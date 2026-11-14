package handler

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// Reboot unavailable reasons reported on host responses.
const (
	RebootUnavailableDisabled      = "reboots_disabled"
	RebootUnavailableNoPermission  = "no_permission"
	RebootUnavailablePolicyForbids = "policy_forbids"
	RebootUnavailableAgentUpdate   = "agent_update_required"
	RebootUnavailableOffline       = "offline"
)

type rebootPresence interface {
	GetBulk(apiIDs []string) map[string]agentregistry.ConnectionInfo
}

// RebootAvailability works out, per request, whether the caller can reboot each host and why not.
type RebootAvailability struct {
	permissions *store.PermissionsStore
	enabled     func(context.Context) bool
	envEnabled  func() bool
	agents      rebootPresence
}

// NewRebootAvailability creates a RebootAvailability.
func NewRebootAvailability(permissions *store.PermissionsStore, enabled func(context.Context) bool, agents rebootPresence) *RebootAvailability {
	return &RebootAvailability{permissions: permissions, enabled: enabled, envEnabled: config.EnvRebootsEnabled, agents: agents}
}

type rebootView struct {
	enabled    bool
	envEnabled bool
	canReboot  bool
	scope      string
	conn       map[string]agentregistry.ConnectionInfo
}

func (a *RebootAvailability) view(r *http.Request, apiIDs []string) *rebootView {
	if a == nil {
		return nil
	}
	ctx := r.Context()
	v := &rebootView{enabled: a.enabled == nil || a.enabled(ctx), envEnabled: a.envEnabled == nil || a.envEnabled(), scope: hostctx.TenantHostKey(ctx)}
	if role, _ := ctx.Value(middleware.UserRoleKey).(string); role != "" && a.permissions != nil {
		if p, err := a.permissions.GetByRole(ctx, role); err == nil && p != nil {
			v.canReboot = middleware.HasPermission(p, "can_reboot_hosts")
		}
	}
	if a.agents != nil && len(apiIDs) > 0 {
		v.conn = a.agents.GetBulk(apiIDs)
	}
	return v
}

func (v *rebootView) connected(apiID string) bool {
	info, ok := v.conn[apiID]
	return ok && info.Connected && info.Scope == v.scope
}

func hostAllowsReboot(perms []byte) *bool {
	if len(perms) == 0 {
		return nil
	}
	var p struct {
		AllowReboot *bool `json:"allow_reboot"`
	}
	if json.Unmarshal(perms, &p) != nil {
		return nil
	}
	return p.AllowReboot
}

const agentUpdateFix = "Update the agent on the host."

// rebootsDisabledFix says who can turn reboots back on: the environment only the server's operator can change.
func rebootsDisabledFix(envEnabled bool) string {
	if envEnabled {
		return "An administrator can turn REBOOTS_ENABLED back on in Settings > Environment."
	}
	return "Reboots are turned off in this server's environment. Contact the administrator who runs your PatchMon server."
}

func policyYAMLFix(osType string) string {
	if store.IsWindowsOSType(osType) {
		return `Set allow_reboot: true in %ProgramData%\PatchMon\policy.yaml on the host.`
	}
	return "Set allow_reboot: true in /etc/patchmon/policy.yaml on the host, or reinstall the agent with PATCHMON_ALLOW_REBOOT=1."
}

func (v *rebootView) annotate(m map[string]interface{}, apiID string, perms []byte, osType string) {
	if v == nil || m == nil {
		return
	}
	allows := hostAllowsReboot(perms)
	m["host_allows_reboot"] = allows
	code, msg, fix := "", "", ""
	switch {
	case !v.canReboot:
		code, msg, fix = RebootUnavailableNoPermission, "Your role cannot reboot hosts.", "Ask an administrator to give your role the Reboot hosts permission."
	case !v.enabled:
		code, msg, fix = RebootUnavailableDisabled, "Reboots are turned off on this server.", rebootsDisabledFix(v.envEnabled)
	case allows != nil && !*allows:
		code, msg, fix = RebootUnavailablePolicyForbids, "This host's policy.yaml does not allow reboots.", policyYAMLFix(osType)
	case len(perms) == 0:
		code, msg, fix = RebootUnavailableAgentUpdate, "This host's agent is too old to be rebooted from PatchMon.", agentUpdateFix
	case !v.connected(apiID):
		code, msg, fix = RebootUnavailableOffline, "The agent is not connected, so the host cannot be rebooted now.",
			"Schedule the reboot for a later time instead: it is sent when the agent is back online, up to about 55 minutes after the scheduled time."
	}
	m["reboot_schedulable"] = code == "" || code == RebootUnavailableOffline
	m["reboot_available"] = code == ""
	if code == "" {
		m["reboot_unavailable_reason"], m["reboot_unavailable_message"], m["reboot_unavailable_fix"] = nil, nil, nil
		return
	}
	m["reboot_unavailable_reason"], m["reboot_unavailable_message"], m["reboot_unavailable_fix"] = code, msg, fix
}
