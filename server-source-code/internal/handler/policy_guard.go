package handler

import (
	"context"
	"errors"
	"net/http"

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
}

// NewPolicyGuard creates the guard.
func NewPolicyGuard(p *store.PermissionsStore) *PolicyGuard {
	return &PolicyGuard{perms: p}
}

type policyPermissionError struct {
	code, msg string
}

func (e *policyPermissionError) Error() string { return e.msg }

var (
	errAutoPatchPermission = &policyPermissionError{code: "patching_permission_required",
		msg: "Starting patch runs automatically needs the can_manage_patching permission"}
	errAutoRebootPermission = &policyPermissionError{code: "reboot_permission_required",
		msg: "Patching that reboots hosts on its own needs the can_reboot_hosts permission"}
	errIntegrationsPermission = &policyPermissionError{code: "integrations_permission_required",
		msg: "Changing integration settings needs the can_manage_hosts permission"}
)

// writePolicyPermissionError writes a 403 for a guard refusal and reports whether err was one.
func writePolicyPermissionError(w http.ResponseWriter, err error) bool {
	var pe *policyPermissionError
	if !errors.As(err, &pe) {
		return false
	}
	JSON(w, http.StatusForbidden, map[string]any{"error": pe.msg, "code": pe.code})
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
	return &automationCheck{hosts: hosts,
		canPatch:  roleHasPermission(r, g.perms, "can_manage_patching"),
		canReboot: roleHasPermission(r, g.perms, "can_reboot_hosts"),
		canHosts:  roleHasPermission(r, g.perms, "can_manage_hosts")}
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
	return nil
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
	hosts       hostLister
	canPatch    bool
	canReboot   bool
	canHosts    bool
	ids         []string
	before      map[string]policy.Automation
	integBefore map[string]policy.IntegrationSettings
}

func (c *automationCheck) Before(ctx context.Context, q *db.Queries) error {
	if c.hosts != nil {
		ids, err := c.hosts(ctx, q)
		if err != nil {
			return err
		}
		c.ids = append([]string{}, ids...)
	}
	var err error
	if c.before, err = policy.AutomationFor(ctx, q, c.ids); err != nil {
		return err
	}
	c.integBefore, err = policy.IntegrationsFor(ctx, q, c.ids)
	return err
}

// After refuses when a host goes from manual to automatic runs without can_manage_patching, or ends up
// with automatic runs that reboot, in a form it did not have before, without can_reboot_hosts, or changes
// a host's effective integrations without can_manage_hosts. Otherwise it writes pending config for the
// hosts whose effective integrations changed.
func (c *automationCheck) After(ctx context.Context, q *db.Queries) error {
	after, err := policy.AutomationFor(ctx, q, c.ids)
	if err != nil {
		return err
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
	}
	_, err = policy.SyncPendingConfig(ctx, q, c.integBefore, integ)
	return err
}
