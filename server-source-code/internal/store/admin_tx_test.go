package store

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestAdminTxEnforcesItsRules(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	users := NewUsersStore(d)
	execSQL(t, d, `INSERT INTO role_permissions (id, role, can_view_dashboard, can_view_hosts, can_view_packages, can_manage_users, created_at, updated_at) VALUES
		('helper', 'helper', false, true, false, true, NOW(), NOW()), ('viewer', 'viewer', false, true, false, false, NOW(), NOW()), ('docker', 'docker', false, true, false, false, NOW(), NOW())`)
	execSQL(t, d, `UPDATE role_permissions SET can_manage_docker = true WHERE role = 'docker'`)
	callers := map[string]*models.User{}
	for _, role := range []string{"superadmin", "admin", "helper", "viewer"} {
		callers[role] = seedUser(t, users, role, true)
	}
	as := func(role string) CallerExpect { return signedIn(ctx, users, callers[role]) }
	newUser := func(role string) *models.User {
		return &models.User{Username: "n" + uuid.NewString(), Email: uuid.NewString() + "@example.com", Role: role, IsActive: true}
	}
	create := func(caller, checked, role string) error {
		return users.AdminTx(ctx, as(caller), func(tx *AdminTx) error {
			if checked != "" {
				if err := tx.CheckGrant(ctx, checked); err != nil {
					return err
				}
			}
			return tx.CreateUser(ctx, newUser(role))
		})
	}
	setRole := func(caller string, target *models.User, checked, role string) error {
		a := AccessRevocation{By: &AdminAct{Expect: AdminEditExpect{Role: target.Role, IsActive: true}, Caller: as(caller)}}
		return users.ChangeRevoking(ctx, target.ID, a, func(tx *AdminTx) error {
			if checked != "" {
				if err := tx.CheckGrant(ctx, checked); err != nil {
					return err
				}
			}
			return tx.SetRole(ctx, role)
		})
	}
	target := func(role string) *models.User { return seedUser(t, users, role, true) }
	none := func(*AdminTx) error { return nil }
	for name, tc := range map[string]struct {
		try  func() error
		want error
	}{
		"nobody acts": {func() error { return users.ChangeRevoking(ctx, callers["viewer"].ID, AccessRevocation{}, none) }, ErrUncheckedChange},
		"no check of the caller given": {func() error {
			return users.AdminTx(ctx, as("superadmin"), func(tx *AdminTx) error { return tx.CheckCaller(ctx) })
		}, ErrUncheckedChange},
		"role: no grant check":             {func() error { return setRole("superadmin", target("user"), "", "superadmin") }, ErrUncheckedChange},
		"role: reserved, no grant check":   {func() error { return setRole("superadmin", target("user"), "", models.RoleMSPClient) }, ErrUncheckedChange},
		"role: other than the checked one": {func() error { return setRole("superadmin", target("user"), "readonly", "superadmin") }, ErrUncheckedChange},
		"role: outside ChangeRevoking": {func() error {
			return users.AdminTx(ctx, as("superadmin"), func(tx *AdminTx) error {
				return errors.Join(tx.CheckGrant(ctx, "readonly"), tx.SetRole(ctx, "readonly"))
			})
		}, ErrUncheckedChange},
		"role: after the check failed": {func() error {
			a := AccessRevocation{By: &AdminAct{Expect: AdminEditExpect{Role: "viewer", IsActive: true}, Caller: as("superadmin")}}
			return users.ChangeRevoking(ctx, callers["viewer"].ID, a, func(tx *AdminTx) error {
				_, _ = tx.CheckGrant(ctx, "readonly"), tx.CheckGrant(ctx, "no_such_role")
				return tx.SetRole(ctx, "readonly")
			})
		}, ErrUncheckedChange},
		"role: above the caller":            {func() error { return setRole("helper", target("viewer"), "docker", "docker") }, ErrCallerChanged},
		"role: admin gives superadmin":      {func() error { return setRole("admin", target("viewer"), "superadmin", "superadmin") }, ErrCallerChanged},
		"role: admin gives admin":           {func() error { return setRole("admin", target("viewer"), "admin", "admin") }, ErrCallerChanged},
		"role: caller may not manage users": {func() error { return setRole("viewer", target("viewer"), "viewer", "viewer") }, ErrCallerChanged},
		"target: above the caller":          {func() error { return setRole("helper", target("docker"), "viewer", "viewer") }, ErrCallerChanged},
		"target: above the caller, no grant asked": {func() error {
			u := target("docker")
			return users.ChangeRevoking(ctx, u.ID, AccessRevocation{By: &AdminAct{Expect: AdminEditExpect{Role: u.Role, IsActive: true}, Caller: as("helper")}}, none)
		}, ErrCallerChanged},
		"target: admin changes admin":           {func() error { return setRole("admin", target("admin"), "viewer", "viewer") }, ErrCallerChanged},
		"target: admin changes superadmin":      {func() error { return setRole("admin", target("superadmin"), "viewer", "viewer") }, ErrCallerChanged},
		"target: helper changes client user":    {func() error { return setRole("helper", seedClientUser(t, d, "viewer"), "viewer", models.RoleMSPClient) }, ErrCallerChanged},
		"new user: no grant check":              {func() error { return create("superadmin", "", "superadmin") }, ErrUncheckedChange},
		"new user: other than the checked one":  {func() error { return create("superadmin", "readonly", "superadmin") }, ErrUncheckedChange},
		"new user: above the caller":            {func() error { return create("helper", "docker", "docker") }, ErrCallerChanged},
		"new user: caller may not":              {func() error { return create("viewer", "viewer", "viewer") }, ErrCallerChanged},
		"new user: helper creates a lesser one": {func() error { return create("helper", "viewer", "viewer") }, nil},
		"new user: reserved after the check":    {func() error { return create("helper", "viewer", models.RoleMSPClient) }, nil},
		"role: helper changes a lesser user":    {func() error { return setRole("helper", target("viewer"), "viewer", models.RoleMSPClient) }, nil},
	} {
		if err := tc.try(); !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	var created, wrong int
	if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FILTER (WHERE username LIKE 'n%'), COUNT(*) FILTER (WHERE username LIKE 'n%' AND role NOT IN ('viewer', 'patchmon_msp_client')) FROM users`).Scan(&created, &wrong); err != nil || created != 2 || wrong != 0 {
		t.Errorf("%d users created, %d in a refused role, %v; want 2 and 0", created, wrong, err)
	}
}

func TestAdminTxSetRoleAlwaysEndsAccess(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	users := NewUsersStore(d)
	boss, u := seedUser(t, users, "superadmin", true), seedUser(t, users, "user", true)
	signedIn(ctx, users, u)
	execSQL(t, d, `INSERT INTO user_trusted_devices (id, user_id, token_hash, expires_at) VALUES ('dev', $1, 'h', NOW() + interval '1 day')`, u.ID)
	a := AccessRevocation{By: &AdminAct{Expect: AdminEditExpect{Role: "user", IsActive: true}, Caller: signedIn(ctx, users, boss)}}
	if err := users.ChangeRevoking(ctx, u.ID, a, func(tx *AdminTx) error {
		return errors.Join(tx.CheckGrant(ctx, "readonly"), tx.SetRole(ctx, "readonly"))
	}); err != nil {
		t.Fatal(err)
	}
	var role string
	var sessions, devices int
	if err := d.RawQueryRow(ctx, `SELECT role, (SELECT COUNT(*) FROM user_sessions WHERE user_id = $1 AND NOT is_revoked), (SELECT COUNT(*) FROM user_trusted_devices WHERE user_id = $1 AND NOT is_revoked) FROM users WHERE id = $1`, u.ID).
		Scan(&role, &sessions, &devices); err != nil || role != "readonly" || sessions != 0 || devices != 0 {
		t.Errorf("role %s, %d sessions, %d trusted devices, %v", role, sessions, devices, err)
	}
}

func TestAdminTxKeepsTheLastAdministrator(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	users := NewUsersStore(d)
	last := seedUser(t, users, "superadmin", true)
	a := AccessRevocation{By: &AdminAct{Expect: AdminEditExpect{Role: "superadmin", IsActive: true}, Caller: signedIn(ctx, users, last)}}
	err := users.ChangeRevoking(ctx, last.ID, a, func(tx *AdminTx) error {
		return errors.Join(tx.CheckGrant(ctx, "readonly"), tx.SetRole(ctx, "readonly"))
	})
	if !errors.Is(err, ErrLastSuperadmin) {
		t.Errorf("%v, want ErrLastSuperadmin", err)
	}
	if u, err := users.GetByID(ctx, last.ID); err != nil || u.Role != "superadmin" {
		t.Errorf("stored %+v %v", u, err)
	}
}
