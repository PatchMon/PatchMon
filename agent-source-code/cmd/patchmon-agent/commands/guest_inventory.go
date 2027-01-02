package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/hypervisor"
	"patchmon-agent/internal/hypervisor/pve"
	"patchmon-agent/internal/privileged"
)

const (
	capabilityGuestInventory = "guest-inventory"

	guestInventoryInterval = 15 * time.Minute
	guestInventoryTimeout  = 5 * time.Minute
	guestInventoryMinGap   = 30 * time.Second
	guestInventoryJitter   = 5 * time.Second

	// Both maxima together stay below guestInventoryInterval.
	guestRetryShortest  = 10 * time.Second
	guestRetryLongest   = 10 * time.Minute
	guestRetryMaxJitter = 30 * time.Second

	// After a restart of the node Proxmox does not know its guests' states yet, so the list is sent again soon.
	guestStateRetries = 3
	guestStateRetry   = time.Minute
)

var isHypervisorNode = pve.Installed

var hypervisorProvider = func(maxUsedPercent int) (hypervisor.Provider, error) {
	if !isHypervisorNode() {
		return nil, hypervisor.ErrNone
	}
	return pve.New(maxUsedPercent), nil
}

var guestListRunning atomic.Bool

// collectGuestInventory runs where root is. policyPath is the file the helper checked; empty means this platform's own.
func collectGuestInventory(ctx context.Context, policyPath string) (*hypervisor.Inventory, error) {
	pol := policyAt(policyPath)
	p, err := hypervisorProvider(pol.GuestSnapshotMaxUsedPercent)
	if err != nil {
		return nil, err
	}
	if !guestListRunning.CompareAndSwap(false, true) {
		return nil, errors.New("the guests are already being listed")
	}
	defer guestListRunning.Store(false)
	ctx, cancel := context.WithTimeout(ctx, guestInventoryTimeout)
	defer cancel()
	return hypervisor.Collect(ctx, p, pol.CheckGuestInventory() == nil, hypervisor.SnapshotPolicy{
		Allowed:        pol.CheckGuestSnapshots() == nil,
		MaxUsedPercent: pol.GuestSnapshotMaxUsedPercent,
	})
}

var guestInventoryWake = make(chan struct{}, 1)

// requestGuestInventory asks for a guest list soon; requests made while one is waiting are merged.
func requestGuestInventory() {
	select {
	case guestInventoryWake <- struct{}{}:
	default:
	}
}

func startGuestInventory(stopCh <-chan struct{}) {
	r := &guestReporter{
		marker: filepath.Join(filepath.Dir(cfgManager.GetConfigFile()), "guest-list-sent"),
		isNode: isHypervisorNode,
		send: func(ctx context.Context) (*hypervisor.Inventory, error) {
			return sendGuestInventory(ctx, privRunner(), client.New(cfgManager, logger))
		},
		sendGone: func(ctx context.Context) error {
			return client.New(cfgManager, logger).SendNotAHypervisor(ctx)
		},
		sendAgain: func(after time.Duration) { time.AfterFunc(after, requestGuestInventory) },
		goneAfter: guestInventoryInterval,
	}
	go guestInventoryLoop(stopCh, guestInventoryWake, guestInventoryInterval, guestInventoryMinGap, guestInventoryJitter, r.report)
}

type guestReporter struct {
	// marker exists while the server may hold a guest list from this host.
	marker    string
	isNode    func() bool
	send      func(context.Context) (*hypervisor.Inventory, error)
	sendGone  func(context.Context) error
	sendAgain func(after time.Duration)
	goneAfter time.Duration

	// unavailable: the server has no guest lists; only a new connection is worth another try.
	unavailable bool
	absentSince time.Time
	// deferred counts the answers in a row that asked this host to wait.
	deferred int
	// unknownStates counts the lists in a row that had a guest in an unknown state.
	unknownStates int
}

// report returns how long to wait before the next try when the server asked for a wait, otherwise zero.
func (r *guestReporter) report(woken bool) time.Duration {
	ctx, cancel := context.WithTimeout(context.Background(), guestInventoryTimeout+time.Minute)
	defer cancel()
	if !r.isNode() {
		return r.reportGone(ctx)
	}
	r.absentSince = time.Time{}
	if r.unavailable && !woken {
		return 0
	}
	inv, err := r.send(ctx)
	var refused *client.GuestInventoryError
	r.unavailable = errors.As(err, &refused) && refused.NotSupported()
	wait := r.askedToWait(err)
	switch {
	case wait > 0:
	case r.unavailable:
		logger.Debug("guest inventory: this server does not accept guest lists")
	case err != nil:
		warnUnlessStopping(err, "guest inventory: not sent")
	default:
		if _, err := os.Lstat(r.marker); os.IsNotExist(err) {
			if err := os.WriteFile(r.marker, nil, 0o600); err != nil {
				logger.WithError(err).Warn("guest inventory: could not record that a list was sent")
			}
		}
		r.followUp(inv)
	}
	return wait
}

func (r *guestReporter) followUp(inv *hypervisor.Inventory) {
	if !slices.ContainsFunc(inv.Guests, func(g hypervisor.Guest) bool { return g.State == hypervisor.StateUnknown }) {
		r.unknownStates = 0
		return
	}
	if r.unknownStates++; r.unknownStates <= guestStateRetries {
		r.sendAgain(guestStateRetry + rand.N(guestStateRetry+1))
	}
}

func (r *guestReporter) askedToWait(err error) time.Duration {
	var refused *client.GuestInventoryError
	if !errors.As(err, &refused) || refused.RetryAfter <= 0 {
		r.deferred = 0
		return 0
	}
	r.deferred++
	wait := min(max(refused.RetryAfter, guestRetryShortest), guestRetryLongest)
	wait += rand.N(min(wait, guestRetryMaxJitter) + 1)
	log := logger.WithError(err).WithField("next_try_in", wait.Round(time.Second).String())
	if r.deferred == 2 {
		log.Warn("guest inventory: the server is still busy")
	} else {
		log.Debug("guest inventory: the server asked to wait")
	}
	return wait
}

// reportGone waits goneAfter first, because pvesh is missing for a moment while its package is upgraded.
func (r *guestReporter) reportGone(ctx context.Context) time.Duration {
	if _, err := os.Lstat(r.marker); err != nil {
		return 0
	}
	if r.absentSince.IsZero() {
		r.absentSince = time.Now()
	}
	if time.Since(r.absentSince) < r.goneAfter {
		return 0
	}
	err := r.sendGone(ctx)
	if wait := r.askedToWait(err); wait > 0 {
		return wait
	}
	var refused *client.GuestInventoryError
	if err != nil && (!errors.As(err, &refused) || !refused.NotSupported()) {
		warnUnlessStopping(err, "guest inventory: could not tell the server that this host is no longer a hypervisor")
		return 0
	}
	logger.Info("This host no longer runs a hypervisor; its guest list is closed")
	if err := os.Remove(r.marker); err != nil {
		logger.WithError(err).Warn("guest inventory: could not remove the record of a sent list")
	}
	return 0
}

// guestInventoryLoop sends on every wake and interval, but not before a wait that send returned has passed.
func guestInventoryLoop(stopCh, wake <-chan struct{}, interval, minGap, jitter time.Duration, send func(woken bool) time.Duration) {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	var last, notBefore time.Time
	for {
		woken := false
		select {
		case <-stopCh:
			return
		case <-wake:
			woken = true
			wait := rand.N(jitter+1) + max(minGap-time.Since(last), time.Until(notBefore), 0)
			select {
			case <-stopCh:
				return
			case <-time.After(wait):
			}
		case <-timer.C:
		}
		last = time.Now()
		next := interval
		if wait := send(woken); wait > 0 {
			next, notBefore = wait, time.Now().Add(wait)
		}
		timer.Reset(next)
	}
}

func sendGuestInventory(ctx context.Context, runner privileged.Runner, c *client.Client) (*hypervisor.Inventory, error) {
	res, err := runner.Run(ctx, &privileged.Request{Op: privileged.OpGuestList}, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("listing guests: %w", err)
	}
	var inv hypervisor.Inventory
	if err := json.Unmarshal(res, &inv); err != nil {
		return nil, fmt.Errorf("decoding the guest list: %w", err)
	}
	if err := c.SendGuestInventory(ctx, &inv); err != nil {
		return nil, err
	}
	logger.WithField("guests", len(inv.Guests)).WithField("allowed", inv.InventoryAllowed).Debug("Guest inventory sent")
	return &inv, nil
}
