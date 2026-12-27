package middleware

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// RequirePermission returns middleware that checks the user has the given permission.
func RequirePermission(perm string, permissions *store.PermissionsStore) func(http.Handler) http.Handler {
	return RequireAnyPermission(permissions, perm)
}

// RequireAnyPermission returns middleware that checks the user has at least one of perms.
func RequireAnyPermission(permissions *store.PermissionsStore, perms ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			role, _ := r.Context().Value(UserRoleKey).(string)
			if role == "" {
				writeJSONError(w, http.StatusUnauthorized, "Unauthorized")
				return
			}
			p, err := permissions.GetByRole(r.Context(), role)
			if authfail.Outage(err) {
				authfail.WriteUnavailable(w, "auth: role permissions", err, "role", role)
				return
			}
			if err != nil || p == nil {
				writeJSONError(w, http.StatusForbidden, "Access denied")
				return
			}
			if !slices.ContainsFunc(perms, func(perm string) bool { return hasPermission(p, perm) }) {
				writeJSONError(w, http.StatusForbidden, "Insufficient permissions")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// HasPermission reports whether p grants the named permission.
func HasPermission(p *models.RolePermission, perm string) bool {
	return hasPermission(p, perm)
}

func hasPermission(p *models.RolePermission, perm string) bool {
	switch perm {
	case "can_view_dashboard":
		return p.CanViewDashboard
	case "can_view_hosts":
		return p.CanViewHosts
	case "can_manage_hosts":
		return p.CanManageHosts
	case "can_view_packages":
		return p.CanViewPackages
	case "can_manage_packages":
		return p.CanManagePackages
	case "can_view_users":
		return p.CanViewUsers
	case "can_manage_users":
		return p.CanManageUsers
	case "can_manage_superusers":
		return p.CanManageSuperusers
	case "can_view_reports":
		return p.CanViewReports
	case "can_export_data":
		return p.CanExportData
	case "can_manage_settings":
		return p.CanManageSettings
	case "can_manage_notifications":
		return p.CanManageNotifications
	case "can_view_notification_logs":
		return p.CanViewNotificationLogs
	case "can_manage_patching":
		return p.CanManagePatching
	case "can_manage_compliance":
		return p.CanManageCompliance
	case "can_manage_docker":
		return p.CanManageDocker
	case "can_manage_alerts":
		return p.CanManageAlerts
	case "can_manage_automation":
		return p.CanManageAutomation
	case "can_use_remote_access":
		return p.CanUseRemoteAccess
	case "can_manage_billing":
		return p.CanManageBilling
	case "can_manage_license":
		return p.CanManageLicense
	case "can_reboot_hosts":
		return p.CanRebootHosts
	case "can_manage_policies":
		return p.CanManagePolicies
	case "can_manage_approval_rules":
		return p.CanManageApprovalRules
	case "can_view_calendar":
		return p.CanViewCalendar
	case "can_subscribe_calendar":
		return p.CanSubscribeCalendar
	case "can_use_support":
		return p.CanUseSupport
	case "can_view_fleet":
		return p.CanViewFleet
	case "can_manage_fleet":
		return p.CanManageFleet
	default:
		return false
	}
}
