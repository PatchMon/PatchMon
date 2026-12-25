package handler

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/jackc/pgx/v5"
)

// missingPermissions lists the permission flags target grants that holder lacks.
func missingPermissions(holder, target *models.RolePermission) []string {
	hv := reflect.ValueOf(holder).Elem()
	tv := reflect.ValueOf(target).Elem()
	var missing []string
	for i := 0; i < tv.NumField(); i++ {
		if tv.Field(i).Kind() == reflect.Bool && tv.Field(i).Bool() && !hv.Field(i).Bool() {
			missing = append(missing, tv.Type().Field(i).Tag.Get("db"))
		}
	}
	return missing
}

// missingToActOn is missingPermissions without can_use_support, for acting on a role's users rather than granting the role.
func missingToActOn(holder, target *models.RolePermission) []string {
	t := *target
	t.CanUseSupport = false
	return missingPermissions(holder, &t)
}

// roleCovers reports whether callerRole may edit or act on users in targetRole: superadmin always may,
// anyone else must hold every permission targetRole grants except can_use_support.
// Use canGrantRole to check whether callerRole may assign targetRole.
func roleCovers(ctx context.Context, perms *store.PermissionsStore, callerRole, targetRole string) bool {
	ok, _ := roleCoverage(ctx, perms, callerRole, targetRole)
	return ok
}

// roleCoverage is roleCovers that also returns the error of a permission lookup that could not run.
func roleCoverage(ctx context.Context, perms *store.PermissionsStore, callerRole, targetRole string) (bool, error) {
	return compareRoles(ctx, perms, callerRole, targetRole, missingToActOn)
}

func compareRoles(ctx context.Context, perms *store.PermissionsStore, callerRole, targetRole string, missing func(holder, target *models.RolePermission) []string) (bool, error) {
	if callerRole == "superadmin" {
		return true, nil
	}
	caller, err := perms.GetByRole(ctx, callerRole)
	if authfail.Outage(err) {
		return false, err
	}
	if err != nil || caller == nil {
		return false, nil
	}
	if targetRole == models.RoleMSPClient {
		return coversClientUsers(caller), nil
	}
	target, err := perms.GetByRole(ctx, targetRole)
	if errors.Is(err, pgx.ErrNoRows) {
		// UserPermissions grants full access to admin and superadmin when their row is missing.
		return targetRole != "admin" && targetRole != "superadmin", nil
	}
	if authfail.Outage(err) {
		return false, err
	}
	if err != nil || target == nil {
		return false, nil
	}
	return len(missing(caller, target)) == 0, nil
}

// coversClientUsers stands in for the row that models.RoleMSPClient never has: acting on a client user needs everything one can hold.
func coversClientUsers(caller *models.RolePermission) bool {
	return caller.CanManageUsers && len(missingPermissions(caller, store.ClientUserCeiling())) == 0
}

// canGrantRole reports whether callerRole may give targetRole, which must exist, to someone.
// Only superadmin may grant admin.
func canGrantRole(ctx context.Context, perms *store.PermissionsStore, callerRole, targetRole string) bool {
	targetRole = strings.TrimSpace(targetRole)
	if perms == nil || targetRole == "" {
		return false
	}
	if _, err := perms.GetByRole(ctx, targetRole); err != nil {
		return false
	}
	if callerRole == "superadmin" {
		return true
	}
	if targetRole == "admin" {
		return false
	}
	ok, _ := compareRoles(ctx, perms, callerRole, targetRole, missingPermissions)
	return ok
}

func canManageSuperusers(ctx context.Context, perms *store.PermissionsStore, role string) bool {
	if role == "superadmin" {
		return true
	}
	if perms == nil {
		return false
	}
	p, err := perms.GetByRole(ctx, role)
	return err == nil && p != nil && p.CanManageSuperusers
}

func signUpRole(ctx context.Context, cfg *config.Config, s *models.Settings) string {
	if s.DefaultUserRole != "" {
		return s.DefaultUserRole
	}
	if cfg == nil {
		return "user"
	}
	return orUser(config.ResolveConfig(ctx, cfg, s).DefaultUserRole)
}

// ungrantableRoleChange reports whether a default role or OIDC group mapping differs between before and after, or sign-up is turned on,
// for a role that callerRole may not grant, and returns the first such role. An empty default counts as the role it leads to.
func ungrantableRoleChange(ctx context.Context, perms *store.PermissionsStore, cfg *config.Config, callerRole string, before, after *models.Settings) (role string, refused bool) {
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	signUp := after.DefaultUserRole != before.DefaultUserRole || after.SignupEnabled && !before.SignupEnabled
	changes := []struct {
		role    string
		changed bool
	}{
		{signUpRole(ctx, cfg, after), signUp},
		// Discord does not read DEFAULT_USER_ROLE.
		{orUser(after.DefaultUserRole), signUp},
		{orUser(deref(after.OidcDefaultRole)), deref(after.OidcDefaultRole) != deref(before.OidcDefaultRole)},
		{"superadmin", deref(after.OidcSuperadminGroup) != deref(before.OidcSuperadminGroup)},
		{"admin", deref(after.OidcAdminGroup) != deref(before.OidcAdminGroup)},
		{"host_manager", deref(after.OidcHostManagerGroup) != deref(before.OidcHostManagerGroup)},
		{"readonly", deref(after.OidcReadonlyGroup) != deref(before.OidcReadonlyGroup)},
		{"user", deref(after.OidcUserGroup) != deref(before.OidcUserGroup)},
	}
	for _, c := range changes {
		if c.changed && !canGrantRole(ctx, perms, callerRole, c.role) {
			return c.role, true
		}
	}
	return "", false
}

// roleOutranks reports whether callerRole is strictly above targetRole: superadmin, or covering
// targetRole without targetRole covering callerRole, both as roleCovers compares them.
func roleOutranks(ctx context.Context, perms *store.PermissionsStore, callerRole, targetRole string) bool {
	if callerRole == "superadmin" {
		return true
	}
	return roleCovers(ctx, perms, callerRole, targetRole) && !roleCovers(ctx, perms, targetRole, callerRole)
}

// callerStillOutranks repeats roleOutranks in the same way.
func callerStillOutranks(c store.RoleCheck) bool {
	return callerStillCovers(c) && (c.Target == nil || len(missingToActOn(c.Target, c.Caller)) > 0)
}

// callerStillGrants repeats canGrantRole for a caller who creates a user.
func callerStillGrants(c store.RoleCheck) bool {
	return c.Caller != nil && c.Caller.CanManageUsers && c.New != nil && c.NewRole != "admin" && len(missingPermissions(c.Caller, c.New)) == 0
}

// writeAdminActRefusal answers for an action whose caller or target changed meanwhile, and returns the reason for the audit log, or "".
func writeAdminActRefusal(w http.ResponseWriter, err error) string {
	switch {
	case errors.Is(err, store.ErrUserChanged):
		Error(w, http.StatusConflict, "User was changed by someone else; reload and try again")
		return "account_changed"
	case errors.Is(err, store.ErrCallerChanged):
		Error(w, http.StatusConflict, "Your role or account status has changed since you signed in; sign in again and retry")
		return "caller_changed"
	}
	return ""
}

func adminAct(r *http.Request, callerRole string, target *models.User, still func(store.RoleCheck) bool, same func(*models.User) bool) *store.AdminAct {
	return &store.AdminAct{Expect: store.AdminEditExpect{Role: target.Role, IsActive: target.IsActive},
		Caller: callerExpect(r, callerRole, still), SameTarget: same}
}

func callerExpect(r *http.Request, callerRole string, still func(store.RoleCheck) bool) store.CallerExpect {
	callerID, _ := r.Context().Value(middleware.UserIDKey).(string)
	sessionID, _ := r.Context().Value(middleware.SessionIDKey).(string)
	return store.CallerExpect{ID: callerID, SessionID: sessionID, Role: callerRole, IP: requestClientIP(r), StillAuthorised: still}
}

// callerStillCovers repeats the user edit and delete permission checks on permissions read under the user lock.
func callerStillCovers(c store.RoleCheck) bool {
	if c.Caller == nil || !c.Caller.CanManageUsers {
		return false
	}
	if c.TargetRole == models.RoleMSPClient {
		if !coversClientUsers(c.Caller) {
			return false
		}
	} else if c.Target == nil {
		if c.TargetRole == "admin" || c.TargetRole == "superadmin" {
			return false
		}
	} else if len(missingToActOn(c.Caller, c.Target)) > 0 {
		return false
	}
	if c.TargetRole == "superadmin" && !c.Caller.CanManageSuperusers {
		return false
	}
	if c.NewRole == "" {
		return true
	}
	if c.New == nil || c.NewRole == "admin" || c.TargetRole == "superadmin" || len(missingPermissions(c.Caller, c.New)) > 0 {
		return false
	}
	return c.Target == nil || len(missingToActOn(c.Target, c.Caller)) > 0
}
