package store

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestAdminEditRechecksCallerPermissionsUnderTheLock(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewUsersStore(d)
	perms := NewPermissionsStore(d)
	managers := "um_" + uuid.New().String()[:8]
	viewers := "uv_" + uuid.New().String()[:8]
	setRole := func(role string, p models.RolePermission) {
		t.Helper()
		p.ID, p.Role = uuid.New().String(), role
		if err := perms.UpsertRole(ctx, &p); err != nil {
			t.Fatal(err)
		}
	}
	setRole(managers, models.RolePermission{CanViewUsers: true, CanManageUsers: true, CanViewHosts: true})
	setRole(viewers, models.RolePermission{CanViewHosts: true})
	caller := seedUser(t, s, managers, true)
	as := signedIn(ctx, s, caller)
	holds := func(c, p *models.RolePermission) bool {
		return p != nil && (c.CanViewHosts || !p.CanViewHosts) && (c.CanManageHosts || !p.CanManageHosts)
	}
	covers := func(rc RoleCheck) bool {
		return rc.Caller.CanManageUsers && holds(rc.Caller, rc.Target) && (rc.NewRole == "" || holds(rc.Caller, rc.New))
	}
	editAs := func(target *models.User, check func(RoleCheck) bool, ch AdminUserChanges) error {
		as.StillAuthorised = check
		_, _, err := s.ApplyAdminEdit(ctx, target.ID, AdminEditExpect{Role: target.Role, IsActive: target.IsActive},
			as, ch)
		return err
	}
	edit := func(target *models.User, check func(RoleCheck) bool) error {
		return editAs(target, check, AdminUserChanges{FirstName: strp("x")})
	}
	del := func(target *models.User) error {
		as.StillAuthorised = covers
		return s.DeleteKeepingAdmin(ctx, target.ID, AdminEditExpect{Role: target.Role, IsActive: target.IsActive},
			as)
	}

	target := seedUser(t, s, viewers, true)
	if err := edit(target, covers); err != nil {
		t.Fatalf("authorised edit: %v", err)
	}

	assigned := "ua_" + uuid.New().String()[:8]
	setRole(assigned, models.RolePermission{CanViewHosts: true})
	other := seedUser(t, s, viewers, true)
	setRole(assigned, models.RolePermission{CanViewHosts: true, CanManageHosts: true})
	if err := editAs(other, covers, AdminUserChanges{Role: &assigned}); !errors.Is(err, ErrCallerChanged) {
		t.Fatalf("assigned role grew past the caller's: %v, want ErrCallerChanged", err)
	}
	if got, _ := s.GetByID(ctx, other.ID); got.Role != viewers {
		t.Fatalf("role was assigned: %q", got.Role)
	}

	setRole(viewers, models.RolePermission{CanViewHosts: true, CanManageHosts: true})
	if err := edit(target, covers); !errors.Is(err, ErrCallerChanged) {
		t.Fatalf("target role grew past the caller's: %v, want ErrCallerChanged", err)
	}
	if err := del(target); !errors.Is(err, ErrCallerChanged) {
		t.Fatalf("delete after the target role grew: %v, want ErrCallerChanged", err)
	}
	if err := edit(target, nil); err != nil {
		t.Fatalf("no permission check requested: %v", err)
	}

	if _, err := d.Exec(ctx, `UPDATE user_sessions SET is_revoked = true WHERE id = $1`, as.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := edit(target, nil); !errors.Is(err, ErrCallerChanged) {
		t.Fatalf("caller signed out: %v, want ErrCallerChanged", err)
	}
	as = signedIn(ctx, s, caller)

	setRole(managers, models.RolePermission{CanViewUsers: true, CanViewHosts: true, CanManageHosts: true})
	if err := edit(target, covers); !errors.Is(err, ErrCallerChanged) {
		t.Fatalf("caller role lost can_manage_users: %v, want ErrCallerChanged", err)
	}
	if err := del(target); !errors.Is(err, ErrCallerChanged) {
		t.Fatalf("delete after the caller lost can_manage_users: %v, want ErrCallerChanged", err)
	}
	if _, err := s.GetByID(ctx, target.ID); err != nil {
		t.Fatalf("target was deleted: %v", err)
	}
}
