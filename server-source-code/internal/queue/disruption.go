package queue

import (
	"context"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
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

const (
	batchFullReason = "the batch is at its concurrency limit"
	nodeBusyReason  = "the host's hypervisor is being patched or rebooted"
)

// nodeBusyWait is how long a run with a snapshot waits for its node. Then it starts, and its failure rule decides.
const nodeBusyWait = 2 * time.Hour

// coordinationDefaultWait is how long a job a coordination rule holds back waits when neither the rule
// nor the run's dispatch deadline sets it.
const coordinationDefaultWait = 2 * time.Hour

// batchHoldDelay doubles DisruptionWait with each hold of a batch run, up to batchHoldMax.
func batchHoldDelay(holds int) time.Duration {
	return min(DisruptionWait<<min(max(holds, 0), 4), batchHoldMax)
}

type disruptionStore interface {
	PatchRunHold(ctx context.Context, hostID string) (*store.RunHold, error)
	HostRebootInProgress(ctx context.Context, hostID string) (bool, error)
	BatchAtLimit(ctx context.Context, batchID string) (bool, error)
	CoordinationHold(ctx context.Context, hostID string, reboot bool, dueAt time.Time) (*store.CoordinationHold, error)
	GuestIsPatching(ctx context.Context, nodeHostID string) (bool, error)
	NodeIsBusy(ctx context.Context, nodeHostID string) (bool, error)
}

// disruption is what the gate is asked about.
type disruption struct {
	hostID, kind string
	batchID      *string
	// dueAt is when the job became due; coordination "after" rules compare predecessors with it.
	dueAt time.Time
	// dryRun marks a validation run, which disrupts nothing, so coordination rules do not hold it.
	dryRun bool
	// nodeID is the hypervisor of a guest whose run has actions, which needs the node to stay up.
	nodeID string
}

// canDisrupt decides whether a patch run or reboot may be dispatched now. Every dispatch that disrupts a
// host goes through it, so cross-host rules have one place to live; a coordination rule that holds the job
// back is returned too.
func canDisrupt(ctx context.Context, s disruptionStore, d disruption) (bool, string, *store.CoordinationHold, error) {
	ok, why, err := hostCanDisrupt(ctx, s, d.hostID, d.kind, d.batchID)
	if err != nil || !ok || d.dryRun {
		return ok, why, nil, err
	}
	if guest, err := s.GuestIsPatching(ctx, d.hostID); err != nil {
		return false, "", nil, err
	} else if guest {
		return false, "a guest of this host is being patched", nil, nil
	}
	if d.nodeID != "" {
		if busy, err := s.NodeIsBusy(ctx, d.nodeID); err != nil {
			return false, "", nil, err
		} else if busy {
			return false, nodeBusyReason, nil, nil
		}
	}
	hold, err := s.CoordinationHold(ctx, d.hostID, d.kind == DisruptReboot, d.dueAt)
	if err != nil || hold == nil {
		return err == nil, "", nil, err
	}
	return false, hold.Reason, hold, nil
}

// coordinationDeadline is when a job held since since by hold gives up: the rule's wait, else the run's
// dispatch deadline, else coordinationDefaultWait.
func coordinationDeadline(hold *store.CoordinationHold, since time.Time, dispatchDeadline *time.Time) time.Time {
	switch {
	case hold.WaitMinutes != nil:
		return since.Add(time.Duration(*hold.WaitMinutes) * time.Minute)
	case dispatchDeadline != nil:
		return *dispatchDeadline
	}
	return since.Add(coordinationDefaultWait)
}

// coordinationFailure is the reason a job held past its wait fails with.
func coordinationFailure(hold *store.CoordinationHold) string {
	return "Held back by coordination rule \"" + hold.RuleName + "\" past its wait: " + hold.Reason
}

func hostCanDisrupt(ctx context.Context, s disruptionStore, hostID, kind string, batchID *string) (bool, string, error) {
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
		hold, err := s.PatchRunHold(ctx, hostID)
		if err != nil {
			return false, "", err
		}
		if hold != nil {
			return false, hold.Message(), nil
		}
	}
	return true, "", nil
}
