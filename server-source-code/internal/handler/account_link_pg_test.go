package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink/accountlinktest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store/storetest"
)

type proofStub struct {
	cluster string
	hang    chan struct{}
}

func (*proofStub) ProofBlocked(context.Context) (string, error) { return "", nil }
func (p *proofStub) ClusterIdentifier(context.Context) string   { return p.cluster }
func (*proofStub) InstallID(ctx context.Context) (string, error) {
	return "install-" + hostctx.TenantHostKey(ctx), nil
}
func (p *proofStub) InstallProof(ctx context.Context) (string, error) {
	if p.hang != nil {
		select {
		case <-p.hang:
		case <-ctx.Done():
			return "", license.ErrProofUnavailable
		}
	}
	return "pmip1_proof", nil
}

type linkPGFixture struct {
	*portalFixture
	portal *accountlinktest.Portal
	proofs *proofStub
	links  *accountlink.Service
	store  *store.AccountLinkStore
	h      *AccountLinkHandler
	boss   *models.User
}

func newLinkPGFixture(t *testing.T) *linkPGFixture {
	t.Helper()
	pf := newPortalFixture(t)
	resolver := &hostctx.DBResolver{Default: pf.d}
	f := &linkPGFixture{portalFixture: pf, portal: accountlinktest.New(t), proofs: &proofStub{cluster: "111"}, store: store.NewAccountLinkStore(resolver)}
	audit := store.NewAuditLogsStore(resolver)
	rr := &hostctx.RedisResolver{Default: f.redis()}
	logs := &logBuffer{}
	log := slog.New(slog.NewTextHandler(logs, nil))
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("calls to /meta %d, others %d, log:\n%s", f.portal.Count("/meta"), f.portal.Total(), logs)
		}
	})
	f.links = accountlink.NewService(accountlink.Config{Enabled: true, MultiContext: true, HandoffReady: true, PortalOrigin: f.portal.URL(), ProductVersion: "2.2.0", HTTP: f.portal.Client()},
		f.store, f.proofs, audit, f.enc, rr, log)
	f.h = NewAccountLinkHandler(f.links, f.ph, store.NewPortalHandoffStore(rr), store.NewUsersStore(resolver), store.NewSessionsStore(resolver), store.NewPermissionsStore(resolver), audit, true, log)
	f.ph.WithAccountLink(f.h)
	f.exec(`UPDATE role_permissions SET can_manage_billing = true WHERE role = 'user'`)
	f.boss = f.create("boss", "boss@example.test", true, false, true)
	f.exec(`UPDATE users SET role = 'superadmin' WHERE id = $1`, f.boss.ID)
	return f
}

func (f *linkPGFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.d.Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

// who is the user in a browser that is known for the link as it is now.
func (f *linkPGFixture) who(ctx context.Context, id string) accountlink.Person {
	l, err := f.store.Link(ctx, id)
	if err != nil {
		f.t.Error(err)
	}
	if l == nil {
		return accountlink.Person{UserID: id, BrowserKey: "none"}
	}
	return accountlink.Person{UserID: id, BrowserKey: l.BrowserKey}
}

func (f *linkPGFixture) link(id string) *store.AccountLinkUser {
	f.t.Helper()
	l, err := f.store.Link(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return l
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(accountlink.LinkLimit + 5*time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
	}
}

func (f *linkPGFixture) signIn(u *models.User, sub string) {
	f.t.Helper()
	if rec := f.handoff(f.claims(sub, u.Email, "")); !signedIn(rec) {
		f.t.Fatalf("sign-in: %d %s", rec.Code, rec.Body)
	}
}

func TestPortalSignInLinksTheUser(t *testing.T) {
	f := newLinkPGFixture(t)
	u := f.create("ana", "ana@example.test", true, false, true)
	f.bind(u, "contact:1")
	f.signIn(u, "contact:1")
	eventually(t, "linked", func() bool { return f.link(u.ID) != nil })
	v, err := f.links.Billing(f.ctx, f.who(f.ctx, u.ID), 1)
	if err != nil || len(v.Invoices) != 1 {
		t.Errorf("billing %+v, %v", v, err)
	}
	var plain int
	if err := f.d.RawQueryRow(f.ctx, `SELECT count(*) FROM account_link_users WHERE access_token_enc LIKE '%pmla1_%' OR refresh_token_enc LIKE '%pmlr1_%'`).Scan(&plain); err != nil || plain != 0 {
		t.Errorf("plain tokens %d, %v", plain, err)
	}
}

func (f *linkPGFixture) signInWith(sub, email string) (*httptest.ResponseRecorder, string) {
	f.t.Helper()
	cookie := f.login(f.ctx)
	assertion := f.sign(f.claims(sub, email, cookie.Value))
	return f.callback(f.ctx, cookie, assertion), assertion
}

func (f *linkPGFixture) storedAnywhere(needle string) []string {
	f.t.Helper()
	rows, err := f.d.Raw(f.ctx, `SELECT table_name, column_name FROM information_schema.columns
		WHERE table_schema = 'public' AND data_type IN ('text', 'character varying', 'json', 'jsonb')
		AND table_name IN (SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE')`)
	if err != nil {
		f.t.Fatal(err)
	}
	var columns [][2]string
	for rows.Next() {
		var c [2]string
		if err := rows.Scan(&c[0], &c[1]); err != nil {
			f.t.Fatal(err)
		}
		columns = append(columns, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(columns) == 0 {
		f.t.Fatalf("columns %d, %v", len(columns), err)
	}
	var found []string
	for _, c := range columns {
		var n int
		sql := "SELECT count(*) FROM " + pgx.Identifier{c[0]}.Sanitize() + " WHERE position($1 in " + pgx.Identifier{c[1]}.Sanitize() + "::text) > 0"
		if err := f.d.RawQueryRow(f.ctx, sql, needle).Scan(&n); err != nil {
			f.t.Fatal(err)
		}
		if n > 0 {
			found = append(found, c[0]+"."+c[1])
		}
	}
	return found
}

type logBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestPortalSignInWithARestrictedSessionCallsNothing(t *testing.T) {
	const signedInBody = `{"redirect":"/?portal=success"}`
	for name, tc := range map[string]struct {
		twoFactor, inactive, unbound bool
		sql                          string
		breakSessions                bool
		status                       int
		body                         string
	}{
		"2FA on an untrusted device": {twoFactor: true, status: 200, body: `"requiresTfa":true`},
		"account confirmation":       {unbound: true, status: 200, body: `"confirmLink":true`},
		"2FA set-up pending":         {sql: `UPDATE users SET tfa_enrolment_required = true WHERE id = $1`, status: 200, body: signedInBody},
		"password change pending":    {sql: `UPDATE users SET password_change_required = true WHERE id = $1`, status: 200, body: signedInBody},
		"disabled account":           {inactive: true, status: 403, body: `"Account is disabled"`},
		"session not created":        {breakSessions: true, status: 500, body: portalMsgFailed},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkPGFixture(t)
			logs := &logBuffer{}
			log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			f.ph.log, f.auth.log, f.h.log = log, log, log
			u := f.create("ana", "ana@example.test", true, tc.twoFactor, !tc.inactive)
			if !tc.unbound {
				f.bind(u, "contact:2")
			}
			if tc.sql != "" {
				f.exec(tc.sql, u.ID)
			}
			if tc.breakSessions {
				f.auth.sessions = store.NewSessionsStore(closedDB(t, f.d))
			}
			rec, assertion := f.signInWith("contact:2", u.Email)
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.body) {
				t.Fatalf("sign-in: %d %s, want %d with %s", rec.Code, rec.Body, tc.status, tc.body)
			}
			time.Sleep(300 * time.Millisecond)
			if f.portal.Total() != 0 || f.link(u.ID) != nil {
				t.Errorf("%d calls to the portal", f.portal.Total())
			}
			if browserCookieIn(rec, f.ctx, u.ID) != nil {
				t.Error("the browser was marked")
			}
			signature := assertion[strings.LastIndex(assertion, ".")+1:]
			for _, k := range f.mr.Keys() {
				if strings.Contains(f.mr.Dump(), signature) {
					t.Errorf("the assertion is in Redis, keys include %s", k)
					break
				}
			}
			if found := f.storedAnywhere(signature); len(found) != 0 {
				t.Errorf("the assertion is in the database: %v", found)
			}
			if strings.Contains(logs.String(), signature) {
				t.Error("the assertion is in the logs")
			}
		})
	}
}

func TestPortalSignInOnATrustedDeviceLinksTheUser(t *testing.T) {
	f := newLinkPGFixture(t)
	u := f.create("ana", "ana@example.test", true, true, true)
	f.bind(u, "contact:1")
	f.auth.trustedDevices = store.NewTrustedDevicesStore(f.d)
	raw, hash, err := store.GenerateTrustToken()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := storetest.TrustedDevice(f.ctx, f.d, u.ID, hash); err != nil {
		t.Fatal(err)
	}
	state := f.login(f.ctx)
	body, _ := json.Marshal(map[string]string{"assertion": f.sign(f.claims("contact:1", u.Email, state.Value))})
	r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/portal/callback", strings.NewReader(string(body))).WithContext(f.ctx)
	r.AddCookie(state)
	r.AddCookie(&http.Cookie{Name: DeviceTrustCookieName, Value: raw})
	rec := httptest.NewRecorder()
	f.ph.Callback(rec, r)
	if !signedIn(rec) {
		t.Fatalf("sign-in: %d %s", rec.Code, rec.Body)
	}
	eventually(t, "linked", func() bool { return f.link(u.ID) != nil })
	if err := f.browserCheck(u.ID, browserCookieIn(rec, f.ctx, u.ID)); err != nil {
		t.Error(err)
	}
}

const ssoUnlinked = "SSO unlinked"

func (f *linkPGFixture) linkable(change string) *models.User {
	f.t.Helper()
	u := f.create("ana", "ana@example.test", true, false, true)
	if change != ssoUnlinked {
		f.bind(u, "contact:1")
	} else {
		if ok, err := f.users.LinkOidcConfirmed(f.ctx, f.reload(u.ID), "sso-1", "oidc", nil); err != nil || !ok {
			f.t.Fatalf("SSO bind: %v %v", ok, err)
		}
	}
	return u
}

func (f *linkPGFixture) connect(u *models.User) <-chan *httptest.ResponseRecorder {
	f.t.Helper()
	ctx := as(f.ctx, u.ID, f.session(u.ID))
	rec := httptest.NewRecorder()
	f.h.CloudStart(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(startBilling)).WithContext(ctx))
	if rec.Code != http.StatusOK {
		f.t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	c := rec.Result().Cookies()[0]
	body, _ := json.Marshal(map[string]string{"assertion": f.sign(f.claims("contact:1", u.Email, c.Value))})
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(body))).WithContext(ctx)
		r.AddCookie(c)
		out := httptest.NewRecorder()
		f.h.CloudComplete(out, r)
		done <- out
	}()
	return done
}

func accountChanges(f *linkPGFixture, u *models.User) map[string]func() error {
	ctx, email, off := f.ctx, "moved@example.test", false
	mcp := store.MCPAuditEntry{ActorID: f.boss.ID, Detail: "test"}
	caller := f.signedInAs(f.boss)
	expect := store.AdminEditExpect{Role: "user", IsActive: true}
	return map[string]func() error{
		"password reset by an admin": func() error {
			return f.users.UpdatePasswordRevoking(ctx, u.ID, "hash", store.AccessRevocation{Sessions: true, TrustedDevices: true, AccountLink: true, MCP: mcp})
		},
		"2FA reset by an admin": func() error {
			if _, err := f.d.Exec(ctx, `UPDATE users SET tfa_enabled = true WHERE id = $1`, u.ID); err != nil {
				return err
			}
			reset, _, err := f.users.AdminResetTfa(ctx, u.ID, nil, nil, store.AuditEntry{Event: "tfa_reset", ActorUserID: f.boss.ID, Success: true})
			if err == nil && !reset {
				err = errors.New("nothing was reset")
			}
			return err
		},
		"deactivated": func() error {
			_, _, err := f.users.ApplyAdminEdit(ctx, u.ID, expect, caller, store.AdminUserChanges{IsActive: &off})
			return err
		},
		"email changed by an admin": func() error {
			_, _, err := f.users.ApplyAdminEdit(ctx, u.ID, expect, caller, store.AdminUserChanges{Email: &email})
			return err
		},
		"email changed by the user": func() error { return f.users.UpdateProfile(ctx, u.ID, store.ProfileChanges{Email: &email}) },
		"portal unlinked": func() error {
			_, err := f.users.ClearPortalLinkRevoking(ctx, u.ID, store.AccessRevocation{Sessions: true, MCP: mcp})
			return err
		},
		ssoUnlinked: func() error {
			_, err := f.users.ClearOidcLinkRevoking(ctx, u.ID, store.AccessRevocation{Sessions: true, TrustedDevices: true, MCP: mcp})
			return err
		},
		"deleted": func() error { _, err := f.d.Exec(ctx, `DELETE FROM users WHERE id = $1`, u.ID); return err },
	}
}

func TestAccountChangeDuringTheExchangeSavesNothing(t *testing.T) {
	probe := newLinkPGFixture(t)
	for name := range accountChanges(probe, probe.boss) {
		for _, via := range []string{"sign-in", "connect"} {
			if name == ssoUnlinked && via == "sign-in" {
				continue
			}
			t.Run(name+" during "+via, func(t *testing.T) {
				f := newLinkPGFixture(t)
				u := f.linkable(name)
				release := f.portal.Hold("/oauth/token")
				defer release()
				var done <-chan *httptest.ResponseRecorder
				if via == "sign-in" {
					f.signIn(u, "contact:1")
				} else {
					done = f.connect(u)
				}
				eventually(t, "exchange started", func() bool { return f.portal.Count("/oauth/token") == 1 })
				if err := accountChanges(f, u)[name](); err != nil {
					t.Fatal(err)
				}
				release()
				eventually(t, "grant revoked", func() bool { return f.portal.Count("/oauth/revoke") == 1 && f.portal.LiveGrants() == 0 })
				if f.link(u.ID) != nil {
					t.Error("a link was saved")
				}
				if via == "connect" {
					if rec := accountlinktest.Receive(t, "the call", done); rec.Code != http.StatusUnauthorized && rec.Code != http.StatusConflict {
						t.Errorf("complete: %d %s", rec.Code, rec.Body)
					}
				}
			})
		}
	}
}

func TestAccountChangeEndsAnExistingLink(t *testing.T) {
	probe := newLinkPGFixture(t)
	for name := range accountChanges(probe, probe.boss) {
		t.Run(name, func(t *testing.T) {
			f := newLinkPGFixture(t)
			u := f.linkable(name)
			if name == ssoUnlinked {
				accountlinktest.Receive(t, "the connection", f.connect(u))
			} else {
				f.signIn(u, "contact:1")
			}
			eventually(t, "linked", func() bool { return f.link(u.ID) != nil })
			if err := accountChanges(f, u)[name](); err != nil {
				t.Fatal(err)
			}
			if f.link(u.ID) != nil {
				t.Fatal("the link survived")
			}
			if err := f.links.Outbox(f.ctx); err != nil || f.portal.LiveGrants() != 0 || f.links.OutboxDue(f.ctx) {
				t.Errorf("err %v, live grants %d", err, f.portal.LiveGrants())
			}
		})
	}
}

func (f *linkPGFixture) session(userID string) string {
	f.t.Helper()
	s, err := storetest.Session(f.ctx, f.d, userID)
	if err != nil {
		f.t.Fatal(err)
	}
	return s.ID
}

func poolOf(t *testing.T, d *database.DB, size int) *database.DB {
	t.Helper()
	var name string
	if err := d.RawQueryRow(context.Background(), `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	small, err := database.NewFromURL(context.Background(), u.String(), size, 1, &config.Config{DBConnectTimeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(small.Close)
	return small
}

// closedDB answers every query and transaction with an error.
func closedDB(t *testing.T, d *database.DB) *database.DB {
	t.Helper()
	closed := poolOf(t, d, 1)
	closed.Close()
	return closed
}

func TestAHangingPortalLeavesTheContextWorking(t *testing.T) {
	for name, tc := range map[string]struct {
		hang func(*linkPGFixture) func()
		work func(*linkPGFixture, context.Context, string)
	}{
		"billing": {
			func(f *linkPGFixture) func() { return f.portal.Hold("/billing") },
			func(f *linkPGFixture, ctx context.Context, id string) { _, _ = f.links.Billing(ctx, f.who(ctx, id), 1) },
		},
		"refresh": {
			func(f *linkPGFixture) func() {
				f.exec(`UPDATE account_link_users SET access_expires_at = now()`)
				return f.portal.Hold("/oauth/token")
			},
			func(f *linkPGFixture, ctx context.Context, id string) { _, _ = f.links.Billing(ctx, f.who(ctx, id), 1) },
		},
		"tickets": {
			func(f *linkPGFixture) func() {
				f.exec(`UPDATE account_link_users SET scopes = 'plan billing tickets'`)
				return f.portal.Hold("/tickets")
			},
			func(f *linkPGFixture, ctx context.Context, id string) {
				_, _ = f.links.Tickets(ctx, f.who(ctx, id), accountlink.TicketQuery{})
			},
		},
		"support cover": {
			func(f *linkPGFixture) func() { return f.portal.Hold("/server") },
			func(f *linkPGFixture, ctx context.Context, _ string) { _, _ = f.links.Cover(ctx) },
		},
		"proving": {
			func(f *linkPGFixture) func() { return f.portal.Hold("/server/prove") },
			func(f *linkPGFixture, ctx context.Context, _ string) { _, _ = f.links.Sweep(ctx) },
		},
		"registering": {
			func(f *linkPGFixture) func() {
				f.exec(`UPDATE account_link_server SET status = 'none', client_secret_enc = NULL`)
				return f.portal.Hold("/servers")
			},
			func(f *linkPGFixture, ctx context.Context, _ string) { _, _ = f.links.Sweep(ctx) },
		},
		"licence server": {
			func(f *linkPGFixture) func() {
				f.proofs.hang = make(chan struct{})
				return sync.OnceFunc(func() { close(f.proofs.hang) })
			},
			func(f *linkPGFixture, ctx context.Context, _ string) { _, _ = f.links.Sweep(ctx) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkPGFixture(t)
			u := f.create("ana", "ana@example.test", true, false, true)
			f.bind(u, "contact:1")
			f.signIn(u, "contact:1")
			eventually(t, "linked", func() bool { return f.link(u.ID) != nil })
			release := tc.hang(f)
			defer release()
			small := poolOf(t, f.d, 5)
			ctx := hostctx.WithDB(f.ctx, small)
			var wg sync.WaitGroup
			for range 50 {
				wg.Go(func() { tc.work(f, ctx, u.ID) })
			}
			time.Sleep(time.Second)
			quick, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			users := store.NewUsersStore(&hostctx.DBResolver{Default: f.d})
			if _, err := users.GetByID(quick, f.boss.ID); err != nil {
				t.Errorf("another page in the context did not answer: %v", err)
			}
			if err := users.UpdatePasswordRevoking(quick, u.ID, "hash", store.AccessRevocation{Sessions: true, AccountLink: true, MCP: store.MCPAuditEntry{Detail: "password_reset"}}); err != nil {
				t.Errorf("a password reset waited for the portal: %v", err)
			}
			release()
			accountlinktest.Wait(t, "all calls", &wg)
		})
	}
}

func TestTwoContextsWithTheirOwnDatabases(t *testing.T) {
	f := newLinkPGFixture(t)
	u := f.create("ana", "ana@example.test", true, false, true)
	f.bind(u, "contact:1")
	f.signIn(u, "contact:1")
	eventually(t, "linked", func() bool { return f.link(u.ID) != nil })
	if _, err := f.links.Billing(f.ctx, f.who(f.ctx, u.ID), 1); err != nil {
		t.Fatal(err)
	}

	other := pgtest.OpenEmpty(t)
	b := hostctx.WithDB(hostctx.WithEntry(context.Background(), &hostctx.Entry{Slug: "other", Host: "other.example.test"}), other)
	if err := store.NewUsersStore(&hostctx.DBResolver{Default: f.d}).Create(b, &models.User{ID: u.ID, Username: "ana", Email: u.Email, Role: "user", IsActive: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.links.Billing(b, f.who(b, u.ID), 1); !errors.Is(err, accountlink.ErrNotLinked) {
		t.Errorf("B without a link: %v", err)
	}
	l := f.link(u.ID)
	srv, err := f.store.Server(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.SaveRegistration(b, 0, store.AccountLinkRegistration{ClientID: srv.ClientID, ClientSecretEnc: srv.ClientSecretEnc, PortalOrigin: f.portal.URL(), ClusterID: "111"}, store.AuditEntry{Event: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Exec(b, `INSERT INTO account_link_users (user_id, client_id, grant_id, status, origin, contact_email, linked_user_email, scopes, access_token_enc, access_expires_at, refresh_token_enc, refresh_expires_at)
		VALUES ($1,$2,$3,'linked','assertion','x','x','plan billing',$4,now()+interval '1 hour',$5,now()+interval '1 day')`, u.ID, l.ClientID, l.GrantID, l.AccessTokenEnc, l.RefreshTokenEnc); err != nil {
		t.Fatal(err)
	}
	calls := f.portal.Count("/billing")
	if _, err := f.links.Billing(b, f.who(b, u.ID), 1); !errors.Is(err, accountlink.ErrReconnect) {
		t.Errorf("A's rows in B: %v", err)
	}
	if f.portal.Count("/billing") != calls || f.link(u.ID) == nil {
		t.Error("A's tokens were used from B, or A's link changed")
	}
}

func TestConnectWritesNoSessionOrPortalSubject(t *testing.T) {
	f := newLinkPGFixture(t)
	f.portalOff()
	u := f.create("ana", "ana@example.test", true, false, true)
	ctx := as(f.ctx, u.ID, f.session(u.ID))
	rec := httptest.NewRecorder()
	f.h.CloudStart(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(startBilling)).WithContext(ctx))
	if rec.Code != http.StatusOK {
		t.Fatalf("start with portal sign-in off: %d %s", rec.Code, rec.Body)
	}
	c := rec.Result().Cookies()[0]
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"assertion":"`+f.sign(f.claims("contact:1", u.Email, c.Value))+`"}`)).WithContext(ctx)
	r.AddCookie(c)
	rec = httptest.NewRecorder()
	f.h.CloudComplete(rec, r)
	if rec.Code != http.StatusOK || f.link(u.ID) == nil {
		t.Fatalf("complete: %d %s", rec.Code, rec.Body)
	}
	var sessions int
	if err := f.d.RawQueryRow(f.ctx, `SELECT count(*) FROM user_sessions WHERE user_id = $1`, u.ID).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if sessions != 1 || f.reload(u.ID).PortalSubject != nil {
		t.Errorf("sessions %d, subject %v", sessions, f.reload(u.ID).PortalSubject)
	}
	if held, err := f.users.EmailHeldByAnother(f.ctx, f.boss.ID, "ANA@example.test"); err != nil || !held {
		t.Errorf("held %v, %v", held, err)
	}
	if held, err := f.users.EmailHeldByAnother(f.ctx, u.ID, u.Email); err != nil || held {
		t.Errorf("own email reported as another's: %v, %v", held, err)
	}
}

func TestMovedDatabaseLinksAgain(t *testing.T) {
	for _, via := range []string{"sign-in", "connect"} {
		t.Run(via, func(t *testing.T) {
			f := newLinkPGFixture(t)
			u := f.linkable("")
			f.signIn(u, "contact:1")
			eventually(t, "linked", func() bool { return f.link(u.ID) != nil })
			old := f.link(u.ID)
			f.proofs.cluster = "222"
			if moved, err := f.store.MoveCluster(f.ctx, "111", "222", store.AuditEntry{Event: "account_link_server_moved", Success: true}); err != nil || !moved {
				t.Fatalf("moved %v, %v", moved, err)
			}
			if f.link(u.ID) != nil || f.links.OutboxDue(f.ctx) {
				t.Fatal("the old link or its revocation was kept")
			}
			if via == "sign-in" {
				f.signIn(u, "contact:1")
			} else if rec := accountlinktest.Receive(t, "the connection", f.connect(u)); rec.Code != http.StatusOK {
				t.Fatalf("connect: %d %s", rec.Code, rec.Body)
			}
			eventually(t, "linked again", func() bool { return f.link(u.ID) != nil })
			if l := f.link(u.ID); l.ClientID == old.ClientID || l.GrantID == old.GrantID {
				t.Errorf("the old link came back: %+v", l)
			}
			if _, err := f.links.Billing(f.ctx, f.who(f.ctx, u.ID), 1); err != nil {
				t.Error(err)
			}
			if f.audit("account_link_server_copy_detected") != 0 {
				t.Error("a copy was reported")
			}
		})
	}
}

func TestStalledUploadsHoldNoDatabaseConnection(t *testing.T) {
	f := newLinkPGFixture(t)
	f.portal.SetMeta(`{"enabled":true,"contract":1,"scopes":["plan","billing","tickets"]}`)
	f.exec(`UPDATE role_permissions SET can_use_support = true WHERE role = 'user'`)
	u := f.linkable("")
	f.signIn(u, "contact:1")
	second := f.create("bob", "bob@example.test", true, false, true)
	f.bind(second, "contact:2")
	f.signIn(second, "contact:2")
	eventually(t, "both linked", func() bool { return f.link(u.ID) != nil && f.link(second.ID) != nil })
	small := poolOf(t, f.d, 1)
	ctx := hostctx.WithDB(f.ctx, small)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inner := context.WithValue(hostctx.WithDB(hostctx.WithEntry(r.Context(), hostctx.EntryFromContext(f.ctx)), small), middleware.UserIDKey, r.Header.Get("X-Expected-User"))
		f.h.CreateTicket(w, r.WithContext(inner))
	}))
	defer srv.Close()
	stop, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	var bodies []*io.PipeReader
	// Do returns only once its body is closed, also after a cancel.
	stopUploads := func() {
		cancel()
		for _, body := range bodies {
			_ = body.Close()
		}
	}
	defer stopUploads()
	for userID, contact := range map[string]string{u.ID: "contact:1", second.ID: "contact:2"} {
		proof, _, err := f.links.ProveAtSignIn(f.ctx, userID, contact, "")
		if err != nil {
			t.Fatal(err)
		}
		pr, pw := io.Pipe()
		bodies = append(bodies, pr)
		mw := multipart.NewWriter(pw)
		go func() {
			_ = mw.WriteField("subject", "s")
			_ = mw.WriteField("description", "d")
			if dst, err := mw.CreateFormFile("files[]", "a"); err == nil {
				_, _ = dst.Write(make([]byte, 1<<16))
			}
		}()
		req, err := http.NewRequestWithContext(stop, http.MethodPost, srv.URL, pr)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Idempotency-Key", uuid.NewString())
		req.Header.Set("X-Expected-User", userID)
		req.AddCookie(&http.Cookie{Name: accountlink.BrowserCookieName(f.ctx, userID), Value: proof})
		wg.Go(func() {
			if resp, err := srv.Client().Do(req); err == nil {
				_ = resp.Body.Close()
			}
		})
	}
	eventually(t, "both uploading", func() bool { return f.portal.Count("/tickets") == 2 })
	quick, done := context.WithTimeout(ctx, 2*time.Second)
	defer done()
	users := store.NewUsersStore(&hostctx.DBResolver{Default: f.d})
	if _, err := users.GetByID(quick, f.boss.ID); err != nil {
		t.Errorf("another page waited for the uploads: %v", err)
	}
	if err := users.UpdatePasswordRevoking(quick, u.ID, "hash", store.AccessRevocation{Sessions: true, AccountLink: true, MCP: store.MCPAuditEntry{Detail: "password_reset"}}); err != nil {
		t.Errorf("a password reset waited for the uploads: %v", err)
	}
	stopUploads()
	accountlinktest.Wait(t, "all calls", &wg)
}
