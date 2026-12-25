package server

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAColleaguesFirstSSOSignInNeverLandsInAnotherAccount(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	r.account(account{name: "boss", role: "superadmin"})
	const colleague = "ceo@example.test"
	person := func(name, mail string) map[string]any {
		return map[string]any{"firstName": "A", "lastName": "B", "username": name, "email": mail, "password": pathsPassword}
	}
	for origin, make := range map[string]func(t *testing.T) string{
		"changed their own email": func(t *testing.T) string {
			id := r.account(account{name: "mallory"})
			b := r.browser("m")
			b.login("mallory", pathsPassword)
			if rec := b.do(http.MethodPut, "/api/v1/auth/profile", map[string]any{"email": colleague}); rec.Code != http.StatusOK {
				t.Fatalf("profile: %d %s", rec.Code, rec.Body)
			}
			return id
		},
		"signed up with it": func(t *testing.T) string {
			if rec := r.browser("m").do(http.MethodPost, "/api/v1/auth/signup", person("mallory", colleague)); rec.Code != http.StatusCreated {
				t.Fatalf("sign-up: %d %s", rec.Code, rec.Body)
			}
			return r.idOf("mallory")
		},
		"created by a user manager": func(t *testing.T) string {
			b := r.browser("m")
			b.login("boss", pathsPassword)
			body := map[string]any{"username": "mallory", "email": colleague, "password": pathsPassword, "role": "user"}
			if rec := b.do(http.MethodPost, "/api/v1/auth/admin/users", body); rec.Code != http.StatusCreated {
				t.Fatalf("create: %d %s", rec.Code, rec.Body)
			}
			return r.idOf("mallory")
		},
	} {
		for _, on := range []bool{false, true} {
			name := origin + ", settings off"
			if on {
				name = origin + ", settings on"
			}
			t.Run(name, func(t *testing.T) {
				r.t = t
				r.next()
				r.exec(`DELETE FROM users WHERE username = 'mallory' OR LOWER(email) = $1`, colleague)
				r.exec(`UPDATE settings SET oidc_enabled = true, oidc_issuer_url = $1, oidc_client_id = 'patchmon', oidc_client_secret = discord_client_secret, oidc_enforce_https = false,
					oidc_redirect_uri = $2, oidc_sync_roles = $3, oidc_auto_create_users = $3, oidc_trust_unverified_email = $3, oidc_default_role = 'readonly'`,
					r.idp.srv.URL, "https://"+pathsHost+"/api/v1/auth/oidc/callback", on)
				id := make(t)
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

func TestTheRelinkWindowNeedsAnEmailTheProviderVerified(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	r.account(account{name: "boss", role: "superadmin"})
	id := r.account(account{name: "mallory", sso: "mallory-sub"})
	if rec := r.browser("m").sso("mallory-sub", "mallory@example.test"); !isSignedIn(rec) {
		t.Fatalf("SSO: %d", rec.Code)
	}
	admin := r.browser("d0")
	admin.login("boss", pathsPassword)
	if rec := admin.do(http.MethodPut, "/api/v1/auth/admin/users/"+id, map[string]any{"email": "ceo@example.test"}); rec.Code != http.StatusOK {
		t.Fatalf("email edit: %d %s", rec.Code, rec.Body)
	}
	if rec := admin.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/unlink-oidc", nil); rec.Code != http.StatusOK {
		t.Fatalf("unlink: %d %s", rec.Code, rec.Body)
	}
	rec := r.browser("c").sso("ceo-sub", "ceo@example.test")
	if isSignedIn(rec) || rec.Header().Get("Location") != "/login/connect-sso" {
		t.Errorf("the colleague: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if sub := r.value(`SELECT oidc_sub FROM users WHERE id = $1`, id); sub != "" {
		t.Errorf("linked to %s", sub)
	}
}

func TestDiscordNeverAdoptsAnAccountMadeBySSO(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	r.account(account{name: "boss", role: "superadmin"})
	if rec := r.browser("d1").sso("sub-1", "staff@example.test"); !isSignedIn(rec) {
		t.Fatalf("SSO: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	id := r.value(`SELECT id FROM users WHERE oidc_sub = 'sub-1'`)
	refused := func(when string) {
		t.Helper()
		rec := r.browser("d2").discord("66", "staff@example.test")
		if isSignedIn(rec) || !strings.HasPrefix(rec.Header().Get("Location"), "/login?error=") || r.discordOf(id) != "" {
			t.Errorf("%s: %d %s, linked %q", when, rec.Code, rec.Header().Get("Location"), r.discordOf(id))
		}
	}
	refused("linked to SSO")
	admin := r.browser("d0")
	admin.login("boss", pathsPassword)
	if rec := admin.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/unlink-oidc", nil); rec.Code != http.StatusOK {
		t.Fatalf("unlink: %d %s", rec.Code, rec.Body)
	}
	refused("unlinked")
	r.exec(`UPDATE users SET oidc_relink_allowed_until = $2 WHERE id = $1`, id, time.Now().UTC().Add(-time.Hour))
	refused("unlinked for more than a day")
	r.exec(`UPDATE users SET oidc_relink_allowed_until = NULL, oidc_relink_email = NULL WHERE id = $1`, id)
	refused("without a trace of the unlink")
}
