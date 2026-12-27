package license

import (
	"context"
	"errors"
	"fmt"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// SeatCheck implements store.SeatPolicy; entitlements are resolved before the transaction so it never waits on a second connection.
func (s *Service) SeatCheck(ctx context.Context, h *models.Host) (func(context.Context, store.SeatTx) error, error) {
	e, err := s.entitlementsStrict(ctx)
	if err != nil {
		return nil, unavailable(err)
	}
	var limits []LimitInfo
	for _, l := range registeredLimits() {
		if l.Consumes != nil && l.Consumes(h) {
			limits = append(limits, l)
		}
	}
	elsewhere, err := s.elsewhereFor(ctx, e, limits)
	if err != nil {
		return nil, unavailable(err)
	}
	return func(ctx context.Context, tx store.SeatTx) error {
		if err := s.admitSeat(ctx, tx, e, h, true); err != nil {
			return unavailable(err)
		}
		for _, l := range limits {
			if err := s.admitLimit(ctx, tx, e, elsewhere, l, h); err != nil {
				return unavailable(err)
			}
		}
		return nil
	}, nil
}

func (s *Service) admitSeat(ctx context.Context, tx store.SeatTx, e Entitlements, h *models.Host, isNew bool) error {
	licCap := e.licenceHostCap()
	if e.RegistryMaxHosts == nil && licCap == nil {
		return nil
	}
	held, err := tx.HeldByDeletedMachine(ctx, h.MachineID)
	if err != nil {
		return err
	}
	if held {
		return nil
	}
	seats, err := tx.Seats(ctx)
	if err != nil {
		return err
	}
	full := func(limit int) (bool, error) {
		if seats < limit {
			return false, nil
		}
		if isNew {
			return true, nil
		}
		c, err := tx.OverLimit(ctx)
		return c.Working >= limit, err
	}
	if e.RegistryMaxHosts != nil {
		refuse, err := full(*e.RegistryMaxHosts)
		if err != nil {
			return err
		}
		if refuse {
			return s.refusedHost(ctx, hostLimitRefusal(*e.RegistryMaxHosts, seats))
		}
		if isNew {
			rows, err := tx.TotalHosts(ctx)
			if err != nil {
				return err
			}
			if rows >= *e.RegistryMaxHosts {
				return s.refusedHost(ctx, hostLimitRefusal(*e.RegistryMaxHosts, seats))
			}
		}
	}
	if licCap != nil && seats >= *licCap {
		if e.OverLimit == licfmt.OverLimitBlock {
			refuse, err := full(*licCap)
			if err != nil {
				return err
			}
			if refuse {
				return s.refusedHost(ctx, hostLimitRefusal(*licCap, seats))
			}
			return nil
		}
		s.log.Warn("licence host limit exceeded; enrolling because the licence is in warn mode", "max_hosts", *licCap, "active_hosts_30d", seats)
	}
	return nil
}

func (s *Service) admitLimit(ctx context.Context, tx store.SeatTx, e Entitlements, elsewhere Usage, l LimitInfo, h *models.Host) error {
	if st := e.Module(l.Module); st != ModuleActive {
		return s.moduleRefusal(ctx, l.Module, st)
	}
	key, label, usage := l.Key, l.Label, l.Usage
	limit, capped := e.Limits[l.Key]
	if c := l.Combined; c != nil && c.Usage != nil {
		if shared, ok := e.Limits[c.Key]; ok {
			hostID := ""
			if h != nil {
				hostID = h.ID
			}
			key, label, limit, capped = c.Key, c.Label, shared, true
			usage = func(ctx context.Context, tx store.SeatTx) (int, error) { return c.Usage(ctx, tx, hostID) }
		}
	}
	if !capped || usage == nil {
		return nil
	}
	used, err := usage(ctx, tx)
	if err != nil {
		return err
	}
	used += elsewhere.Limits[key]
	if used < limit {
		return nil
	}
	if e.OverLimit == licfmt.OverLimitBlock {
		body := map[string]any{
			"error":     fmt.Sprintf("Licence limit reached: %s", label),
			"code":      "module_limit_reached",
			"limit_key": key,
		}
		if !inWorkspace(ctx) {
			body["limit"], body["used"] = limit, used
		}
		return s.refusedHost(ctx, &Refusal{Body: body})
	}
	s.log.Warn("licence limit exceeded; allowing because the licence is in warn mode", "limit_key", key, "limit", limit, "used", used)
	return nil
}

const seatWindow = 30 * 24 * time.Hour

func reportedInWindow(h *models.Host, now time.Time) bool {
	since := now.Add(-seatWindow)
	if h.Status == "pending" {
		return !h.CreatedAt.Before(since)
	}
	return !h.LastUpdate.Before(since)
}

func holdsSeat(h *models.Host, now time.Time) bool {
	if h.ReadOnlyReleasedAt != nil && !h.ReadOnlyReleasedAt.Before(now.Add(-seatWindow)) {
		return true
	}
	return reportedInWindow(h, now)
}

// AdmitHostChange admits an existing host that is about to report: one outside the seat window must take a seat again,
// and one that would start consuming a limit must fit under it.
func (s *Service) AdmitHostChange(ctx context.Context, before, after *models.Host) error {
	if before.ReadOnlyAt != nil {
		return ReadOnlyRefusal()
	}
	needSeat := !holdsSeat(before, s.now().UTC())
	var pending []LimitInfo
	for _, l := range registeredLimits() {
		if l.Consumes != nil && l.Consumes(after) && (needSeat || !l.Consumes(before)) {
			pending = append(pending, l)
		}
	}
	if !needSeat && len(pending) == 0 {
		return nil
	}
	e, err := s.entitlementsStrict(ctx)
	if err != nil {
		return unavailable(err)
	}
	elsewhere, err := s.elsewhereFor(ctx, e, pending)
	if err != nil {
		return unavailable(err)
	}
	err = s.store.WithSeatLock(ctx, func(tx store.SeatTx) error {
		if needSeat {
			if err := s.admitSeat(ctx, tx, e, after, false); err != nil {
				return err
			}
		}
		for _, l := range pending {
			if err := s.admitLimit(ctx, tx, e, elsewhere, l, before); err != nil {
				return err
			}
			if l.Mark != nil && !l.Consumes(before) {
				if err := l.Mark(ctx, tx, before.ID); err != nil {
					return err
				}
			}
		}
		if needSeat {
			return tx.RecordSeat(ctx, before.ID, after.MachineID)
		}
		return nil
	})
	if r, ok := AsRefusal(err); ok && r.Body["code"] == CodeHostLimitReached {
		s.markReadOnly(ctx, before)
	}
	return unavailable(err)
}

// TouchSeat records a report from a host in the seat ledger.
func (s *Service) TouchSeat(ctx context.Context, h *models.Host) {
	if h == nil {
		return
	}
	if err := s.store.TouchSeat(ctx, h.MachineID, h.ID); err != nil {
		s.log.Debug("seat ledger write failed", "host_id", h.ID, "error", err)
	}
}

func (s *Service) refusedHost(ctx context.Context, r *Refusal) *Refusal {
	host := hostctx.TenantHostKey(ctx)
	now := s.now()
	s.mu.Lock()
	if s.refused == nil {
		s.refused = map[string]time.Time{}
	}
	due := now.Sub(s.refused[host]) >= time.Hour
	if due {
		s.refused[host] = now
	}
	s.mu.Unlock()
	if due {
		go s.record(context.WithoutCancel(ctx), "", "license.host_limit_refused", false, map[string]any{"code": r.Body["code"]})
	}
	return r
}

// ErrUnavailable means the licence state or seat count could not be read, so a host was not admitted.
var ErrUnavailable = errors.New("licence check unavailable")

func unavailable(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := AsRefusal(err); ok {
		return err
	}
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}

func hostLimitRefusal(max, seats int) *Refusal {
	return &Refusal{Body: map[string]any{
		"error":            "Licence host limit reached",
		"code":             CodeHostLimitReached,
		"max_hosts":        max,
		"active_hosts_30d": seats,
	}}
}
