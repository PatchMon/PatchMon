package store

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

type mspRig struct {
	t       *testing.T
	d       *database.DB
	users   *UsersStore
	clients *MSPClientsStore
	boss    *models.User
}

func newMSPRig(t *testing.T) *mspRig {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	x := &mspRig{t: t, d: d, users: NewUsersStore(d), clients: NewMSPClientsStore(d)}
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

func (x *mspRig) caller() CallerExpect {
	return signedIn(context.Background(), x.users, x.boss)
}

func (x *mspRig) group(name string) string {
	x.t.Helper()
	id := uuid.NewString()
	x.exec(`INSERT INTO host_groups (id, name, created_at, updated_at) VALUES ($1, $2, NOW(), NOW())`, id, name)
	return id
}

func (x *mspRig) client(name string, groups ...string) *MSPClient {
	x.t.Helper()
	c, err := x.clients.Create(context.Background(), name, groups, x.caller(), AuditEntry{Event: "c", ActorUserID: x.boss.ID, Success: true})
	if err != nil {
		x.t.Fatal(err)
	}
	return c
}

func (x *mspRig) clientUser(c *MSPClient, role string) *models.User {
	x.t.Helper()
	u := &models.User{Username: "u" + uuid.NewString(), Email: uuid.NewString() + "@example.com", IsActive: true}
	if _, err := x.users.CreateClientUser(context.Background(), u, c.ID, role, nil, x.caller(), AuditEntry{Event: "cu", ActorUserID: x.boss.ID, Success: true}); err != nil {
		x.t.Fatal(err)
	}
	return u
}

func actOn(u *models.User, caller CallerExpect) AdminAct {
	return AdminAct{Expect: AdminEditExpect{Role: u.Role, IsActive: u.IsActive}, Caller: caller}
}

func (x *mspRig) toClient(u *models.User, c *MSPClient, role string, caller CallerExpect) error {
	_, err := x.users.SetClientUser(context.Background(), u.ID, actOn(u, caller), c.ID, role, AuditEntry{Event: "set", ActorUserID: caller.ID, Success: true})
	return err
}

func (x *mspRig) mapping(userID string) string {
	return x.text(`SELECT u.role || '|' || COALESCE(m.client_id || '|' || m.role, 'none') FROM users u LEFT JOIN msp_client_users m ON m.user_id = u.id WHERE u.id = $1`, userID)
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

func TestMSPClientsHoldNamesAndHostGroupsOnce(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	g1, g2, g3 := x.group("one"), x.group("two"), x.group("three")
	acme := x.client("Acme", g1, g2, g1)
	if len(acme.HostGroups) != 2 || acme.HostGroups[0].Name != "one" || acme.HostGroups[1].Name != "two" {
		t.Fatalf("groups %+v", acme.HostGroups)
	}
	if _, err := x.clients.Create(ctx, "aCME ", nil, x.caller(), AuditEntry{}); !errors.Is(err, ErrClientNameTaken) {
		t.Errorf("same name: %v", err)
	}
	var taken *HostGroupsTakenError
	if _, err := x.clients.Create(ctx, "Beta", []string{g3, g2}, x.caller(), AuditEntry{}); !errors.As(err, &taken) || !slices.Equal(taken.IDs, []string{g2}) {
		t.Errorf("a taken group: %v", err)
	}
	if n := x.text(`SELECT COUNT(*) FROM msp_clients`); n != "1" {
		t.Errorf("%s clients after refusals", n)
	}
	if _, err := x.clients.Create(ctx, "Beta", []string{"nope"}, x.caller(), AuditEntry{}); !errors.Is(err, ErrHostGroupGone) {
		t.Errorf("an unknown group: %v", err)
	}
	beta := x.client("Beta", g3)
	if _, err := x.clients.Update(ctx, beta.ID, "ACME", []string{g3}, x.caller(), AuditEntry{}); !errors.Is(err, ErrClientNameTaken) {
		t.Errorf("renamed to a taken name: %v", err)
	}
	if _, err := x.clients.Update(ctx, beta.ID, "Beta", []string{g1}, x.caller(), AuditEntry{}); !errors.As(err, &taken) {
		t.Errorf("moved to a taken group: %v", err)
	}
	if got := x.text(`SELECT string_agg(host_group_id, ',') FROM msp_client_groups WHERE client_id = $1`, beta.ID); got != g3 {
		t.Errorf("a refused update changed the groups to %q", got)
	}
	got, err := x.clients.Update(ctx, acme.ID, "Acme Ltd", []string{g2}, x.caller(), AuditEntry{Event: "upd", ActorUserID: x.boss.ID, Success: true})
	if err != nil || got.Name != "Acme Ltd" || len(got.HostGroups) != 1 || got.HostGroups[0].ID != g2 {
		t.Fatalf("%+v %v", got, err)
	}
	if a := x.text(`SELECT details FROM audit_logs WHERE event = 'upd' AND user_id = $1`, x.boss.ID); !strings.Contains(a, acme.ID) || !strings.Contains(a, `"previous_name":"Acme"`) {
		t.Errorf("audit %s", a)
	}
	if _, err := x.clients.Update(ctx, "nope", "X", nil, x.caller(), AuditEntry{}); !errors.Is(err, ErrClientGone) {
		t.Errorf("unknown client: %v", err)
	}
}

func TestDeletingAClientNeedsItToHaveNoUsersAndKeepsItsHostGroups(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	g := x.group("g")
	c := x.client("Acme", g)
	u := x.clientUser(c, "readonly")
	if err := x.clients.Delete(ctx, c.ID, x.caller(), AuditEntry{}); !errors.Is(err, ErrClientHasUsers) {
		t.Fatalf("with a user: %v", err)
	}
	if err := deleteAs(ctx, x.users, x.boss, u); err != nil {
		t.Fatal(err)
	}
	if err := x.clients.Delete(ctx, c.ID, x.caller(), AuditEntry{Event: "del", Success: true}); err != nil {
		t.Fatal(err)
	}
	if got := x.text(`SELECT (SELECT COUNT(*) FROM msp_clients) || ' ' || (SELECT COUNT(*) FROM msp_client_groups) || ' ' || (SELECT COUNT(*) FROM host_groups) || ' ' || (SELECT COUNT(*) FROM audit_logs WHERE event = 'del')`); got != "0 0 1 1" {
		t.Errorf("clients, mappings, groups, audits: %s", got)
	}
	if err := x.clients.Delete(ctx, c.ID, x.caller(), AuditEntry{}); !errors.Is(err, ErrClientGone) {
		t.Errorf("again: %v", err)
	}
}

func TestDeletingAHostGroupTakesItFromItsClient(t *testing.T) {
	x := newMSPRig(t)
	g, keep := x.group("g"), x.group("keep")
	c := x.client("Acme", g, keep)
	if err := NewHostGroupsStore(x.d).DeleteChecked(context.Background(), g, nil); err != nil {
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
		for i, c := range []*MSPClient{a, b} {
			caller := x.caller()
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = x.clients.Update(ctx, c.ID, c.Name, []string{g}, caller, AuditEntry{})
			}()
		}
		wg.Wait()
		var taken *HostGroupsTakenError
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
		_, err := x.clients.Update(ctx, b.ID, "B", []string{g}, caller, AuditEntry{})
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
	var taken *HostGroupsTakenError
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
		"client gone":   {"new-user", "nope", "readonly", ErrClientGone},
		"role gone":     {"new-user", c.ID, "no_such_role", ErrRoleGone},
		"reserved role": {"new-user", c.ID, models.RoleMSPClient, ErrRoleGone},
		"name in use":   {strings.ToUpper(u.Username), c.ID, "readonly", ErrUsernameOrEmailTaken},
	} {
		n := &models.User{Username: tc.username, Email: "new@example.com", IsActive: true}
		if _, err := x.users.CreateClientUser(ctx, n, tc.client, tc.role, nil, x.caller(), AuditEntry{}); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	n := &models.User{Username: "new-user", Email: "new@example.com", IsActive: true}
	if _, err := x.users.CreateClientUser(ctx, n, c.ID, "admin", nil, x.caller(), AuditEntry{}); err == nil {
		t.Error("a client user was given admin")
	}
	if after := x.text(`SELECT COUNT(*) FROM users`); after != before {
		t.Errorf("%s users, had %s: a refusal left a user behind", after, before)
	}
}

func (x *mspRig) access(u *models.User) {
	x.t.Helper()
	id := u.ID
	signedIn(context.Background(), x.users, u)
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
	signedIn(context.Background(), x.users, u)
	if err := x.toClient(u, other, "readonly", x.caller()); err != nil {
		t.Fatal(err)
	}
	if got := x.mapping(u.ID); got != models.RoleMSPClient+"|"+other.ID+"|readonly" || !strings.HasPrefix(x.live(u.ID), "1 ") {
		t.Errorf("moved to another client: %s, live %s", got, x.live(u.ID))
	}

	if err := x.users.ReleaseClientUser(context.Background(), u.ID, actOn(u, x.caller()), "host_manager", AuditEntry{Event: "rel", Success: true}); err != nil {
		t.Fatal(err)
	}
	if got := x.mapping(u.ID); got != "host_manager|none" || !strings.HasPrefix(x.live(u.ID), "0 ") {
		t.Errorf("back to staff: %s, live %s", got, x.live(u.ID))
	}
	if a := x.text(`SELECT details FROM audit_logs WHERE event = 'rel' AND target_user_id = $1`, u.ID); !strings.Contains(a, other.ID) || !strings.Contains(a, `"role":"host_manager"`) {
		t.Errorf("audit %s", a)
	}
	u.Role = "host_manager"
	if err := x.users.ReleaseClientUser(context.Background(), u.ID, actOn(u, x.caller()), "user", AuditEntry{}); !errors.Is(err, ErrReservedRole) {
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
	if err := x.toClient(u, c, "readonly", x.caller()); !errors.Is(err, ErrOwnsAPITokens) {
		t.Fatalf("%v, want ErrOwnsAPITokens", err)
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
	ctx := context.Background()
	for _, role := range []string{"superadmin", "admin"} {
		t.Run(role, func(t *testing.T) {
			x := newMSPRig(t)
			c := x.client("Acme")
			for round := range 10 {
				a, b := seedUser(t, x.users, role, true), seedUser(t, x.users, role, true)
				x.exec(`UPDATE users SET is_active = false WHERE role IN ('superadmin', 'admin') AND id NOT IN ($1, $2)`, a.ID, b.ID)
				errs := make([]error, 2)
				var wg sync.WaitGroup
				for i, u := range []*models.User{a, b} {
					caller := signedIn(ctx, x.users, u)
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
				want := ErrLastAdmin
				if role == "superadmin" {
					want = ErrLastSuperadmin
				}
				if !errors.Is(errs[0], want) && !errors.Is(errs[1], want) {
					t.Fatalf("round %d: %v, want %v", round, errs, want)
				}
				u, v := seedUser(t, x.users, role, true), seedUser(t, x.users, role, true)
				x.exec(`UPDATE users SET is_active = false WHERE role = $1 AND id NOT IN ($2, $3)`, role, u.ID, v.ID)
				uc, vc := signedIn(ctx, x.users, u), signedIn(ctx, x.users, v)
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
	for name, other := range map[string]func(u *models.User, caller CallerExpect) error{
		"role change": func(u *models.User, caller CallerExpect) error {
			_, _, err := x.users.ApplyAdminEdit(ctx, u.ID, AdminEditExpect{Role: "user", IsActive: true}, caller, AdminUserChanges{Role: strp("host_manager")})
			return err
		},
		"SSO role sync": func(u *models.User, _ CallerExpect) error {
			_, err := x.users.ApplyOidcRoleSync(ctx, u.ID, OidcLoginProfile{}, "host_manager", AuditEntry{})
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
				if (convErr == nil && got != asClient) || (convErr != nil && (!errors.Is(convErr, ErrUserChanged) || got != "host_manager|none")) {
					t.Fatalf("round %d: %s, conversion %v, other %v", round, got, convErr, otherErr)
				}
			}
		})
	}
}

func TestNoOtherWriterMovesUsersToOrFromTheReservedRole(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	c := x.client("Acme")
	u, staff := x.clientUser(c, "readonly"), seedUser(t, x.users, "user", true)
	signedIn(ctx, x.users, u)
	for _, mapped := range []string{"superadmin", "admin", "user"} {
		first := "Synced " + mapped
		res, err := x.users.ApplyOidcRoleSync(ctx, u.ID, OidcLoginProfile{FirstName: &first}, mapped, AuditEntry{})
		if err != nil || res.Role != models.RoleMSPClient {
			t.Fatalf("SSO sync to %s: %+v %v", mapped, res, err)
		}
		if got := x.text(`SELECT first_name FROM users WHERE id = $1`, u.ID); got != first {
			t.Errorf("the sign-in was not recorded: %q", got)
		}
	}
	if got := x.mapping(u.ID); got != models.RoleMSPClient+"|"+c.ID+"|readonly" || !strings.HasPrefix(x.live(u.ID), "1 ") {
		t.Errorf("after SSO sync: %s, live %s", got, x.live(u.ID))
	}
	if res, err := x.users.ApplyOidcRoleSync(ctx, staff.ID, OidcLoginProfile{}, models.RoleMSPClient, AuditEntry{}); err != nil || res.Role != "user" {
		t.Errorf("SSO gave staff the reserved role: %+v %v", res, err)
	}
	if err := adminEdit(ctx, x.users, x.boss, u, AdminUserChanges{Role: strp("user")}); !errors.Is(err, ErrReservedRole) {
		t.Errorf("admin edit of a client user: %v", err)
	}
	if err := adminEdit(ctx, x.users, x.boss, staff, AdminUserChanges{Role: strp(models.RoleMSPClient)}); !errors.Is(err, ErrReservedRole) {
		t.Errorf("admin edit to the reserved role: %v", err)
	}
	reserved := func() *models.User {
		return &models.User{Username: "r" + uuid.NewString(), Email: uuid.NewString() + "@example.com", Role: models.RoleMSPClient, IsActive: true}
	}
	if err := x.users.Create(ctx, reserved()); !errors.Is(err, ErrReservedRole) {
		t.Errorf("sign-up: %v", err)
	}
	if err := x.users.CreateOidcUser(ctx, reserved(), "s", "i", nil); !errors.Is(err, ErrReservedRole) {
		t.Errorf("SSO: %v", err)
	}
	if err := x.users.CreateDiscordUser(ctx, uuid.NewString(), "disc", "d@example.com", models.RoleMSPClient, strp("1"), strp("d"), nil, time.Now()); !errors.Is(err, ErrReservedRole) {
		t.Errorf("Discord: %v", err)
	}
	if err := x.users.CreateByAdmin(ctx, reserved(), x.caller()); !errors.Is(err, ErrRoleGone) {
		t.Errorf("by an administrator: %v", err)
	}
	if got := x.mapping(staff.ID); got != "user|none" {
		t.Error(got)
	}
}

func TestClientWritesAreCheckedAgainUnderTheLock(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	x.exec(`INSERT INTO role_permissions (id, role, can_manage_users, can_manage_hosts, created_at, updated_at) VALUES ('ops', 'ops', true, true, NOW(), NOW())`)
	ops := seedUser(t, x.users, "ops", true)
	both := func(c RoleCheck) bool { return c.Caller != nil && c.Caller.CanManageUsers && c.Caller.CanManageHosts }
	create := func(caller CallerExpect) error {
		caller.StillAuthorised = both
		_, err := x.clients.Create(ctx, "c"+uuid.NewString(), nil, caller, AuditEntry{})
		return err
	}
	if err := create(signedIn(ctx, x.users, ops)); err != nil {
		t.Fatal(err)
	}
	for name, sql := range map[string]string{
		"cannot manage hosts now": `UPDATE role_permissions SET can_manage_hosts = false WHERE role = 'ops'`,
		"cannot manage users now": `UPDATE role_permissions SET can_manage_users = false WHERE role = 'ops'`,
		"demoted":                 `UPDATE users SET role = 'user' WHERE role = 'ops'`,
		"deactivated":             `UPDATE users SET is_active = false WHERE role = 'ops'`,
	} {
		caller := signedIn(ctx, x.users, ops)
		x.exec(sql)
		if err := create(caller); !errors.Is(err, ErrCallerChanged) {
			t.Errorf("%s: %v, want ErrCallerChanged", name, err)
		}
		x.exec(`UPDATE role_permissions SET can_manage_hosts = true, can_manage_users = true WHERE role = 'ops'`)
		x.exec(`UPDATE users SET role = 'ops', is_active = true WHERE id = $1`, ops.ID)
	}
	caller := signedIn(ctx, x.users, ops)
	x.exec(`UPDATE user_sessions SET is_revoked = true WHERE id = $1`, caller.SessionID)
	if err := create(caller); !errors.Is(err, ErrCallerChanged) {
		t.Errorf("signed out: %v", err)
	}
}

func TestConflictsStayFastWithAThousandHosts(t *testing.T) {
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
	clients, err := x.clients.List(ctx)
	if err != nil || len(clients) != 25 || clients[0].HostCount < 40 {
		t.Fatalf("%d clients, first %+v, %v", len(clients), clients[0], err)
	}
	t.Logf("conflicts over 1,000 hosts and 2,300 memberships took %s", took)
	if took > time.Second {
		t.Errorf("conflicts took %s", took)
	}
}

func TestARoleHeldOnlyByClientUsersCannotBeDeleted(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	perms := NewPermissionsStore(x.d)
	x.exec(`INSERT INTO role_permissions (id, role, created_at, updated_at) VALUES ('picked', 'picked', NOW(), NOW())`)
	u := x.clientUser(x.client("Acme"), "picked")
	remove := func() error {
		return perms.DeleteRoleChecked(ctx, x.caller(), "picked", func(RoleEditCheck) error { return nil })
	}
	if err := remove(); !errors.Is(err, ErrRoleInUse) {
		t.Fatalf("%v, want ErrRoleInUse", err)
	}
	if err := deleteAs(ctx, x.users, x.boss, u); err != nil {
		t.Fatal(err)
	}
	if err := remove(); err != nil {
		t.Fatalf("after the client user is gone: %v", err)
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
	tokens := NewAutoEnrollmentStore(x.d)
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
	if err := <-done; !errors.Is(err, ErrOwnsAPITokens) || x.mapping(u.ID) != "user|none" {
		t.Fatalf("%v, %s; want ErrOwnsAPITokens and no change", err, x.mapping(u.ID))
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
			_, errs[i] = x.users.CreateClientUser(ctx, u, c.ID, "readonly", &limit, caller, AuditEntry{})
		}()
	}
	wg.Wait()
	refused := 0
	for _, err := range errs {
		if errors.Is(err, ErrUserLimit) {
			refused++
		} else if err != nil {
			t.Error(err)
		}
	}
	if n := x.text(`SELECT COUNT(*) FROM users`); n != "3" || refused != 4 {
		t.Errorf("%s users with a limit of 3, %d refused", n, refused)
	}
}
