package queue

import (
	"context"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type fakeDisruption struct{ activeRun, rebooting, batchFull bool }

func (f fakeDisruption) PatchRunHold(context.Context, string) (*store.RunHold, error) {
	if f.activeRun {
		return &store.RunHold{RunID: "run", Status: "running"}, nil
	}
	return nil, nil
}
func (f fakeDisruption) HostRebootInProgress(context.Context, string) (bool, error) {
	return f.rebooting, nil
}
func (f fakeDisruption) BatchAtLimit(context.Context, string) (bool, error) { return f.batchFull, nil }
func (f fakeDisruption) CoordinationHold(context.Context, string, bool, time.Time) (*store.CoordinationHold, error) {
	return nil, nil
}

func TestCanDisrupt(t *testing.T) {
	batch := "b1"
	cases := []struct {
		name  string
		s     fakeDisruption
		kind  string
		batch *string
		want  bool
	}{
		{"patch on a quiet host", fakeDisruption{}, DisruptPatch, nil, true},
		{"patch while the host reboots", fakeDisruption{rebooting: true}, DisruptPatch, nil, false},
		{"patch in a full batch", fakeDisruption{batchFull: true}, DisruptPatch, &batch, false},
		{"batch limit ignored without a batch", fakeDisruption{batchFull: true}, DisruptPatch, nil, true},
		{"patch is not blocked by its own run", fakeDisruption{activeRun: true}, DisruptPatch, nil, true},
		{"reboot on a quiet host", fakeDisruption{}, DisruptReboot, nil, true},
		{"reboot during a patch run", fakeDisruption{activeRun: true}, DisruptReboot, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, why, _, err := canDisrupt(context.Background(), tc.s, disruption{hostID: "h1", kind: tc.kind, batchID: tc.batch})
			if err != nil || ok != tc.want || (!ok && why == "") {
				t.Fatalf("ok=%v why=%q err=%v, want %v", ok, why, err, tc.want)
			}
		})
	}
}

func (f fakeDisruption) GuestIsPatching(context.Context, string) (bool, error) { return false, nil }

func (f fakeDisruption) NodeIsBusy(context.Context, string) (bool, error) { return false, nil }
