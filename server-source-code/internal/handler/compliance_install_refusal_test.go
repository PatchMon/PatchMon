package handler

import (
	"net/http"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

func TestInstallScannerRefusedOnWindows(t *testing.T) {
	f := newPoliciesFixture(t)
	opt := asynq.RedisClientOpt{Addr: miniredis.RunT(t).Addr()}
	client, inspector := asynq.NewClient(opt), asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	h := &ComplianceHandler{hostsStore: store.NewHostsStore(f.d), queueClient: client, queueInspector: inspector}

	queued := func() int {
		t.Helper()
		queues, err := inspector.Queues()
		if err != nil {
			t.Fatal(err)
		}
		if len(queues) == 0 {
			return 0
		}
		info, err := inspector.GetQueueInfo(queue.QueueCompliance)
		if err != nil {
			t.Fatal(err)
		}
		return info.Size
	}
	install := func(osType string) (int, string) {
		t.Helper()
		id := uuid.NewString()
		f.host(id)
		f.exec(`UPDATE hosts SET os_type = $2 WHERE id = $1`, id, osType)
		rec := f.do(h.InstallScanner, http.MethodPost, "/", "", "hostId", id)
		return rec.Code, rec.Body.String()
	}

	code, body := install("Windows Server 2022")
	if code != http.StatusBadRequest || !strings.Contains(body, "OpenSCAP compliance scanning is not available on Windows") {
		t.Errorf("Windows: %d %s", code, body)
	}
	if n := queued(); n != 0 {
		t.Errorf("Windows: %d install jobs queued, want 0", n)
	}
	for i, osType := range []string{"Ubuntu", "FreeBSD"} {
		if code, body := install(osType); code != http.StatusOK || queued() != i+1 {
			t.Errorf("%s: %d %s, %d jobs", osType, code, body, queued())
		}
	}
}
