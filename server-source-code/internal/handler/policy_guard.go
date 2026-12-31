package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// PolicyGuard refuses writes that leave a host patching or rebooting on its own without the
// permissions that takes. Policy, assignment, override and group membership writes all use it.
type PolicyGuard struct {
	perms *store.PermissionsStore
	audit *store.AuditLogsStore
}

// NewPolicyGuard creates the guard.
func NewPolicyGuard(p *store.PermissionsStore) *PolicyGuard {
	return &PolicyGuard{perms: p}
}

// WithAudit records refused writes that would remove the second approver requirement.
func (g *PolicyGuard) WithAudit(a *store.AuditLogsStore) *PolicyGuard {
	g.audit = a
	return g
}

const (
	auditEventApprovalRulesRefused  = "approval_rules_change_refused"
	auditEventHostDownAlertsChanged = "host_down_alerts_changed_by_groups"
)

type policyPermissionError struct {
	code, msg string
	hosts     []string
	// showHosts puts hosts in the 403 body; the audit row always has them.
	showHosts bool
	// record audits the refusal once the write's transaction has ended.
	record func()
}

func (e *policyPermissionError) Error() string { return e.msg }

var (
	errAutoPatchPermission = &policyPermissionError{code: "patching_permission_required",
		msg: "Starting patch runs automatically needs the can_manage_patching permission"}
	errAutoRebootPermission = &policyPermissionError{code: "reboot_permission_required",
		msg: "Patching that reboots hosts on its own needs the can_reboot_hosts permission"}
	errIntegrationsPermission = &policyPermissionError{code: "integrations_permission_required",
		msg: "Changing integration settings needs the can_manage_hosts permission"}
	errReportingPermission = &policyPermissionError{code: "reporting_permission_required",
		msg: "Changing host-down alert settings needs the can_manage_hosts permission"}
)

var errRebootSettingPermission = &policyPermissionError{code: "reboot_permission_required",
	msg: "Rebooting after patching needs the can_reboot_hosts permission"}

const approvalRulesPermissionCode = "approval_rules_permission_required"

const approvalRulesPermissionMessage = "Removing the second approver requirement (approval.approver_must_differ) from hosts needs the can_manage_approval_rules permission"

func approvalRulesRefusal(hosts []string, showHosts bool) *policyPermissionError {
	slices.Sort(hosts)
	return &policyPermissionError{code: approvalRulesPermissionCode, msg: approvalRulesPermissionMessage, hosts: capIDs(hosts), showHosts: showHosts}
}

// writePolicyPermissionError writes a 403 for a guard refusal and reports whether err was one.
func writePolicyPermissionError(w http.ResponseWriter, err error) bool {
	var pe *policyPermissionError
	if !errors.As(err, &pe) {
		return false
	}
	if pe.record != nil {
		pe.record()
	}
	body := map[string]any{"error": pe.msg, "code": pe.code}
	if pe.hosts != nil && pe.showHosts {
		body["host_ids"] = pe.hosts
	}
	JSON(w, http.StatusForbidden, body)
	return true
}

func roleHasPermission(r *http.Request, perms *store.PermissionsStore, perm string) bool {
	role, _ := r.Context().Value(middleware.UserRoleKey).(string)
	if perms == nil || role == "" {
		return false
	}
	p, err := perms.GetByRole(r.Context(), role)
	return err == nil && p != nil && middleware.HasPermission(p, perm)
}

// hostLister lists the hosts a write can change, read inside the write's transaction; nil means every host.
type hostLister func(ctx context.Context, q *db.Queries) ([]string, error)

// For returns the check for one write. The permissions are read before the transaction starts, so the
// check never needs a second connection while the write holds one.
func (g *PolicyGuard) For(r *http.Request, hosts hostLister) store.PolicyWriteCheck {
	if g == nil {
		return nil
	}
	actor, _ := r.Context().Value(middleware.UserIDKey).(string)
	return &automationCheck{hosts: hosts, actor: actor,
		canPatch:     roleHasPermission(r, g.perms, "can_manage_patching"),
		canReboot:    roleHasPermission(r, g.perms, "can_reboot_hosts"),
		canHosts:     roleHasPermission(r, g.perms, "can_manage_hosts"),
		canApprovals: roleHasPermission(r, g.perms, "can_manage_approval_rules"),
		canViewHosts: roleHasPermission(r, g.perms, "can_view_hosts"),
		audit:        g.refusalAudit(r)}
}

// ForGroups is For for a change of the hosts' groups, which also audits what it changes about their host-down alerts.
func (g *PolicyGuard) ForGroups(r *http.Request, hosts hostLister) store.PolicyWriteCheck {
	if g == nil {
		return nil
	}
	c := g.For(r, hosts).(*automationCheck)
	if g.audit != nil {
		entry := newAuditEntry(r, auditEventHostDownAlertsChanged, c.actor, "", true, map[string]any{"path": r.URL.Path})
		c.groupAudit = &entry
	}
	return c
}

// GroupRefusal returns the 403 error for pointing new hosts at groupID (an enrolment token's default
// group) when the caller could not set up what that group's policy does to them, or nil.
func (g *PolicyGuard) GroupRefusal(r *http.Request, groupID string) error {
	if g == nil {
		return nil
	}
	d := hostctx.DBFromContext(r.Context())
	if d == nil {
		return errors.New("no database for this request")
	}
	a, err := policy.GroupMemberAutomation(r.Context(), d.Queries, groupID)
	if err != nil {
		return err
	}
	if a.Automatic() && !roleHasPermission(r, g.perms, "can_manage_patching") {
		return errAutoPatchPermission
	}
	if a.Automatic() && a.Reboots() && !roleHasPermission(r, g.perms, "can_reboot_hosts") {
		return errAutoRebootPermission
	}
	if !roleHasPermission(r, g.perms, "can_manage_hosts") {
		assigned, err := policy.AssignedSectionsNow(r.Context(), d.Queries)
		if err != nil {
			return err
		}
		if assigned.GroupChangesIntegrations(groupID) {
			return errIntegrationsPermission
		}
		if assigned.GroupChangesReporting(groupID) {
			return errReportingPermission
		}
	}
	if !roleHasPermission(r, g.perms, "can_manage_approval_rules") {
		loosens, err := policy.GroupMemberLoosensApproval(r.Context(), d.Queries, groupID)
		if err != nil {
			return err
		}
		if loosens {
			e := approvalRulesRefusal(nil, false)
			audit := g.refusalAudit(r)
			e.record = func() { audit(e, map[string]any{"group_id": groupID, "reason": "enrolment token default group"}) }
			return e
		}
	}
	return nil
}

// refusalAudit returns how a refusal of r is audited; a nil audit store records nothing.
func (g *PolicyGuard) refusalAudit(r *http.Request) func(*policyPermissionError, map[string]any) {
	if g == nil || g.audit == nil {
		return func(*policyPermissionError, map[string]any) {}
	}
	actor, _ := r.Context().Value(middleware.UserIDKey).(string)
	entry := newAuditEntry(r, auditEventApprovalRulesRefused, actor, "", false, nil)
	return func(e *policyPermissionError, meta map[string]any) {
		if meta == nil {
			meta = map[string]any{}
		}
		meta["code"], meta["host_ids"], meta["path"] = e.code, e.hosts, r.URL.Path
		entry.Metadata = meta
		if err := g.audit.Record(context.WithoutCancel(r.Context()), entry); err != nil {
			slog.Warn("policy guard: refusal audit write failed", "error", err)
		}
	}
}

// ApprovalsOnly is the check for a write no user makes (enrolment by token): it refuses only a change that
// turns approval.approver_must_differ off for a host, since no one could hold can_manage_approval_rules.
func (g *PolicyGuard) ApprovalsOnly(ctx context.Context, hosts hostLister) store.PolicyWriteCheck {
	c := &automationCheck{hosts: hosts, canPatch: true, canReboot: true, canHosts: true}
	if g != nil && g.audit != nil {
		audit := g.audit
		c.audit = func(e *policyPermissionError, meta map[string]any) {
			if meta == nil {
				meta = map[string]any{}
			}
			meta["code"], meta["host_ids"], meta["reason"] = e.code, e.hosts, "enrolment by token"
			if err := audit.Record(context.WithoutCancel(ctx), store.AuditEntry{Event: auditEventApprovalRulesRefused, Metadata: meta}); err != nil {
				slog.Warn("policy guard: refusal audit write failed", "error", err)
			}
		}
	}
	return c
}

func hostsOf(ids ...string) hostLister {
	return func(context.Context, *db.Queries) ([]string, error) { return ids, nil }
}

func hostsInGroup(groupID string) hostLister {
	return func(ctx context.Context, q *db.Queries) ([]string, error) { return q.ListHostIDsInGroup(ctx, groupID) }
}

func hostsOfPolicies(ids ...string) hostLister {
	return func(ctx context.Context, q *db.Queries) ([]string, error) { return q.ListHostIDsForPolicies(ctx, ids) }
}

type automationCheck struct {
	hosts          hostLister
	actor          string
	canPatch       bool
	canReboot      bool
	canHosts       bool
	canApprovals   bool
	canViewHosts   bool
	audit          func(*policyPermissionError, map[string]any)
	ids            []string
	before         map[string]policy.Automation
	approvalBefore map[string]bool
	integBefore    map[string]policy.IntegrationSettings
	reportBefore   policy.HostReporting
	assignedBefore policy.AssignedSections
	groupAudit     *store.AuditEntry
}

func (c *automationCheck) Before(ctx context.Context, q *db.Queries) error {
	if c.actor != "" {
		if err := q.SetAuditActor(ctx, c.actor); err != nil {
			return err
		}
	}
	if c.hosts != nil {
		ids, err := c.hosts(ctx, q)
		if err != nil {
			return err
		}
		c.ids = append([]string{}, ids...)
	}
	var err error
	if c.before, c.approvalBefore, err = policy.AutomationAndApprovalFor(ctx, q, c.ids); err != nil {
		return err
	}
	if c.integBefore, err = policy.IntegrationsFor(ctx, q, c.ids); err != nil {
		return err
	}
	if !c.canHosts || c.groupAudit != nil {
		if c.reportBefore, err = policy.ReportingFor(ctx, q, c.ids); err != nil {
			return err
		}
	}
	if !c.canHosts {
		c.assignedBefore, err = policy.AssignedSectionsNow(ctx, q)
	}
	return err
}

// After refuses when a host goes from manual to automatic runs without can_manage_patching, or ends up
// with automatic runs that reboot, in a form it did not have before, without can_reboot_hosts, or changes
// a host's effective integrations or host-down alerts, or what an assignment says about either even for a
// group without hosts, without can_manage_hosts. Otherwise it writes pending config for the
// hosts whose effective integrations changed.
func (c *automationCheck) After(ctx context.Context, q *db.Queries) error {
	after, approval, err := policy.AutomationAndApprovalFor(ctx, q, c.ids)
	if err != nil {
		return err
	}
	if !c.canApprovals {
		var loosened []string
		for id, on := range approval {
			if !on && c.approvalBefore[id] {
				loosened = append(loosened, id)
			}
		}
		if len(loosened) > 0 {
			e := approvalRulesRefusal(loosened, c.canViewHosts)
			if c.audit != nil {
				n := len(loosened)
				e.record = func() { c.audit(e, map[string]any{"hosts": n}) }
			}
			return e
		}
	}
	for id, a := range after {
		b := c.before[id]
		if a.Automatic() && !b.Automatic() && !c.canPatch {
			return errAutoPatchPermission
		}
		if a.Automatic() && a.Reboots() && !a.Same(b) && !c.canReboot {
			return errAutoRebootPermission
		}
	}
	integ, err := policy.IntegrationsFor(ctx, q, c.ids)
	if err != nil {
		return err
	}
	if c.integBefore == nil {
		c.integBefore = map[string]policy.IntegrationSettings{}
	}
	if !c.canHosts {
		for id, a := range integ {
			if !policy.SameIntegrations(c.integBefore[id], a) {
				return errIntegrationsPermission
			}
		}
		assigned, err := policy.AssignedSectionsNow(ctx, q)
		if err != nil {
			return err
		}
		if !assigned.SameIntegrations(c.assignedBefore) {
			return errIntegrationsPermission
		}
		if !assigned.SameReporting(c.assignedBefore) {
			return errReportingPermission
		}
	}
	if err := c.checkReporting(ctx, q); err != nil {
		return err
	}
	_, err = policy.SyncPendingConfig(ctx, q, c.integBefore, integ)
	return err
}

func (c *automationCheck) checkReporting(ctx context.Context, q *db.Queries) error {
	if c.canHosts && c.groupAudit == nil {
		return nil
	}
	report, err := policy.ReportingFor(ctx, q, c.ids)
	if err != nil {
		return err
	}
	if !c.canHosts && !report.Same(c.reportBefore) {
		return errReportingPermission
	}
	changed := report.Changed(c.reportBefore)
	if c.groupAudit == nil || len(changed) == 0 {
		return nil
	}
	first := make([]map[string]any, 0, min(len(changed), bulkApplyListLimit))
	for _, id := range changed[:cap(first)] {
		first = append(first, map[string]any{"host_id": truncateForLog(id, 64), "before": c.reportBefore.For(id), "after": report.For(id)})
	}
	c.groupAudit.Metadata["hosts"], c.groupAudit.Metadata["changes"] = len(changed), first
	return store.RecordAudit(ctx, q, *c.groupAudit)
}

func capIDs(ids []string) []string {
	if ids == nil {
		return nil
	}
	if len(ids) > bulkApplyListLimit {
		ids = ids[:bulkApplyListLimit]
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = truncateForLog(id, 64)
	}
	return out
}
