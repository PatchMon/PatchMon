package msp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PatchMon/PatchMon/server-source-code/ee/migrations"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store/storetest"
)

type mspRig struct {
	t       *testing.T
	d       *database.DB
	users   *store.UsersStore
	clients *clientStore
	boss    *models.User
}

func seedUser(t *testing.T, s *store.UsersStore, role string, active bool) *models.User {
	t.Helper()
	u := &models.User{ID: uuid.NewString(), Username: "u" + uuid.NewString(), Email: uuid.NewString() + "@example.com", Role: role, IsActive: active}
	installed := clientscope.Installed()
	clientscope.Install(nil)
	defer clientscope.Install(installed)
	if err := s.Create(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	return u
}

func signedIn(t *testing.T, d *database.DB, u *models.User) store.CallerExpect {
	t.Helper()
	id, err := storetest.LiveSession(context.Background(), d, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return store.CallerExpect{ID: u.ID, SessionID: id, Role: u.Role, StillAuthorised: mayManageClients}
}

func (x *mspRig) deleteUser(u *models.User) {
	x.t.Helper()
	if err := x.users.DeleteKeepingAdmin(context.Background(), u.ID, store.AdminEditExpect{Role: u.Role, IsActive: u.IsActive}, x.caller()); err != nil {
		x.t.Fatal(err)
	}
}

func strp(s string) *string { return &s }

func newMSPRig(t *testing.T) *mspRig {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	x := &mspRig{t: t, d: d, users: store.NewUsersStore(d), clients: newClientStore(d, store.NewUsersStore(d))}
	x.boss = seedUser(t, x.users, "superadmin", true)
	return x
}

func (x *mspRig) exec(sql string, args ...any) {
	x.t.Helper()
	if _, err := x.d.Exec(context.Background(), sql, args...); err != nil {
		x.t.Fatal(err)
	}
}

func (x *mspRig) text(sql string, args ...any) string {
	x.t.Helper()
	var s string
	if err := x.d.RawQueryRow(context.Background(), "SELECT COALESCE(("+sql+")::text, '')", args...).Scan(&s); err != nil {
		x.t.Fatal(err)
	}
	return s
}

func (x *mspRig) caller() store.CallerExpect {
	return signedIn(x.t, x.d, x.boss)
}

func (x *mspRig) group(name string) string {
	x.t.Helper()
	id := uuid.NewString()
	x.exec(`INSERT INTO host_groups (id, name, created_at, updated_at) VALUES ($1, $2, NOW(), NOW())`, id, name)
	return id
}

func (x *mspRig) client(name string, groups ...string) *client {
	x.t.Helper()
	c, err := x.clients.Create(context.Background(), name, groups, x.caller(), store.AuditEntry{Event: "c", ActorUserID: x.boss.ID, Success: true})
	if err != nil {
		x.t.Fatal(err)
	}
	return c
}

func (x *mspRig) clientUser(c *client, role string) *models.User {
	x.t.Helper()
	u := &models.User{Username: "u" + uuid.NewString(), Email: uuid.NewString() + "@example.com", IsActive: true}
	if _, err := createClientUser(context.Background(), x.users, u, c.ID, role, nil, nil, x.caller(), store.AuditEntry{Event: "cu", ActorUserID: x.boss.ID, Success: true}); err != nil {
		x.t.Fatal(err)
	}
	return u
}

func actOn(u *models.User, caller store.CallerExpect) store.AdminAct {
	return store.AdminAct{Expect: store.AdminEditExpect{Role: u.Role, IsActive: u.IsActive}, Caller: caller}
}

func (x *mspRig) toClient(u *models.User, c *client, role string, caller store.CallerExpect) error {
	_, err := setClientUser(context.Background(), x.users, u.ID, actOn(u, caller), c.ID, role, nil, store.AuditEntry{Event: "set", ActorUserID: caller.ID, Success: true})
	return err
}

func (x *mspRig) mapping(userID string) string {
	return x.text(`SELECT u.role || '|' || COALESCE(m.client_id || '|' || m.role, 'none') FROM users u LEFT JOIN msp_client_users m ON m.user_id = u.id WHERE u.id = $1`, userID)
}

func TestMSPClientsHoldNamesAndHostGroupsOnce(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	g1, g2, g3 := x.group("one"), x.group("two"), x.group("three")
	acme := x.client("Acme", g1, g2, g1)
	if len(acme.HostGroups) != 2 || acme.HostGroups[0].Name != "one" || acme.HostGroups[1].Name != "two" {
		t.Fatalf("groups %+v", acme.HostGroups)
	}
	if _, err := x.clients.Create(ctx, "aCME ", nil, x.caller(), store.AuditEntry{}); !errors.Is(err, errClientNameTaken) {
		t.Errorf("same name: %v", err)
	}
	var taken *hostGroupsTakenError
	if _, err := x.clients.Create(ctx, "Beta", []string{g3, g2}, x.caller(), store.AuditEntry{}); !errors.As(err, &taken) || !slices.Equal(taken.IDs, []string{g2}) {
		t.Errorf("a taken group: %v", err)
	}
	if n := x.text(`SELECT COUNT(*) FROM msp_clients`); n != "1" {
		t.Errorf("%s clients after refusals", n)
	}
	if _, err := x.clients.Create(ctx, "Beta", []string{"nope"}, x.caller(), store.AuditEntry{}); !errors.Is(err, errHostGroupGone) {
		t.Errorf("an unknown group: %v", err)
	}
	beta := x.client("Beta", g3)
	if _, err := x.clients.Update(ctx, beta.ID, "ACME", []string{g3}, x.caller(), store.AuditEntry{}); !errors.Is(err, errClientNameTaken) {
		t.Errorf("renamed to a taken name: %v", err)
	}
	if _, err := x.clients.Update(ctx, beta.ID, "Beta", []string{g1}, x.caller(), store.AuditEntry{}); !errors.As(err, &taken) {
		t.Errorf("moved to a taken group: %v", err)
	}
	if got := x.text(`SELECT string_agg(host_group_id, ',') FROM msp_client_groups WHERE client_id = $1`, beta.ID); got != g3 {
		t.Errorf("a refused update changed the groups to %q", got)
	}
	got, err := x.clients.Update(ctx, acme.ID, "Acme Ltd", []string{g2}, x.caller(), store.AuditEntry{Event: "upd", ActorUserID: x.boss.ID, Success: true})
	if err != nil || got.Name != "Acme Ltd" || len(got.HostGroups) != 1 || got.HostGroups[0].ID != g2 {
		t.Fatalf("%+v %v", got, err)
	}
	if a := x.text(`SELECT details FROM audit_logs WHERE event = 'upd' AND user_id = $1`, x.boss.ID); !strings.Contains(a, acme.ID) || !strings.Contains(a, `"previous_name":"Acme"`) {
		t.Errorf("audit %s", a)
	}
	if _, err := x.clients.Update(ctx, "nope", "X", nil, x.caller(), store.AuditEntry{}); !errors.Is(err, errClientGone) {
		t.Errorf("unknown client: %v", err)
	}
}

func TestDeletingAClientNeedsItToHaveNoUsersAndKeepsItsHostGroups(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	g := x.group("g")
	c := x.client("Acme", g)
	u := x.clientUser(c, "readonly")
	if err := x.clients.Delete(ctx, c.ID, x.caller(), store.AuditEntry{}); !errors.Is(err, errClientHasUsers) {
		t.Fatalf("with a user: %v", err)
	}
	x.deleteUser(u)
	if err := x.clients.Delete(ctx, c.ID, x.caller(), store.AuditEntry{Event: "del", Success: true}); err != nil {
		t.Fatal(err)
	}
	if got := x.text(`SELECT (SELECT COUNT(*) FROM msp_clients) || ' ' || (SELECT COUNT(*) FROM msp_client_groups) || ' ' || (SELECT COUNT(*) FROM host_groups) || ' ' || (SELECT COUNT(*) FROM audit_logs WHERE event = 'del')`); got != "0 0 1 1" {
		t.Errorf("clients, mappings, groups, audits: %s", got)
	}
	if err := x.clients.Delete(ctx, c.ID, x.caller(), store.AuditEntry{}); !errors.Is(err, errClientGone) {
		t.Errorf("again: %v", err)
	}
}

func TestDeletingAHostGroupTakesItFromItsClient(t *testing.T) {
	x := newMSPRig(t)
	g, keep := x.group("g"), x.group("keep")
	c := x.client("Acme", g, keep)
	if err := store.NewHostGroupsStore(x.d).DeleteChecked(context.Background(), g, nil); err != nil {
		t.Fatal(err)
	}
	l, err := x.clients.List(context.Background())
	if err != nil || len(l) != 1 || l[0].ID != c.ID || len(l[0].HostGroups) != 1 || l[0].HostGroups[0].ID != keep {
		t.Fatalf("%+v %v", l, err)
	}
}

func TestTwoAdministratorsCannotGiveOneHostGroupToTwoClients(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	a, b := x.client("A"), x.client("B")
	for range 20 {
		g := x.group("g" + uuid.NewString())
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i, c := range []*client{a, b} {
			caller := x.caller()
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = x.clients.Update(ctx, c.ID, c.Name, []string{g}, caller, store.AuditEntry{})
			}()
		}
		wg.Wait()
		var taken *hostGroupsTakenError
		if (errs[0] == nil) == (errs[1] == nil) || (!errors.As(errs[0], &taken) && !errors.As(errs[1], &taken)) {
			t.Fatalf("both or neither won: %v, %v", errs[0], errs[1])
		}
	}
}

func TestAMappingWrittenOutsideTheAdminLockIsSeen(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	a, b, g := x.client("A"), x.client("B"), x.group("g")
	tx, err := x.d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO msp_client_groups (host_group_id, client_id) VALUES ($1, $2)`, g, a.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	caller := x.caller()
	go func() {
		_, err := x.clients.Update(ctx, b.ID, "B", []string{g}, caller, store.AuditEntry{})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("did not wait for the other write: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var taken *hostGroupsTakenError
	if err := <-done; !errors.As(err, &taken) {
		t.Fatalf("%v, want the group to be taken", err)
	}
}

func TestCreateClientUserStoresTheReservedRoleAndTheMapping(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	c := x.client("Acme")
	u := x.clientUser(c, "readonly")
	if got := x.mapping(u.ID); got != models.RoleMSPClient+"|"+c.ID+"|readonly" {
		t.Fatal(got)
	}
	if a := x.text(`SELECT details FROM audit_logs WHERE event = 'cu' AND target_user_id = $1 AND user_id = $2`, u.ID, x.boss.ID); !strings.Contains(a, c.ID) || !strings.Contains(a, `"role":"readonly"`) {
		t.Errorf("audit %s", a)
	}
	before := x.text(`SELECT COUNT(*) FROM users`)
	for name, tc := range map[string]struct {
		username, client, role string
		want                   error
	}{
		"client gone":   {"new-user", "nope", "readonly", errClientGone},
		"role gone":     {"new-user", c.ID, "no_such_role", store.ErrRoleGone},
		"reserved role": {"new-user", c.ID, models.RoleMSPClient, store.ErrRoleGone},
		"name in use":   {strings.ToUpper(u.Username), c.ID, "readonly", store.ErrUsernameOrEmailTaken},
	} {
		n := &models.User{Username: tc.username, Email: "new@example.com", IsActive: true}
		if _, err := createClientUser(ctx, x.users, n, tc.client, tc.role, nil, nil, x.caller(), store.AuditEntry{}); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	n := &models.User{Username: "new-user", Email: "new@example.com", IsActive: true}
	if _, err := createClientUser(ctx, x.users, n, c.ID, "admin", nil, nil, x.caller(), store.AuditEntry{}); err == nil {
		t.Error("a client user was given admin")
	}
	if after := x.text(`SELECT COUNT(*) FROM users`); after != before {
		t.Errorf("%s users, had %s: a refusal left a user behind", after, before)
	}
}

func (x *mspRig) access(u *models.User) {
	x.t.Helper()
	id := u.ID
	signedIn(x.t, x.d, u)
	x.exec(`INSERT INTO user_trusted_devices (id, user_id, token_hash, expires_at) VALUES ($1, $2, $1, NOW() + interval '1 day')`, uuid.NewString(), id)
	x.exec(`INSERT INTO calendar_feeds (id, user_id, name, secret_hash) VALUES ($1, $2, 'f', '\x00')`, uuid.NewString(), id)
	x.exec(`INSERT INTO mcp_oauth_grants (id, user_id, client_id, resource, scopes, expires_at) VALUES ($1, $2, 'c', 'r', '[]', NOW() + interval '1 hour')`, uuid.NewString(), id)
	x.exec(`INSERT INTO account_link_users (user_id, client_id, grant_id, status, origin, contact_email, linked_user_email, scopes) VALUES ($1, 'c', 'g', 'linked', 'consent', 'e', 'e', 's')`, id)
}

func (x *mspRig) live(id string) string {
	return x.text(`SELECT concat_ws(' ', (SELECT COUNT(*) FROM user_sessions WHERE user_id = $1 AND NOT is_revoked), (SELECT COUNT(*) FROM user_trusted_devices WHERE user_id = $1 AND NOT is_revoked),
		(SELECT COUNT(*) FROM calendar_feeds WHERE user_id = $1), (SELECT COUNT(*) FROM mcp_oauth_grants WHERE user_id = $1 AND revoked_at IS NULL), (SELECT COUNT(*) FROM account_link_users WHERE user_id = $1))`, id)
}

func TestAStaffUserWhoBecomesAClientUserLosesTheirAccess(t *testing.T) {
	x := newMSPRig(t)
	c, other := x.client("Acme"), x.client("Beta")
	u := seedUser(t, x.users, "admin", true)
	x.access(u)
	if got := x.live(u.ID); got != "1 1 1 1 1" {
		t.Fatalf("before: %s", got)
	}
	if err := x.toClient(u, c, "user", x.caller()); err != nil {
		t.Fatal(err)
	}
	if got := x.live(u.ID); got != "0 0 0 0 0" {
		t.Errorf("sessions, devices, feeds, grants, link: %s", got)
	}
	if got := x.mapping(u.ID); got != models.RoleMSPClient+"|"+c.ID+"|user" {
		t.Error(got)
	}
	if a := x.text(`SELECT user_id FROM audit_logs WHERE event = 'calendar_feed_deleted' AND target_user_id = $1`, u.ID); a != x.boss.ID {
		t.Errorf("the calendar feed audit names %q", a)
	}
	if a := x.text(`SELECT details FROM audit_logs WHERE event = 'set' AND target_user_id = $1`, u.ID); !strings.Contains(a, `"previous_role":"admin"`) || !strings.Contains(a, c.ID) {
		t.Errorf("audit %s", a)
	}

	u.Role = models.RoleMSPClient
	signedIn(x.t, x.d, u)
	if err := x.toClient(u, other, "readonly", x.caller()); err != nil {
		t.Fatal(err)
	}
	if got := x.mapping(u.ID); got != models.RoleMSPClient+"|"+other.ID+"|readonly" || !strings.HasPrefix(x.live(u.ID), "1 ") {
		t.Errorf("moved to another client: %s, live %s", got, x.live(u.ID))
	}

	x.exec(`INSERT INTO user_trusted_devices (id, user_id, token_hash, expires_at) VALUES ($1, $2, $1, NOW() + interval '1 day')`, uuid.NewString(), u.ID)
	if err := releaseClientUser(context.Background(), x.users, u.ID, actOn(u, x.caller()), "host_manager", store.AuditEntry{Event: "rel", Success: true}); err != nil {
		t.Fatal(err)
	}
	if got := x.mapping(u.ID); got != "host_manager|none" || !strings.HasPrefix(x.live(u.ID), "0 0 ") {
		t.Errorf("back to staff: %s, live %s", got, x.live(u.ID))
	}
	if a := x.text(`SELECT details FROM audit_logs WHERE event = 'rel' AND target_user_id = $1`, u.ID); !strings.Contains(a, other.ID) || !strings.Contains(a, `"role":"host_manager"`) {
		t.Errorf("audit %s", a)
	}
	u.Role = "host_manager"
	if err := releaseClientUser(context.Background(), x.users, u.ID, actOn(u, x.caller()), "user", store.AuditEntry{}); !errors.Is(err, store.ErrReservedRole) {
		t.Errorf("released a staff user: %v", err)
	}
}

func TestAUserWithActiveAPITokensCannotBecomeAClientUser(t *testing.T) {
	x := newMSPRig(t)
	c := x.client("Acme")
	u := seedUser(t, x.users, "user", true)
	token := func(active bool, expires string) {
		x.exec(`INSERT INTO auto_enrollment_tokens (id, token_name, token_key, token_secret, created_by_user_id, is_active, allowed_ip_ranges, updated_at, expires_at)
			VALUES ($1, 't', $1, 's', $2, $3, '{}', NOW(), NOW() + $4::interval)`, uuid.NewString(), u.ID, active, expires)
	}
	token(false, "1 day")
	token(true, "-1 day")
	token(true, "1 day")
	if err := x.toClient(u, c, "readonly", x.caller()); !errors.Is(err, errOwnsAPITokens) {
		t.Fatalf("%v, want errOwnsAPITokens", err)
	}
	if got := x.mapping(u.ID); got != "user|none" {
		t.Fatal(got)
	}
	x.exec(`UPDATE auto_enrollment_tokens SET is_active = false WHERE created_by_user_id = $1`, u.ID)
	if err := x.toClient(u, c, "readonly", x.caller()); err != nil {
		t.Fatal(err)
	}
}

func TestTheLastAdministratorsCannotAllBecomeClientUsers(t *testing.T) {
	for _, role := range []string{"superadmin", "admin"} {
		t.Run(role, func(t *testing.T) {
			if role == "admin" {
				x := newMSPRig(t)
				a, b := seedUser(t, x.users, role, true), seedUser(t, x.users, role, true)
				for _, u := range []*models.User{a, b} {
					if err := x.toClient(u, x.client("Acme "+u.ID), "readonly", signedIn(t, x.d, a)); !errors.Is(err, store.ErrCallerChanged) || x.mapping(u.ID) != "admin|none" {
						t.Errorf("an admin converted an admin: %v %s", err, x.mapping(u.ID))
					}
				}
				return
			}
			x := newMSPRig(t)
			c := x.client("Acme")
			for round := range 10 {
				a, b := seedUser(t, x.users, role, true), seedUser(t, x.users, role, true)
				x.exec(`UPDATE users SET is_active = false WHERE role IN ('superadmin', 'admin') AND id NOT IN ($1, $2)`, a.ID, b.ID)
				errs := make([]error, 2)
				var wg sync.WaitGroup
				for i, u := range []*models.User{a, b} {
					caller := signedIn(x.t, x.d, u)
					wg.Add(1)
					go func() {
						defer wg.Done()
						errs[i] = x.toClient(u, c, "readonly", caller)
					}()
				}
				wg.Wait()
				if left := x.text(`SELECT COUNT(*) FROM users WHERE role = $1 AND is_active`, role); left != "1" {
					t.Fatalf("round %d: %s active left, errors %v", round, left, errs)
				}
				if !errors.Is(errs[0], store.ErrLastSuperadmin) && !errors.Is(errs[1], store.ErrLastSuperadmin) {
					t.Fatalf("round %d: %v, want ErrLastSuperadmin", round, errs)
				}
				u, v := seedUser(t, x.users, role, true), seedUser(t, x.users, role, true)
				x.exec(`UPDATE users SET is_active = false WHERE role = $1 AND id NOT IN ($2, $3)`, role, u.ID, v.ID)
				uc, vc := signedIn(x.t, x.d, u), signedIn(x.t, x.d, v)
				wg.Add(2)
				go func() { defer wg.Done(); errs[0] = x.toClient(v, c, "readonly", uc) }()
				go func() { defer wg.Done(); errs[1] = x.toClient(u, c, "readonly", vc) }()
				wg.Wait()
				if (errs[0] == nil) == (errs[1] == nil) {
					t.Fatalf("round %d: each converting the other gave %v", round, errs)
				}
			}
		})
	}
}

func TestRoleWritersRacingAConversionLeaveOneAnswer(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	c := x.client("Acme")
	for name, other := range map[string]func(u *models.User, caller store.CallerExpect) error{
		"role change": func(u *models.User, caller store.CallerExpect) error {
			_, _, err := x.users.ApplyAdminEdit(ctx, u.ID, store.AdminEditExpect{Role: "user", IsActive: true}, caller, store.AdminUserChanges{Role: strp("host_manager")})
			return err
		},
		"SSO role sync": func(u *models.User, _ store.CallerExpect) error {
			_, err := x.users.ApplyOidcRoleSync(ctx, u.ID, store.OidcLoginProfile{}, "host_manager", store.AuditEntry{})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			for round := range 15 {
				u := seedUser(t, x.users, "user", true)
				c1, c2 := x.caller(), x.caller()
				var convErr, otherErr error
				var wg sync.WaitGroup
				wg.Add(2)
				go func() { defer wg.Done(); convErr = x.toClient(u, c, "readonly", c1) }()
				go func() { defer wg.Done(); otherErr = other(u, c2) }()
				wg.Wait()
				got := x.mapping(u.ID)
				asClient := models.RoleMSPClient + "|" + c.ID + "|readonly"
				if (convErr == nil && got != asClient) || (convErr != nil && (!errors.Is(convErr, store.ErrUserChanged) || got != "host_manager|none")) {
					t.Fatalf("round %d: %s, conversion %v, other %v", round, got, convErr, otherErr)
				}
			}
		})
	}
}

func TestClientWritesAreCheckedAgainUnderTheLock(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	x.exec(`INSERT INTO role_permissions (id, role, can_manage_users, can_manage_hosts, created_at, updated_at) VALUES ('ops', 'ops', true, true, NOW(), NOW())`)
	ops := seedUser(t, x.users, "ops", true)
	both := func(c store.RoleCheck) bool {
		return c.Caller != nil && c.Caller.CanManageUsers && c.Caller.CanManageHosts
	}
	create := func(caller store.CallerExpect) error {
		caller.StillAuthorised = both
		_, err := x.clients.Create(ctx, "c"+uuid.NewString(), nil, caller, store.AuditEntry{})
		return err
	}
	if err := create(signedIn(x.t, x.d, ops)); err != nil {
		t.Fatal(err)
	}
	for name, sql := range map[string]string{
		"cannot manage hosts now": `UPDATE role_permissions SET can_manage_hosts = false WHERE role = 'ops'`,
		"cannot manage users now": `UPDATE role_permissions SET can_manage_users = false WHERE role = 'ops'`,
		"demoted":                 `UPDATE users SET role = 'user' WHERE role = 'ops'`,
		"deactivated":             `UPDATE users SET is_active = false WHERE role = 'ops'`,
	} {
		caller := signedIn(x.t, x.d, ops)
		x.exec(sql)
		if err := create(caller); !errors.Is(err, store.ErrCallerChanged) {
			t.Errorf("%s: %v, want store.ErrCallerChanged", name, err)
		}
		x.exec(`UPDATE role_permissions SET can_manage_hosts = true, can_manage_users = true WHERE role = 'ops'`)
		x.exec(`UPDATE users SET role = 'ops', is_active = true WHERE id = $1`, ops.ID)
	}
	caller := signedIn(x.t, x.d, ops)
	x.exec(`UPDATE user_sessions SET is_revoked = true WHERE id = $1`, caller.SessionID)
	if err := create(caller); !errors.Is(err, store.ErrCallerChanged) {
		t.Errorf("signed out: %v", err)
	}
}

func TestCountsAndConflictsWithAThousandHosts(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	x.exec(`INSERT INTO hosts (id, machine_id, friendly_name, os_type, os_version, api_id, api_key, status, last_update, created_at, updated_at)
		SELECT 'h' || n, 'm' || n, 'host ' || lpad(n::text, 4, '0'), 'linux', '1', 'a' || n, 'k' || n, 'active', NOW(), NOW(), NOW() FROM generate_series(1, 1000) n`)
	x.exec(`INSERT INTO host_groups (id, name, created_at, updated_at) SELECT 'g' || n, 'group ' || n, NOW(), NOW() FROM generate_series(0, 49) n`)
	x.exec(`INSERT INTO msp_clients (id, name) SELECT 'c' || n, 'client ' || n FROM generate_series(0, 24) n`)
	x.exec(`INSERT INTO msp_client_groups (host_group_id, client_id) SELECT 'g' || n, 'c' || (n % 25) FROM generate_series(0, 49) n`)
	x.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) SELECT gen_random_uuid()::text, 'h' || n, 'g' || (n % 50) FROM generate_series(1, 1000) n`)
	x.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) SELECT gen_random_uuid()::text, 'h' || n, 'g' || ((n + 25) % 50) FROM generate_series(1, 1000) n`)
	x.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) SELECT gen_random_uuid()::text, 'h' || n, 'g' || ((n + 1) % 50) FROM generate_series(1, 300) n`)
	start := time.Now()
	got, err := x.clients.Conflicts(ctx)
	took := time.Since(start)
	if err != nil || len(got) != 300 {
		t.Fatalf("%d conflicts, %v", len(got), err)
	}
	if first := fmt.Sprint(got[0]); first != "{h1 host 0001 [client 1 client 2]}" {
		t.Errorf("first conflict %s", first)
	}
	start = time.Now()
	clients, err := x.clients.List(ctx)
	listed := time.Since(start)
	if err != nil || len(clients) != 25 {
		t.Fatalf("%d clients, %v", len(clients), err)
	}
	t.Logf("over 1,000 hosts and 2,300 memberships conflicts took %s and the list %s", took, listed)
	if took > time.Second || listed > time.Second {
		t.Errorf("conflicts took %s, the list %s", took, listed)
	}
	seen, shared := 0, 0
	for _, c := range clients {
		seen, shared = seen+c.HostCount, shared+c.ConflictCount
		if visible := x.visibleHosts(c.ID); c.HostCount != visible {
			t.Errorf("%s: host_count %d, its users see %d", c.Name, c.HostCount, visible)
		}
	}
	if seen != 700 || shared != 600 {
		t.Errorf("%d hosts seen and %d in conflict, want 700 and 600", seen, shared)
	}
}

func (x *mspRig) visibleHosts(clientID string) (n int) {
	x.t.Helper()
	ctx := context.Background()
	tx, err := x.d.Begin(ctx)
	if err != nil {
		x.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT set_config('patchmon.client_id', $1, true)`, clientID); err != nil {
		x.t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM hosts t WHERE `+on(ownHost, "t.id")).Scan(&n); err != nil {
		x.t.Fatal(err)
	}
	return n
}

func TestTheDatabaseItselfKeepsTheReservedRole(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	c := x.client("Acme")
	u, staff := x.clientUser(c, "readonly"), seedUser(t, x.users, "user", true)
	for name, tc := range map[string]struct {
		want, sql string
		args      []any
	}{
		"a client user leaves the reserved role":   {"msp_client_users_reserved_role", `UPDATE users SET role = 'admin' WHERE id = $1`, []any{u.ID}},
		"a staff user is mapped to a client":       {"msp_client_users_reserved_role", `INSERT INTO msp_client_users (user_id, client_id, role) VALUES ($1, $2, 'readonly')`, []any{staff.ID, c.ID}},
		"a mapping moves to a staff user":          {"msp_client_users_reserved_role", `UPDATE msp_client_users SET user_id = $2 WHERE user_id = $1`, []any{u.ID, staff.ID}},
		"the reserved role is given permissions":   {"role_permissions_msp_client_reserved", `INSERT INTO role_permissions (id, role, updated_at) VALUES ('r', $1, NOW())`, []any{models.RoleMSPClient}},
		"a role is renamed to the reserved role":   {"role_permissions_msp_client_reserved", `UPDATE role_permissions SET role = $1 WHERE role = 'host_manager'`, []any{models.RoleMSPClient}},
		"a client user is mapped to an admin role": {"msp_client_users_role_allowed", `UPDATE msp_client_users SET role = 'admin' WHERE user_id = $1`, []any{u.ID}},
	} {
		if _, err := x.d.Exec(ctx, tc.sql, tc.args...); brokenConstraint(err) != tc.want {
			t.Errorf("%s: %v, want %s", name, err, tc.want)
		}
	}
	x.exec(`UPDATE users SET role = $2, first_name = 'New' WHERE id = $1`, u.ID, models.RoleMSPClient)
	x.exec(`UPDATE users SET role = 'readonly' WHERE id = $1`, staff.ID)
}

func TestAClientUserCannotGetAnActiveToken(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	staff, u := seedUser(t, x.users, "user", true), seedUser(t, x.users, "user", true)
	x.exec(addToken, "off", u.ID, false, "1 day")
	x.exec(addToken, "old", u.ID, true, "-1 day")
	x.exec(addToken, "staffs", staff.ID, true, "1 day")
	if err := x.toClient(u, x.client("Acme"), "readonly", x.caller()); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		sql  string
		args []any
	}{
		"created":           {addToken, []any{"new", u.ID, true, "1 day"}},
		"switched on":       {`UPDATE auto_enrollment_tokens SET is_active = true WHERE id = 'off'`, nil},
		"extended":          {`UPDATE auto_enrollment_tokens SET expires_at = NOW() + interval '1 day' WHERE id = 'old'`, nil},
		"never expires now": {`UPDATE auto_enrollment_tokens SET expires_at = NULL WHERE id = 'old'`, nil},
		"handed over":       {`UPDATE auto_enrollment_tokens SET created_by_user_id = $1 WHERE id = 'staffs'`, []any{u.ID}},
	} {
		if _, err := x.d.Exec(ctx, tc.sql, tc.args...); brokenConstraint(err) != "auto_enrollment_tokens_msp_client" {
			t.Errorf("%s: %v", name, err)
		}
	}
	x.exec(addToken, "new-off", u.ID, false, "1 day")
	tokens := store.NewAutoEnrollmentStore(x.d)
	for _, id := range []string{"off", "old"} {
		tok, err := x.d.Queries.GetAutoEnrollmentTokenRaw(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := tokens.Update(ctx, db.UpdateAutoEnrollmentTokenParams{ID: id, TokenName: "renamed", IsActive: tok.IsActive, MaxHostsPerDay: tok.MaxHostsPerDay,
			AllowedIpRanges: tok.AllowedIpRanges, ExpiresAt: tok.ExpiresAt, DefaultHostGroupID: tok.DefaultHostGroupID, Scopes: tok.Scopes, UpdatedAt: tok.UpdatedAt}); err != nil {
			t.Errorf("renaming %s: %v", id, err)
		}
	}
	if n := x.text(`SELECT COUNT(*) FROM auto_enrollment_tokens WHERE token_name = 'renamed'`); n != "2" {
		t.Errorf("%s tokens renamed", n)
	}
	x.exec(`UPDATE auto_enrollment_tokens SET is_active = false WHERE id = 'old'`)
}

func TestATokenRequestThatWaitedForAConversionIsRefused(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	c, u := x.client("Acme"), seedUser(t, x.users, "user", true)
	tx, err := x.d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, []any{u.ID}},
		{`UPDATE users SET role = $2 WHERE id = $1`, []any{u.ID, models.RoleMSPClient}},
		{`INSERT INTO msp_client_users (user_id, client_id, role) VALUES ($1, $2, 'readonly')`, []any{u.ID, c.ID}},
	} {
		if _, err := tx.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 1)
	go func() {
		_, err := x.d.Exec(ctx, addToken, "late", u.ID, true, "1 day")
		done <- err
	}()
	waits(t, done)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; brokenConstraint(err) != "auto_enrollment_tokens_msp_client" {
		t.Fatalf("a client user owns an active token: %v", err)
	}
}

func TestAConversionThatWaitedForATokenRequestIsRefused(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	c, u, caller := x.client("Acme"), seedUser(t, x.users, "user", true), x.caller()
	tx, err := x.d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, addToken, "first", u.ID, true, "1 day"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- x.toClient(u, c, "readonly", caller) }()
	waits(t, done)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, errOwnsAPITokens) || x.mapping(u.ID) != "user|none" {
		t.Fatalf("%v, %s; want errOwnsAPITokens and no change", err, x.mapping(u.ID))
	}
}

func TestClientUsersCountTowardsTheUserLimit(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	c := x.client("Acme")
	limit := 3
	errs := make([]error, 6)
	var wg sync.WaitGroup
	for i := range errs {
		caller := x.caller()
		wg.Add(1)
		go func() {
			defer wg.Done()
			u := &models.User{Username: "u" + uuid.NewString(), Email: uuid.NewString() + "@example.com", IsActive: true}
			_, errs[i] = createClientUser(ctx, x.users, u, c.ID, "readonly", nil, &limit, caller, store.AuditEntry{})
		}()
	}
	wg.Wait()
	refused := 0
	for _, err := range errs {
		if errors.Is(err, errUserLimit) {
			refused++
		} else if err != nil {
			t.Error(err)
		}
	}
	if n := x.text(`SELECT COUNT(*) FROM users`); n != "3" || refused != 4 {
		t.Errorf("%s users with a limit of 3, %d refused", n, refused)
	}
}

const addToken = `INSERT INTO auto_enrollment_tokens (id, token_name, token_key, token_secret, created_by_user_id, is_active, allowed_ip_ranges, updated_at, expires_at)
	VALUES ($1, 't', $1, 's', $2, $3, '{}', NOW(), NOW() + $4::interval)`

func brokenConstraint(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.ConstraintName
	}
	return fmt.Sprint(err)
}

func waits(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		t.Fatalf("did not wait for the other transaction: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestDeletingAHostGroupMappedToAClient(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	for _, sql := range []string{
		`INSERT INTO host_groups (id, name, created_at, updated_at) VALUES ('g', 'g', NOW(), NOW())`,
		`INSERT INTO msp_clients (id, name) VALUES ('c', 'Acme')`,
		`INSERT INTO msp_client_groups (host_group_id, client_id) VALUES ('g', 'c')`,
	} {
		if _, err := d.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	h := handler.NewHostGroupsHandler(store.NewHostGroupsStore(d), store.NewHostsStore(d))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", "g")
	rec := httptest.NewRecorder()
	h.Delete(rec, httptest.NewRequest(http.MethodDelete, "/host-groups/g", nil).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rctx)))
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var left string
	if err := d.RawQueryRow(ctx, `SELECT concat_ws(' ', (SELECT COUNT(*) FROM host_groups), (SELECT COUNT(*) FROM msp_client_groups), (SELECT COUNT(*) FROM msp_clients))`).Scan(&left); err != nil || left != "0 0 1" {
		t.Errorf("groups, mappings, clients: %s %v", left, err)
	}
}

func TestTheMigrationRemembersThatThereWereClients(t *testing.T) {
	x := newMSPRig(t)
	run := func(file string) {
		t.Helper()
		sql, err := migrations.FS.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := x.d.Exec(context.Background(), string(sql), pgx.QueryExecModeSimpleProtocol); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
	const up, down = "000010_v2-2-0_msp_clients.up.sql", "000010_v2-2-0_msp_clients.down.sql"
	want := func(when, rows string) {
		t.Helper()
		if got := x.text(`SELECT COUNT(*) FROM msp_had_clients`); got != rows {
			t.Errorf("%s: %s rows, want %s", when, got, rows)
		}
	}
	run(up)
	want("never a client", "0")
	x.exec(`DROP TABLE msp_had_clients`)
	x.exec(`ALTER TABLE msp_clients DISABLE TRIGGER msp_clients_remember`)
	x.exec(`INSERT INTO msp_clients (id, name) VALUES ('old', 'from before')`)
	run(up)
	want("clients from before the table", "1")
	x.exec(`DELETE FROM msp_clients`)
	want("the last client deleted", "1")
	x.client("Acme")
	x.client("Beta")
	want("clients again", "1")

	files, err := fs.Glob(migrations.FS, "*.down.sql")
	if err != nil || !slices.Contains(files, down) {
		t.Fatalf("%v %v", files, err)
	}
	for _, file := range slices.Backward(slices.Sorted(slices.Values(files))) {
		if file >= down {
			run(file)
		}
	}
	if left := x.text(`SELECT string_agg(name, ' ') FROM (SELECT tgname AS name FROM pg_trigger UNION SELECT proname FROM pg_proc UNION SELECT relname FROM pg_class WHERE relkind = 'r') n
		WHERE name LIKE 'msp_client%' OR name LIKE 'msp_had%' OR name LIKE 'host_groups_empty%' OR name LIKE 'host_group_memberships_audit%' OR name LIKE '%_msp_client%'`); left != "" {
		t.Errorf("left after the way down: %s", left)
	}
	run(up)
	want("down and up", "0")
	x.client("Acme")
	want("a client after that", "1")
}
