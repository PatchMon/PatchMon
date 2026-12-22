package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink/accountlinktest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type proofStub struct {
	hang chan struct{}
}

func (*proofStub) ProofBlocked(context.Context) (string, error) { return "", nil }
func (*proofStub) ClusterIdentifier(context.Context) string     { return "111" }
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
	f := &linkPGFixture{portalFixture: pf, portal: accountlinktest.New(t), proofs: &proofStub{}, store: store.NewAccountLinkStore(resolver)}
	audit := store.NewAuditLogsStore(resolver)
	rr := &hostctx.RedisResolver{Default: f.redis()}
	f.links = accountlink.NewService(accountlink.Config{Enabled: true, MultiContext: true, HandoffReady: true, PortalOrigin: f.portal.URL(), ProductVersion: "2.2.0", HTTP: f.portal.Client()},
		f.store, f.proofs, audit, f.enc, rr, nil)
	f.h = NewAccountLinkHandler(f.links, f.ph, store.NewPortalHandoffStore(rr), store.NewUsersStore(resolver), store.NewSessionsStore(resolver), store.NewPermissionsStore(resolver), audit, true, nil)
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
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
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
	v, err := f.links.Billing(f.ctx, u.ID, 1)
	if err != nil || len(v.Invoices) != 1 {
		t.Errorf("billing %+v, %v", v, err)
	}
	var plain int
	if err := f.d.RawQueryRow(f.ctx, `SELECT count(*) FROM account_link_users WHERE access_token_enc LIKE '%pmla1_%' OR refresh_token_enc LIKE '%pmlr1_%'`).Scan(&plain); err != nil || plain != 0 {
		t.Errorf("plain tokens %d, %v", plain, err)
	}
}

func TestPortalSignInWithARestrictedSessionCallsNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare func(*linkPGFixture) (*models.User, *httptest.ResponseRecorder)
	}{
		"2FA on an untrusted device": {func(f *linkPGFixture) (*models.User, *httptest.ResponseRecorder) {
			u := f.create("tfa", "tfa@example.test", true, true, true)
			f.bind(u, "contact:2")
			return u, f.handoff(f.claims("contact:2", u.Email, ""))
		}},
		"account confirmation": {func(f *linkPGFixture) (*models.User, *httptest.ResponseRecorder) {
			u := f.create("conf", "conf@example.test", true, false, true)
			return u, f.handoff(f.claims("contact:3", u.Email, ""))
		}},
		"2FA set-up pending": {func(f *linkPGFixture) (*models.User, *httptest.ResponseRecorder) {
			u := f.create("setup", "setup@example.test", true, false, true)
			f.bind(u, "contact:4")
			f.exec(`UPDATE users SET tfa_enrolment_required = true WHERE id = $1`, u.ID)
			return u, f.handoff(f.claims("contact:4", u.Email, ""))
		}},
		"password change pending": {func(f *linkPGFixture) (*models.User, *httptest.ResponseRecorder) {
			u := f.create("pw", "pw@example.test", true, false, true)
			f.bind(u, "contact:5")
			f.exec(`UPDATE users SET password_change_required = true WHERE id = $1`, u.ID)
			return u, f.handoff(f.claims("contact:5", u.Email, ""))
		}},
		"disabled account": {func(f *linkPGFixture) (*models.User, *httptest.ResponseRecorder) {
			u := f.create("dis", "dis@example.test", true, false, false)
			f.bind(u, "contact:6")
			return u, f.handoff(f.claims("contact:6", u.Email, ""))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkPGFixture(t)
			u, _ := tc.prepare(f)
			time.Sleep(300 * time.Millisecond)
			if f.portal.Total() != 0 || f.link(u.ID) != nil {
				t.Errorf("%d calls to the portal", f.portal.Total())
			}
			for _, k := range f.mr.Keys() {
				if v, _ := f.mr.Get(k); strings.Contains(v, "eyJ") {
					t.Errorf("an assertion was stored in %s", k)
				}
			}
		})
	}
}

func accountChanges(f *linkPGFixture, u *models.User) map[string]func() error {
	ctx, email, off := f.ctx, "moved@example.test", false
	mcp := store.MCPAuditEntry{ActorID: f.boss.ID, Detail: "test"}
	caller := store.CallerExpect{ID: f.boss.ID, Role: "superadmin"}
	expect := store.AdminEditExpect{Role: "user", IsActive: true}
	return map[string]func() error{
		"password reset by an admin": func() error {
			return f.users.UpdatePasswordRevoking(ctx, u.ID, "hash", store.AccessRevocation{Sessions: true, TrustedDevices: true, AccountLink: true, MCP: mcp})
		},
		"2FA reset by an admin": func() error {
			if _, err := f.d.Exec(ctx, `UPDATE users SET tfa_enabled = true WHERE id = $1`, u.ID); err != nil {
				return err
			}
			reset, _, err := f.users.AdminResetTfa(ctx, u.ID, nil, store.AuditEntry{Event: "tfa_reset", ActorUserID: f.boss.ID, Success: true})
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
		"deleted": func() error { _, err := f.d.Exec(ctx, `DELETE FROM users WHERE id = $1`, u.ID); return err },
	}
}

func TestAccountChangeDuringTheExchangeSavesNothing(t *testing.T) {
	probe := newLinkPGFixture(t)
	for name := range accountChanges(probe, probe.boss) {
		for _, via := range []string{"sign-in", "connect"} {
			t.Run(name+" during "+via, func(t *testing.T) {
				f := newLinkPGFixture(t)
				u := f.create("ana", "ana@example.test", true, false, true)
				f.bind(u, "contact:1")
				release := f.portal.Hold("/oauth/token")
				defer release()
				done := make(chan *httptest.ResponseRecorder, 1)
				if via == "sign-in" {
					f.signIn(u, "contact:1")
				} else {
					ctx := as(f.ctx, u.ID, f.session(u.ID))
					rec := httptest.NewRecorder()
					f.h.CloudStart(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(startBilling)).WithContext(ctx))
					c := rec.Result().Cookies()[0]
					body, _ := json.Marshal(map[string]string{"assertion": f.sign(f.claims("contact:1", u.Email, c.Value))})
					go func() {
						r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(body))).WithContext(ctx)
						r.AddCookie(c)
						out := httptest.NewRecorder()
						f.h.CloudComplete(out, r)
						done <- out
					}()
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
					if rec := <-done; rec.Code != http.StatusUnauthorized && rec.Code != http.StatusConflict {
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
			u := f.create("ana", "ana@example.test", true, false, true)
			f.bind(u, "contact:1")
			f.signIn(u, "contact:1")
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
	s, err := f.auth.sessions.Create(f.ctx, userID, uuid.NewString(), uuid.NewString(), "127.0.0.1", "test", "", "", time.Now().Add(time.Hour), false, nil)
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

func TestAHangingPortalLeavesTheContextWorking(t *testing.T) {
	for name, tc := range map[string]struct {
		hang func(*linkPGFixture) func()
		work func(*linkPGFixture, context.Context, string)
	}{
		"billing": {
			func(f *linkPGFixture) func() { return f.portal.Hold("/billing") },
			func(f *linkPGFixture, ctx context.Context, id string) { _, _ = f.links.Billing(ctx, id, 1) },
		},
		"refresh": {
			func(f *linkPGFixture) func() {
				f.exec(`UPDATE account_link_users SET access_expires_at = now()`)
				return f.portal.Hold("/oauth/token")
			},
			func(f *linkPGFixture, ctx context.Context, id string) { _, _ = f.links.Billing(ctx, id, 1) },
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
			wg.Wait()
		})
	}
}

func TestTwoContextsWithTheirOwnDatabases(t *testing.T) {
	f := newLinkPGFixture(t)
	u := f.create("ana", "ana@example.test", true, false, true)
	f.bind(u, "contact:1")
	f.signIn(u, "contact:1")
	eventually(t, "linked", func() bool { return f.link(u.ID) != nil })
	if _, err := f.links.Billing(f.ctx, u.ID, 1); err != nil {
		t.Fatal(err)
	}

	other := pgtest.OpenEmpty(t)
	b := hostctx.WithDB(hostctx.WithEntry(context.Background(), &hostctx.Entry{Slug: "other", Host: "other.example.test"}), other)
	if err := store.NewUsersStore(&hostctx.DBResolver{Default: f.d}).Create(b, &models.User{ID: u.ID, Username: "ana", Email: u.Email, Role: "user", IsActive: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.links.Billing(b, u.ID, 1); !errors.Is(err, accountlink.ErrNotLinked) {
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
	if _, err := f.links.Billing(b, u.ID, 1); !errors.Is(err, accountlink.ErrReconnect) {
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
