package store

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
)

func execSQL(t *testing.T, d *database.DB, sql string, args ...any) {
	t.Helper()
	if _, err := d.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func seedClientUser(t *testing.T, d *database.DB, role string) *models.User {
	t.Helper()
	u := seedUser(t, NewUsersStore(d), "user", true)
	u.Role = models.RoleMSPClient
	execSQL(t, d, `UPDATE users SET role = $2 WHERE id = $1`, u.ID, u.Role)
	execSQL(t, d, `INSERT INTO msp_clients (id, name) VALUES ($1, $1)`, u.ID)
	execSQL(t, d, `INSERT INTO msp_client_users (user_id, client_id, role) VALUES ($1, $1, $2)`, u.ID, role)
	return u
}

func clientMapping(t *testing.T, d *database.DB, userID string) (s string) {
	t.Helper()
	if err := d.RawQueryRow(context.Background(), `SELECT u.role || '|' || COALESCE(m.role, 'none') FROM users u LEFT JOIN msp_client_users m ON m.user_id = u.id WHERE u.id = $1`, userID).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestClientUserCeilingIsTheSixPermissionsAClientCanHold(t *testing.T) {
	v := reflect.ValueOf(ClientUserCeiling()).Elem()
	var got []string
	for i := range v.NumField() {
		if v.Field(i).Kind() == reflect.Bool && v.Field(i).Bool() {
			got = append(got, v.Type().Field(i).Tag.Get("db"))
		}
	}
	slices.Sort(got)
	want := []string{"can_manage_hosts", "can_manage_patching", "can_reboot_hosts", "can_view_dashboard", "can_view_hosts", "can_view_packages"}
	if !slices.Equal(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
}

func TestNoOtherWriterMovesUsersToOrFromTheReservedRole(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	users := NewUsersStore(d)
	boss, staff, u := seedUser(t, users, "superadmin", true), seedUser(t, users, "user", true), seedClientUser(t, d, "readonly")
	signedIn(ctx, users, u)
	for _, mapped := range []string{"superadmin", "admin", "user"} {
		first := "Synced " + mapped
		res, err := users.ApplyOidcRoleSync(ctx, u.ID, OidcLoginProfile{FirstName: &first}, mapped, AuditEntry{})
		if err != nil || res.Role != models.RoleMSPClient {
			t.Fatalf("SSO sync to %s: %+v %v", mapped, res, err)
		}
		if got, err := users.GetByID(ctx, u.ID); err != nil || *got.FirstName != first {
			t.Errorf("the sign-in was not recorded: %v %v", got, err)
		}
	}
	var live int
	if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FROM user_sessions WHERE user_id = $1 AND NOT is_revoked`, u.ID).Scan(&live); err != nil {
		t.Fatal(err)
	}
	if got := clientMapping(t, d, u.ID); got != models.RoleMSPClient+"|readonly" || live != 1 {
		t.Errorf("after SSO sync: %s, %d live sessions", got, live)
	}
	if res, err := users.ApplyOidcRoleSync(ctx, staff.ID, OidcLoginProfile{}, models.RoleMSPClient, AuditEntry{}); err != nil || res.Role != "user" {
		t.Errorf("SSO gave staff the reserved role: %+v %v", res, err)
	}
	if err := adminEdit(ctx, users, boss, u, AdminUserChanges{Role: strp("user")}); !errors.Is(err, ErrReservedRole) {
		t.Errorf("admin edit of a client user: %v", err)
	}
	if err := adminEdit(ctx, users, boss, staff, AdminUserChanges{Role: strp(models.RoleMSPClient)}); !errors.Is(err, ErrReservedRole) {
		t.Errorf("admin edit to the reserved role: %v", err)
	}
	reserved := func() *models.User {
		return &models.User{Username: "r" + uuid.NewString(), Email: uuid.NewString() + "@example.com", Role: models.RoleMSPClient, IsActive: true}
	}
	if err := users.Create(ctx, reserved()); !errors.Is(err, ErrReservedRole) {
		t.Errorf("sign-up: %v", err)
	}
	if err := users.CreateOidcUser(ctx, reserved(), "s", "i", nil); !errors.Is(err, ErrReservedRole) {
		t.Errorf("SSO: %v", err)
	}
	if err := users.CreateDiscordUser(ctx, uuid.NewString(), "disc", "d@example.com", models.RoleMSPClient, strp("1"), strp("d"), nil, time.Now()); !errors.Is(err, ErrReservedRole) {
		t.Errorf("Discord: %v", err)
	}
	if err := users.CreateByAdmin(ctx, reserved(), signedIn(ctx, users, boss)); !errors.Is(err, ErrRoleGone) {
		t.Errorf("by an administrator: %v", err)
	}
	if got := clientMapping(t, d, staff.ID); got != "user|none" {
		t.Error(got)
	}
}

func TestARoleHeldOnlyByClientUsersCannotBeDeleted(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	users, perms := NewUsersStore(d), NewPermissionsStore(d)
	boss := seedUser(t, users, "superadmin", true)
	execSQL(t, d, `INSERT INTO role_permissions (id, role, created_at, updated_at) VALUES ('picked', 'picked', NOW(), NOW())`)
	u := seedClientUser(t, d, "picked")
	remove := func() error {
		return perms.DeleteRoleChecked(ctx, signedIn(ctx, users, boss), "picked", func(RoleEditCheck) error { return nil })
	}
	if err := remove(); !errors.Is(err, ErrRoleInUse) {
		t.Fatalf("%v, want ErrRoleInUse", err)
	}
	if err := deleteAs(ctx, users, boss, u); err != nil {
		t.Fatal(err)
	}
	if err := remove(); err != nil {
		t.Fatalf("after the client user is gone: %v", err)
	}
}
func TestHeldByClientUsersOnEveryPostgresVersion(t *testing.T) {
	for _, tc := range []struct {
		code, constraint string
		want             bool
	}{
		{"23503", "msp_client_users_role_fkey", true},
		{"23001", "msp_client_users_role_fkey", true},
		{"23503", "some_other_fkey", false},
		{"23514", "msp_client_users_role_fkey", false},
	} {
		if got := heldByClientUsers(fmt.Errorf("delete: %w", &pgconn.PgError{Code: tc.code, ConstraintName: tc.constraint})); got != tc.want {
			t.Errorf("%s %s: %v", tc.code, tc.constraint, got)
		}
	}
	if heldByClientUsers(errors.New("x")) || heldByClientUsers(nil) {
		t.Error("accepted another error")
	}
}

func TestTokensOfClientUsersAnswerErrTokenOwner(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	u := seedClientUser(t, d, "readonly")
	s := NewAutoEnrollmentStore(d)
	create := func(id string, active bool) error {
		return s.Create(ctx, db.CreateAutoEnrollmentTokenParams{ID: id, TokenName: id, TokenKey: id, TokenSecret: "s", CreatedByUserID: &u.ID, IsActive: active, AllowedIpRanges: []string{}, UpdatedAt: pgtime.Now()})
	}
	if err := create("on", true); !errors.Is(err, ErrTokenOwner) {
		t.Errorf("active: %v", err)
	}
	if err := create("off", false); err != nil {
		t.Fatal(err)
	}
	update := func(name string, active bool) error {
		return s.Edit(ctx, "off", func(t *db.AutoEnrollmentToken) error {
			t.TokenName, t.IsActive = name, active
			return nil
		})
	}
	if err := update("off", true); !errors.Is(err, ErrTokenOwner) {
		t.Errorf("switched on: %v", err)
	}
	if err := update("renamed", false); err != nil {
		t.Errorf("renamed: %v", err)
	}
	if tok, err := s.GetRaw(ctx, "off"); err != nil || tok.TokenName != "renamed" || tok.IsActive {
		t.Errorf("stored %+v %v", tok, err)
	}
}

func TestEditingATokenWaitsForItsOwnersDeletion(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	owner := seedUser(t, NewUsersStore(d), "user", true)
	s := NewAutoEnrollmentStore(d)
	if err := s.Create(ctx, db.CreateAutoEnrollmentTokenParams{ID: "tok", TokenName: "a", TokenKey: "k", TokenSecret: "s", CreatedByUserID: &owner.ID, AllowedIpRanges: []string{}, UpdatedAt: pgtime.Now()}); err != nil {
		t.Fatal(err)
	}
	tx, err := d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, owner.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- s.Edit(ctx, "tok", func(t *db.AutoEnrollmentToken) error {
			t.TokenName, t.IsActive = "b", true
			return nil
		})
	}()
	select {
	case err := <-done:
		t.Fatalf("did not wait for the owner: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if _, err := tx.Exec(ctx, `DELETE FROM users WHERE id = $1`, owner.ID); err != nil {
		t.Fatalf("the deletion: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("the edit: %v", err)
	}
	if tok, err := s.GetRaw(ctx, "tok"); err != nil || tok.TokenName != "b" || tok.CreatedByUserID != nil {
		t.Errorf("stored %+v %v", tok, err)
	}
}

type clientsHook struct {
	clientscope.Hook
	asked int
	fail  error
}

func (h *clientsHook) HasClients(ctx context.Context, query clientscope.QueryRow) (has bool, err error) {
	h.asked++
	if h.fail != nil {
		return false, h.fail
	}
	return has, query(ctx, clientscope.HasClientsSQL).Scan(&has)
}

func (h *clientsHook) BelongsToClient(ctx context.Context, query clientscope.QueryRow, userID string) (belongs bool, err error) {
	return belongs, query(ctx, `SELECT EXISTS (SELECT 1 FROM msp_client_users WHERE user_id = $1)`, userID).Scan(&belongs)
}

func installClientsHook(t *testing.T) *clientsHook {
	t.Helper()
	before, h := clientscope.Installed(), &clientsHook{}
	clientscope.Install(h)
	t.Cleanup(func() { clientscope.Install(before) })
	return h
}

func TestSelfMadeAccountsAreNotStaffOnceThereAreClients(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	users := NewUsersStore(d)
	n := 0
	fresh := func() *models.User {
		n++
		id := fmt.Sprintf("self%d", n)
		return &models.User{ID: id, Username: "name-" + id, Email: id + "@example.com", Role: "user", IsActive: true}
	}
	ways := map[string]func(*models.User) error{
		"sign-up":             func(u *models.User) error { return users.Create(ctx, u) },
		"SSO without a group": func(u *models.User) error { return users.CreateSelfMadeOidcUser(ctx, u, "sub-"+u.ID, "idp", nil) },
		"Discord": func(u *models.User) error {
			return users.CreateDiscordUser(ctx, u.ID, u.Username, u.Email, u.Role, &u.ID, &u.Username, nil, time.Now())
		},
	}
	check := func(when, want string) {
		t.Helper()
		for way, create := range ways {
			u := fresh()
			if err := create(u); err != nil {
				t.Fatalf("%s, %s: %v", way, when, err)
			}
			if got := clientMapping(t, d, u.ID); got != want+"|none" {
				t.Errorf("%s, %s: %s, want %s without a client", way, when, got, want)
			}
		}
	}
	check("without the Enterprise code", "user")
	hook := installClientsHook(t)
	check("without clients", "user")
	if hook.asked != len(ways) {
		t.Errorf("asked %d times for %d new accounts", hook.asked, len(ways))
	}
	execSQL(t, d, `INSERT INTO msp_clients (id, name) VALUES ('c', 'Acme')`)
	check("with a client", models.RoleMSPClient)
	execSQL(t, d, `DELETE FROM msp_clients`)
	check("after the last client was deleted", models.RoleMSPClient)

	u := fresh()
	if err := users.CreateOidcUser(ctx, u, "grouped", "idp", nil); err != nil || clientMapping(t, d, u.ID) != "user|none" {
		t.Errorf("a role from an SSO group: %v %s", err, clientMapping(t, d, u.ID))
	}
	hook.fail = errors.New("database gone")
	for way, create := range ways {
		u := fresh()
		if err := create(u); !errors.Is(err, hook.fail) {
			t.Errorf("%s when nobody can tell: %v", way, err)
		}
		if _, err := users.GetByID(ctx, u.ID); err == nil {
			t.Errorf("%s when nobody can tell created the account", way)
		}
	}
}

func TestRoleSyncAndAccountsThatHoldTheReservedRole(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	users := NewUsersStore(d)
	unassigned := func() *models.User {
		u := seedUser(t, users, "user", true)
		execSQL(t, d, `UPDATE users SET role = $2 WHERE id = $1`, u.ID, models.RoleMSPClient)
		return u
	}
	client := func() *models.User { return seedClientUser(t, d, "readonly") }
	hook := installClientsHook(t)
	for name, tc := range map[string]struct {
		user        *models.User
		mapped, grp string
		noHook      bool
		want        string
	}{
		"unassigned, group match":                     {unassigned(), "admin", "admin", false, "admin|none"},
		"unassigned, default role":                    {unassigned(), "user", "", false, models.RoleMSPClient + "|none"},
		"unassigned, group match, no Enterprise code": {unassigned(), "admin", "admin", true, models.RoleMSPClient + "|none"},
		"client user, group match":                    {client(), "admin", "admin", false, models.RoleMSPClient + "|readonly"},
		"client user, default role":                   {client(), "user", "", false, models.RoleMSPClient + "|readonly"},
	} {
		clientscope.Install(hook)
		if tc.noHook {
			clientscope.Install(nil)
		}
		res, err := users.ApplyOidcRoleSync(ctx, tc.user.ID, OidcLoginProfile{GroupRole: tc.grp}, tc.mapped, AuditEntry{})
		got := clientMapping(t, d, tc.user.ID)
		if err != nil || got != tc.want || !strings.HasPrefix(tc.want, res.Role+"|") {
			t.Errorf("%s: stored %s, answered %s %v, want %s", name, got, res.Role, err, tc.want)
		}
	}
}

func TestAClientUserCannotCreateARunWithoutAnAllowedAction(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	execSQL(t, d, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ('h', 'h', 'linux', '1', NOW(), 'h', 'h')`)
	runs := NewPatchRunsStore(d)
	create := func(ctx context.Context, id string) error {
		_, err := runs.CreateRun(ctx, id, "h", id, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, nil)
		return err
	}
	if err := create(clientscope.With(t.Context(), clientscope.Scope{ClientID: "c", UserID: "u"}), "by-client"); !errors.Is(err, clientscope.ErrAccessChanged) {
		t.Errorf("a client user without an action: %v", err)
	}
	if err := create(t.Context(), "by-staff"); err != nil {
		t.Errorf("staff: %v", err)
	}
}

func TestCancelLeavesAnApprovedRequestAlone(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	execSQL(t, d, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ('h', 'h', 'linux', '1', NOW(), 'h', 'h')`)
	execSQL(t, d, `INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, updated_at) VALUES ('approved', 'h', 'a', 'patch_all', 'approved', NOW()), ('queued', 'h', 'q', 'patch_all', 'queued', NOW())`)
	for run, want := range map[string]int64{"approved": 0, "queued": 1} {
		if n, err := NewPatchRunsStore(d).Cancel(t.Context(), run, "stopped"); err != nil || n != want {
			t.Errorf("%s: %d rows %v, want %d", run, n, err, want)
		}
	}
}
