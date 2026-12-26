package store

import (
	"reflect"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

// MissingPermissions lists the permission flags target grants that holder lacks.
func MissingPermissions(holder, target *models.RolePermission) []string {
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

// MissingToActOn is MissingPermissions without can_use_support, for acting on a role's users rather than granting the role.
func MissingToActOn(holder, target *models.RolePermission) []string {
	t := *target
	t.CanUseSupport = false
	return MissingPermissions(holder, &t)
}

// CoversClientUsers stands in for the row that models.RoleMSPClient never has: acting on a client user needs everything one can hold.
func CoversClientUsers(caller *models.RolePermission) bool {
	return caller.CanManageUsers && len(MissingPermissions(caller, ClientUserCeiling())) == 0
}

// CallerGrants reports whether a caller who creates a user may give them c.NewRole.
func CallerGrants(c RoleCheck) bool {
	return c.Caller != nil && c.Caller.CanManageUsers && c.New != nil && c.NewRole != "admin" && len(MissingPermissions(c.Caller, c.New)) == 0
}

// CallerCovers reports whether a caller may edit or delete the target, and give them c.NewRole when it is set.
func CallerCovers(c RoleCheck) bool {
	if c.Caller == nil || !c.Caller.CanManageUsers {
		return false
	}
	if c.TargetRole == models.RoleMSPClient {
		if !CoversClientUsers(c.Caller) {
			return false
		}
	} else if c.Target == nil {
		if c.TargetRole == "admin" || c.TargetRole == "superadmin" {
			return false
		}
	} else if len(MissingToActOn(c.Caller, c.Target)) > 0 {
		return false
	}
	if c.TargetRole == "superadmin" && !c.Caller.CanManageSuperusers {
		return false
	}
	if c.NewRole == "" {
		return true
	}
	if c.New == nil || c.NewRole == "admin" || c.TargetRole == "superadmin" || len(MissingPermissions(c.Caller, c.New)) > 0 {
		return false
	}
	return c.Target == nil || len(MissingToActOn(c.Target, c.Caller)) > 0
}
