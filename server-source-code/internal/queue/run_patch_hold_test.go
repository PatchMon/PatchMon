package queue

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
)

func TestBatchHoldsBackOffAndHostHoldsDoNot(t *testing.T) {
	want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute}
	for i, w := range want {
		if got := batchHoldDelay(i); got != w {
			t.Errorf("batchHoldDelay(%d) = %v, want %v", i, got, w)
		}
	}

	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	h := &RunPatchHandler{queueClient: client, log: slog.Default()}

	hold := func(runID, reason string, holds int, policy bool) (time.Duration, int) {
		t.Helper()
		start := time.Now()
		if err := h.waitToDisrupt(context.Background(), RunPatchPayload{PatchRunID: runID, BatchHolds: holds, PolicyBatch: policy}, reason); err != nil {
			t.Fatal(err)
		}
		info, err := inspector.GetTaskInfo(QueuePatching, RunPatchRetryTaskIDs(runID)[0])
		if err != nil {
			t.Fatal(err)
		}
		var p RunPatchPayload
		_ = json.Unmarshal(info.Payload, &p)
		return info.NextProcessAt.Sub(start), p.BatchHolds
	}
	if wait, holds := hold("batch", batchFullReason, 3, true); !near(wait, 4*time.Minute) || holds != 4 {
		t.Errorf("policy batch hold: retry in %v with holds %d, want 4m and 4", wait, holds)
	}
	if wait, holds := hold("bulk", batchFullReason, 3, false); !near(wait, DisruptionWait) || holds != 3 {
		t.Errorf("manual bulk batch hold: retry in %v with holds %d, want 30s and 3", wait, holds)
	}
	if wait, holds := hold("host", "the host is rebooting", 3, true); !near(wait, DisruptionWait) || holds != 3 {
		t.Errorf("single-host hold: retry in %v with holds %d, want 30s and 3", wait, holds)
	}
}

func near(got, want time.Duration) bool {
	d := got - want
	return d > -2*time.Second && d < 2*time.Second
}
