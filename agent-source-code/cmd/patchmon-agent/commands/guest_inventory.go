package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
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
	// A server without this endpoint answers 404; only a new connection is worth another try.
	unavailable := false
	send := func(woken bool) {
		if !isHypervisorNode() || unavailable && !woken {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), guestInventoryTimeout+time.Minute)
		defer cancel()
		err := sendGuestInventory(ctx, privRunner(), client.New(cfgManager, logger))
		var refused *client.GuestInventoryError
		unavailable = errors.As(err, &refused) && refused.Status == http.StatusNotFound
		switch {
		case unavailable:
			logger.Debug("guest inventory: this server does not accept guest lists")
		case err != nil:
			warnUnlessStopping(err, "guest inventory: not sent")
		}
	}
	go guestInventoryLoop(stopCh, guestInventoryWake, guestInventoryInterval, guestInventoryMinGap, guestInventoryJitter, send)
}

func guestInventoryLoop(stopCh, wake <-chan struct{}, interval, minGap, jitter time.Duration, send func(woken bool)) {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	var last time.Time
	for {
		woken := false
		select {
		case <-stopCh:
			return
		case <-wake:
			woken = true
			wait := rand.N(jitter + 1)
			if !last.IsZero() {
				wait += max(minGap-time.Since(last), 0)
			}
			select {
			case <-stopCh:
				return
			case <-time.After(wait):
			}
		case <-timer.C:
		}
		last = time.Now()
		send(woken)
		timer.Reset(interval)
	}
}

func sendGuestInventory(ctx context.Context, runner privileged.Runner, c *client.Client) error {
	res, err := runner.Run(ctx, &privileged.Request{Op: privileged.OpGuestList}, nil, nil)
	if err != nil {
		return fmt.Errorf("listing guests: %w", err)
	}
	var inv hypervisor.Inventory
	if err := json.Unmarshal(res, &inv); err != nil {
		return fmt.Errorf("decoding the guest list: %w", err)
	}
	if err := c.SendGuestInventory(ctx, &inv); err != nil {
		return err
	}
	logger.WithField("guests", len(inv.Guests)).WithField("allowed", inv.InventoryAllowed).Debug("Guest inventory sent")
	return nil
}
