package handler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// PermissionsHandler handles permissions routes.
type PermissionsHandler struct {
	permissions *store.PermissionsStore
	terminals   *TerminalConns
	log         *slog.Logger
	audit       *store.AuditLogsStore
}

func (h *PermissionsHandler) WithAudit(a *store.AuditLogsStore) *PermissionsHandler {
	h.audit = a
	return h
}

// WithTerminalConns lets removing can_use_remote_access from a role close its users' SSH terminals.
func (h *PermissionsHandler) WithTerminalConns(t *TerminalConns, log *slog.Logger) *PermissionsHandler {
	h.terminals = t
	h.log = log
	return h
}

// NewPermissionsHandler creates a new permissions handler.
func NewPermissionsHandler(permissions *store.PermissionsStore) *PermissionsHandler {
	return &PermissionsHandler{permissions: permissions}
}

// GetRoles returns all role permissions (for settings users/roles tabs).
func (h *PermissionsHandler) GetRoles(w http.ResponseWriter, r *http.Request) {
	place := placeForRows(w, r, h.permissions, `SELECT * FROM role_permissions`)
	if place == nil {
		return
	}
	defer place.done()
	roles, err := h.permissions.ListRoles(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to fetch role permissions")
		return
	}
	data := make([]map[string]interface{}, len(roles))
	for i, p := range roles {
		data[i] = map[string]interface{}{
			"id":                         p.ID,
			"role":                       p.Role,
			"can_view_dashboard":         p.CanViewDashboard,
			"can_view_hosts":             p.CanViewHosts,
			"can_manage_hosts":           p.CanManageHosts,
			"can_view_packages":          p.CanViewPackages,
			"can_manage_packages":        p.CanManagePackages,
			"can_view_users":             p.CanViewUsers,
			"can_manage_users":           p.CanManageUsers,
			"can_manage_superusers":      p.CanManageSuperusers,
			"can_view_reports":           p.CanViewReports,
			"can_export_data":            p.CanExportData,
			"can_manage_settings":        p.CanManageSettings,
			"can_manage_notifications":   p.CanManageNotifications,
			"can_view_notification_logs": p.CanViewNotificationLogs,
			"can_manage_patching":        p.CanManagePatching,
			"can_manage_compliance":      p.CanManageCompliance,
			"can_manage_docker":          p.CanManageDocker,
			"can_manage_alerts":          p.CanManageAlerts,
			"can_manage_automation":      p.CanManageAutomation,
			"can_use_remote_access":      p.CanUseRemoteAccess,
			"can_manage_billing":         p.CanManageBilling,
			"can_manage_license":         p.CanManageLicense,
			"can_reboot_hosts":           p.CanRebootHosts,
			"can_manage_policies":        p.CanManagePolicies,
			"can_manage_approval_rules":  p.CanManageApprovalRules,
			"can_view_calendar":          p.CanViewCalendar,
			"can_subscribe_calendar":     p.CanSubscribeCalendar,
			"can_use_support":            p.CanUseSupport,
			"can_view_fleet":             p.CanViewFleet,
			"can_manage_fleet":           p.CanManageFleet,
			"created_at":                 p.CreatedAt,
			"updated_at":                 p.UpdatedAt,
		}
	}
	place.json(data)
}

// maxRoles and maxRoleName are for new roles.
const (
	maxRoles    = 200
	maxRoleName = 100
)

// GetRole handles GET /permissions/roles/:role.
func (h *PermissionsHandler) GetRole(w http.ResponseWriter, r *http.Request) {
	role := decodedURLParam(r, "role")
	if role == "" {
		Error(w, http.StatusBadRequest, "Role is required")
		return
	}
	p, err := h.permissions.GetByRole(r.Context(), role)
	if err != nil || p == nil {
		Error(w, http.StatusNotFound, "Role not found")
		return
	}
	JSON(w, http.StatusOK, roleToResponse(p))
}

// UpdateRole handles PUT /permissions/roles/:role (create or update role).
func (h *PermissionsHandler) UpdateRole(w http.ResponseWriter, r *http.Request) {
	role := decodedURLParam(r, "role")
	if role == "" {
		Error(w, http.StatusBadRequest, "Role is required")
		return
	}
	immutableRoles := map[string]bool{
		"superadmin": true, "admin": true, "user": true, models.RoleMSPClient: true,
	}
	if immutableRoles[role] {
		Error(w, http.StatusBadRequest, "Cannot modify built-in role permissions")
		return
	}
	var req struct {
		CanViewDashboard        *bool `json:"can_view_dashboard"`
		CanViewHosts            *bool `json:"can_view_hosts"`
		CanManageHosts          *bool `json:"can_manage_hosts"`
		CanViewPackages         *bool `json:"can_view_packages"`
		CanManagePackages       *bool `json:"can_manage_packages"`
		CanViewUsers            *bool `json:"can_view_users"`
		CanManageUsers          *bool `json:"can_manage_users"`
		CanManageSuperusers     *bool `json:"can_manage_superusers"`
		CanViewReports          *bool `json:"can_view_reports"`
		CanExportData           *bool `json:"can_export_data"`
		CanManageSettings       *bool `json:"can_manage_settings"`
		CanManageNotifications  *bool `json:"can_manage_notifications"`
		CanViewNotificationLogs *bool `json:"can_view_notification_logs"`
		CanManagePatching       *bool `json:"can_manage_patching"`
		CanManageCompliance     *bool `json:"can_manage_compliance"`
		CanManageDocker         *bool `json:"can_manage_docker"`
		CanManageAlerts         *bool `json:"can_manage_alerts"`
		CanManageAutomation     *bool `json:"can_manage_automation"`
		CanUseRemoteAccess      *bool `json:"can_use_remote_access"`
		CanManageBilling        *bool `json:"can_manage_billing"`
		CanManageLicense        *bool `json:"can_manage_license"`
		CanRebootHosts          *bool `json:"can_reboot_hosts"`
		CanManagePolicies       *bool `json:"can_manage_policies"`
		CanManageApprovalRules  *bool `json:"can_manage_approval_rules"`
		CanViewCalendar         *bool `json:"can_view_calendar"`
		CanSubscribeCalendar    *bool `json:"can_subscribe_calendar"`
		CanUseSupport           *bool `json:"can_use_support"`
		CanViewFleet            *bool `json:"can_view_fleet"`
		CanManageFleet          *bool `json:"can_manage_fleet"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	boolVal := func(b *bool) bool {
		if b != nil {
			return *b
		}
		return false
	}
	p := &models.RolePermission{
		Role:                    role,
		CanViewDashboard:        boolVal(req.CanViewDashboard),
		CanViewHosts:            boolVal(req.CanViewHosts),
		CanManageHosts:          boolVal(req.CanManageHosts),
		CanViewPackages:         boolVal(req.CanViewPackages),
		CanManagePackages:       boolVal(req.CanManagePackages),
		CanViewUsers:            boolVal(req.CanViewUsers),
		CanManageUsers:          boolVal(req.CanManageUsers),
		CanManageSuperusers:     boolVal(req.CanManageSuperusers),
		CanViewReports:          boolVal(req.CanViewReports),
		CanExportData:           boolVal(req.CanExportData),
		CanManageSettings:       boolVal(req.CanManageSettings),
		CanManageNotifications:  boolVal(req.CanManageNotifications),
		CanViewNotificationLogs: boolVal(req.CanViewNotificationLogs),
		CanManagePatching:       boolVal(req.CanManagePatching),
		CanManageCompliance:     boolVal(req.CanManageCompliance),
		CanManageDocker:         boolVal(req.CanManageDocker),
		CanManageAlerts:         boolVal(req.CanManageAlerts),
		CanManageAutomation:     boolVal(req.CanManageAutomation),
		CanUseRemoteAccess:      boolVal(req.CanUseRemoteAccess),
		CanManageLicense:        boolVal(req.CanManageLicense),
		CanRebootHosts:          boolVal(req.CanRebootHosts),
		CanManagePolicies:       boolVal(req.CanManagePolicies),
	}
	callerRole, _ := r.Context().Value(middleware.UserRoleKey).(string)
	callerID, _ := r.Context().Value(middleware.UserIDKey).(string)
	roles, err := h.permissions.CountRoles(r.Context())
	if err != nil {
		h.writeRoleError(w, err, "Failed to update role permissions")
		return
	}
	var before *models.RolePermission
	err = h.permissions.UpsertRoleChecked(r.Context(), callerExpect(r, callerRole, nil), p, func(rc store.RoleEditCheck) error {
		before = rc.Current
		if rc.Current == nil && utf8.RuneCountInString(role) > maxRoleName {
			return roleLimit(fmt.Sprintf("A role name can have at most %d characters", maxRoleName))
		}
		if rc.Current == nil && roles >= maxRoles {
			return roleLimit(fmt.Sprintf("There can be at most %d roles. Delete one first", maxRoles))
		}
		if req.CanManageApprovalRules != nil {
			p.CanManageApprovalRules = *req.CanManageApprovalRules
		} else if rc.Current != nil {
			p.CanManageApprovalRules = rc.Current.CanManageApprovalRules
		}
		if req.CanViewCalendar != nil {
			p.CanViewCalendar = *req.CanViewCalendar
		} else if rc.Current != nil {
			p.CanViewCalendar = rc.Current.CanViewCalendar
		}
		if req.CanSubscribeCalendar != nil {
			p.CanSubscribeCalendar = *req.CanSubscribeCalendar
		} else if rc.Current != nil {
			p.CanSubscribeCalendar = rc.Current.CanSubscribeCalendar
		}
		p.CanManageBilling = billingPermission(req.CanManageBilling, rc)
		p.CanUseSupport = supportPermission(req.CanUseSupport, rc)
		if req.CanViewFleet != nil {
			p.CanViewFleet = *req.CanViewFleet
		} else if rc.Current != nil {
			p.CanViewFleet = rc.Current.CanViewFleet
		}
		if req.CanManageFleet != nil {
			p.CanManageFleet = *req.CanManageFleet
		} else if rc.Current != nil {
			p.CanManageFleet = rc.Current.CanManageFleet
		}
		if rc.Caller == nil {
			return nil
		}
		if !rc.Caller.CanManageSettings {
			return roleRefusal("Insufficient permissions")
		}
		if rc.Current != nil && len(missingPermissions(rc.Caller, rc.Current)) > 0 {
			return roleRefusal("Cannot modify a role that holds permissions you do not have")
		}
		if missing := missingPermissions(rc.Caller, p); len(missing) > 0 {
			return roleRefusal("You cannot grant permissions you do not hold: " + strings.Join(missing, ", "))
		}
		return nil
	})
	if err != nil {
		h.writeRoleError(w, err, "Failed to update role permissions")
		return
	}
	if h.audit != nil {
		granted, revoked := permissionChanges(before, p)
		meta := map[string]any{"role": role, "created": before == nil, "granted": granted, "revoked": revoked}
		if err := h.audit.Record(r.Context(), newAuditEntry(r, AuditRolePermissionsUpdated, callerID, "", true, meta)); err != nil && h.log != nil {
			h.log.Warn("role permissions audit write failed", "role", role, "error", err)
		}
	}
	if !p.CanUseRemoteAccess {
		h.closeRoleTerminals(r, role)
	}
	updated, _ := h.permissions.GetByRole(r.Context(), role)
	if updated != nil {
		JSON(w, http.StatusOK, map[string]interface{}{
			"message":     "Role permissions updated successfully",
			"permissions": roleToResponse(updated),
		})
	} else {
		JSON(w, http.StatusOK, map[string]interface{}{"message": "Role permissions updated successfully"})
	}
}

func billingPermission(requested *bool, rc store.RoleEditCheck) bool {
	if requested != nil {
		return *requested
	}
	return rc.Current != nil && rc.Current.CanManageBilling
}

func supportPermission(requested *bool, rc store.RoleEditCheck) bool {
	switch {
	case requested != nil:
		return *requested
	case rc.Current != nil:
		return rc.Current.CanUseSupport
	case rc.Caller != nil:
		return rc.Caller.CanUseSupport
	default:
		return true
	}
}

func (h *PermissionsHandler) closeRoleTerminals(r *http.Request, role string) {
	if h.terminals == nil {
		return
	}
	ids, err := h.permissions.ListUserIDsByRole(context.WithoutCancel(r.Context()), role)
	if err != nil {
		if h.log != nil {
			h.log.Error("listing a role's users to close their SSH terminals failed", "role", role, "error", err)
		}
		return
	}
	n := 0
	for _, id := range ids {
		n += h.terminals.CloseUser(r.Context(), id, TerminalCloseAccessRemoved)
	}
	if n > 0 && h.log != nil {
		h.log.Info("closed SSH terminals after remote access was removed from a role", "role", role, "terminals", n)
	}
}

// DeleteRole handles DELETE /permissions/roles/:role.
func (h *PermissionsHandler) DeleteRole(w http.ResponseWriter, r *http.Request) {
	role := decodedURLParam(r, "role")
	if role == "" {
		Error(w, http.StatusBadRequest, "Role is required")
		return
	}
	builtInRoles := map[string]bool{
		"superadmin": true, "admin": true, "host_manager": true, "readonly": true, "user": true, models.RoleMSPClient: true,
	}
	if builtInRoles[role] {
		Error(w, http.StatusBadRequest, "Cannot delete built-in role")
		return
	}
	callerRole, _ := r.Context().Value(middleware.UserRoleKey).(string)
	err := h.permissions.DeleteRoleChecked(r.Context(), callerExpect(r, callerRole, nil), role, func(rc store.RoleEditCheck) error {
		if rc.Caller == nil {
			return nil
		}
		if !rc.Caller.CanManageSettings {
			return roleRefusal("Insufficient permissions")
		}
		if rc.Current != nil && len(missingPermissions(rc.Caller, rc.Current)) > 0 {
			return roleRefusal("Cannot delete a role that holds permissions you do not have")
		}
		return nil
	})
	if errors.Is(err, store.ErrRoleInUse) {
		Error(w, http.StatusBadRequest, "Cannot delete role: users are assigned to it")
		return
	}
	if err != nil {
		h.writeRoleError(w, err, "Failed to delete role")
		return
	}
	JSON(w, http.StatusOK, map[string]string{"message": "Role deleted successfully"})
}

type roleRefusal string

func (e roleRefusal) Error() string { return string(e) }

type roleLimit string

func (e roleLimit) Error() string { return string(e) }

func (h *PermissionsHandler) writeRoleError(w http.ResponseWriter, err error, msg string) {
	var refusal roleRefusal
	var limit roleLimit
	switch {
	case errors.As(err, &limit):
		Error(w, http.StatusBadRequest, string(limit))
	case errors.As(err, &refusal):
		Error(w, http.StatusForbidden, string(refusal))
	case errors.Is(err, store.ErrCallerChanged):
		Error(w, http.StatusConflict, "Your role or permissions changed; reload and try again")
	default:
		if h.log != nil {
			h.log.Error("role write failed", "error", err)
		}
		Error(w, http.StatusInternalServerError, msg)
	}
}

func roleToResponse(p *models.RolePermission) map[string]interface{} {
	return map[string]interface{}{
		"id": p.ID, "role": p.Role,
		"can_view_dashboard": p.CanViewDashboard, "can_view_hosts": p.CanViewHosts,
		"can_manage_hosts": p.CanManageHosts, "can_view_packages": p.CanViewPackages,
		"can_manage_packages": p.CanManagePackages, "can_view_users": p.CanViewUsers,
		"can_manage_users": p.CanManageUsers, "can_manage_superusers": p.CanManageSuperusers,
		"can_view_reports": p.CanViewReports, "can_export_data": p.CanExportData,
		"can_manage_settings":        p.CanManageSettings,
		"can_manage_notifications":   p.CanManageNotifications,
		"can_view_notification_logs": p.CanViewNotificationLogs,
		"can_manage_patching":        p.CanManagePatching,
		"can_manage_compliance":      p.CanManageCompliance,
		"can_manage_docker":          p.CanManageDocker,
		"can_manage_alerts":          p.CanManageAlerts,
		"can_manage_automation":      p.CanManageAutomation,
		"can_use_remote_access":      p.CanUseRemoteAccess,
		"can_manage_billing":         p.CanManageBilling,
		"can_manage_license":         p.CanManageLicense,
		"can_reboot_hosts":           p.CanRebootHosts,
		"can_manage_policies":        p.CanManagePolicies,
		"can_manage_approval_rules":  p.CanManageApprovalRules,
		"can_view_calendar":          p.CanViewCalendar,
		"can_subscribe_calendar":     p.CanSubscribeCalendar,
		"can_use_support":            p.CanUseSupport,
		"can_view_fleet":             p.CanViewFleet,
		"can_manage_fleet":           p.CanManageFleet,
		"created_at":                 p.CreatedAt, "updated_at": p.UpdatedAt,
	}
}

// UserPermissions returns the current user's permissions based on their role.
func (h *PermissionsHandler) UserPermissions(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(middleware.UserRoleKey).(string)
	if role == "" {
		Error(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	p, err := h.permissions.GetByRole(r.Context(), role)
	if err != nil || p == nil {
		// Admin/superadmin without explicit permissions - return full access
		if role == "admin" || role == "superadmin" {
			JSON(w, http.StatusOK, fullPermissions())
			return
		}
		Error(w, http.StatusForbidden, "No permissions found")
		return
	}
	JSON(w, http.StatusOK, map[string]bool{
		"can_view_dashboard":         p.CanViewDashboard,
		"can_view_hosts":             p.CanViewHosts,
		"can_manage_hosts":           p.CanManageHosts,
		"can_view_packages":          p.CanViewPackages,
		"can_manage_packages":        p.CanManagePackages,
		"can_view_users":             p.CanViewUsers,
		"can_manage_users":           p.CanManageUsers,
		"can_view_reports":           p.CanViewReports,
		"can_export_data":            p.CanExportData,
		"can_manage_settings":        p.CanManageSettings,
		"can_manage_superusers":      p.CanManageSuperusers,
		"can_manage_notifications":   p.CanManageNotifications,
		"can_view_notification_logs": p.CanViewNotificationLogs,
		"can_manage_patching":        p.CanManagePatching,
		"can_manage_compliance":      p.CanManageCompliance,
		"can_manage_docker":          p.CanManageDocker,
		"can_manage_alerts":          p.CanManageAlerts,
		"can_manage_automation":      p.CanManageAutomation,
		"can_use_remote_access":      p.CanUseRemoteAccess,
		"can_manage_billing":         p.CanManageBilling,
		"can_manage_license":         p.CanManageLicense,
		"can_reboot_hosts":           p.CanRebootHosts,
		"can_manage_policies":        p.CanManagePolicies,
		"can_manage_approval_rules":  p.CanManageApprovalRules,
		"can_view_calendar":          p.CanViewCalendar,
		"can_subscribe_calendar":     p.CanSubscribeCalendar,
		"can_use_support":            p.CanUseSupport,
		"can_view_fleet":             p.CanViewFleet,
		"can_manage_fleet":           p.CanManageFleet,
	})
}

func fullPermissions() map[string]bool {
	return map[string]bool{
		"can_view_dashboard": true, "can_view_hosts": true, "can_manage_hosts": true,
		"can_view_packages": true, "can_manage_packages": true, "can_view_users": true,
		"can_manage_users": true, "can_view_reports": true, "can_export_data": true,
		"can_manage_settings": true, "can_manage_superusers": true,
		"can_manage_notifications": true, "can_view_notification_logs": true,
		"can_manage_patching": true, "can_manage_compliance": true,
		"can_manage_docker": true, "can_manage_alerts": true,
		"can_manage_automation": true, "can_use_remote_access": true,
		"can_manage_billing":        true,
		"can_manage_license":        true,
		"can_reboot_hosts":          true,
		"can_manage_policies":       true,
		"can_manage_approval_rules": true,
		"can_view_calendar":         false,
		"can_subscribe_calendar":    false,
		"can_use_support":           true,
		"can_view_fleet":            true,
		"can_manage_fleet":          true,
	}
}

const AuditRolePermissionsUpdated = "role_permissions_updated"

func permissionChanges(before, after *models.RolePermission) (granted, revoked []string) {
	granted, revoked = []string{}, []string{}
	if before == nil {
		before = &models.RolePermission{}
	}
	bv, av := reflect.ValueOf(before).Elem(), reflect.ValueOf(after).Elem()
	for i := 0; i < av.NumField(); i++ {
		if av.Field(i).Kind() != reflect.Bool || av.Field(i).Bool() == bv.Field(i).Bool() {
			continue
		}
		if name := av.Type().Field(i).Tag.Get("db"); av.Field(i).Bool() {
			granted = append(granted, name)
		} else {
			revoked = append(revoked, name)
		}
	}
	return granted, revoked
}
