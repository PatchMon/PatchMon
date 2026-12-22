package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// roleRowsTX answers the role_permissions reads from memory, so these tests need no database.
type roleRowsTX []models.RolePermission

func (r roleRowsTX) Exec(context.Context, string, ...interface{}) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, fmt.Errorf("unexpected write")
}

func (r roleRowsTX) Query(context.Context, string, ...interface{}) (pgx.Rows, error) {
	return &roleRows{rows: r}, nil
}

func (r roleRowsTX) QueryRow(_ context.Context, _ string, args ...interface{}) pgx.Row {
	i := slices.IndexFunc(r, func(p models.RolePermission) bool { return p.Role == args[0] })
	if i < 0 {
		return &roleRows{}
	}
	return &roleRows{rows: r[i : i+1], next: 1}
}

type roleRows struct {
	pgx.Rows
	rows []models.RolePermission
	next int
}

func (r *roleRows) Next() bool { r.next++; return r.next <= len(r.rows) }
func (r *roleRows) Close()     {}
func (r *roleRows) Err() error { return nil }

func (r *roleRows) Scan(dest ...any) error {
	if r.next == 0 {
		return pgx.ErrNoRows
	}
	src := reflect.ValueOf(r.rows[r.next-1])
	cols := reflect.TypeFor[db.RolePermission]()
	if len(dest) != cols.NumField() {
		return fmt.Errorf("scan of %d columns, want %d", len(dest), cols.NumField())
	}
	for i, d := range dest {
		if f := src.FieldByName(cols.Field(i).Name); f.IsValid() && f.Type() == reflect.TypeOf(d).Elem() {
			reflect.ValueOf(d).Elem().Set(f)
		}
	}
	return nil
}

func rolesInMemory(roles ...models.RolePermission) *store.PermissionsStore {
	return store.NewPermissionsStore(&database.DB{Queries: db.New(roleRowsTX(roles))})
}

func supportGuardRoles() []models.RolePermission {
	return []models.RolePermission{
		{Role: "readonly", CanViewHosts: true, CanUseSupport: true},
		{Role: "readonly_off", CanViewHosts: true},
		{Role: "mgr_on", CanManageUsers: true, CanViewHosts: true, CanUseSupport: true},
		{Role: "mgr_off", CanManageUsers: true, CanViewHosts: true},
		{Role: "wider", CanManageUsers: true, CanViewHosts: true, CanManageHosts: true, CanUseSupport: true},
		{Role: "wider_off", CanManageUsers: true, CanViewHosts: true, CanManageHosts: true},
		{Role: "admin", CanManageUsers: true, CanViewHosts: true, CanManageHosts: true, CanUseSupport: true},
	}
}

func TestSupportCountsForGrantingARoleButNotForActingOnItsUsers(t *testing.T) {
	t.Parallel()
	perms := rolesInMemory(supportGuardRoles()...)
	ctx := context.Background()
	for _, c := range []struct {
		caller, target          string
		covers, outranks, grant bool
	}{
		{"mgr_off", "readonly", true, true, false},
		{"mgr_off", "readonly_off", true, true, true},
		{"mgr_on", "readonly", true, true, true},
		{"mgr_off", "mgr_on", true, false, false},
		{"mgr_on", "mgr_off", true, false, true},
		{"mgr_on", "wider", false, false, false},
		{"mgr_off", "wider_off", false, false, false},
		{"wider_off", "mgr_on", true, true, false},
		{"mgr_off", "admin", false, false, false},
		{"mgr_off", "no_such_role", true, true, false},
		{"superadmin", "readonly", true, true, true},
	} {
		if got := roleCovers(ctx, perms, c.caller, c.target); got != c.covers {
			t.Errorf("roleCovers(%s, %s) = %v, want %v", c.caller, c.target, got, c.covers)
		}
		if got := roleOutranks(ctx, perms, c.caller, c.target); got != c.outranks {
			t.Errorf("roleOutranks(%s, %s) = %v, want %v", c.caller, c.target, got, c.outranks)
		}
		if got := canGrantRole(ctx, perms, c.caller, c.target); got != c.grant {
			t.Errorf("canGrantRole(%s, %s) = %v, want %v", c.caller, c.target, got, c.grant)
		}
		if got := feedOwnerCovered(ctx, perms, c.caller, c.target); got != c.covers {
			t.Errorf("feedOwnerCovered(%s, %s) = %v, want %v", c.caller, c.target, got, c.covers)
		}
	}
}

func TestPreLockChecksAgreeWithCallerStillCovers(t *testing.T) {
	t.Parallel()
	roles := supportGuardRoles()
	perms := rolesInMemory(roles...)
	ctx := context.Background()
	row := func(role string) *models.RolePermission {
		for i := range roles {
			if roles[i].Role == role {
				return &roles[i]
			}
		}
		return nil
	}
	allowed := 0
	for _, caller := range []string{"mgr_on", "mgr_off", "wider", "wider_off"} {
		for _, target := range roles {
			for _, next := range append([]models.RolePermission{{}}, roles...) {
				if next.Role == target.Role {
					continue
				}
				before := roleCovers(ctx, perms, caller, target.Role)
				if next.Role != "" {
					before = before && canGrantRole(ctx, perms, caller, next.Role) && roleOutranks(ctx, perms, caller, target.Role)
				}
				locked := callerStillCovers(store.RoleCheck{Caller: row(caller), TargetRole: target.Role, Target: row(target.Role), NewRole: next.Role, New: row(next.Role)})
				if before != locked {
					t.Errorf("%s on %s, new role %q: before the lock %v, under it %v", caller, target.Role, next.Role, before, locked)
				}
				if locked {
					allowed++
				}
			}
		}
	}
	if allowed == 0 {
		t.Error("nothing was allowed, so the comparison proves nothing")
	}
}

func TestPreLockChecksAgreeWithTheOtherLockedOnes(t *testing.T) {
	t.Parallel()
	roles := supportGuardRoles()
	perms := rolesInMemory(roles...)
	ctx := context.Background()
	outranked, granted := 0, 0
	for _, caller := range roles {
		if !caller.CanManageUsers {
			continue
		}
		for _, other := range roles {
			before := roleOutranks(ctx, perms, caller.Role, other.Role)
			locked := callerStillOutranks(store.RoleCheck{Caller: &caller, TargetRole: other.Role, Target: &other})
			if before != locked {
				t.Errorf("%s outranks %s: before the lock %v, under it %v", caller.Role, other.Role, before, locked)
			}
			grants := canGrantRole(ctx, perms, caller.Role, other.Role)
			lockedGrant := callerStillGrants(store.RoleCheck{Caller: &caller, NewRole: other.Role, New: &other})
			if grants != lockedGrant {
				t.Errorf("%s grants %s: before the lock %v, under it %v", caller.Role, other.Role, grants, lockedGrant)
			}
			if locked {
				outranked++
			}
			if lockedGrant {
				granted++
			}
		}
	}
	if outranked == 0 || granted == 0 {
		t.Errorf("%d outranked, %d granted: the comparison proves nothing", outranked, granted)
	}
	none := store.RoleCheck{Caller: &models.RolePermission{Role: "user"}, NewRole: "user", New: &models.RolePermission{Role: "user"}, TargetRole: "user", Target: &models.RolePermission{Role: "user"}}
	if callerStillOutranks(none) || callerStillGrants(none) || callerStillGrants(store.RoleCheck{Caller: &models.RolePermission{CanManageUsers: true}, NewRole: "gone"}) {
		t.Error("a caller without Manage Users, or a role that is gone, was accepted")
	}
}

func TestCreateUserInARoleWithSupportNeedsSupport(t *testing.T) {
	t.Parallel()
	perms := rolesInMemory(supportGuardRoles()...)
	uh := &UsersHandler{permissions: perms}
	req := roleRequest(http.MethodPost, "", "mgr_off", `{"username":"newuser","email":"new@ex.test","password":"Str0ng!Passw0rd","role":"readonly"}`)
	rec := httptest.NewRecorder()
	uh.Create(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "assign the role: readonly") {
		t.Fatalf("create in a role with Support: %d %s", rec.Code, rec.Body.String())
	}
	if !uh.canAssignRole(req, "mgr_off", "readonly_off") {
		t.Fatal("a role within the caller's permissions was refused")
	}
}

func TestUserManagerWithoutSupportStillManagesUsers(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	perms := store.NewPermissionsStore(d)
	users := store.NewUsersStore(d)
	uh := &UsersHandler{users: users, sessions: store.NewSessionsStore(d), permissions: perms}
	readonly, err := perms.GetByRole(context.Background(), "readonly")
	if err != nil {
		t.Fatal(err)
	}
	manager, plain := *readonly, *readonly
	manager.Role, manager.CanViewUsers, manager.CanManageUsers, manager.CanUseSupport = "sg_manager", true, true, false
	plain.Role, plain.CanUseSupport = "sg_plain", false
	peer := manager
	peer.Role, peer.CanUseSupport = "sg_peer", true
	for _, p := range []*models.RolePermission{&manager, &plain, &peer} {
		p.ID = uuid.NewString()
		if err := perms.UpsertRole(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
	caller := seedEditUser(t, users, "sg_manager")
	target, other := seedEditUser(t, users, "readonly"), seedEditUser(t, users, "sg_peer")
	for _, c := range []struct {
		name   string
		target *models.User
		body   string
		want   int
	}{
		{"edit a user whose role has Support", target, `{"first_name":"x"}`, http.StatusOK},
		{"assign a role with Support", target, `{"role":"sg_peer"}`, http.StatusForbidden},
		{"change the role of a peer who differs only by Support", other, `{"role":"sg_plain"}`, http.StatusForbidden},
		{"assign a role without Support", target, `{"role":"sg_plain"}`, http.StatusOK},
	} {
		if got := callAdmin(t, d, uh.Update, http.MethodPut, caller, c.target.ID, c.body); got.code != c.want {
			t.Errorf("%s: %d %v, want %d", c.name, got.code, got.body, c.want)
		}
	}
	if uh.canResetTfaOf(context.Background(), other, caller) || uh.canResetTfaOf(context.Background(), caller, other) {
		t.Error("roles that differ only by Support may reset each other's two-factor")
	}
}
