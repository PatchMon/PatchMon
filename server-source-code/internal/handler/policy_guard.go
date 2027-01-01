package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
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
	auditEventApprovalRulesRefused = "approval_rules_change_refused"
	auditEventGroupSettingsChanged = "host_settings_changed_by_groups"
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
		msg: `Starting or changing automatic patch runs needs the "Manage Patching" permission`}
	errAutoRebootPermission = &policyPermissionError{code: "reboot_permission_required",
		msg: "Patching that reboots hosts on its own needs the can_reboot_hosts permission"}
	errAutoPatchScope = &policyPermissionError{code: "patching_permission_required",
		msg: `Starting or changing automatic patch runs needs the scope patching:run on this API key`}
	errAutoRebootScope = &policyPermissionError{code: "reboot_permission_required",
		msg: `Patching that reboots hosts on its own needs the scope reboot:run on this API key`}
	errIntegrationsPermission = &policyPermissionError{code: "integrations_permission_required",
		msg: "Changing integration settings needs the can_manage_hosts permission"}
	errReportingPermission = &policyPermissionError{code: "reporting_permission_required",
		msg: "Changing host-down alert settings needs the can_manage_hosts permission"}
)

var errRebootSettingPermission = &policyPermissionError{code: "reboot_permission_required",
	msg: "Rebooting after patching needs the can_reboot_hosts permission"}

const approvalRulesPermissionCode = "approval_rules_permission_required"

const approvalRulesKeyMessage = "An API key cannot remove the second approver requirement (approval.approver_must_differ) from hosts"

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

// may reports whether the caller may do what perm allows. A request with an API credential also needs the scope that stands for perm,
// and can never loosen an approval rule.
func (g *PolicyGuard) may(r *http.Request, perm string) bool {
	if !roleHasPermission(r, g.perms, perm) {
		return false
	}
	token := middleware.GetApiToken(r.Context())
	if token == nil {
		return true
	}
	scopes, err := apiscope.Parse(token.Scopes)
	if err != nil {
		return false
	}
	switch perm {
	case "can_manage_patching":
		return scopesCanPatch(scopes)
	case "can_reboot_hosts":
		return scopesCanReboot(scopes)
	case "can_view_hosts":
		return apiscope.Has(scopes, "host", "get")
	case "can_manage_hosts":
		return true
	}
	return false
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
	return &automationCheck{hosts: hosts, actor: actor, withKey: middleware.GetApiToken(r.Context()) != nil,
		ownerPatch: roleHasPermission(r, g.perms, "can_manage_patching"), ownerReboot: roleHasPermission(r, g.perms, "can_reboot_hosts"),
		canPatch:     g.may(r, "can_manage_patching"),
		canReboot:    g.may(r, "can_reboot_hosts"),
		canHosts:     g.may(r, "can_manage_hosts"),
		canApprovals: g.may(r, "can_manage_approval_rules"),
		canViewHosts: g.may(r, "can_view_hosts"),
		audit:        g.refusalAudit(r)}
}

// ForGroups is For for a change of the hosts' groups, which also audits what it changes about their integrations and
// host-down alerts.
func (g *PolicyGuard) ForGroups(r *http.Request, hosts hostLister) store.PolicyWriteCheck {
	if g == nil {
		return nil
	}
	c := g.For(r, hosts).(*automationCheck)
	if g.audit != nil {
		meta := map[string]any{"path": r.URL.Path}
		if key := middleware.GetApiToken(r.Context()); key != nil {
			meta["credential_id"], meta["credential_name"] = key.ID, key.TokenName
		}
		entry := newAuditEntry(r, auditEventGroupSettingsChanged, c.actor, "", true, meta)
		c.groupAudit = &entry
	}
	return c
}

// TokenCheck checks an enrolment token's default group inside the token's write.
type TokenCheck struct {
	canPatch, canReboot, canHosts, canApprovals bool
	audit                                       func(*policyPermissionError, map[string]any)
}

// ForToken reads the caller's permissions before the write starts, or returns nil without a guard.
func (g *PolicyGuard) ForToken(r *http.Request) *TokenCheck {
	if g == nil {
		return nil
	}
	return &TokenCheck{canPatch: roleHasPermission(r, g.perms, "can_manage_patching"), canReboot: roleHasPermission(r, g.perms, "can_reboot_hosts"),
		canHosts: roleHasPermission(r, g.perms, "can_manage_hosts"), canApprovals: roleHasPermission(r, g.perms, "can_manage_approval_rules"), audit: g.refusalAudit(r)}
}

// Edit checks a changed token. The groups are compared whenever they differ, also on a token that lets nobody in, or it
// could be moved while off and switched on again. A token that starts to let hosts in is checked like a new one.
func (c *TokenCheck) Edit(ctx context.Context, q *db.Queries, before, after db.AutoEnrollmentToken, now time.Time) error {
	from, to := strDeref(before.DefaultHostGroupID), strDeref(after.DefaultHostGroupID)
	if from != to {
		if err := c.Moves(ctx, q, from, to); err != nil {
			return err
		}
	}
	if !tokenLetsHostsIn(before, now) && tokenLetsHostsIn(after, now) {
		return c.Moves(ctx, q, "", to)
	}
	return nil
}

func tokenLetsHostsIn(t db.AutoEnrollmentToken, now time.Time) bool {
	return t.IsActive && (!t.ExpiresAt.Valid || t.ExpiresAt.Time.After(now))
}

// Moves refuses to change which group new hosts join from one to another ("" is none) when the caller could not give a
// host what that changes.
func (c *TokenCheck) Moves(ctx context.Context, q *db.Queries, from, to string) error {
	if c == nil {
		return nil
	}
	if !c.canHosts {
		assigned, err := policy.AssignedSectionsNow(ctx, q)
		if err != nil {
			return err
		}
		if assigned.IntegrationsDiffer(from, to) {
			return errIntegrationsPermission
		}
		if assigned.ReportingDiffers(from, to) {
			return errReportingPermission
		}
	}
	if to == "" {
		return nil
	}
	a, err := policy.GroupMemberAutomation(ctx, q, to)
	if err != nil {
		return err
	}
	if a.Automatic() && !c.canPatch {
		return errAutoPatchPermission
	}
	if a.Automatic() && a.Reboots() && !c.canReboot {
		return errAutoRebootPermission
	}
	if c.canApprovals {
		return nil
	}
	loosens, err := policy.GroupMemberLoosensApproval(ctx, q, to)
	if err != nil || !loosens {
		return err
	}
	e := approvalRulesRefusal(nil, false)
	e.record = func() { c.audit(e, map[string]any{"group_id": to, "reason": "enrolment token default group"}) }
	return e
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
	hosts   hostLister
	actor   string
	withKey bool
	// ownerPatch and ownerReboot are what the role allows, so that a refusal names the scope only when the scope is what is missing.
	ownerPatch, ownerReboot bool
	canPatch                bool
	canReboot               bool
	canHosts                bool
	canApprovals            bool
	canViewHosts            bool
	audit                   func(*policyPermissionError, map[string]any)
	ids                     []string
	before                  map[string]policy.Automation
	approvalBefore          map[string]bool
	integBefore             map[string]policy.IntegrationSettings
	reportBefore            policy.HostReporting
	assignedBefore          policy.AssignedSections
	groupAudit              *store.AuditEntry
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

// After refuses when a host ends up with automatic runs in a form it did not have before without can_manage_patching,
// or, when those runs reboot, without can_reboot_hosts, or changes a host's effective integrations or host-down alerts,
// or what an assignment says about either even for a group without hosts, without can_manage_hosts. Otherwise it writes pending config for the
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
			if c.withKey {
				e.msg = approvalRulesKeyMessage
			}
			if c.audit != nil {
				n := len(loosened)
				e.record = func() { c.audit(e, map[string]any{"hosts": n}) }
			}
			return e
		}
	}
	for id, a := range after {
		b := c.before[id]
		if !a.Automatic() || a.Same(b) {
			continue
		}
		patch, reboot := errAutoPatchPermission, errAutoRebootPermission
		if c.withKey && c.ownerPatch {
			patch = errAutoPatchScope
		}
		if c.withKey && c.ownerReboot {
			reboot = errAutoRebootScope
		}
		if !c.canPatch {
			return patch
		}
		if a.Reboots() && !c.canReboot {
			return reboot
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
	if err := c.checkReporting(ctx, q, integ); err != nil {
		return err
	}
	_, err = policy.SyncPendingConfig(ctx, q, c.integBefore, integ)
	return err
}

func (c *automationCheck) checkReporting(ctx context.Context, q *db.Queries, integrations map[string]policy.IntegrationSettings) error {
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
	if c.groupAudit == nil {
		return nil
	}
	changed := report.Changed(c.reportBefore)
	for id, now := range integrations {
		if was, existed := c.integBefore[id]; existed && !policy.SameIntegrations(was, now) {
			changed = append(changed, id)
		}
	}
	slices.Sort(changed)
	if changed = slices.Compact(changed); len(changed) == 0 {
		return nil
	}
	first := make([]map[string]any, 0, min(len(changed), bulkApplyListLimit))
	for _, id := range changed[:cap(first)] {
		first = append(first, map[string]any{"host_id": truncateForLog(id, 64),
			"before": map[string]any{"integrations": c.integBefore[id], "reporting": c.reportBefore.For(id)},
			"after":  map[string]any{"integrations": integrations[id], "reporting": report.For(id)}})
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
