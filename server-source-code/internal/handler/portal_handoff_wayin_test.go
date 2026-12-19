package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (f *portalFixture) owner(t *testing.T, id string) *models.User {
	t.Helper()
	email := "owner" + id + "@example.test"
	c := f.claims(portalSub(id, email), email, "")
	c.Owner = true
	if rec := f.handoff(c); !signedIn(rec) {
		t.Fatalf("owner: %d %s", rec.Code, rec.Body.String())
	}
	u, err := f.users.GetByPortalSubject(f.ctx, portalSub(id, email))
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (f *portalFixture) ssoOn(localAuthOff bool) {
	f.exec(`UPDATE settings SET oidc_enabled = true, oidc_issuer_url = 'https://idp.example.test', oidc_client_id = 'pm', oidc_client_secret = $2,
		oidc_redirect_uri = 'https://acme.example.test/api/v1/auth/oidc/callback', oidc_disable_local_auth = $1`, localAuthOff, f.encrypted("secret"))
}

func (f *portalFixture) superadmin(name string, password bool, ssoSub string) *models.User {
	f.t.Helper()
	u := f.create(name, name+"@example.test", password, false, true)
	f.exec(`UPDATE users SET role = 'superadmin' WHERE id = $1`, u.ID)
	if ssoSub != "" {
		f.exec(`UPDATE users SET oidc_sub = $1, oidc_provider = 'https://idp.example.test' WHERE id = $2`, ssoSub, u.ID)
	}
	return f.reload(u.ID)
}

func TestSuperadminWayInGuard(t *testing.T) {
	expect := store.AdminEditExpect{Role: "superadmin", IsActive: true}
	role, inactive := "admin", false

	t.Run("(a) SSO switched off while portal sign-in is off", func(t *testing.T) {
		f := newPortalFixture(t)
		f.owner(t, "a1")
		f.superadmin("dsso", false, "idp|d")
		f.ssoOn(false)
		f.portalOff()
		oh := &OidcHandler{cfg: f.auth.cfg, settings: store.NewSettingsStore(f.d).WithSignInPolicy(SignInPolicy(f.auth.cfg, f.enc)), users: f.users, enc: f.enc}
		rec := httptest.NewRecorder()
		oh.UpdateSettings(rec, httptest.NewRequest(http.MethodPut, "/api/v1/auth/oidc/settings", strings.NewReader(`{"oidc_enabled":false}`)).WithContext(context.WithValue(f.ctx, middleware.UserRoleKey, "superadmin")))
		if rec.Code != http.StatusConflict {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		if s, _ := oh.settings.GetFirst(f.ctx); !s.OidcEnabled {
			t.Fatal("SSO switched off")
		}
	})

	t.Run("(b) portal on but local auth off: the SSO superadmin is the only way in", func(t *testing.T) {
		f := newPortalFixture(t)
		owner := f.owner(t, "b1")
		d := f.superadmin("dsso", false, "idp|d")
		f.ssoOn(true)
		caller := store.CallerExpect{ID: owner.ID, Role: "superadmin"}
		if _, _, err := f.users.ApplyAdminEdit(f.ctx, d.ID, expect, caller, store.AdminUserChanges{Role: &role}); !errors.Is(err, store.ErrLastWayIn) {
			t.Fatalf("demote: %v", err)
		}
		if _, _, err := f.users.ApplyAdminEdit(f.ctx, d.ID, expect, caller, store.AdminUserChanges{IsActive: &inactive}); !errors.Is(err, store.ErrLastWayIn) {
			t.Fatalf("deactivate: %v", err)
		}
		if err := f.users.DeleteKeepingAdmin(f.ctx, d.ID, expect, caller); !errors.Is(err, store.ErrLastWayIn) {
			t.Fatalf("delete: %v", err)
		}
		if _, err := f.users.ClearOidcLinkRevoking(f.ctx, d.ID, store.AccessRevocation{}); !errors.Is(err, store.ErrLastWayIn) {
			t.Fatalf("OIDC unlink: %v", err)
		}
		if _, err := f.users.ApplyOidcRoleSync(f.ctx, d.ID, store.OidcLoginProfile{LastLogin: time.Now()}, "user", store.AuditEntry{Event: "oidc_role_sync_refused"}); !errors.Is(err, store.ErrLastWayIn) {
			t.Fatalf("role sync: %v", err)
		}
		if after := f.reload(d.ID); after.Role != "superadmin" || !after.IsActive || after.OidcSub == nil {
			t.Fatalf("changed: %s %v %v", after.Role, after.IsActive, after.OidcSub)
		}
	})

	t.Run("(c) a password does not count while local auth is off", func(t *testing.T) {
		f := newPortalFixture(t)
		owner := f.owner(t, "c1")
		f.superadmin("bpw", true, "")
		d := f.superadmin("dsso", false, "idp|d")
		f.ssoOn(true)
		f.portalOff()
		if _, _, err := f.users.ApplyAdminEdit(f.ctx, d.ID, expect, store.CallerExpect{ID: owner.ID, Role: "superadmin"}, store.AdminUserChanges{Role: &role}); !errors.Is(err, store.ErrLastWayIn) {
			t.Fatalf("demote: %v", err)
		}
	})

	t.Run("an SSO binding to another issuer does not count", func(t *testing.T) {
		f := newPortalFixture(t)
		owner := f.owner(t, "d1")
		d := f.superadmin("dsso", false, "idp|d")
		other := f.superadmin("other", false, "idp|o")
		f.exec(`UPDATE users SET oidc_provider = 'https://old-idp.example.test' WHERE id = $1`, other.ID)
		f.ssoOn(true)
		if _, _, err := f.users.ApplyAdminEdit(f.ctx, d.ID, expect, store.CallerExpect{ID: owner.ID, Role: "superadmin"}, store.AdminUserChanges{Role: &role}); !errors.Is(err, store.ErrLastWayIn) {
			t.Fatalf("demote: %v", err)
		}
	})

	t.Run("unlinking the owner's portal sign-in when it is the only way in", func(t *testing.T) {
		f := newPortalFixture(t)
		owner := f.owner(t, "e1")
		if _, err := f.users.ClearPortalLinkRevoking(f.ctx, owner.ID, store.AccessRevocation{}); !errors.Is(err, store.ErrLastWayIn) {
			t.Fatalf("portal unlink: %v", err)
		}
		if f.reload(owner.ID).PortalSubject == nil {
			t.Fatal("unlinked")
		}
	})

	t.Run("allowed when another superadmin can still sign in", func(t *testing.T) {
		f := newPortalFixture(t)
		owner := f.owner(t, "f1")
		d := f.superadmin("dsso", false, "idp|d")
		f.ssoOn(false)
		if _, _, err := f.users.ApplyAdminEdit(f.ctx, d.ID, expect, store.CallerExpect{ID: owner.ID, Role: "superadmin"}, store.AdminUserChanges{Role: &role}); err != nil {
			t.Fatalf("portal still works for the owner: %v", err)
		}
	})

	t.Run("self-hosted is unchanged", func(t *testing.T) {
		f := newPortalFixture(t)
		owner := f.owner(t, "g1")
		d := f.superadmin("dsso", false, "idp|d")
		f.ssoOn(true)
		f.portalOff()
		ctx := context.Background()
		if _, _, err := f.users.ApplyAdminEdit(ctx, d.ID, expect, store.CallerExpect{ID: owner.ID, Role: "superadmin"}, store.AdminUserChanges{Role: &role}); err != nil {
			t.Fatalf("no registry entry: %v", err)
		}
	})
}

func TestEmailEditKeepsTheOwnerAbleToSignIn(t *testing.T) {
	t.Run("own profile", func(t *testing.T) {
		f := newPortalFixture(t)
		owner := f.owner(t, "m1")
		ctx := context.WithValue(f.ctx, middleware.UserIDKey, owner.ID)
		rec := httptest.NewRecorder()
		f.auth.UpdateProfile(rec, httptest.NewRequest(http.MethodPut, "/api/v1/auth/profile", strings.NewReader(`{"email":"typo@example.test"}`)).WithContext(ctx))
		if rec.Code != http.StatusConflict || f.reload(owner.ID).Email != owner.Email {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("admin edit", func(t *testing.T) {
		f := newPortalFixture(t)
		owner := f.owner(t, "m2")
		email := "typo2@example.test"
		_, _, err := f.users.ApplyAdminEdit(f.ctx, owner.ID, store.AdminEditExpect{Role: "superadmin", IsActive: true}, store.CallerExpect{ID: owner.ID, Role: "superadmin"}, store.AdminUserChanges{Email: &email})
		if !errors.Is(err, store.ErrLastWayIn) || f.reload(owner.ID).Email != owner.Email {
			t.Fatalf("%v", err)
		}
	})

	t.Run("allowed when another superadmin can sign in", func(t *testing.T) {
		f := newPortalFixture(t)
		owner := f.owner(t, "m3")
		f.superadmin("bpw", true, "")
		ctx := context.WithValue(f.ctx, middleware.UserIDKey, owner.ID)
		rec := httptest.NewRecorder()
		f.auth.UpdateProfile(rec, httptest.NewRequest(http.MethodPut, "/api/v1/auth/profile", strings.NewReader(`{"email":"new@example.test"}`)).WithContext(ctx))
		if rec.Code != http.StatusOK || f.reload(owner.ID).Email != "new@example.test" {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	})
}

func TestRoleSyncRefusalForLastWayInAdvisesAPassword(t *testing.T) {
	ev := roleSyncRefusedEvent(httptest.NewRequest(http.MethodGet, "/", nil), "192.0.2.1", &models.User{ID: "u", Username: "dsso"}, "superadmin", "admin", store.ErrLastWayIn)
	if !strings.Contains(ev.Message, "PatchMon password") || strings.Contains(ev.Message, "Give another user that role") {
		t.Fatal(ev.Message)
	}
}

func TestPortalUnlinkAnswers409WhenNoSuperadminCouldSignIn(t *testing.T) {
	f := newPortalFixture(t)
	h := &UsersHandler{users: f.users, permissions: store.NewPermissionsStore(f.d), audit: store.NewAuditLogsStore(f.d)}
	target := f.owner(t, "u1")
	caller := f.superadmin("caller", true, "")
	f.ssoOn(true)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("userId", target.ID)
	ctx := context.WithValue(context.WithValue(f.ctx, chi.RouteCtxKey, rctx), middleware.UserIDKey, caller.ID)
	ctx = context.WithValue(ctx, middleware.UserRoleKey, "superadmin")
	rec := httptest.NewRecorder()
	h.UnlinkPortal(rec, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx))
	if rec.Code != http.StatusConflict || f.reload(target.ID).PortalSubject == nil {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	var details string
	if err := f.d.RawQueryRow(f.ctx, `SELECT coalesce(details, '') FROM audit_logs WHERE event = 'user_portal_unlink' AND target_user_id = $1`, target.ID).Scan(&details); err != nil || !strings.Contains(details, "last_way_in") {
		t.Fatalf("audit %q %v", details, err)
	}
}

func TestPortalSwitchRefusalWhileLocalAuthIsOffDoesNotAdviseAPassword(t *testing.T) {
	f := newPortalFixture(t)
	owner := f.owner(t, "s1")
	f.superadmin("bpw", true, "")
	f.ssoOn(true)
	ctx := context.WithValue(context.WithValue(f.ctx, middleware.UserIDKey, owner.ID), middleware.UserRoleKey, "superadmin")
	rec := httptest.NewRecorder()
	f.ph.UpdateSettings(rec, httptest.NewRequest(http.MethodPut, "/api/v1/auth/portal/settings", strings.NewReader(`{"portal_signin_enabled":false}`)).WithContext(ctx))
	if rec.Code != http.StatusConflict || strings.Contains(rec.Body.String(), "Set a password for a superadmin first") || !strings.Contains(rec.Body.String(), "SSO") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestCaseOnlyEmailEditKeepsThePortalWayIn(t *testing.T) {
	f := newPortalFixture(t)
	owner := f.owner(t, "k1")
	lower := owner.Email
	upper := strings.ToUpper(lower[:1]) + lower[1:]
	f.exec(`UPDATE users SET email = $1 WHERE id = $2`, upper, owner.ID)
	ctx := context.WithValue(f.ctx, middleware.UserIDKey, owner.ID)
	rec := httptest.NewRecorder()
	f.auth.UpdateProfile(rec, httptest.NewRequest(http.MethodPut, "/api/v1/auth/profile", strings.NewReader(`{"email":"`+lower+`"}`)).WithContext(ctx))
	if rec.Code != http.StatusOK || f.reload(owner.ID).Email != lower {
		t.Fatalf("own profile: %d %s", rec.Code, rec.Body.String())
	}
	if _, _, err := f.users.ApplyAdminEdit(f.ctx, owner.ID, store.AdminEditExpect{Role: "superadmin", IsActive: true}, store.CallerExpect{ID: owner.ID, Role: "superadmin"}, store.AdminUserChanges{Email: &upper}); err != nil {
		t.Fatalf("admin edit: %v", err)
	}
	nonASCII := "ówner" + owner.Email[5:]
	if _, _, err := f.users.ApplyAdminEdit(f.ctx, owner.ID, store.AdminEditExpect{Role: "superadmin", IsActive: true}, store.CallerExpect{ID: owner.ID, Role: "superadmin"}, store.AdminUserChanges{Email: &nonASCII}); !errors.Is(err, store.ErrLastWayIn) {
		t.Fatalf("non-ASCII change: %v", err)
	}
}
