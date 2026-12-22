package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

type linkFixture struct {
	t       *testing.T
	d       *database.DB
	users   *UsersStore
	links   *AccountLinkStore
	user    *models.User
	session string
}

func newLinkFixture(t *testing.T) *linkFixture {
	t.Helper()
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	f := &linkFixture{t: t, d: d, users: NewUsersStore(d), links: NewAccountLinkStore(d)}
	seedUser(t, f.users, "superadmin", true)
	f.user = seedUser(t, f.users, "admin", true)
	sess, err := seedSession(ctx, d, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.session = sess.ID
	f.register("pml_one")
	return f
}

func (f *linkFixture) current() *models.User {
	f.t.Helper()
	u, err := f.users.GetByID(context.Background(), f.user.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return u
}

func (f *linkFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.d.Exec(context.Background(), sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *linkFixture) count(sql string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.d.RawQueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *linkFixture) register(clientID string) {
	f.t.Helper()
	ctx := context.Background()
	srv, err := f.links.Server(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.links.SaveRegistration(ctx, srv.Revision, AccountLinkRegistration{
		ClientID: clientID, ClientSecretEnc: "enc", PortalOrigin: "https://portal.example.test", ReturnOrigin: "https://a.example.test", Company: "Example Ltd", ClusterID: "111",
	}, AuditEntry{Event: "account_link_server_connected", Success: true}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *linkFixture) save(refresh string) error {
	_, err := f.saveAs("contact:1", "k-"+refresh, refresh)
	return err
}

func (f *linkFixture) saveAs(contact, key, refresh string) (string, error) {
	return f.links.SaveLink(context.Background(), AccountLinkUser{
		UserID: f.user.ID, ClientID: "pml_one", GrantID: "gr_1", ContactEmail: "ana@example.com", ContactSubject: contact, BrowserKey: key,
		AccountLinkTokens: AccountLinkTokens{Scopes: []string{"plan", "billing"}, AccessTokenEnc: "a", AccessExpiresAt: time.Now().Add(10 * time.Minute), RefreshTokenEnc: refresh, RefreshExpiresAt: time.Now().Add(time.Hour)},
	}, AccountLinkExpect{SessionID: f.session, Email: f.user.Email, PortalSubject: f.user.PortalSubject}, AuditEntry{Event: "account_link_user_linked", TargetUserID: f.user.ID, Success: true})
}

func (f *linkFixture) mustSave() {
	f.t.Helper()
	if err := f.save("r1"); err != nil {
		f.t.Fatal(err)
	}
}

func (f *linkFixture) linkAgain() {
	f.t.Helper()
	f.exec(`DELETE FROM account_link_outbox`)
	f.mustSave()
}

func (f *linkFixture) linkDiscord(id string) error {
	return f.users.LinkDiscord(context.Background(), f.user.ID, f.session, id, "ana", nil, AuditEntry{Event: "discord_linked", Success: true})
}

func (f *linkFixture) unlinkDiscord() error {
	f.exec(`UPDATE users SET password_hash = 'h' WHERE id = $1`, f.user.ID)
	_, err := f.users.ClearDiscordLinkRevoking(context.Background(), f.user.ID, AccessRevocation{MCP: MCPAuditEntry{Detail: "discord_unlinked"}}, AuditEntry{Event: "user_discord_unlink", Success: true})
	return err
}

func done(ok bool, err error) error {
	if err == nil && !ok {
		return errors.New("nothing was changed")
	}
	return err
}

func (f *linkFixture) linked() bool {
	f.t.Helper()
	l, err := f.links.Link(context.Background(), f.user.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return l != nil
}

func (f *linkFixture) queued() int {
	return f.count(`SELECT COUNT(*) FROM account_link_outbox WHERE user_id=$1 AND token_enc='r1' AND client_id='pml_one'`, f.user.ID)
}

func TestAccountLinkUsersTriggerEndsTheLink(t *testing.T) {
	ctx := context.Background()
	str := func(s string) *string { return &s }
	cases := map[string]struct {
		change func(*linkFixture) error
		ends   bool
	}{
		"own email change": {func(f *linkFixture) error {
			return f.users.UpdateProfile(ctx, f.user.ID, ProfileChanges{Email: str("new@example.com")})
		}, true},
		"own name change": {func(f *linkFixture) error {
			return f.users.UpdateProfile(ctx, f.user.ID, ProfileChanges{SetFirstName: true, FirstName: str("Ana")})
		}, false},
		"deactivated": {func(f *linkFixture) error {
			f.exec(`UPDATE users SET is_active=false WHERE id=$1`, f.user.ID)
			return nil
		}, true},
		"portal bound": {func(f *linkFixture) error {
			return done(f.users.LinkPortalConfirmed(ctx, f.current(), "contact:1", nil))
		}, true},
		"portal bound without a credential": {func(f *linkFixture) error {
			return done(f.users.LinkPortalWithoutCredential(ctx, f.user.ID, "contact:1", nil))
		}, true},
		"portal unlinked": {func(f *linkFixture) error {
			if err := done(f.users.LinkPortalConfirmed(ctx, f.current(), "contact:1", nil)); err != nil {
				return err
			}
			f.user.PortalSubject = str("contact:1")
			f.linkAgain()
			_, err := f.users.ClearPortalLinkRevoking(ctx, f.user.ID, AccessRevocation{MCP: MCPAuditEntry{Detail: "portal_unlinked"}})
			return err
		}, true},
		"SSO bound by email": {func(f *linkFixture) error {
			return done(f.users.LinkOidcByEmail(ctx, f.user.ID, "sso-1", "oidc", nil))
		}, true},
		"SSO bound": {func(f *linkFixture) error {
			return done(f.users.LinkOidcConfirmed(ctx, f.current(), "sso-1", "oidc", nil))
		}, true},
		"SSO bound again after an unlink": {func(f *linkFixture) error {
			if err := done(f.users.LinkOidcConfirmed(ctx, f.current(), "sso-1", "oidc", nil)); err != nil {
				return err
			}
			if _, err := f.users.ClearOidcLinkRevoking(ctx, f.user.ID, AccessRevocation{MCP: MCPAuditEntry{Detail: "oidc_unlinked"}}); err != nil {
				return err
			}
			f.linkAgain()
			return done(f.users.LinkOidcByRelinkAllowance(ctx, f.user.ID, "sso-2", "oidc", f.user.Email, nil))
		}, true},
		"Discord linked": {func(f *linkFixture) error { return f.linkDiscord("d-1") }, true},
		"Discord unlinked by an admin": {func(f *linkFixture) error {
			if err := f.linkDiscord("d-1"); err != nil {
				return err
			}
			f.linkAgain()
			return f.unlinkDiscord()
		}, true},
		"own Discord unlinked": {func(f *linkFixture) error {
			if err := f.linkDiscord("d-1"); err != nil {
				return err
			}
			f.linkAgain()
			return f.users.UpdateDiscordUnlink(ctx, f.user.ID)
		}, false},
		"another Discord linked after an unlink": {func(f *linkFixture) error {
			if err := errors.Join(f.linkDiscord("d-1"), f.unlinkDiscord()); err != nil {
				return err
			}
			f.linkAgain()
			return f.linkDiscord("d-2")
		}, true},
		"Discord linked by email": {func(f *linkFixture) error {
			return done(f.users.AdoptDiscordByEmail(ctx, f.user.ID, "d-1", "ana", nil))
		}, true},
		"Discord name change": {func(f *linkFixture) error {
			if err := f.linkDiscord("d-1"); err != nil {
				return err
			}
			f.linkAgain()
			return f.users.UpdateDiscordProfile(ctx, f.user.ID, "d-1", "ana2", nil)
		}, false},
		"email case only": {func(f *linkFixture) error {
			f.exec(`UPDATE users SET email=UPPER(email) WHERE id=$1`, f.user.ID)
			return nil
		}, false},
		"deleted": {func(f *linkFixture) error { f.exec(`DELETE FROM users WHERE id=$1`, f.user.ID); return nil }, true},
		"password reset by admin": {func(f *linkFixture) error {
			return f.users.UpdatePasswordRevoking(ctx, f.user.ID, "h", AccessRevocation{Sessions: true, AccountLink: true, MCP: MCPAuditEntry{Detail: "password_reset"}})
		}, true},
		"own password change": {func(f *linkFixture) error {
			return f.users.UpdatePasswordRevoking(ctx, f.user.ID, "h", AccessRevocation{Sessions: true, KeepSessionID: f.session, MCP: MCPAuditEntry{Detail: "password_changed"}})
		}, false},
		"2FA reset by admin": {func(f *linkFixture) error {
			f.exec(`UPDATE users SET tfa_enabled=true WHERE id=$1`, f.user.ID)
			reset, _, err := f.users.AdminResetTfa(ctx, f.user.ID, nil, nil, AuditEntry{Event: "tfa_reset", Success: true})
			if err == nil && !reset {
				return errors.New("2FA was not reset")
			}
			return err
		}, true},
		"SSO unlinked by admin": {func(f *linkFixture) error {
			if err := done(f.users.LinkOidcConfirmed(ctx, f.current(), "sso-1", "oidc", nil)); err != nil {
				return err
			}
			f.linkAgain()
			_, err := f.users.ClearOidcLinkRevoking(ctx, f.user.ID, AccessRevocation{MCP: MCPAuditEntry{Detail: "oidc_unlinked"}})
			return err
		}, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			f.mustSave()
			if err := c.change(f); err != nil {
				t.Fatal(err)
			}
			if got := f.linked(); got == c.ends {
				t.Errorf("linked = %v, want %v", got, !c.ends)
			}
			want := 0
			if c.ends {
				want = 1
			}
			if got := f.queued(); got != want {
				t.Errorf("queued revocations = %d, want %d", got, want)
			}
		})
	}
}

func TestSaveLinkRefusesAnAccountThatChanged(t *testing.T) {
	for name, c := range map[string]struct {
		sql  string
		want error
	}{
		"session revoked":     {`UPDATE user_sessions SET is_revoked=true WHERE user_id=$1`, ErrAccountLinkSession},
		"session expired":     {`UPDATE user_sessions SET expires_at=NOW()-interval '1 hour' WHERE user_id=$1`, ErrAccountLinkSession},
		"deactivated":         {`UPDATE users SET is_active=false WHERE id=$1`, ErrAccountLinkSession},
		"2FA set-up pending":  {`UPDATE users SET tfa_enrolment_required=true, password_hash='h' WHERE id=$1`, ErrAccountLinkSession},
		"password pending":    {`UPDATE users SET password_change_required=true, password_hash='h' WHERE id=$1`, ErrAccountLinkSession},
		"email changed":       {`UPDATE users SET email='other@example.com' WHERE id=$1`, ErrAccountLinkUserChanged},
		"portal link changed": {`UPDATE users SET portal_subject='s' WHERE id=$1`, ErrAccountLinkUserChanged},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			f.exec(c.sql, f.user.ID)
			if err := f.save("r1"); !errors.Is(err, c.want) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
			if f.linked() {
				t.Error("a link was saved")
			}
		})
	}
	t.Run("server link replaced", func(t *testing.T) {
		f := newLinkFixture(t)
		f.register("pml_two")
		if err := f.save("r1"); !errors.Is(err, ErrAccountLinkChanged) || f.linked() {
			t.Errorf("err = %v, linked %v", err, f.linked())
		}
	})
}

func TestSaveLinkWaitsForAResetInProgress(t *testing.T) {
	ctx := context.Background()
	f := newLinkFixture(t)
	inTx, release := make(chan struct{}), make(chan struct{})
	reset := make(chan error, 1)
	go func() {
		tx, err := f.d.Begin(ctx)
		if err != nil {
			close(inTx)
			reset <- err
			return
		}
		q := f.d.Queries.WithTx(tx)
		err = errors.Join(q.LockUserForRevocation(ctx, f.user.ID), q.DeleteAccountLinkUser(ctx, f.user.ID), q.RevokeAllSessionsForUser(ctx, f.user.ID))
		close(inTx)
		<-release
		reset <- errors.Join(err, tx.Commit(ctx))
	}()
	<-inTx
	saved := make(chan error, 1)
	go func() { saved <- f.save("r1") }()
	select {
	case err := <-saved:
		t.Fatalf("save did not wait for the reset: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if err := <-reset; err != nil {
		t.Fatal(err)
	}
	if err := <-saved; !errors.Is(err, ErrAccountLinkSession) || f.linked() {
		t.Errorf("err = %v, linked %v", err, f.linked())
	}
}

func TestSaveRefreshOnlyReplacesTheTokenThatWasSent(t *testing.T) {
	ctx := context.Background()
	f := newLinkFixture(t)
	f.mustSave()
	next := AccountLinkTokens{Scopes: []string{"plan"}, AccessTokenEnc: "a2", AccessExpiresAt: time.Now(), RefreshTokenEnc: "r2", RefreshExpiresAt: time.Now().Add(time.Hour)}
	for name, c := range map[string][2]string{"another token": {"gr_1", "stale"}, "another grant": {"gr_2", "r1"}} {
		if ok, err := f.links.SaveRefresh(ctx, f.user.ID, c[0], c[1], next); ok || err != nil {
			t.Errorf("%s: saved %v, err %v", name, ok, err)
		}
	}
	if ok, err := f.links.SaveRefresh(ctx, f.user.ID, "gr_1", "r1", next); !ok || err != nil {
		t.Fatalf("saved %v, err %v", ok, err)
	}
	if n := f.count(`SELECT COUNT(*) FROM account_link_outbox`); n != 0 {
		t.Errorf("a refresh queued %d revocations", n)
	}
}

func TestReplacingALinkQueuesNothing(t *testing.T) {
	f := newLinkFixture(t)
	f.mustSave()
	if err := f.save("r9"); err != nil {
		t.Fatal(err)
	}
	if n := f.count(`SELECT COUNT(*) FROM account_link_outbox`); n != 0 {
		t.Errorf("queued %d", n)
	}
}

func TestSaveLinkKeepsTheBrowserKeyOfTheSameContact(t *testing.T) {
	ctx := context.Background()
	f := newLinkFixture(t)
	step := func(what, contact, key, want string) {
		t.Helper()
		got, err := f.saveAs(contact, key, "r1")
		if err != nil {
			t.Fatal(err)
		}
		l, err := f.links.Link(ctx, f.user.ID)
		if err != nil || got != want || l.BrowserKey != want || l.ContactSubject != contact {
			t.Errorf("%s: returned %q, stored %+v, want %q, %v", what, got, l, want, err)
		}
	}
	step("a new link", "contact:1", "k1", "k1")
	step("the same contact", "contact:1", "k2", "k1")
	if err := f.links.SetLinkReconnect(ctx, f.user.ID, "gr_1", AuditEntry{Event: "account_link_user_unlinked", Success: true}); err != nil {
		t.Fatal(err)
	}
	step("the same contact after the link ended", "contact:1", "k3", "k1")
	step("another contact", "contact:2", "k4", "k4")
	step("the first contact again", "contact:1", "k5", "k5")
	f.exec(`UPDATE account_link_users SET contact_subject = NULL`)
	step("a contact nobody wrote down", "contact:1", "k6", "k6")
	if err := f.links.DeleteLink(ctx, f.user.ID); err != nil {
		t.Fatal(err)
	}
	step("after the link was deleted", "contact:1", "k7", "k7")
}

func TestNewRegistrationEndsLinksOfTheOldClient(t *testing.T) {
	ctx := context.Background()
	f := newLinkFixture(t)
	f.mustSave()
	if err := f.links.QueueRevocation(ctx, "pml_one", f.user.ID, "old"); err != nil {
		t.Fatal(err)
	}
	if err := f.links.SaveRegistration(ctx, 0, AccountLinkRegistration{ClientID: "x", ClientSecretEnc: "x"}, AuditEntry{Event: "e"}); !errors.Is(err, ErrAccountLinkChanged) {
		t.Errorf("stale revision: %v", err)
	}
	f.register("pml_two")
	l, err := f.links.Link(ctx, f.user.ID)
	if err != nil || l == nil || l.Status != AccountLinkReconnect || l.RefreshTokenEnc != "" || l.AccessTokenEnc != "" {
		t.Errorf("link = %+v, err %v", l, err)
	}
	if n := f.count(`SELECT COUNT(*) FROM account_link_outbox`); n != 0 {
		t.Errorf("%d rows of the old client left", n)
	}
}

func TestCheckCluster(t *testing.T) {
	ctx := context.Background()
	f := newLinkFixture(t)
	f.mustSave()
	audit := AuditEntry{Event: "account_link_server_copy_detected", Success: true}
	for _, same := range []string{"", "111"} {
		if copied, err := f.links.CheckCluster(ctx, same, audit); copied || err != nil {
			t.Fatalf("%q: copied %v, err %v", same, copied, err)
		}
	}
	for range 2 {
		if copied, err := f.links.CheckCluster(ctx, "222", audit); !copied || err != nil {
			t.Fatalf("copied %v, err %v", copied, err)
		}
	}
	srv, err := f.links.Server(ctx)
	if err != nil || srv.Status != AccountLinkCopied || srv.ClientSecretEnc != "" || f.linked() {
		t.Errorf("server = %+v, err %v, linked %v", srv, err, f.linked())
	}
	if n := f.count(`SELECT COUNT(*) FROM account_link_outbox`); n != 0 {
		t.Errorf("a copy kept %d queued revocations", n)
	}
	if n := f.count(`SELECT COUNT(*) FROM audit_logs WHERE event='account_link_server_copy_detected'`); n != 1 {
		t.Errorf("audits = %d", n)
	}
}

func TestCheckClusterWithoutARegistration(t *testing.T) {
	ctx := context.Background()
	f := newLinkFixture(t)
	f.exec(`UPDATE account_link_server SET status='none', client_id=NULL, client_secret_enc=NULL`)
	for range 2 {
		if copied, err := f.links.CheckCluster(ctx, "222", AuditEntry{Event: "account_link_server_copy_detected"}); copied || err != nil {
			t.Fatalf("copied %v, err %v", copied, err)
		}
	}
	if srv, err := f.links.Server(ctx); err != nil || srv.ClusterID != "222" || srv.Status != AccountLinkNone {
		t.Errorf("server %+v, %v", srv, err)
	}
}

func TestPurge(t *testing.T) {
	ctx := context.Background()
	f := newLinkFixture(t)
	f.mustSave()
	f.exec(`UPDATE role_permissions SET can_manage_billing=false WHERE role='admin'`)
	if err := f.links.Purge(ctx, time.Now().Add(-time.Hour)); err != nil || !f.linked() {
		t.Fatalf("a role that still has support lost its link: %v", err)
	}
	f.exec(`UPDATE role_permissions SET can_use_support=false WHERE role='admin'`)
	if err := f.links.Purge(ctx, time.Now().Add(-time.Hour)); err != nil || f.linked() || f.queued() != 1 {
		t.Fatalf("err %v, linked %v, queued %d", err, f.linked(), f.queued())
	}
	if err := f.links.Purge(ctx, time.Now().Add(time.Hour)); err != nil || f.queued() != 0 {
		t.Fatalf("err %v, queued %d", err, f.queued())
	}
}

func TestPurgeEndsExpiredLinks(t *testing.T) {
	ctx := context.Background()
	f := newLinkFixture(t)
	f.mustSave()
	if err := f.links.Purge(ctx, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if l, err := f.links.Link(ctx, f.user.ID); err != nil || l.Status != AccountLinkLinked {
		t.Fatalf("a live link ended: %+v, %v", l, err)
	}
	f.exec(`UPDATE account_link_users SET refresh_expires_at = NOW() - interval '1 minute'`)
	if err := f.links.Purge(ctx, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	l, err := f.links.Link(ctx, f.user.ID)
	if err != nil || l.Status != AccountLinkReconnect || l.AccessTokenEnc != "" || l.RefreshTokenEnc != "" || f.queued() != 0 {
		t.Errorf("link %+v, %v, queued %d", l, err, f.queued())
	}
}

func TestRegisteringWithAnotherPortalEndsEveryLink(t *testing.T) {
	ctx := context.Background()
	f := newLinkFixture(t)
	f.mustSave()
	f.register("pml_one")
	if l, err := f.links.Link(ctx, f.user.ID); err != nil || l.Status != AccountLinkLinked {
		t.Fatalf("same portal, same client: %+v, %v", l, err)
	}
	if err := f.links.QueueRevocation(ctx, "pml_one", f.user.ID, "old"); err != nil {
		t.Fatal(err)
	}
	srv, err := f.links.Server(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.links.SaveRegistration(ctx, srv.Revision, AccountLinkRegistration{ClientID: "pml_one", ClientSecretEnc: "enc", PortalOrigin: "https://other.example.test", ClusterID: "111"}, AuditEntry{Event: "account_link_server_connected", Success: true}); err != nil {
		t.Fatal(err)
	}
	l, err := f.links.Link(ctx, f.user.ID)
	if err != nil || l.Status != AccountLinkReconnect || l.AccessTokenEnc != "" || l.RefreshTokenEnc != "" {
		t.Errorf("link %+v, %v", l, err)
	}
	if n := f.count(`SELECT COUNT(*) FROM account_link_outbox`); n != 0 {
		t.Errorf("%d revocations of the other portal are still queued", n)
	}
}

func TestSetScopesOnlyReplacesWhatWasHeld(t *testing.T) {
	ctx := context.Background()
	f := newLinkFixture(t)
	f.mustSave()
	held, plan := []string{"plan", "billing"}, []string{"plan"}
	scopes := func() []string {
		t.Helper()
		l, err := f.links.Link(ctx, f.user.ID)
		if err != nil || l.Status != AccountLinkLinked || l.RefreshTokenEnc != "r1" {
			t.Fatalf("link %+v, %v", l, err)
		}
		return l.Scopes
	}
	for _, c := range []struct {
		grant string
		held  []string
		want  []string
	}{{"gr_other", held, held}, {"gr_1", []string{"plan", "tickets"}, held}, {"gr_1", held, plan}} {
		if err := f.links.SetScopes(ctx, f.user.ID, c.grant, c.held, plan); err != nil {
			t.Fatal(err)
		}
		if got := scopes(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s holding %v: %v, want %v", c.grant, c.held, got, c.want)
		}
	}
}
