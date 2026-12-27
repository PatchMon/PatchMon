package commands

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"patchmon-agent/internal/hypervisor"
	"patchmon-agent/internal/hypervisor/pve"
	"patchmon-agent/internal/privileged"
)

// refuseDuringGuestTask returns why work on the node must not start now, or nil. refusal is the text for a running task.
func refuseDuringGuestTask(ctx context.Context, refusal string) error {
	switch busy, err := guestTaskRunning(ctx); {
	case err != nil:
		return fmt.Errorf("PatchMon could not check whether a snapshot of a guest is under way, so nothing was started: %w", err)
	case busy:
		return errors.New(refusal)
	}
	return nil
}

func patchBesideNoSnapshot(ctx context.Context, dryRun bool, patch func() error) error {
	if !dryRun {
		patchesUnderWay.Add(1)
		defer patchesUnderWay.Add(-1)
		if err := refuseDuringGuestTask(ctx, msgNoPatchSnapshot); err != nil {
			return err
		}
	}
	return patch()
}

var guestOpLimits = map[string]time.Duration{
	privileged.OpGuestReadProof:      45 * time.Second,
	privileged.OpGuestCheck:          60 * time.Second,
	privileged.OpGuestSnapshotStatus: 30 * time.Second,
	privileged.OpGuestSnapshotCreate: 600 * time.Second,
	privileged.OpGuestSnapshotDelete: 600 * time.Second,
}

var (
	guestMutating atomic.Bool
	// snapshotInHand is the snapshot this process is preparing or taking. Until its task runs, nothing else shows that it will come.
	snapshotInHand atomic.Pointer[string]
	// These count where root is, so also when their agent has gone.
	patchesUnderWay, restartsUnderWay atomic.Int32
)

// guestTaskRunning runs where root is, and also sees a snapshot task that outlived the process that started it.
var guestTaskRunning = func(ctx context.Context) (bool, error) {
	if guestMutating.Load() {
		return true, nil
	}
	return proxmoxTaskRunning(ctx)
}

// proxmoxTaskRunning looks only for the task itself, not for a snapshot this process is still preparing.
var proxmoxTaskRunning = func(ctx context.Context) (bool, error) {
	if !isHypervisorNode() {
		return false, nil
	}
	return pve.New(hypervisor.DefaultMaxUsedPercent).TaskRunning(ctx)
}

// runGuestOperation runs where root is. It reads policy.yaml again itself, because an agent without the
// helper reaches it without any policy check.
func runGuestOperation(ctx context.Context, req *privileged.Request, policyPath string) (any, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	pol := policyAt(policyPath)
	if err := pol.CheckGuestSnapshots(); err != nil {
		return nil, fmt.Errorf("%w: %w", privileged.ErrRefusedByPolicy, err)
	}
	p, err := hypervisorProvider(pol.GuestSnapshotMaxUsedPercent)
	if err != nil {
		return nil, err
	}
	if req.Detached() {
		if !guestMutating.CompareAndSwap(false, true) {
			return nil, hypervisor.Errorf(hypervisor.CodeProviderBusy, "another snapshot is being taken or removed on this node")
		}
		defer guestMutating.Store(false)
		if patchesUnderWay.Load() > 0 || restartsUnderWay.Load() > 0 {
			return nil, hypervisor.Errorf(hypervisor.CodeProviderBusy, "this node is being patched or is about to restart")
		}
		ctx = context.WithoutCancel(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, guestOpLimits[req.Op])
	defer cancel()
	switch req.Op {
	case privileged.OpGuestReadProof:
		proof, err := p.ReadProof(ctx, *req.Guest)
		if err != nil {
			return nil, err
		}
		return map[string]string{"proof": proof}, nil
	case privileged.OpGuestCheck:
		return codedResult(p.Check(ctx, *req.Guest))
	case privileged.OpGuestSnapshotCreate:
		inHand := snapshotKey(req)
		snapshotInHand.Store(&inHand)
		defer snapshotInHand.Store(nil)
		return codedResult(p.CreateSnapshot(ctx, *req.Guest, *req.Snapshot))
	case privileged.OpGuestSnapshotStatus:
		if inHand := snapshotInHand.Load(); inHand != nil && *inHand == snapshotKey(req) {
			// A running task is reported as such, because it may hang.
			if running, err := proxmoxTaskRunning(ctx); err != nil || !running {
				return hypervisor.State{State: hypervisor.SnapshotCreating}, nil
			}
		}
		return codedResult(p.SnapshotStatus(ctx, *req.Guest, *req.Snapshot))
	case privileged.OpGuestSnapshotDelete:
		if err := p.DeleteSnapshot(ctx, *req.Guest, *req.Snapshot); err != nil {
			return nil, err
		}
		return map[string]bool{"deleted": true}, nil
	}
	return nil, errors.New("unknown guest operation")
}

func snapshotKey(req *privileged.Request) string {
	return req.Guest.ExternalID + " " + req.Snapshot.Name
}

func codedResult[T any](res T, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return res, nil
}

func policyAt(path string) privileged.Policy {
	if path != "" {
		pol, _ := privileged.LoadPolicy(path)
		return pol
	}
	pol, _ := loadHostPolicy()
	return pol
}
