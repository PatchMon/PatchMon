package queue

import (
	"context"
	"time"
)

// Disruption kinds the gate decides on.
const (
	DisruptPatch  = "patch"
	DisruptReboot = "reboot"
)

// DisruptionWait is how long a task the gate holds back waits before asking again.
const DisruptionWait = 30 * time.Second

// batchHoldMax caps the back-off of a run waiting for a free slot in its batch.
const batchHoldMax = 5 * time.Minute

const batchFullReason = "the batch is at its concurrency limit"

// batchHoldDelay doubles DisruptionWait with each hold of a batch run, up to batchHoldMax.
func batchHoldDelay(holds int) time.Duration {
	return min(DisruptionWait<<min(max(holds, 0), 4), batchHoldMax)
}

type disruptionStore interface {
	HostHasActiveRun(ctx context.Context, hostID string) (bool, error)
	HostRebootInProgress(ctx context.Context, hostID string) (bool, error)
	BatchAtLimit(ctx context.Context, batchID string) (bool, error)
}

// canDisrupt decides whether a patch run or reboot may be dispatched to hostID now.
// Every dispatch that disrupts a host goes through it, so cross-host rules have one place to live.
func canDisrupt(ctx context.Context, s disruptionStore, hostID, kind string, batchID *string) (bool, string, error) {
	switch kind {
	case DisruptPatch:
		rebooting, err := s.HostRebootInProgress(ctx, hostID)
		if err != nil {
			return false, "", err
		}
		if rebooting {
			return false, "the host is rebooting", nil
		}
		if batchID != nil {
			full, err := s.BatchAtLimit(ctx, *batchID)
			if err != nil {
				return false, "", err
			}
			if full {
				return false, batchFullReason, nil
			}
		}
	case DisruptReboot:
		busy, err := s.HostHasActiveRun(ctx, hostID)
		if err != nil {
			return false, "", err
		}
		if busy {
			return false, "a patch run is active on the host", nil
		}
	}
	return true, "", nil
}
