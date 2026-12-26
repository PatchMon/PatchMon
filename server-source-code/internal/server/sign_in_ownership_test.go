package server

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// ssoFromSettings switches the rig from OIDC environment variables, which win over the page, to settings saved on the page.
func (r *signInRig) ssoFromSettings(t *testing.T, admin *browser, more map[string]any) {
	t.Helper()
	for _, k := range []string{"OIDC_ENABLED", "OIDC_ISSUER_URL", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URI", "OIDC_SCOPES"} {
		t.Setenv(k, "")
	}
	body := map[string]any{"oidc_enabled": true, "oidc_issuer_url": r.idp.srv.URL, "oidc_client_id": "patchmon", "oidc_client_secret": "oidc-secret",
		"oidc_redirect_uri": "https://" + pathsHost + "/api/v1/auth/oidc/callback", "oidc_enforce_https": false}
	maps.Copy(body, more)
	if rec := admin.do(http.MethodPut, "/api/v1/auth/oidc/settings", body); rec.Code != http.StatusOK {
		t.Fatalf("SSO settings: %d %s", rec.Code, rec.Body)
	}
}

func TestAColleaguesFirstSSOSignInNeverLandsInAnotherAccount(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	r.account(account{name: "boss", role: "superadmin"})
	const colleague = "ceo@example.test"
	r.idp.groups = []string{"supers"}
	origins := map[string]func(t *testing.T, admin *browser) string{
		"changed their own email": func(t *testing.T, _ *browser) string {
			id := r.account(account{name: "mallory"})
			b := r.browser("m")
			b.login("mallory", pathsPassword)
			if rec := b.do(http.MethodPut, "/api/v1/auth/profile", map[string]any{"email": colleague}); rec.Code != http.StatusOK {
				t.Fatalf("profile: %d %s", rec.Code, rec.Body)
			}
			return id
		},
		"signed up with it": func(t *testing.T, _ *browser) string {
			body := map[string]any{"firstName": "A", "lastName": "B", "username": "mallory", "email": colleague, "password": pathsPassword}
			if rec := r.browser("m").do(http.MethodPost, "/api/v1/auth/signup", body); rec.Code != http.StatusCreated {
				t.Fatalf("sign-up: %d %s", rec.Code, rec.Body)
			}
			return r.idOf("mallory")
		},
		"created by a user manager": func(t *testing.T, admin *browser) string {
			body := map[string]any{"username": "mallory", "email": colleague, "password": pathsPassword, "role": "user"}
			if rec := admin.do(http.MethodPost, "/api/v1/auth/admin/users", body); rec.Code != http.StatusCreated {
				t.Fatalf("create: %d %s", rec.Code, rec.Body)
			}
			return r.idOf("mallory")
		},
	}
	for origin, make := range origins {
		for n := range 8 {
			sync, create, trust := n&1 != 0, n&2 != 0, n&4 != 0
			for _, unverified := range []bool{false, true} {
				if unverified && !trust {
					continue
				}
				t.Run(fmt.Sprintf("%s, sync %v, create %v, trust %v, unverified %v", origin, sync, create, trust, unverified), func(t *testing.T) {
					r.t = t
					r.next()
					r.exec(`DELETE FROM users WHERE username = 'mallory' OR LOWER(email) = $1`, colleague)
					admin := r.browser("d0")
					admin.login("boss", pathsPassword)
					r.ssoFromSettings(t, admin, map[string]any{"oidc_sync_roles": sync, "oidc_auto_create_users": create, "oidc_trust_unverified_email": trust, "oidc_superadmin_group": "supers"})
					id := make(t, admin)
					r.idp.unverified = unverified
					b := r.browser("c")
					rec := b.sso("ceo-sub", "CEO@example.test")
					if isSignedIn(rec) || rec.Header().Get("Location") != "/login/connect-sso" {
						t.Fatalf("SSO: %d %s", rec.Code, rec.Header().Get("Location"))
					}
					untouched := func(when string) {
						t.Helper()
						if got := r.value(`SELECT role||':'||COALESCE(oidc_sub, '') FROM users WHERE id = $1`, id); got != "user:" {
							t.Errorf("%s: %s", when, got)
						}
					}
					untouched("after the sign-in")
					if rec := b.do(http.MethodGet, "/api/v1/auth/oidc/link", nil); !strings.Contains(rec.Body.String(), `"username":"mallory"`) || !strings.Contains(rec.Body.String(), `"requiresPassword":true`) {
						t.Errorf("the page does not name the account: %s", rec.Body)
					}
					for _, body := range []map[string]any{{}, {"password": ""}, {"password": "the-colleagues-own"}, {"token": "000000"}} {
						if rec := b.do(http.MethodPost, "/api/v1/auth/oidc/link", body); rec.Code < 400 || isSignedIn(rec) {
							t.Errorf("%v: %d %s", body, rec.Code, rec.Body)
						}
					}
					untouched("after confirming without the account's password")
				})
			}
		}
	}
}

func TestClearingARoleMappingGroup(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	r.account(account{name: "boss", role: "superadmin"})
	admin := r.browser("d0")
	admin.login("boss", pathsPassword)
	r.ssoFromSettings(t, admin, map[string]any{"oidc_sync_roles": true, "oidc_auto_create_users": true, "oidc_default_role": "readonly", "oidc_superadmin_group": "supers", "oidc_admin_group": "admins"})
	signIn := func(name, group string) string {
		t.Helper()
		r.idp.groups = []string{group}
		if rec := r.browser(name).sso(name+"-sub", name+"@example.test"); !isSignedIn(rec) {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Header().Get("Location"))
		}
		return r.value(`SELECT role FROM users WHERE oidc_sub = $1`, name+"-sub")
	}
	if a, b := signIn("anna", "supers"), signIn("adam", "admins"); a != "superadmin" || b != "admin" {
		t.Fatalf("before: %s %s", a, b)
	}
	if rec := admin.do(http.MethodPut, "/api/v1/auth/oidc/settings", map[string]any{"oidc_superadmin_group": "", "oidc_admin_group": ""}); rec.Code != http.StatusOK {
		t.Fatalf("clear: %d %s", rec.Code, rec.Body)
	}
	if rec := admin.do(http.MethodGet, "/api/v1/auth/oidc/settings", nil); !strings.Contains(rec.Body.String(), `"oidc_superadmin_group":null`) || !strings.Contains(rec.Body.String(), `"oidc_admin_group":null`) {
		t.Errorf("the page still gets the old groups: %s", rec.Body)
	}
	if got := signIn("anna", "supers"); got != "superadmin" {
		t.Errorf("a superadmin became %s", got)
	}
	if got := signIn("nora", "supers"); got != "readonly" {
		t.Errorf("a new member of the old superadmin group became %s", got)
	}
	if got := signIn("adam", "admins"); got != "readonly" {
		t.Errorf("a member of the old admin group stayed %s", got)
	}
}

func (b *browser) unlinkSSO(id string) {
	b.r.t.Helper()
	if rec := b.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/unlink-oidc", nil); rec.Code != http.StatusOK {
		b.r.t.Fatalf("unlink: %d %s", rec.Code, rec.Body)
	}
}

func TestTheRelinkWindowNeedsAnEmailTheProviderVerified(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	r.account(account{name: "boss", role: "superadmin"})
	admin := r.browser("d0")
	admin.login("boss", pathsPassword)
	r.ssoFromSettings(t, admin, map[string]any{"oidc_sync_roles": true, "oidc_superadmin_group": "supers"})
	r.idp.groups = []string{"supers"}
	for i, setBy := range []string{"NULL", "'self'", "'admin'", "'portal'"} {
		name := "mallory" + string(rune('a'+i))
		id := r.account(account{name: name, sso: name + "-sub", set: "email_set_by = " + setBy})
		admin.unlinkSSO(id)
		rec := r.browser("c").sso("ceo-sub"+name, name+"@example.test")
		if isSignedIn(rec) || rec.Header().Get("Location") != "/login/connect-sso" {
			t.Errorf("email_set_by %s: %d %s", setBy, rec.Code, rec.Header().Get("Location"))
		}
		if got := r.value(`SELECT role||':'||COALESCE(oidc_sub, '') FROM users WHERE id = $1`, id); got != "user:" {
			t.Errorf("email_set_by %s: %s", setBy, got)
		}
	}
	id := r.account(account{name: "edited", sso: "edited-sub"})
	r.browser("e").sso("edited-sub", "edited@example.test")
	if rec := admin.do(http.MethodPut, "/api/v1/auth/admin/users/"+id, map[string]any{"email": "ceo@example.test"}); rec.Code != http.StatusOK {
		t.Fatalf("email edit: %d %s", rec.Code, rec.Body)
	}
	admin.unlinkSSO(id)
	if rec := r.browser("c").sso("ceo-sub", "ceo@example.test"); isSignedIn(rec) || rec.Header().Get("Location") != "/login/connect-sso" {
		t.Errorf("an email an administrator typed in: %d %s", rec.Code, rec.Header().Get("Location"))
	}
}

func TestEveryUnlinkedAccountHasAWayBack(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	r.account(account{name: "boss", role: "superadmin"})
	admin := r.browser("d0")
	admin.login("boss", pathsPassword)
	unlinked := func(a account) string {
		t.Helper()
		a.sso, a.set = a.name+"-old", "email_set_by = NULL"
		id := r.account(a)
		admin.unlinkSSO(id)
		return id
	}
	wantBack := func(what, id string, rec *httptest.ResponseRecorder) {
		t.Helper()
		if !isSignedIn(rec) || r.value(`SELECT oidc_sub FROM users WHERE id = $1`, id) == "" {
			t.Errorf("%s: %d %s %s", what, rec.Code, rec.Header().Get("Location"), rec.Body)
		}
	}
	confirm := func(b *browser, body map[string]any) *httptest.ResponseRecorder {
		return b.do(http.MethodPost, "/api/v1/auth/oidc/link", body)
	}

	id := unlinked(account{name: "neither", noPassword: true})
	wantBack("no password and no 2FA", id, r.browser("d1").sso("neither-new", "neither@example.test"))

	id = unlinked(account{name: "codeonly", noPassword: true, twoFactor: true})
	b := r.browser("d1")
	if rec := b.sso("codeonly-new", "codeonly@example.test"); isSignedIn(rec) {
		t.Error("2FA only: signed in without the code")
	}
	wantBack("2FA only, with the code", id, confirm(b, map[string]any{"token": r.code()}))

	id = unlinked(account{name: "lostphone", noPassword: true, twoFactor: true})
	if rec := admin.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/reset-tfa", map[string]any{"password": pathsPassword}); rec.Code != http.StatusOK {
		t.Fatalf("reset 2FA: %d %s", rec.Code, rec.Body)
	}
	wantBack("2FA only, reset by an administrator", id, r.browser("d1").sso("lostphone-new", "lostphone@example.test"))

	id = unlinked(account{name: "forgot"})
	b = r.browser("d1")
	b.sso("forgot-new", "forgot@example.test")
	if rec := confirm(b, map[string]any{"password": "not-it"}); isSignedIn(rec) {
		t.Error("wrong password: signed in")
	}
	if rec := admin.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/reset-password", map[string]any{"newPassword": pathsNew}); rec.Code != http.StatusOK {
		t.Fatalf("reset password: %d %s", rec.Code, rec.Body)
	}
	b = r.browser("d1")
	b.sso("forgot-new", "forgot@example.test")
	wantBack("forgotten password, reset by an administrator", id, confirm(b, map[string]any{"password": pathsNew}))
}

func TestDiscordNeverAdoptsAnAccountByEmail(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	r.account(account{name: "boss", role: "superadmin"})
	admin := r.browser("d0")
	admin.login("boss", pathsPassword)
	refused := func(what, id, mail string) {
		t.Helper()
		rec := r.browser("d2").discord("66", mail)
		if isSignedIn(rec) || !strings.HasPrefix(rec.Header().Get("Location"), "/login?error=An+account+with+this+email+already+exists") || r.discordOf(id) != "" {
			t.Errorf("%s: %d %s, linked %q", what, rec.Code, rec.Header().Get("Location"), r.discordOf(id))
		}
	}
	for i, setBy := range []string{"NULL", "'self'", "'admin'", "'portal'", "'sso_verified'"} {
		a := account{name: "plain" + string(rune('a'+i)), noPassword: true, set: "email_set_by = " + setBy}
		refused("email_set_by "+setBy, r.account(a), a.mail())
	}
	for _, a := range []account{{name: "pw"}, {name: "tfa", noPassword: true, twoFactor: true}, {name: "sso", noPassword: true, sso: "s-1"}, {name: "portal", noPassword: true, portal: "contact:1"}} {
		refused(a.name, r.account(a), a.mail())
	}

	id := r.account(account{name: "left", noPassword: true, sso: "s-2"})
	admin.unlinkSSO(id)
	for _, active := range []bool{false, true} {
		if rec := admin.do(http.MethodPut, "/api/v1/auth/admin/users/"+id, map[string]any{"is_active": active}); rec.Code != http.StatusOK {
			t.Fatalf("is_active %v: %d %s", active, rec.Code, rec.Body)
		}
	}
	if left := r.value(`SELECT oidc_relink_allowed_until::text FROM users WHERE id = $1`, id); left != "" {
		t.Fatalf("the relink window is still open: %s", left)
	}
	refused("unlinked, deactivated and reactivated", id, "left@example.test")

	linked := r.account(account{name: "linked", noPassword: true, discord: "77"})
	if rec := r.browser("d1").discord("77", "another@example.test"); !isSignedIn(rec) || r.live(linked) != "1" {
		t.Errorf("a linked user: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := r.browser("d1").discord("78", "brandnew@example.test"); !isSignedIn(rec) || r.value(`SELECT discord_id FROM users WHERE email = 'brandnew@example.test'`) != "78" {
		t.Errorf("a new sign-up: %d %s", rec.Code, rec.Header().Get("Location"))
	}
}

func TestTwoFactorChangesAreRateLimited(t *testing.T) {
	for _, route := range []string{"/api/v1/tfa/disable", newCodesPath} {
		t.Run(route, func(t *testing.T) {
			t.Setenv("MAX_LOGIN_ATTEMPTS", "1000")
			t.Setenv("PASSWORD_RATE_LIMIT_MAX", "3")
			r := newSignInRig(t, signInRigOptions{link: "off"})
			_, b := r.signedIn(account{name: "tfa", twoFactor: true})
			for n := 1; n <= 4; n++ {
				want := http.StatusUnauthorized
				if n == 4 {
					want = http.StatusTooManyRequests
				}
				if rec := b.do(http.MethodPost, route, map[string]any{"password": "wrong"}); rec.Code != want || (n == 4) != (rec.Header().Get("Retry-After") != "") {
					t.Errorf("request %d: %d %s, want %d", n, rec.Code, rec.Body, want)
				}
			}
		})
	}
}
