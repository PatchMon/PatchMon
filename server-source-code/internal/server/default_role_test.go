package server

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

var blankValues = []any{" ", "", "\t", "\u00a0", nil}

func (r *signInRig) settingsOnly() *browser {
	r.t.Helper()
	r.exec(`INSERT INTO role_permissions (id, role, can_manage_settings, updated_at) VALUES ($1, 'settings_only', true, NOW())`, uuid.NewString())
	_, b := r.signedIn(account{name: "clerk", role: "settings_only"})
	return b
}

func TestABlankValueKeepsTheDefaultUserRole(t *testing.T) {
	t.Setenv("DEFAULT_USER_ROLE", "host_manager")
	r := newSignInRig(t, signInRigOptions{link: "off"})
	_, boss := r.signedIn(account{name: "boss", role: "superadmin"})
	callers := map[string]*browser{"settings only": r.settingsOnly(), "superadmin": boss}
	signUps := 0
	signUp := func(want string) {
		r.t.Helper()
		signUps++
		name := fmt.Sprintf("new%d", signUps)
		body := map[string]any{"firstName": "A", "lastName": "B", "username": name, "email": name + "@example.test", "password": pathsPassword}
		if rec := r.browser("n").do(http.MethodPost, "/api/v1/auth/signup", body); rec.Code != http.StatusCreated {
			r.t.Fatalf("sign-up: %d %s", rec.Code, rec.Body)
		}
		if got := r.value(`SELECT role FROM users WHERE username = $1`, name); got != want {
			r.t.Errorf("sign-up gave %q, want %q", got, want)
		}
	}
	r.exec(`UPDATE settings SET default_user_role = ''`)
	signUp("host_manager")
	for _, w := range []struct {
		method, path, field string
		want                int
	}{
		{http.MethodPut, "/api/v1/settings", "default_user_role", http.StatusOK},
		{http.MethodPatch, "/api/v1/settings", "defaultUserRole", http.StatusOK},
		{http.MethodPatch, "/api/v1/settings/environment/DEFAULT_USER_ROLE", "value", http.StatusBadRequest},
	} {
		for caller, b := range callers {
			for _, v := range blankValues {
				t.Run(fmt.Sprintf("%s %s %s %#v, %s", w.method, w.path, w.field, v, caller), func(t *testing.T) {
					r.t = t
					r.exec(`UPDATE settings SET default_user_role = 'readonly', update_interval = 60`)
					rec := b.do(w.method, w.path, map[string]any{w.field: v, "update_interval": 45})
					if rec.Code != w.want {
						t.Errorf("%d %s, want %d", rec.Code, rec.Body, w.want)
					}
					if got := r.value(`SELECT default_user_role FROM settings`); got != "readonly" {
						t.Errorf("the default role became %q", got)
					}
					if got := r.value(`SELECT update_interval::text FROM settings`); w.want == http.StatusOK && got != "45" {
						t.Errorf("the rest of the change was not saved: update_interval %s", got)
					}
					signUp("readonly")
				})
			}
		}
	}
}

func TestABlankValueKeepsTheOidcDefaultRole(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	_, boss := r.signedIn(account{name: "boss", role: "superadmin"})
	callers := map[string]*browser{"settings only": r.settingsOnly(), "superadmin": boss}
	r.ssoFromSettings(t, boss, map[string]any{"oidc_sync_roles": true, "oidc_auto_create_users": true, "oidc_default_role": "readonly"})
	signIns := 0
	for caller, b := range callers {
		for _, field := range []string{"oidc_default_role", "oidcDefaultRole"} {
			for _, v := range blankValues {
				t.Run(fmt.Sprintf("%s %#v, %s", field, v, caller), func(t *testing.T) {
					r.t = t
					r.exec(`UPDATE settings SET oidc_default_role = 'readonly', oidc_button_text = 'old'`)
					rec := b.do(http.MethodPut, "/api/v1/auth/oidc/settings", map[string]any{field: v, "oidc_button_text": "new"})
					if rec.Code != http.StatusOK {
						t.Errorf("%d %s", rec.Code, rec.Body)
					}
					if got := r.value(`SELECT oidc_default_role||':'||oidc_button_text FROM settings`); got != "readonly:new" {
						t.Errorf("stored %q", got)
					}
					signIns++
					sub := fmt.Sprintf("sub%d", signIns)
					if rec := r.browser("n").sso(sub, sub+"@example.test"); !isSignedIn(rec) {
						t.Fatalf("SSO: %d %s", rec.Code, rec.Header().Get("Location"))
					}
					if got := r.value(`SELECT role FROM users WHERE oidc_sub = $1`, sub); got != "readonly" {
						t.Errorf("SSO gave %q", got)
					}
				})
			}
		}
	}
}

func TestImportingABlankOidcDefaultRoleStoresTheRoleInUse(t *testing.T) {
	t.Setenv("OIDC_DEFAULT_ROLE", " ")
	r := newSignInRig(t, signInRigOptions{link: "off"})
	_, boss := r.signedIn(account{name: "boss", role: "superadmin"})
	clerk := r.settingsOnly()
	r.exec(`INSERT INTO role_permissions (id, role, can_manage_settings, can_manage_superusers, updated_at) VALUES ($1, 'sso_only', true, true, NOW())`, uuid.NewString())
	_, sso := r.signedIn(account{name: "sso", role: "sso_only"})
	if rec := r.browser("n").sso("in-use", "in-use@example.test"); !isSignedIn(rec) || r.value(`SELECT role FROM users WHERE oidc_sub = 'in-use'`) != "user" {
		t.Fatalf("SSO before the import: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	for _, c := range []struct {
		name   string
		b      *browser
		code   int
		stored string
	}{
		{"settings only", clerk, http.StatusForbidden, "readonly"},
		{"may change SSO but not grant user", sso, http.StatusForbidden, "readonly"},
		{"superadmin", boss, http.StatusOK, "user"},
	} {
		r.exec(`UPDATE settings SET oidc_default_role = 'readonly'`)
		if rec := c.b.do(http.MethodPost, "/api/v1/auth/oidc/settings/import-from-env", nil); rec.Code != c.code {
			t.Errorf("%s: %d %s, want %d", c.name, rec.Code, rec.Body, c.code)
		}
		if got := r.value(`SELECT oidc_default_role FROM settings`); got != c.stored {
			t.Errorf("%s: stored %q, want %q", c.name, got, c.stored)
		}
	}
}

func TestTurningOnSignUpNeedsTheRightToGrantItsRole(t *testing.T) {
	t.Setenv("DEFAULT_USER_ROLE", "")
	r := newSignInRig(t, signInRigOptions{link: "off"})
	r.exec(`UPDATE role_permissions SET can_manage_settings = true WHERE role = 'readonly'`)
	clerk := r.settingsOnly()
	_, viewer := r.signedIn(account{name: "viewer", role: "readonly"})
	_, admin := r.signedIn(account{name: "adam", role: "admin"})
	_, boss := r.signedIn(account{name: "boss", role: "superadmin"})
	on := map[string]any{"signup_enabled": true}
	for _, c := range []struct {
		name, env, stored string
		was               bool
		b                 *browser
		body              map[string]any
		refused           string
		want              string
	}{
		{"stored admin, settings only", "", "admin", false, clerk, on, "admin", "off admin"},
		{"stored admin, admin", "", "admin", false, admin, map[string]any{"signupEnabled": true, "defaultUserRole": "admin"}, "admin", "off admin"},
		{"stored admin, blank role sent", "", "admin", false, clerk, map[string]any{"signup_enabled": true, "default_user_role": " "}, "admin", "off admin"},
		{"stored admin, superadmin", "", "admin", false, boss, on, "", "on admin"},
		{"stored admin, another role sent", "", "admin", false, clerk, map[string]any{"signup_enabled": true, "default_user_role": "settings_only"}, "", "on settings_only"},
		{"environment admin, settings only", "admin", "", false, clerk, on, "admin", "off "},
		{"environment admin, admin", "admin", "", false, admin, on, "admin", "off "},
		{"environment admin, stored readonly", "admin", "readonly", false, viewer, on, "", "on readonly"},
		{"environment readonly, Discord gives user", "readonly", "", false, viewer, on, "user", "off "},
		{"nothing set, admin", "", "", false, admin, on, "", "on "},
		{"stored readonly, may grant it", "", "readonly", false, viewer, on, "", "on readonly"},
		{"stored readonly, settings only", "", "readonly", false, clerk, on, "readonly", "off readonly"},
		{"already on, another field", "", "admin", true, clerk, map[string]any{"auto_update": true}, "", "on admin"},
		{"already on, sent again", "", "admin", true, clerk, map[string]any{"signupEnabled": true, "defaultUserRole": "admin"}, "", "on admin"},
		{"turning it off", "", "admin", true, clerk, map[string]any{"signup_enabled": false}, "", "off admin"},
		{"off, another field", "", "admin", false, clerk, map[string]any{"auto_update": true}, "", "off admin"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r.t = t
			t.Setenv("DEFAULT_USER_ROLE", c.env)
			r.exec(`UPDATE settings SET default_user_role = $1, signup_enabled = $2`, c.stored, c.was)
			rec := c.b.do(http.MethodPut, "/api/v1/settings", c.body)
			if c.refused == "" && rec.Code != http.StatusOK {
				t.Errorf("%d %s", rec.Code, rec.Body)
			}
			if c.refused != "" {
				if got := jsonField(t, rec, "error"); rec.Code != http.StatusForbidden || got != "You cannot turn on sign-up, because new accounts would get a role you are not allowed to grant: "+c.refused {
					t.Errorf("%d %s", rec.Code, got)
				}
			}
			if got := r.value(`SELECT CASE WHEN signup_enabled THEN 'on ' ELSE 'off ' END || default_user_role FROM settings`); got != c.want {
				t.Errorf("now %q, want %q", got, c.want)
			}
		})
	}
}
