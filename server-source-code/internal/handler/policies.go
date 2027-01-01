package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
)

const (
	maxPolicyBody        = 256 << 10
	maxPolicyName        = 100
	maxPolicyDescription = 1000
	maxPolicyPriority    = 1000000
)

// Audit events for policy changes.
const (
	auditEventPolicyCreated          = "policy_created"
	auditEventPolicyUpdated          = "policy_updated"
	auditEventPolicyDeleted          = "policy_deleted"
	auditEventPoliciesReordered      = "policies_reordered"
	auditEventPolicyAssignmentAdded  = "policy_assignment_added"
	auditEventPolicyAssignmentRemove = "policy_assignment_removed"
	auditEventHostOverrideSet        = "host_policy_override_set"
	auditEventHostOverrideCleared    = "host_policy_override_cleared"
	auditEventUpgradeNotesAcked      = "policy_upgrade_notes_acknowledged"
)

// VulnScanEnqueuer queues tasks; *asynq.Client satisfies it.
type VulnScanEnqueuer interface {
	EnqueueContext(ctx context.Context, task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error)
}

// VulnScanFlips hands the hosts whose CVE scanning a change may have turned on to a per-context queue
// task, which checks again and asks their agents to scan. Take Before, make the change, then call After;
// it does nothing until a queue is set, which NewRouter does only when a module handles the task.
type VulnScanFlips struct {
	resolver *policy.Resolver
	queue    VulnScanEnqueuer
	awaiting func(ctx context.Context, apiID string) (string, string, bool, error)
	agents   func(apiID string) agentregistry.ConnectionInfo
	scans    *ScanIntervals
}

// UseScanIntervals makes After also send agents the compliance scan interval a change gave them.
func (v *VulnScanFlips) UseScanIntervals(s *ScanIntervals) {
	if v != nil {
		v.scans = s
	}
}

// UseStore lets Reconnected read whether a host has scanned since its scanning was turned on.
func (v *VulnScanFlips) UseStore(s *store.PoliciesStore) {
	if v != nil && s != nil {
		v.awaiting = s.HostAwaitsVulnScan
	}
}

// UseRegistry lets Reconnected skip agents that cannot scan.
func (v *VulnScanFlips) UseRegistry(r *agentregistry.Registry) {
	if v != nil && r != nil {
		v.agents = r.Get
	}
}

// reconnectScanDelay lets a reconnected agent finish its startup work before it is asked to scan;
// reconnectScanUnique keeps a flapping agent to one queued scan an hour.
const (
	reconnectScanDelay  = 30 * time.Second
	reconnectScanUnique = time.Hour
	vulnInventoryCap    = "vuln-inventory"
)

// vulnScanUnsupportedOS mirrors the CVE scan starter, which never scans these.
func vulnScanUnsupportedOS(osType string) bool {
	o := strings.ToLower(osType)
	return strings.Contains(o, "windows") || strings.Contains(o, "freebsd")
}

// Reconnected queues a CVE scan for a host whose scanning was turned on after its last accepted inventory,
// so an agent that was offline when it flipped, or whose last inventory was refused, scans when it
// connects. Hosts the starter would refuse are skipped, and the task re-checks the gate and the cooldown.
func (v *VulnScanFlips) Reconnected(ctx context.Context, apiID string) {
	if !v.active() || v.awaiting == nil {
		return
	}
	hostID, osType, awaiting, err := v.awaiting(ctx, apiID)
	if err != nil || !awaiting || vulnScanUnsupportedOS(osType) {
		return
	}
	if v.agents != nil && !v.agents(apiID).HasCapability(vulnInventoryCap) {
		return
	}
	if on, err := v.resolver.VulnScanningEnabled(ctx, hostID); err != nil || !on {
		return
	}
	scope := hostctx.TenantHostKey(ctx)
	tasks, err := queue.NewPolicyVulnScanTasks(queue.PolicyVulnScanPayload{Host: scope, HostIDs: []string{hostID}})
	if err != nil {
		return
	}
	for _, t := range tasks {
		_, err := v.queue.EnqueueContext(context.WithoutCancel(ctx), t, asynq.ProcessIn(reconnectScanDelay),
			asynq.TaskID(reconnectScanTaskID(scope, hostID, time.Now())), asynq.Unique(reconnectScanUnique), asynq.Retention(reconnectScanUnique))
		if err != nil && !errors.Is(err, asynq.ErrTaskIDConflict) && !errors.Is(err, asynq.ErrDuplicateTask) {
			slog.Warn("agent connect: could not queue a CVE scan", "host_id", hostID, "error", err)
		}
	}
}

// The hour in the ID keeps a task left in the archive from blocking the host's later scans.
func reconnectScanTaskID(scope, hostID string, now time.Time) string {
	return fmt.Sprintf("policy-vuln-reconnect:%s:%s:%d", scope, hostID, now.Unix()/int64(reconnectScanUnique/time.Second))
}

// NewVulnScanFlips creates the shared flip check.
func NewVulnScanFlips(r *policy.Resolver) *VulnScanFlips {
	return &VulnScanFlips{resolver: r}
}

// SetQueue sets where the scan tasks go.
func (v *VulnScanFlips) SetQueue(q VulnScanEnqueuer) {
	if v != nil {
		v.queue = q
	}
}

func (v *VulnScanFlips) active() bool {
	return v != nil && v.queue != nil && v.resolver != nil
}

// Before records CVE scanning for hostIDs; nil means unknown, so After queues nothing.
func (v *VulnScanFlips) Before(ctx context.Context, hostIDs []string) map[string]bool {
	if !v.active() || len(hostIDs) == 0 {
		return nil
	}
	m, err := v.resolver.VulnScanningEnabledFor(ctx, hostIDs)
	if err != nil {
		slog.Warn("policies: could not read CVE scanning before a change", "error", err)
		return nil
	}
	return m
}

// After queues the hosts that had CVE scanning off before the change, on a context detached from the
// request so a client that disconnects after the commit does not lose them.
func (v *VulnScanFlips) After(r *http.Request, before map[string]bool) {
	if v != nil {
		v.scans.Changed(r.Context())
	}
	if !v.active() || before == nil {
		return
	}
	var off []string
	for id, on := range before {
		if !on {
			off = append(off, id)
		}
	}
	if len(off) == 0 {
		return
	}
	sort.Strings(off)
	ctx := context.WithoutCancel(r.Context())
	actor, _ := ctx.Value(middleware.UserIDKey).(string)
	entry := newAuditEntry(r, "", actor, "", true, nil)
	tasks, err := queue.NewPolicyVulnScanTasks(queue.PolicyVulnScanPayload{
		Host: hostctx.TenantHostKey(ctx), HostIDs: off,
		ActorID: entry.ActorUserID, IPAddress: entry.IPAddress, UserAgent: entry.UserAgent, RequestID: entry.RequestID,
	})
	if err != nil {
		slog.Warn("policies: could not build CVE scan tasks", "error", err)
		return
	}
	for _, t := range tasks {
		if _, err := v.queue.EnqueueContext(ctx, t); err != nil {
			slog.Warn("policies: could not queue CVE scans after a change; agents scan on their own schedule", "hosts", len(off), "error", err)
			return
		}
	}
}

// vulnSetting is a document's own CVE scanning value: "true", "false" or "" when it inherits.
func vulnSetting(raw []byte) string {
	s, err := policy.Parse(raw)
	if err != nil {
		return "?"
	}
	if s.Integrations == nil || s.Integrations.VulnScanningEnabled == nil {
		return ""
	}
	if *s.Integrations.VulnScanningEnabled {
		return "true"
	}
	return "false"
}

// PoliciesHandler serves /policies and the per-host policy routes.
type PoliciesHandler struct {
	store       *store.PoliciesStore
	resolver    *policy.Resolver
	audit       *store.AuditLogsStore
	flips       *VulnScanFlips
	permissions *store.PermissionsStore
	guard       *PolicyGuard
	readiness   *GuestReadiness
}

// WithPermissions lets the handler require can_reboot_hosts and can_manage_hosts for the settings they govern.
func (h *PoliciesHandler) WithPermissions(p *store.PermissionsStore) *PoliciesHandler {
	h.permissions = p
	h.guard = NewPolicyGuard(p).WithAudit(h.audit)
	return h
}

func (h *PoliciesHandler) hasPermission(r *http.Request, perm string) bool {
	return roleHasPermission(r, h.permissions, perm)
}

func (h *PoliciesHandler) check(r *http.Request, hosts hostLister) store.PolicyWriteCheck {
	if h.guard == nil {
		return NewPolicyGuard(nil).For(r, hosts)
	}
	return h.guard.For(r, hosts)
}

func (h *PoliciesHandler) checkPolicy(r *http.Request, p *db.Policy) store.PolicyWriteCheck {
	if p.IsDefault {
		return h.check(r, nil)
	}
	return h.check(r, hostsOfPolicies(p.ID))
}

func reportingOf(s *policy.Settings) policy.ReportingDoc {
	if s == nil || s.Reporting == nil {
		return policy.ReportingDoc{}
	}
	return *s.Reporting
}

func integrationsJSON(s *policy.Settings) string {
	if s == nil || s.Integrations == nil {
		return "{}"
	}
	b, err := json.Marshal(s.Integrations)
	if err != nil {
		return "?"
	}
	return string(b)
}

// settingsCheck reads the stored document under the write lock, for the audit row, and refuses a changed section
// the caller may not change. next is nil for a delete.
type settingsCheck struct {
	inner                         store.PolicyWriteCheck
	read                          func(ctx context.Context, q *db.Queries) ([]byte, error)
	next                          []byte
	canReboot, canPatch, canHosts bool
	before                        []byte
}

func (h *PoliciesHandler) settingsCheck(r *http.Request, inner store.PolicyWriteCheck, next []byte, read func(ctx context.Context, q *db.Queries) ([]byte, error)) *settingsCheck {
	return &settingsCheck{inner: inner, read: read, next: next, canReboot: h.hasPermission(r, "can_reboot_hosts"),
		canPatch: h.hasPermission(r, "can_manage_patching"), canHosts: h.hasPermission(r, "can_manage_hosts")}
}

func storedPolicy(id string) func(ctx context.Context, q *db.Queries) ([]byte, error) {
	return func(ctx context.Context, q *db.Queries) ([]byte, error) {
		p, err := q.GetPolicy(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, store.ErrPolicyNotFound
		}
		return p.Settings, err
	}
}

func storedOverride(hostID string) func(ctx context.Context, q *db.Queries) ([]byte, error) {
	return func(ctx context.Context, q *db.Queries) ([]byte, error) {
		o, err := q.GetHostPolicyOverride(ctx, hostID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return o.Settings, err
	}
}

func noStored(context.Context, *db.Queries) ([]byte, error) { return nil, nil }

func (c *settingsCheck) Before(ctx context.Context, q *db.Queries) error {
	var err error
	if c.before, err = c.read(ctx, q); err != nil {
		return err
	}
	if c.next != nil {
		if err := c.refusal(); err != nil {
			return err
		}
	}
	if c.inner != nil {
		return c.inner.Before(ctx, q)
	}
	return nil
}

func (c *settingsCheck) After(ctx context.Context, q *db.Queries) error {
	if c.inner != nil {
		return c.inner.After(ctx, q)
	}
	return nil
}

// refusal requires can_reboot_hosts to set a reboot_policy other than never, can_manage_patching for an automatic
// trigger, and can_manage_hosts to change the integrations or reporting section, as the per-host routes do.
func (c *settingsCheck) refusal() error {
	before, err := policy.Parse(c.before)
	if err != nil {
		return fmt.Errorf("stored settings: %w", err)
	}
	next, err := policy.Parse(c.next)
	if err != nil {
		return err
	}
	var was, wasTrigger *string
	if before.Reboot != nil {
		was = before.Reboot.RebootPolicy
	}
	if before.Schedule != nil {
		wasTrigger = before.Schedule.Trigger
	}
	switch {
	case !c.canReboot && next.Reboot != nil && next.Reboot.RebootPolicy != nil && *next.Reboot.RebootPolicy != store.RebootPolicyNever &&
		(was == nil || *was != *next.Reboot.RebootPolicy):
		return errRebootSettingPermission
	case !c.canPatch && next.Schedule != nil && next.Schedule.Trigger != nil && *next.Schedule.Trigger != "manual" &&
		(wasTrigger == nil || *wasTrigger != *next.Schedule.Trigger):
		return errAutoPatchPermission
	case !c.canHosts && integrationsJSON(&before) != integrationsJSON(&next):
		return errIntegrationsPermission
	case !c.canHosts && !reflect.DeepEqual(reportingOf(&before), reportingOf(&next)):
		return errReportingPermission
	}
	return nil
}

// NewPoliciesHandler creates a policies handler.
func NewPoliciesHandler(s *store.PoliciesStore, r *policy.Resolver, audit *store.AuditLogsStore) *PoliciesHandler {
	return &PoliciesHandler{store: s, resolver: r, audit: audit, flips: NewVulnScanFlips(r)}
}

// WithVulnScanFlips shares the flip check with other handlers that change what applies to a host.
func (h *PoliciesHandler) WithVulnScanFlips(f *VulnScanFlips) *PoliciesHandler {
	h.flips = f
	return h
}

type policyResponse struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	Description     *string         `json:"description"`
	Priority        int32           `json:"priority"`
	IsDefault       bool            `json:"is_default"`
	Settings        json.RawMessage `json:"settings"`
	AssignmentCount *int32          `json:"assignment_count,omitempty"`
	HostCount       *int32          `json:"host_count,omitempty"`
	PendingHosts    *int32          `json:"pending_hosts,omitempty"`
	// PendingRequested counts pending hosts an Apply already covers, delivered when their agents connect.
	PendingRequested *int32     `json:"pending_requested,omitempty"`
	NotReadyCount    *int       `json:"not_ready_count,omitempty"`
	CreatedAt        *time.Time `json:"created_at"`
	UpdatedAt        *time.Time `json:"updated_at"`
}

func policyJSON(p *db.Policy) policyResponse {
	return policyResponse{ID: p.ID, Name: p.Name, Description: p.Description, Priority: p.Priority, IsDefault: p.IsDefault,
		Settings: settingsJSON(p.Settings), CreatedAt: tsPtr(p.CreatedAt.Time, p.CreatedAt.Valid), UpdatedAt: tsPtr(p.UpdatedAt.Time, p.UpdatedAt.Valid)}
}

func settingsJSON(raw []byte) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(raw)
}

func tsPtr(t time.Time, ok bool) *time.Time {
	if !ok {
		return nil
	}
	u := t.UTC()
	return &u
}

type policyBody struct {
	Name        *string         `json:"name"`
	Description *string         `json:"description"`
	Priority    *int32          `json:"priority"`
	IsDefault   *bool           `json:"is_default"`
	Settings    json.RawMessage `json:"settings"`
	acknowledgement
}

func writeValidation(w http.ResponseWriter, fields []policy.FieldError) {
	JSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid policy", "fields": fields})
}

func decodeLimited(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxPolicyBody)
	if err := decodeJSON(r, v); err != nil {
		Error(w, http.StatusBadRequest, "Invalid JSON body")
		return false
	}
	return true
}

// policyInput validates a create or update body; the settings go through policy.ParseForWrite then Marshal.
func policyInput(b policyBody) (store.PolicyInput, []policy.FieldError) {
	var errs []policy.FieldError
	in := store.PolicyInput{Priority: b.Priority, IsDefault: b.IsDefault}
	if b.Name == nil || strings.TrimSpace(*b.Name) == "" {
		errs = append(errs, policy.FieldError{Field: "name", Message: "is required"})
	} else if n := strings.TrimSpace(*b.Name); utf8.RuneCountInString(n) > maxPolicyName {
		errs = append(errs, policy.FieldError{Field: "name", Message: "must be at most 100 characters"})
	} else {
		in.Name = n
	}
	if b.Description != nil {
		d := strings.TrimSpace(*b.Description)
		if utf8.RuneCountInString(d) > maxPolicyDescription {
			errs = append(errs, policy.FieldError{Field: "description", Message: "must be at most 1000 characters"})
		} else if d != "" {
			in.Description = &d
		}
	}
	if b.Priority != nil && (*b.Priority < 0 || *b.Priority > maxPolicyPriority) {
		errs = append(errs, policy.FieldError{Field: "priority", Message: "must be between 0 and 1000000"})
	}
	raw := []byte(b.Settings)
	if len(raw) == 0 {
		raw = []byte(`{"version":1}`)
	}
	s, err := policy.ParseForWrite(raw)
	var v *policy.ValidationError
	switch {
	case errors.As(err, &v):
		for _, f := range v.Fields {
			if f.Field == "" {
				f.Field = "settings"
			} else {
				f.Field = "settings." + f.Field
			}
			errs = append(errs, f)
		}
	case err != nil:
		errs = append(errs, policy.FieldError{Field: "settings", Message: err.Error()})
	default:
		for _, f := range policy.CheckSchedule(&s) {
			f.Field = "settings." + f.Field
			errs = append(errs, f)
		}
		if in.Settings, err = s.Marshal(); err != nil {
			errs = append(errs, policy.FieldError{Field: "settings", Message: err.Error()})
		}
	}
	return in, errs
}

func (h *PoliciesHandler) writeStoreError(w http.ResponseWriter, err error) {
	if writeNoRoom(w, err) {
		return
	}
	if writePolicyPermissionError(w, err) || writeWindowGapError(w, err) || writeHostsNotReady(w, err) {
		return
	}
	var def *store.DefaultPolicyError
	switch {
	case errors.As(err, &def):
		Error(w, http.StatusConflict, def.Reason)
	case errors.Is(err, store.ErrPolicyNotFound):
		Error(w, http.StatusNotFound, "Policy not found")
	case errors.Is(err, store.ErrPolicyTargetNotFound):
		Error(w, http.StatusNotFound, "Host or host group not found")
	case errors.Is(err, store.ErrPolicyHostNotFound):
		Error(w, http.StatusNotFound, "Host not found")
	case errors.Is(err, store.ErrReorderSet):
		Error(w, http.StatusBadRequest, "List every policy except the default exactly once")
	default:
		slog.Error("policies: store error", "error", err)
		Error(w, http.StatusInternalServerError, "Policy change failed")
	}
}

func (h *PoliciesHandler) record(r *http.Request, event string, meta map[string]any) {
	if h.audit == nil {
		return
	}
	actor, _ := r.Context().Value(middleware.UserIDKey).(string)
	if err := h.audit.Record(r.Context(), newAuditEntry(r, event, actor, "", true, meta)); err != nil {
		slog.Warn("policies: audit write failed", "event", event, "error", err)
	}
}

// reorderMayChangeVuln reports whether the listed policies disagree on CVE scanning; if they all set
// the same value, reordering them cannot change any host's.
func (h *PoliciesHandler) reorderMayChangeVuln(ctx context.Context, ids []string) bool {
	seen := map[string]bool{}
	for _, id := range ids {
		p, err := h.store.GetPolicy(ctx, id)
		if err != nil || p == nil {
			return true
		}
		seen[vulnSetting(p.Settings)] = true
	}
	return len(seen) > 1
}

func (h *PoliciesHandler) hostsForPolicy(ctx context.Context, p *db.Policy) []string {
	if !h.flips.active() {
		return nil
	}
	var ids []string
	var err error
	if p.IsDefault {
		ids, err = h.store.AllHostIDs(ctx)
	} else {
		ids, err = h.store.HostIDsForPolicies(ctx, []string{p.ID})
	}
	if err != nil {
		slog.Warn("policies: could not list hosts for a policy", "policy_id", p.ID, "error", err)
		return nil
	}
	return ids
}

// List handles GET /policies.
func (h *PoliciesHandler) List(w http.ResponseWriter, r *http.Request) {
	place := placeForRows(w, r, h.store, `SELECT name, description, settings FROM policies`)
	if place == nil {
		return
	}
	defer place.done()
	rows, err := h.store.ListPolicies(r.Context())
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	out := make([]policyResponse, 0, len(rows))
	for _, row := range rows {
		count := row.AssignmentCount
		p := db.Policy{ID: row.ID, Name: row.Name, Description: row.Description, Priority: row.Priority, IsDefault: row.IsDefault,
			Settings: row.Settings, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}
		resp := policyJSON(&p)
		resp.AssignmentCount = &count
		out = append(out, resp)
	}
	place.json(map[string]any{"policies": out})
}

// Get handles GET /policies/{policyId}.
func (h *PoliciesHandler) Get(w http.ResponseWriter, r *http.Request) {
	p, err := h.store.GetPolicy(r.Context(), chi.URLParam(r, "policyId"))
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	if p == nil {
		Error(w, http.StatusNotFound, "Policy not found")
		return
	}
	place := h.placeForReadiness(w, r)
	if place == nil {
		return
	}
	defer place.done()
	out := policyJSON(p)
	g, err := h.store.PolicyGovernedHosts(r.Context(), p, 0, 0)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	out.HostCount, out.PendingHosts, out.PendingRequested = &g.Total, &g.Pending, &g.Requested
	notReady, err := h.notReadyCount(r.Context(), p)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	out.NotReadyCount = &notReady
	place.json(out)
}

const maxPolicyPage = 500

func pageParams(r *http.Request) (int32, int32) {
	limit := parseIntQuery(r, "limit", 50)
	if limit < 1 || limit > maxPolicyPage {
		limit = 50
	}
	return int32(limit), int32(clampOffset(parseIntQuery(r, "offset", 0)))
}

// Hosts handles GET /policies/{policyId}/hosts: a page of the hosts the policy governs after resolution,
// with why ("host" or "group" assignment, or "default"), and the total.
func (h *PoliciesHandler) Hosts(w http.ResponseWriter, r *http.Request) {
	p, err := h.store.GetPolicy(r.Context(), chi.URLParam(r, "policyId"))
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	if p == nil {
		Error(w, http.StatusNotFound, "Policy not found")
		return
	}
	limit, offset := pageParams(r)
	g, err := h.store.PolicyGovernedHosts(r.Context(), p, limit, offset)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	hosts := make([]map[string]any, 0, len(g.Hosts))
	for _, row := range g.Hosts {
		via, reason := row.Via, "host assignment"
		switch via {
		case "group":
			reason = "group " + row.GroupName
		case "":
			via, reason = "default", "default policy"
		}
		hosts = append(hosts, map[string]any{"id": row.ID, "friendly_name": row.FriendlyName, "via": via, "group_name": row.GroupName, "reason": reason})
	}
	JSON(w, http.StatusOK, map[string]any{"hosts": hosts, "total": g.Total, "pending_hosts": g.Pending, "pending_requested": g.Requested,
		"limit": limit, "offset": offset})
}

// Overrides handles GET /policy-overrides: a page of the hosts that have an override, and which sections it sets.
func (h *PoliciesHandler) Overrides(w http.ResponseWriter, r *http.Request) {
	limit, offset := pageParams(r)
	rows, total, err := h.store.HostOverrides(r.Context(), limit, offset)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		sections := []string{}
		if s, err := policy.Parse(row.Settings); err == nil {
			for name, set := range map[string]bool{"schedule": s.Schedule != nil, "reboot": s.Reboot != nil, "run_options": s.RunOptions != nil,
				"integrations": s.Integrations != nil, "approval": s.Approval != nil, "actions": s.Actions != nil, "reporting": s.Reporting != nil} {
				if set {
					sections = append(sections, name)
				}
			}
			slices.Sort(sections)
		}
		out = append(out, map[string]any{"host_id": row.HostID, "friendly_name": row.FriendlyName,
			"updated_at": tsPtr(row.UpdatedAt.Time, row.UpdatedAt.Valid), "sections": sections})
	}
	JSON(w, http.StatusOK, map[string]any{"overrides": out, "total": total, "limit": limit, "offset": offset})
}

// Create handles POST /policies.
func (h *PoliciesHandler) Create(w http.ResponseWriter, r *http.Request) {
	var b policyBody
	if !decodeLimited(w, r, &b) {
		return
	}
	in, errs := policyInput(b)
	if len(errs) > 0 {
		writeValidation(w, errs)
		return
	}
	if h.refuseIncompleteSchedule(w, r, in.Settings, false) {
		return
	}
	p, err := h.store.CreatePolicy(r.Context(), in, &windowCheck{inner: h.settingsCheck(r, nil, in.Settings, noStored), ownAll: true, where: whereOnPolicy})
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	h.record(r, auditEventPolicyCreated, map[string]any{"policy_id": p.ID, "name": p.Name, "priority": p.Priority,
		"settings": settingsJSON(p.Settings)})
	JSON(w, http.StatusCreated, policyJSON(p))
}

// Update handles PUT /policies/{policyId}: name, description, priority and settings are replaced.
func (h *PoliciesHandler) Update(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "policyId")
	var b policyBody
	if !decodeLimited(w, r, &b) {
		return
	}
	if len(b.Settings) == 0 {
		writeValidation(w, []policy.FieldError{{Field: "settings", Message: "is required; PUT replaces the whole policy"}})
		return
	}
	in, errs := policyInput(b)
	if len(errs) > 0 {
		writeValidation(w, errs)
		return
	}
	cur, err := h.store.GetPolicy(r.Context(), id)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	if cur == nil {
		Error(w, http.StatusNotFound, "Policy not found")
		return
	}
	if cur.IsDefault && (in.Name != strings.TrimSpace(cur.Name) || strDeref(in.Description) != strings.TrimSpace(strDeref(cur.Description))) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "The Default policy's name and description cannot be changed; its settings can", "code": "default_policy_fixed_fields"})
		return
	}
	if h.refuseIncompleteSchedule(w, r, in.Settings, cur.IsDefault) {
		return
	}
	place := h.placeForReadiness(w, r)
	if place == nil {
		return
	}
	defer place.done()
	var before map[string]bool
	if vulnSetting(cur.Settings) != vulnSetting(in.Settings) {
		before = h.flips.Before(r.Context(), h.hostsForPolicy(r.Context(), cur))
	}
	settings := h.settingsCheck(r, h.checkPolicy(r, cur), in.Settings, storedPolicy(id))
	ready := h.readyCheck(r, &windowCheck{inner: settings, own: "policy:" + id, where: whereOnPolicy,
		showHosts: h.hasPermission(r, "can_view_hosts")}, b.acknowledgement, hostsUnderPolicy(cur), actionsFrom(id))
	p, err := h.store.UpdatePolicy(r.Context(), id, in, ready)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	h.flips.After(r, before)
	h.record(r, auditEventPolicyUpdated, map[string]any{"policy_id": p.ID, "name": p.Name, "priority": p.Priority,
		"settings_before": settingsJSON(settings.before), "settings_after": json.RawMessage(settingsJSON(p.Settings))})
	h.recordReady(r, ready, map[string]any{"policy_id": p.ID, "name": p.Name})
	JSON(w, http.StatusOK, policyJSON(p))
}

// Delete handles DELETE /policies/{policyId}.
func (h *PoliciesHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "policyId")
	cur, err := h.store.GetPolicy(r.Context(), id)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	if cur == nil {
		Error(w, http.StatusNotFound, "Policy not found")
		return
	}
	var before map[string]bool
	if !cur.IsDefault {
		before = h.flips.Before(r.Context(), h.hostsForPolicy(r.Context(), cur))
	}
	settings := h.settingsCheck(r, h.checkPolicy(r, cur), nil, storedPolicy(id))
	if err := h.store.DeletePolicy(r.Context(), id, settings); err != nil {
		h.writeStoreError(w, err)
		return
	}
	h.flips.After(r, before)
	h.record(r, auditEventPolicyDeleted, map[string]any{"policy_id": cur.ID, "name": cur.Name, "settings_before": settingsJSON(settings.before)})
	w.WriteHeader(http.StatusNoContent)
}

// Reorder handles POST /policies/reorder with {"policy_ids": [...]}, highest precedence first.
func (h *PoliciesHandler) Reorder(w http.ResponseWriter, r *http.Request) {
	var b struct {
		PolicyIDs []string `json:"policy_ids"`
	}
	if !decodeLimited(w, r, &b) {
		return
	}
	var before map[string]bool
	if h.flips.active() && h.reorderMayChangeVuln(r.Context(), b.PolicyIDs) {
		ids, err := h.store.HostIDsForPolicies(r.Context(), b.PolicyIDs)
		if err == nil {
			before = h.flips.Before(r.Context(), ids)
		}
	}
	if err := h.store.ReorderPolicies(r.Context(), b.PolicyIDs, h.check(r, hostsOfPolicies(b.PolicyIDs...))); err != nil {
		h.writeStoreError(w, err)
		return
	}
	h.flips.After(r, before)
	h.record(r, auditEventPoliciesReordered, map[string]any{"policy_ids": b.PolicyIDs})
	h.List(w, r)
}

// ListAssignments handles GET /policies/{policyId}/assignments.
func (h *PoliciesHandler) ListAssignments(w http.ResponseWriter, r *http.Request) {
	rows, err := h.store.ListAssignments(r.Context(), chi.URLParam(r, "policyId"))
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, a := range rows {
		out = append(out, map[string]any{"id": a.ID, "target_type": a.TargetType, "target_id": a.TargetID, "target_name": a.TargetName,
			"created_at": tsPtr(a.CreatedAt.Time, a.CreatedAt.Valid)})
	}
	JSON(w, http.StatusOK, map[string]any{"assignments": out})
}

func targetLister(targetType, targetID string) hostLister {
	if targetType == "host" {
		return hostsOf(targetID)
	}
	return hostsInGroup(targetID)
}

func (h *PoliciesHandler) targetHosts(ctx context.Context, targetType, targetID string) []string {
	if !h.flips.active() {
		return nil
	}
	if targetType == "host" {
		return []string{targetID}
	}
	ids, err := h.store.HostIDsInGroup(ctx, targetID)
	if err != nil {
		slog.Warn("policies: could not list group members", "group_id", targetID, "error", err)
		return nil
	}
	return ids
}

// AddAssignment handles POST /policies/{policyId}/assignments with {"target_type": "group"|"host", "target_id": "..."}.
func (h *PoliciesHandler) AddAssignment(w http.ResponseWriter, r *http.Request) {
	policyID := chi.URLParam(r, "policyId")
	var b struct {
		TargetType string `json:"target_type"`
		TargetID   string `json:"target_id"`
		acknowledgement
	}
	if !decodeLimited(w, r, &b) {
		return
	}
	var errs []policy.FieldError
	if b.TargetType != "group" && b.TargetType != "host" {
		errs = append(errs, policy.FieldError{Field: "target_type", Message: "must be group or host"})
	}
	if strings.TrimSpace(b.TargetID) == "" {
		errs = append(errs, policy.FieldError{Field: "target_id", Message: "is required"})
	}
	if len(errs) > 0 {
		writeValidation(w, errs)
		return
	}
	place := h.placeForReadiness(w, r)
	if place == nil {
		return
	}
	defer place.done()
	before := h.flips.Before(r.Context(), h.targetHosts(r.Context(), b.TargetType, b.TargetID))
	ready := h.readyCheck(r, h.check(r, targetLister(b.TargetType, b.TargetID)), b.acknowledgement, func(ctx context.Context, q *db.Queries) ([]string, error) {
		if b.TargetType == "host" {
			return []string{b.TargetID}, nil
		}
		return q.ListHostIDsInGroup(ctx, b.TargetID)
	}, func(_ string, a policy.HostActions) bool { return a.PolicyID == policyID })
	id, created, err := h.store.AddAssignment(r.Context(), policyID, b.TargetType, b.TargetID, ready)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	h.flips.After(r, before)
	status := http.StatusOK
	if created {
		status = http.StatusCreated
		h.record(r, auditEventPolicyAssignmentAdded, map[string]any{"policy_id": policyID, "target_type": b.TargetType, "target_id": b.TargetID})
	}
	h.recordReady(r, ready, map[string]any{"policy_id": policyID})
	JSON(w, status, map[string]any{"id": id, "policy_id": policyID, "target_type": b.TargetType, "target_id": b.TargetID})
}

// RemoveAssignment handles DELETE /policies/{policyId}/assignments/{assignmentId}.
func (h *PoliciesHandler) RemoveAssignment(w http.ResponseWriter, r *http.Request) {
	policyID, id := chi.URLParam(r, "policyId"), chi.URLParam(r, "assignmentId")
	a, err := h.store.GetAssignment(r.Context(), policyID, id)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	if a == nil {
		Error(w, http.StatusNotFound, "Assignment not found")
		return
	}
	before := h.flips.Before(r.Context(), h.targetHosts(r.Context(), a.TargetType, a.TargetID))
	if err := h.store.RemoveAssignment(r.Context(), policyID, id, h.check(r, targetLister(a.TargetType, a.TargetID))); err != nil {
		if errors.Is(err, store.ErrPolicyNotFound) {
			Error(w, http.StatusNotFound, "Assignment not found")
			return
		}
		h.writeStoreError(w, err)
		return
	}
	h.flips.After(r, before)
	h.record(r, auditEventPolicyAssignmentRemove, map[string]any{"policy_id": policyID, "target_type": a.TargetType, "target_id": a.TargetID})
	w.WriteHeader(http.StatusNoContent)
}

// GetOverride handles GET /hosts/{hostId}/policy-override.
func (h *PoliciesHandler) GetOverride(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	ok, err := h.store.HostExists(r.Context(), hostID)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	if !ok {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	ov, err := h.store.HostOverride(r.Context(), hostID)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	if ov == nil {
		JSON(w, http.StatusOK, map[string]any{"host_id": hostID, "settings": json.RawMessage(`{"version":1}`), "updated_at": nil})
		return
	}
	JSON(w, http.StatusOK, map[string]any{"host_id": hostID, "settings": settingsJSON(ov.Settings), "updated_at": tsPtr(ov.UpdatedAt.Time, ov.UpdatedAt.Valid)})
}

// PutOverride handles PUT /hosts/{hostId}/policy-override with {"settings": {...}}; it replaces the whole override.
func (h *PoliciesHandler) PutOverride(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	var b struct {
		Settings json.RawMessage `json:"settings"`
		acknowledgement
	}
	if !decodeLimited(w, r, &b) {
		return
	}
	if len(b.Settings) == 0 {
		writeValidation(w, []policy.FieldError{{Field: "settings", Message: "is required"}})
		return
	}
	s, err := policy.ParseForWrite(b.Settings)
	if err != nil {
		var v *policy.ValidationError
		if errors.As(err, &v) {
			fields := make([]policy.FieldError, 0, len(v.Fields))
			for _, f := range v.Fields {
				if f.Field == "" {
					f.Field = "settings"
				} else {
					f.Field = "settings." + f.Field
				}
				fields = append(fields, f)
			}
			writeValidation(w, fields)
			return
		}
		writeValidation(w, []policy.FieldError{{Field: "settings", Message: err.Error()}})
		return
	}
	if errs := s.ValidateOverride(); len(errs) > 0 {
		for i := range errs {
			errs[i].Field = "settings." + errs[i].Field
		}
		writeValidation(w, errs)
		return
	}
	if h.resolver != nil {
		inherited, err := h.resolver.InheritedLayers(r.Context(), hostID)
		if err != nil {
			h.writeStoreError(w, err)
			return
		}
		if errs := policy.CheckSchedule(append([]*policy.Settings{&s}, inherited...)...); len(errs) > 0 {
			for i := range errs {
				errs[i].Field = "settings." + errs[i].Field
			}
			writeValidation(w, errs)
			return
		}
		if policy.TouchesManualStart(&s) {
			if errs := policy.CheckManualStart(append([]*policy.Settings{&s}, inherited...)...); len(errs) > 0 {
				writeValidation(w, prefixSettings(errs))
				return
			}
		}
		if policy.TouchesWindow(&s) {
			if errs := policy.CheckWindow(append([]*policy.Settings{&s}, inherited...)...); len(errs) > 0 {
				writeWindowIncomplete(w, errs, whereOnHost)
				return
			}
		}
	}
	if a := s.Approval; a != nil && a.ApproverMustDiffer != nil && !*a.ApproverMustDiffer && h.resolver != nil {
		inherited, err := h.resolver.InheritedForHost(r.Context(), hostID)
		if err != nil && !errors.Is(err, policy.ErrHostNotFound) {
			h.writeStoreError(w, err)
			return
		}
		if inherited != nil && inherited.Approval.ApproverMustDiffer {
			JSON(w, http.StatusBadRequest, map[string]any{
				"error":  "A host override can require a second approver but cannot turn it off where its policy requires one",
				"code":   "override_cannot_loosen_approval",
				"fields": []policy.FieldError{{Field: "settings.approval.approver_must_differ", Message: "cannot be false while the inherited policy sets it to true"}},
			})
			return
		}
	}
	raw, err := s.Marshal()
	if err != nil {
		writeValidation(w, []policy.FieldError{{Field: "settings", Message: err.Error()}})
		return
	}
	old, err := h.store.HostOverride(r.Context(), hostID)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	oldRaw := []byte(`{}`)
	if old != nil {
		oldRaw = old.Settings
	}
	var before map[string]bool
	if vulnSetting(oldRaw) != vulnSetting(raw) {
		before = h.flips.Before(r.Context(), []string{hostID})
	}
	settings := h.settingsCheck(r, h.check(r, hostsOf(hostID)), raw, storedOverride(hostID))
	check := h.readyCheck(r, &windowCheck{inner: settings, own: "host:" + hostID, where: whereOnHost}, b.acknowledgement,
		func(context.Context, *db.Queries) ([]string, error) { return []string{hostID}, nil }, nil)
	if err := h.store.SetHostOverride(r.Context(), hostID, raw, check); err != nil {
		h.writeStoreError(w, err)
		return
	}
	h.flips.After(r, before)
	h.record(r, auditEventHostOverrideSet, map[string]any{"host_id": hostID,
		"settings_before": settingsJSON(settings.before), "settings_after": json.RawMessage(raw)})
	h.recordReady(r, check, map[string]any{"host_id": hostID})
	JSON(w, http.StatusOK, map[string]any{"host_id": hostID, "settings": json.RawMessage(raw)})
}

// DeleteOverride handles DELETE /hosts/{hostId}/policy-override.
func (h *PoliciesHandler) DeleteOverride(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	var before map[string]bool
	if ov, err := h.store.HostOverride(r.Context(), hostID); err == nil && ov != nil && vulnSetting(ov.Settings) != "" {
		before = h.flips.Before(r.Context(), []string{hostID})
	}
	settings := h.settingsCheck(r, h.check(r, hostsOf(hostID)), nil, storedOverride(hostID))
	removed, err := h.store.DeleteHostOverride(r.Context(), hostID, settings)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	if !removed {
		Error(w, http.StatusNotFound, "Host has no policy override")
		return
	}
	h.flips.After(r, before)
	h.record(r, auditEventHostOverrideCleared, map[string]any{"host_id": hostID, "settings_before": settingsJSON(settings.before)})
	w.WriteHeader(http.StatusNoContent)
}

// EffectivePolicy handles GET /hosts/{hostId}/effective-policy.
func (h *PoliciesHandler) EffectivePolicy(w http.ResponseWriter, r *http.Request) {
	e, err := h.resolver.ForHost(r.Context(), chi.URLParam(r, "hostId"))
	if errors.Is(err, policy.ErrHostNotFound) {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	if err != nil {
		slog.Error("policies: resolve failed", "error", err)
		Error(w, http.StatusInternalServerError, "Could not resolve the host's policy")
		return
	}
	JSON(w, http.StatusOK, struct {
		*policy.Effective
		ScanInterval *scanIntervalState `json:"compliance_scan_interval_state,omitempty"`
	}{shownPolicy(e, apiscope.Groups(r.Context())), h.scanIntervalState(r.Context(), chi.URLParam(r, "hostId"), e)})
}

// scanIntervalState says that the host's agent is yet to be told a new interval. It is left out otherwise.
type scanIntervalState struct {
	State string `json:"state"`
	// AgentMinutes is what the agent was last told, when it was.
	AgentMinutes *int32 `json:"agent_minutes"`
}

func (h *PoliciesHandler) scanIntervalState(ctx context.Context, hostID string, e *policy.Effective) *scanIntervalState {
	row, err := h.store.HostScanInterval(ctx, hostID)
	if err != nil {
		slog.Warn("policies: the agent's scan interval was not read", "host_id", hostID, "error", err)
		return nil
	}
	want := int32(policy.DefaultScanIntervalMinutes)
	if m := e.Integrations.ComplianceScanIntervalMinutes; m != nil {
		want = *m
	}
	if !row.Scheduled || (row.Minutes != nil && *row.Minutes == want) {
		return nil
	}
	s := &scanIntervalState{State: "waiting"}
	if row.Told {
		s.AgentMinutes = row.Minutes
	}
	return s
}

// NewHost handles GET /policies/new-host?group_ids=a,b: the compliance mode a host added to these groups starts with.
func (h *PoliciesHandler) NewHost(w http.ResponseWriter, r *http.Request) {
	ids := strings.FieldsFunc(r.URL.Query().Get("group_ids"), func(c rune) bool { return c == ',' })
	if len(ids) > 1000 {
		writeValidation(w, []policy.FieldError{{Field: "group_ids", Message: "must list at most 1000 groups"}})
		return
	}
	mode, fromGroup, err := policy.NewHostMode(r.Context(), h.store.Queries(r.Context()), ids)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"compliance_mode": mode, "from_group_policy": fromGroup})
}

// shownPolicy leaves out which group a setting comes from when a limited credential does not reach that group.
func shownPolicy(e *policy.Effective, allowed []string) *policy.Effective {
	if allowed == nil {
		return e
	}
	shown := *e
	shown.Sources = make(map[string]policy.Source, len(e.Sources))
	for field, src := range e.Sources {
		shown.Sources[field] = shownSource(src, allowed)
	}
	if !slices.Contains(allowed, shown.WinningPolicy.GroupID) {
		shown.WinningPolicy.GroupID, shown.WinningPolicy.GroupName = "", ""
	}
	return &shown
}

func shownSource(src policy.Source, allowed []string) policy.Source {
	if allowed != nil && !slices.Contains(allowed, src.GroupID) {
		src.GroupID, src.GroupName = "", ""
	}
	return src
}

const upgradeNotesPerKind = 50

// ListUpgradeNotes handles GET /policies/upgrade-notes: the open notes per kind (at most 50 each) and their counts.
func (h *PoliciesHandler) ListUpgradeNotes(w http.ResponseWriter, r *http.Request) {
	notes, err := h.store.UnacknowledgedUpgradeNotes(r.Context(), upgradeNotesPerKind)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	counts, err := h.store.UnacknowledgedUpgradeNoteCounts(r.Context())
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(notes))
	for _, n := range notes {
		out = append(out, map[string]any{"id": n.ID, "host_id": n.HostID, "friendly_name": n.HostFriendlyName, "policy_id": n.PolicyID, "policy_name": n.PolicyName,
			"legacy_timing_kept": n.LegacyTimingKept, "kind": n.Kind, "outcome": n.Outcome,
			"old_start": rawOrNil(n.OldStart), "new_start": rawOrNil(n.NewStart), "created_at": tsPtr(n.CreatedAt.Time, n.CreatedAt.Valid)})
	}
	JSON(w, http.StatusOK, map[string]any{"notes": out, "counts": counts, "per_kind_limit": upgradeNotesPerKind})
}

func rawOrNil(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return json.RawMessage(b)
}

// AcknowledgeUpgradeNotes handles POST /policies/upgrade-notes/acknowledge with {"ids": [...]} or {"kind": "..."}.
func (h *PoliciesHandler) AcknowledgeUpgradeNotes(w http.ResponseWriter, r *http.Request) {
	var b struct {
		IDs  []string `json:"ids"`
		Kind string   `json:"kind"`
	}
	if !decodeLimited(w, r, &b) {
		return
	}
	var n int64
	var err error
	switch {
	case b.Kind != "" && len(b.IDs) > 0:
		writeValidation(w, []policy.FieldError{{Field: "kind", Message: "send either ids or kind, not both"}})
		return
	case b.Kind != "":
		if refusedNoteKind(w, b.Kind) {
			return
		}
		n, err = h.store.AcknowledgeUpgradeNotesOfKind(r.Context(), b.Kind)
	case len(b.IDs) == 0 || len(b.IDs) > 10000:
		writeValidation(w, []policy.FieldError{{Field: "ids", Message: "must list between 1 and 10000 note IDs"}})
		return
	default:
		n, err = h.store.AcknowledgeUpgradeNotes(r.Context(), b.IDs)
	}
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	if n > 0 {
		h.record(r, auditEventUpgradeNotesAcked, map[string]any{"count": n, "kind": b.Kind})
	}
	JSON(w, http.StatusOK, map[string]any{"acknowledged": n})
}
