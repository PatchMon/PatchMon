package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

func (b *browser) setupAdmin(name string) *httptest.ResponseRecorder {
	b.r.t.Helper()
	return b.do(http.MethodPost, "/api/v1/auth/setup-admin", map[string]any{"firstName": "Ana", "lastName": "Ruiz", "username": name, "email": name + "@example.test", "password": pathsPassword})
}

func (b *browser) signUp(name string) *httptest.ResponseRecorder {
	b.r.t.Helper()
	return b.do(http.MethodPost, "/api/v1/auth/signup", map[string]any{"firstName": "Ana", "lastName": "Ruiz", "username": name, "email": name + "@example.test", "password": pathsPassword})
}

func (r *signInRig) from(host string) *browser {
	b := r.browser("d1")
	b.host = ""
	if host != "(none)" {
		b.headers = map[string]string{"X-Forwarded-Host": host}
	}
	return b
}

func (r *signInRig) wantUsers(what, want string) {
	r.t.Helper()
	if got := r.value(`SELECT COALESCE((SELECT string_agg(role, ',' ORDER BY role) FROM users), '')||'/'||(SELECT COUNT(*) FROM install_state)`); got != want {
		r.t.Errorf("%s: users and latch %q, want %q", what, got, want)
	}
}

func TestOnlyThePortalOwnerSetsUpAContext(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, portal: true, link: "off"})
	for host, code := range map[string]int{"(none)": 403, "": 403, " ": 403, "unknown.example.test": 503, pathsHost: 403, pathsAlias: 403} {
		rec := r.from(host).setupAdmin("intruder")
		if rec.Code != code || isSignedIn(rec) {
			t.Errorf("set-up from host %q: %d %s", host, rec.Code, rec.Body)
		}
		r.wantUsers("set-up from host "+host, "/0")
	}
	for host, says := range map[string]string{"(none)": "No context matches this host", "": "No context matches this host", pathsHost: "set up through the client portal"} {
		for door, open := range map[string]func(b *browser) *httptest.ResponseRecorder{
			"SSO":     func(b *browser) *httptest.ResponseRecorder { return b.sso("first-sub", "first@example.test") },
			"Discord": func(b *browser) *httptest.ResponseRecorder { return b.discord("50", "first@example.test") },
			"sign-up": func(b *browser) *httptest.ResponseRecorder { return b.signUp("first") },
		} {
			want := says
			if closed := map[string]string{"Discord": "Unable to sign in with this account", "sign-up": "User signup is currently disabled"}[door]; closed != "" {
				want = closed
			}
			rec := open(r.from(host))
			said, _ := url.QueryUnescape(rec.Header().Get("Location"))
			if isSignedIn(rec) || !strings.Contains(said+rec.Body.String(), want) || (rec.Code != http.StatusForbidden && !strings.HasPrefix(said, "/login?error=")) {
				t.Errorf("first %s from host %q: %d %s %s", door, host, rec.Code, said, rec.Body)
			}
			r.wantUsers("first "+door+" from host "+host, "/0")
		}
	}
	if rec := r.browser("d1").portal("contact:2", "colleague@example.test", false); isSignedIn(rec) {
		t.Errorf("a colleague before the owner: %d %s", rec.Code, rec.Body)
	}
	r.wantUsers("a colleague before the owner", "/0")
	if rec := r.browser("d1").portal("contact:1", "owner@example.test", true); !isSignedIn(rec) {
		t.Errorf("the owner: %d %s", rec.Code, rec.Body)
	}
	r.wantUsers("the owner", "superadmin/1")
	if rec := r.browser("d2").sso("first-sub", "first@example.test"); !isSignedIn(rec) {
		t.Errorf("SSO sign-in after set-up: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	r.wantUsers("SSO sign-in after set-up", "superadmin,user/1")
}

func TestTheOwnerSetsUpAContextWhilePortalSignInIsOff(t *testing.T) {
	const off = "turned off for this PatchMon instance"
	r := newSignInRig(t, signInRigOptions{contexts: true, portal: true, link: "off"})
	r.exec(`UPDATE settings SET portal_signin_enabled = false`)
	wantConfig := func(when, want string) {
		t.Helper()
		if got := r.browser("d1").do(http.MethodGet, "/api/v1/auth/portal/config", nil).Body.String(); !strings.Contains(got, want) {
			t.Errorf("%s: %s, want %s", when, got, want)
		}
	}
	refused := func(what string, rec *httptest.ResponseRecorder, says string) {
		t.Helper()
		if rec.Code != http.StatusForbidden || isSignedIn(rec) || !strings.Contains(rec.Body.String(), says) {
			t.Errorf("%s: %d %s", what, rec.Code, rec.Body)
		}
	}
	const start = "/api/v1/auth/portal/login"
	wantConfig("before set-up", `"enabled":true,"setupViaPortal":true`)
	refused("a colleague before set-up", r.browser("d1").portal("contact:2", "colleague@example.test", false), "Unable to sign in with this account")
	r.wantUsers("a colleague before set-up", "/0")
	again, colleague := r.browser("d2"), r.browser("d3")
	waiting, late := again.provider(start), colleague.provider(start)
	const hands = 8
	var owners [hands]*browser
	var states [hands]string
	var answers [hands]*httptest.ResponseRecorder
	for i := range hands {
		owners[i] = r.browser("d1")
		states[i] = owners[i].provider(start)
	}
	var wg sync.WaitGroup
	for i := range hands {
		wg.Go(func() { answers[i] = owners[i].backFromPortal(states[i], "contact:1", "owner@example.test", true) })
	}
	wg.Wait()
	var owner *browser
	for i, rec := range answers {
		if owner == nil && isSignedIn(rec) {
			owner = owners[i]
			continue
		}
		refused("the owner's other hand-offs at the same time", rec, off)
	}
	if owner == nil {
		t.Fatal("no hand-off of the owner signed in")
	}
	r.wantUsers("the owner", "superadmin/1")
	if rec := owner.do(http.MethodGet, "/api/v1/auth/profile", nil); !strings.Contains(rec.Body.String(), `"show_backup_password_reminder":true`) {
		t.Errorf("the owner is not asked to set a password: %s", rec.Body)
	}
	if rec := owner.do(http.MethodPut, "/api/v1/auth/change-password", map[string]any{"newPassword": pathsNew}); rec.Code != http.StatusOK {
		t.Errorf("the owner's first password: %d %s", rec.Code, rec.Body)
	}
	if rec := r.browser("d6").login("owner@example.test", pathsNew); !isSignedIn(rec) {
		t.Errorf("the owner's next sign-in: %d %s", rec.Code, rec.Body)
	}
	refused("a hand-off of the owner that started before set-up", again.backFromPortal(waiting, "contact:1", "owner@example.test", true), off)
	refused("a hand-off of a colleague that started before set-up", colleague.backFromPortal(late, "contact:2", "colleague@example.test", false), off)
	r.wantUsers("hand-offs that started before set-up", "superadmin/1")
	wantConfig("after set-up", `"enabled":false,"setupViaPortal":false`)
	if to, _ := url.QueryUnescape(r.browser("d4").do(http.MethodGet, start, nil).Header().Get("Location")); !strings.Contains(to, off) {
		t.Errorf("a new hand-off after set-up goes to %s", to)
	}
	if rec := owner.do(http.MethodGet, "/api/v1/auth/profile", nil); rec.Code != http.StatusOK {
		t.Errorf("the owner's session: %d %s", rec.Code, rec.Body)
	}
}

func TestSelfHostedWithLocalSignInOff(t *testing.T) {
	t.Setenv("OIDC_DISABLE_LOCAL_AUTH", "true")
	localOff := func(r *signInRig, name string) {
		r.t.Helper()
		for what, rec := range map[string]*httptest.ResponseRecorder{"password": r.browser("d9").login(name, pathsPassword), "sign-up": r.browser("d9").signUp("visitor")} {
			if rec.Code != http.StatusForbidden || isSignedIn(rec) || !strings.Contains(rec.Body.String(), "Local authentication is disabled. Please use SSO.") {
				r.t.Errorf("%s: %d %s", what, rec.Code, rec.Body)
			}
		}
	}
	sso := func(r *signInRig, sub, want string) {
		r.t.Helper()
		if rec := r.browser("d1").sso(sub, sub+"@example.test"); !isSignedIn(rec) || r.value(`SELECT role FROM users WHERE oidc_sub = $1`, sub) != want {
			r.t.Errorf("SSO as %s: %d %s", sub, rec.Code, rec.Header().Get("Location"))
		}
	}
	t.Run("an administrator exists", func(t *testing.T) {
		r := newSignInRig(t, signInRigOptions{link: "off"})
		r.account(account{name: "boss", role: "superadmin", sso: "boss"})
		sso(r, "boss", "superadmin")
		sso(r, "newcomer", "user")
		localOff(r, "boss")
		if rec := r.browser("d9").setupAdmin("second"); rec.Code != http.StatusBadRequest {
			t.Errorf("set-up: %d %s", rec.Code, rec.Body)
		}
		r.wantUsers("an administrator exists", "superadmin,user/0")
	})
	t.Run("an empty database", func(t *testing.T) {
		r := newSignInRig(t, signInRigOptions{link: "off"})
		localOff(r, "nobody")
		sso(r, "first", "superadmin")
		sso(r, "second", "user")
		sso(r, "first", "superadmin")
		r.wantUsers("an empty database", "superadmin,user/1")
	})
}

func TestARegistryWithoutTheHandoffStillNeedsAContext(t *testing.T) {
	for _, door := range []struct {
		name   string
		create func(b *browser) *httptest.ResponseRecorder
		want   string
	}{
		{"set-up", func(b *browser) *httptest.ResponseRecorder { return b.setupAdmin("first") }, "superadmin/1"},
		{"SSO", func(b *browser) *httptest.ResponseRecorder { return b.sso("first-sub", "first@example.test") }, "superadmin/1"},
		{"sign-up", func(b *browser) *httptest.ResponseRecorder { return b.signUp("first") }, "/0"},
		{"Discord", func(b *browser) *httptest.ResponseRecorder { return b.discord("50", "first@example.test") }, "/0"},
	} {
		create := door.create
		t.Run(door.name, func(t *testing.T) {
			r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
			for _, host := range []string{"(none)", ""} {
				if rec := create(r.from(host)); isSignedIn(rec) || rec.Code == http.StatusCreated {
					t.Errorf("host %q: %d %s", host, rec.Code, rec.Body)
				}
				r.wantUsers("host "+host, "/0")
			}
			if rec := create(r.browser("d1")); isSignedIn(rec) != (door.want != "/0") {
				t.Errorf("registered context: %d %s", rec.Code, rec.Body)
			}
			r.wantUsers("registered context", door.want)
		})
	}
}

func TestSelfHostedFirstSetUpIsOpenToTheFirstVisitor(t *testing.T) {
	for _, portal := range []bool{false, true} {
		for _, host := range []string{"(none)", "", "example.com"} {
			for door, create := range map[string]func(b *browser) *httptest.ResponseRecorder{
				"set-up": func(b *browser) *httptest.ResponseRecorder { return b.setupAdmin("first") },
				"SSO":    func(b *browser) *httptest.ResponseRecorder { return b.sso("first-sub", "first@example.test") },
			} {
				t.Run(door+" from "+host, func(t *testing.T) {
					r := newSignInRig(t, signInRigOptions{portal: portal, link: "off"})
					if rec := create(r.from(host)); !isSignedIn(rec) {
						t.Errorf("portal variables %v: %d %s %s", portal, rec.Code, rec.Header().Get("Location"), rec.Body)
					}
					r.wantUsers("first visitor", "superadmin/1")
					if rec := r.from(host).setupAdmin("second"); rec.Code != http.StatusBadRequest {
						t.Errorf("second set-up: %d %s", rec.Code, rec.Body)
					}
				})
			}
		}
	}
}

func TestSignUpSignsTheBrowserIn(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	r.account(account{name: "boss", role: "superadmin"})
	b := r.browser("d1")
	rec := b.signUp("ana")
	if rec.Code != http.StatusCreated || !isSignedIn(rec) {
		t.Fatalf("sign-up: %d %s", rec.Code, rec.Body)
	}
	if rec := b.do(http.MethodGet, "/api/v1/auth/profile", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"username":"ana"`) {
		t.Errorf("the next request: %d %s", rec.Code, rec.Body)
	}
	delete(b.cookies, "token")
	if rec := b.do(http.MethodPost, "/api/v1/auth/refresh", nil); !isSignedIn(rec) {
		t.Errorf("refresh: %d %s", rec.Code, rec.Body)
	}
	if rec := r.browser("d2").signUp("ana"); rec.Code != http.StatusConflict || isSignedIn(rec) {
		t.Errorf("a taken name: %d %s", rec.Code, rec.Body)
	}
}

func TestManagedModeCreatesNoAccountBySignUp(t *testing.T) {
	for name, c := range map[string]struct {
		adminMode string
		contexts  bool
		direct    bool
		open      bool
	}{
		"managed":                  {"on", true, false, false},
		"several contexts":         {"", true, false, false},
		"several contexts, direct": {"", true, true, false},
		"self-hosted":              {"", false, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("ADMIN_MODE", c.adminMode)
			r := newSignInRig(t, signInRigOptions{contexts: c.contexts, link: "off"})
			r.account(account{name: "boss", role: "superadmin"})
			r.account(account{name: "linked", noPassword: true, discord: "77"})
			r.exec(`UPDATE settings SET default_user_role = 'superadmin'`)
			if got := r.value(`SELECT signup_enabled::text FROM settings`); got != "true" {
				t.Fatalf("stored setting %s", got)
			}
			visitor := func(device string) *browser {
				b := r.browser(device)
				if c.direct {
					b.host = ""
				}
				return b
			}
			if rec := visitor("d1").do(http.MethodGet, "/health", nil); rec.Code != http.StatusOK {
				t.Errorf("health check: %d %s", rec.Code, rec.Body)
			}
			for page, field := range map[string]string{"/api/v1/auth/signup-enabled": "signupEnabled", "/api/v1/settings/login-settings": "signup_enabled"} {
				if body := visitor("d1").do(http.MethodGet, page, nil).Body.String(); !strings.Contains(body, fmt.Sprintf(`"%s":%v`, field, c.open)) {
					t.Errorf("%s: %s", page, body)
				}
			}
			want := "superadmin,user/0"
			if c.open {
				want = "superadmin,superadmin,superadmin,user/0"
			}
			if rec := visitor("d1").signUp("ana"); (rec.Code == http.StatusCreated) != c.open || (!c.open && rec.Code != http.StatusForbidden) {
				t.Errorf("sign-up: %d %s", rec.Code, rec.Body)
			}
			if rec := visitor("d2").discord("78", "new@example.test"); isSignedIn(rec) != c.open {
				t.Errorf("a new Discord visitor: %d %s", rec.Code, rec.Header().Get("Location"))
			}
			r.wantUsers("sign-up and Discord", want)
			if rec := visitor("d3").discord("77", "linked@example.test"); !isSignedIn(rec) {
				t.Errorf("a linked Discord user: %d %s", rec.Code, rec.Header().Get("Location"))
			}
			b := visitor("d4")
			if rec := b.login("boss", pathsPassword); !isSignedIn(rec) {
				t.Errorf("password: %d %s", rec.Code, rec.Body)
			}
			if body := b.do(http.MethodGet, "/api/v1/settings/public", nil).Body.String(); !strings.Contains(body, fmt.Sprintf(`"signup_available":%v`, c.open)) {
				t.Errorf("public settings: %s", body)
			}
			if rec := b.do(http.MethodPost, "/api/v1/auth/admin/users", map[string]any{"username": "made", "email": "made@example.test", "password": pathsPassword, "role": "user"}); rec.Code != http.StatusCreated {
				t.Errorf("an account made by an administrator: %d %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestAStoredDefaultRoleMakesNoSuperadminOnAManagedServer(t *testing.T) {
	for name, contexts := range map[string]bool{"managed": true, "self-hosted": false} {
		for _, sync := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, role sync %v", name, sync), func(t *testing.T) {
				r := newSignInRig(t, signInRigOptions{contexts: contexts, link: "off"})
				r.account(account{name: "boss", role: "superadmin"})
				admin := r.browser("d0")
				admin.login("boss", pathsPassword)
				r.ssoFromSettings(t, admin, map[string]any{"oidc_sync_roles": sync, "oidc_auto_create_users": true, "oidc_default_role": "superadmin", "oidc_superadmin_group": "supers"})
				through := "superadmin"
				if contexts {
					through = "user"
				}
				r.account(account{name: "old", role: "superadmin", noPassword: true, sso: "old"})
				r.account(account{name: "plain", role: "readonly", noPassword: true, sso: "plain"})
				unsynced := through
				if !sync {
					unsynced = "readonly"
				}
				for _, c := range []struct{ sub, group, want string }{
					{"new", "staff", through},
					{"new", "staff", through},
					{"chief", "supers", "superadmin"},
					{"old", "staff", "superadmin"},
					{"plain", "staff", unsynced},
				} {
					r.idp.groups = []string{c.group}
					if rec := r.browser("d1").sso(c.sub, c.sub+"@example.test"); !isSignedIn(rec) {
						t.Fatalf("%s: %d %s", c.sub, rec.Code, rec.Header().Get("Location"))
					}
					if got := r.value(`SELECT role FROM users WHERE oidc_sub = $1`, c.sub); got != c.want {
						t.Errorf("%s in %s: %s, want %s", c.sub, c.group, got, c.want)
					}
				}
			})
		}
	}
}

func TestARoleChangeDuringAnSSOSignInStays(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	r.account(account{name: "boss", role: "superadmin"})
	admin := r.browser("d0")
	admin.login("boss", pathsPassword)
	r.ssoFromSettings(t, admin, map[string]any{"oidc_sync_roles": true, "oidc_default_role": "superadmin", "oidc_superadmin_group": "supers"})
	for name, c := range map[string]struct{ role, sql, group, want string }{
		"demoted":              {"superadmin", `UPDATE users SET role = 'user' WHERE id = $1`, "staff", "user"},
		"promoted":             {"user", `UPDATE users SET role = 'superadmin' WHERE id = $1`, "staff", "superadmin"},
		"renamed":              {"superadmin", `UPDATE users SET first_name = 'New' WHERE id = $1`, "staff", "superadmin"},
		"demoted in the group": {"superadmin", `UPDATE users SET role = 'user' WHERE id = $1`, "supers", "superadmin"},
	} {
		t.Run(name, func(t *testing.T) {
			tag := strings.ReplaceAll(name, " ", "")
			a := account{name: tag, role: c.role, noPassword: true, sso: tag}
			id := r.account(a)
			r.idp.groups = []string{c.group}
			rec := r.during(id, c.sql, nil, func() *httptest.ResponseRecorder { return r.browser("d1").sso(a.sso, a.mail()) })
			if got := r.value(`SELECT role FROM users WHERE id = $1`, id); got != c.want {
				t.Errorf("role %s, want %s: %d %s", got, c.want, rec.Code, rec.Header().Get("Location"))
			}
			if rec := r.browser("d2").sso(a.sso, a.mail()); !isSignedIn(rec) || r.value(`SELECT role FROM users WHERE id = $1`, id) != c.want {
				t.Errorf("the next sign-in: %d %s", rec.Code, rec.Header().Get("Location"))
			}
		})
	}
}
