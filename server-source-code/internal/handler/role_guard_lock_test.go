package handler

import (
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestCallerStillCovers(t *testing.T) {
	t.Parallel()
	mgr := &models.RolePermission{CanManageUsers: true, CanViewHosts: true}
	viewer := &models.RolePermission{CanViewHosts: true}
	wider := &models.RolePermission{CanViewHosts: true, CanManageHosts: true}
	for _, c := range []struct {
		name  string
		check store.RoleCheck
		want  bool
	}{
		{"covered", store.RoleCheck{Caller: mgr, TargetRole: "viewer", Target: viewer}, true},
		{"target holds more", store.RoleCheck{Caller: mgr, TargetRole: "hosts", Target: wider}, false},
		{"caller lost can_manage_users", store.RoleCheck{Caller: viewer, TargetRole: "viewer", Target: viewer}, false},
		{"caller role has no row", store.RoleCheck{TargetRole: "viewer", Target: viewer}, false},
		{"custom role without a row", store.RoleCheck{Caller: mgr, TargetRole: "gone"}, true},
		{"admin without a row", store.RoleCheck{Caller: mgr, TargetRole: "admin"}, false},
		{"superadmin without can_manage_superusers", store.RoleCheck{Caller: mgr, TargetRole: "superadmin", Target: &models.RolePermission{}}, false},
		{"superadmin with can_manage_superusers", store.RoleCheck{Caller: &models.RolePermission{CanManageUsers: true, CanManageSuperusers: true}, TargetRole: "superadmin", Target: &models.RolePermission{CanManageUsers: true}}, true},
		{"assign a covered role", store.RoleCheck{Caller: mgr, TargetRole: "viewer", Target: viewer, NewRole: "viewer2", New: viewer}, true},
		{"assign a role that grew", store.RoleCheck{Caller: mgr, TargetRole: "viewer", Target: viewer, NewRole: "hosts", New: wider}, false},
		{"assign a role that was deleted", store.RoleCheck{Caller: mgr, TargetRole: "viewer", Target: viewer, NewRole: "gone"}, false},
		{"assign admin", store.RoleCheck{Caller: mgr, TargetRole: "viewer", Target: viewer, NewRole: "admin", New: viewer}, false},
		{"change a peer's role", store.RoleCheck{Caller: mgr, TargetRole: "peer", Target: mgr, NewRole: "viewer", New: viewer}, false},
		{"change a superadmin's role", store.RoleCheck{Caller: &models.RolePermission{CanManageUsers: true, CanManageSuperusers: true}, TargetRole: "superadmin", Target: &models.RolePermission{CanManageUsers: true}, NewRole: "viewer", New: viewer}, false},
	} {
		if got := callerStillCovers(c.check); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
