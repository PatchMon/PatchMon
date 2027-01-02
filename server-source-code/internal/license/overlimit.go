package license

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// Refusal codes an agent backs off on.
const (
	CodeHostLimitReached = "host_limit_reached"
	CodeHostReadOnly     = "host_read_only"
)

const (
	hostsChangedTimeout = 10 * time.Second
	maxRemovalsPerSweep = 50
)

// RefusalRetryAfter is how long a refused agent is asked to wait before it calls again.
const RefusalRetryAfter = 6 * time.Hour

// BlockingMaxHosts is the host limit that refuses hosts: the registry limit, and on Cloud the licence limit in block mode.
func (e Entitlements) BlockingMaxHosts() *int {
	limit := e.RegistryMaxHosts
	if lic := e.licenceHostCap(); lic != nil && e.OverLimit == licfmt.OverLimitBlock {
		limit = minCap(limit, lic)
	}
	return limit
}

// ReadOnlyRefusal is the answer to an agent whose host is read-only.
func ReadOnlyRefusal() *Refusal {
	return &Refusal{Body: map[string]any{
		"error": "This host is read-only because the plan's host limit is exceeded",
		"code":  CodeHostReadOnly,
	}}
}

// WholeHost reports whether a refusal applies to every request from the host, whatever it sends.
func WholeHost(r *Refusal) bool {
	code, _ := r.Body["code"].(string)
	return code == CodeHostReadOnly || code == CodeHostLimitReached
}

// HostRefusalBody is the JSON an agent receives for a refusal, with the retry hint.
func HostRefusalBody(r *Refusal) []byte {
	body := make(map[string]any, len(r.Body)+1)
	for k, v := range r.Body {
		body[k] = v
	}
	body["retry_after_seconds"] = int(RefusalRetryAfter.Seconds())
	b, _ := json.Marshal(body)
	return b
}

// WriteHostRefusal writes an agent refusal as 402 with Retry-After.
func WriteHostRefusal(w http.ResponseWriter, body []byte, retryAfterSeconds int) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds))
	w.WriteHeader(http.StatusPaymentRequired)
	_, _ = w.Write(body)
}

// SetReadOnlyHooks wires the store of remembered agent refusals, reset when read-only state changes, and
// the function that closes the agent connections of hosts that became read-only in the context named by scope.
func (s *Service) SetReadOnlyHooks(refusals *store.AgentRefusalStore, disconnect func(scope string, hosts []store.SeatHost)) {
	s.mu.Lock()
	s.refusals, s.disconnect = refusals, disconnect
	s.mu.Unlock()
}

func (s *Service) resetRefusals(ctx context.Context) {
	s.mu.Lock()
	r := s.refusals
	s.mu.Unlock()
	r.Reset(ctx)
}

func (s *Service) disconnectHosts(scope string, hosts []store.SeatHost) {
	s.mu.Lock()
	d := s.disconnect
	s.mu.Unlock()
	if d != nil {
		d(scope, hosts)
	}
}

func (s *Service) entryFor(ctx context.Context) (*hostctx.Entry, bool) {
	host := hostctx.TenantHostKey(ctx)
	if s.registry == nil || host == "" {
		return s.entry(ctx), true
	}
	entry := s.registry.GetByHost(host)
	return entry, entry != nil && entry.Identity() == s.contextIdentity(ctx, host)
}

func (s *Service) entitlementsFor(ctx context.Context) (Entitlements, bool) {
	entry, ok := s.entryFor(ctx)
	if !ok {
		return Entitlements{}, false
	}
	v, err := s.verifiedErr(ctx, hostctx.TenantHostKey(ctx))
	if err != nil {
		s.log.Warn("licence state unavailable; read-only hosts left as they are", "error", err)
		return Entitlements{}, false
	}
	return merge(entry, v), true
}

func needsReconcile(limit *int, c store.OverLimitCounts) bool {
	if limit == nil {
		return c.ReadOnly > 0
	}
	return c.Working > *limit || (c.Working < *limit && c.ReadOnly > 0)
}

// HostsChanged brings the read-only hosts of the context in ctx in line with its host limit;
// it implements store.SeatPolicy and runs after hosts are added or deleted and after the licence changes.
func (s *Service) HostsChanged(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hostsChangedTimeout)
	defer cancel()
	s.resetRefusals(ctx)
	e, ok := s.entitlementsFor(ctx)
	if !ok {
		return
	}
	if _, err := s.reconcile(ctx, e.BlockingMaxHosts()); err != nil {
		s.log.Warn("read-only hosts not reconciled", "context", hostctx.TenantHostKey(ctx), "error", err)
	}
}

func (s *Service) reconcile(ctx context.Context, limit *int) (bool, error) {
	c, err := s.store.OverLimit(ctx)
	if err != nil {
		return false, err
	}
	if !needsReconcile(limit, c) {
		return false, nil
	}
	var marked, released []store.SeatHost
	err = s.store.WithSeatLock(ctx, func(tx store.SeatTx) error {
		c, err := tx.OverLimit(ctx)
		if err != nil {
			return err
		}
		switch {
		case limit == nil:
			released, err = tx.ReleaseAllReadOnly(ctx)
		case c.Working > *limit:
			marked, err = tx.MarkNewestReadOnly(ctx, c.Working-*limit)
		case c.Working < *limit && c.ReadOnly > 0:
			released, err = tx.ReleaseOldestReadOnly(ctx, min(*limit-c.Working, c.ReadOnly))
		}
		return err
	})
	if err != nil {
		return false, err
	}
	if len(marked)+len(released) == 0 {
		return false, nil
	}
	s.resetRefusals(ctx)
	host := hostctx.TenantHostKey(ctx)
	if len(marked) > 0 {
		s.log.Warn("hosts made read-only: the context is over its host limit", "context", host, "hosts", len(marked), "max_hosts", *limit)
		s.record(ctx, "", "license.hosts_read_only", true, map[string]any{"hosts": len(marked), "max_hosts": *limit, "host_ids": hostIDs(marked)})
		s.disconnectHosts(host, marked)
	}
	if len(released) > 0 {
		s.log.Info("read-only hosts returned to service", "context", host, "hosts", len(released))
		s.record(ctx, "", "license.hosts_read_only_released", true, map[string]any{"hosts": len(released), "host_ids": hostIDs(released)})
	}
	return true, nil
}

func hostIDs(hosts []store.SeatHost) []string {
	out := make([]string, len(hosts))
	for i, h := range hosts {
		out[i] = h.ID
	}
	return out
}

func (s *Service) markReadOnly(ctx context.Context, h *models.Host) {
	ctx = context.WithoutCancel(ctx)
	changed, err := s.store.MarkHostReadOnly(ctx, h.ID)
	if err != nil {
		s.log.Warn("host not marked read-only", "host_id", h.ID, "error", err)
		return
	}
	if !changed {
		return
	}
	s.record(ctx, "", "license.hosts_read_only", true, map[string]any{"hosts": 1, "host_ids": []string{h.ID}, "reason": "returned_over_limit"})
	if h.ApiID != "" {
		s.disconnectHosts(hostctx.TenantHostKey(ctx), []store.SeatHost{{ID: h.ID, ApiID: h.ApiID}})
	}
	s.HostsChanged(ctx)
}

// SetHostsRemovedHook sets what runs once per context after a sweep has removed hosts.
func (s *Service) SetHostsRemovedHook(removed func(ctx context.Context, host string)) {
	s.mu.Lock()
	s.removed = removed
	s.mu.Unlock()
}

func (s *Service) sweepReadOnly(ctx context.Context, host string) {
	if host != "" && hostctx.TenantHostKey(ctx) != host {
		ctx = hostctx.WithEntry(ctx, &hostctx.Entry{Host: host})
	}
	e, ok := s.entitlementsFor(ctx)
	if !ok {
		return
	}
	if _, err := s.reconcile(ctx, e.BlockingMaxHosts()); err != nil {
		s.log.Warn("read-only hosts not reconciled", "context", host, "error", err)
		return
	}
	s.removeExpired(ctx, host)
}

func (s *Service) removeExpired(ctx context.Context, host string) {
	days := s.cfg.ReadOnlyRemovalDays
	if !s.cfg.ReadOnlyRemoval || days < 1 {
		return
	}
	due, err := s.store.ReadOnlyFor(ctx, days)
	if err != nil {
		s.log.Warn("read-only hosts due for removal not listed", "context", host, "error", err)
		return
	}
	if len(due) > maxRemovalsPerSweep {
		s.log.Warn("more read-only hosts are due for removal than one sweep removes; the rest wait for the next sweep",
			"context", host, "due", len(due), "removing", maxRemovalsPerSweep)
		due = due[:maxRemovalsPerSweep]
	}
	gone := 0
	for _, h := range due {
		removed, err := s.store.DeleteReadOnlyFor(ctx, h.ID, days)
		if err != nil {
			s.log.Error("read-only host not removed", "context", host, "host_id", h.ID, "error", err)
			continue
		}
		if !removed {
			continue
		}
		gone++
		s.log.Warn("removed a host that stayed read-only past the removal period",
			"context", host, "host_id", h.ID, "friendly_name", h.FriendlyName, "read_only_at", h.ReadOnlyAt, "removal_days", days)
		s.record(ctx, "", "license.read_only_host_removed", true, map[string]any{
			"host_id": h.ID, "friendly_name": h.FriendlyName, "hostname": h.Hostname,
			"enrolled_at": h.CreatedAt, "read_only_at": h.ReadOnlyAt, "removal_days": days,
		})
	}
	s.mu.Lock()
	hook := s.removed
	s.mu.Unlock()
	if gone > 0 && hook != nil {
		hook(ctx, host)
	}
}

// ReadOnlySummary describes the read-only hosts of one context.
type ReadOnlySummary struct {
	Hosts            int        `json:"read_only_hosts"`
	MaxHosts         *int       `json:"max_hosts"`
	Since            *time.Time `json:"read_only_since"`
	RemovalEnabled   bool       `json:"removal_enabled"`
	RemovalAfterDays int        `json:"removal_after_days"`
	WarningDays      int        `json:"warning_days"`
	WarningAt        *time.Time `json:"warning_at"`
	RemovalAt        *time.Time `json:"removal_at"`
	UpgradeURL       string     `json:"upgrade_url,omitempty"`
}

func (s *Service) summarise(c store.OverLimitCounts, limit *int) ReadOnlySummary {
	sum := ReadOnlySummary{
		Hosts: c.ReadOnly, MaxHosts: limit, Since: c.EarliestReadOnlyAt,
		RemovalEnabled: s.cfg.ReadOnlyRemoval, RemovalAfterDays: s.cfg.ReadOnlyRemovalDays, WarningDays: s.cfg.ReadOnlyWarningDays,
		UpgradeURL: s.cfg.UpgradeURL,
	}
	if sum.RemovalEnabled && sum.Since != nil {
		removal := sum.Since.AddDate(0, 0, sum.RemovalAfterDays)
		warning := removal.AddDate(0, 0, -sum.WarningDays)
		sum.RemovalAt, sum.WarningAt = &removal, &warning
	}
	return sum
}

// ReadOnlySummary returns the read-only host count and removal dates of the request's context.
func (s *Service) ReadOnlySummary(ctx context.Context) (ReadOnlySummary, error) {
	c, err := s.store.OverLimit(ctx)
	if err != nil {
		return ReadOnlySummary{}, err
	}
	if inWorkspace(ctx) {
		return ReadOnlySummary{Hosts: c.ReadOnly}, nil
	}
	return s.summarise(c, s.Entitlements(ctx).BlockingMaxHosts()), nil
}

func rfc3339(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
