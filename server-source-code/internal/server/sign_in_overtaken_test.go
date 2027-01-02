package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

type pathStart func(r *signInRig, a account) func() *httptest.ResponseRecorder

var pathNeedsTwoFactor = map[string]bool{"2FA code": true, "trusted device": true, "Discord 2FA code": true}

var overtakenPaths = map[string]pathStart{
	"password": func(r *signInRig, a account) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder { return r.browser("d1").login(a.name, pathsPassword) }
	},
	"2FA code": func(r *signInRig, a account) func() *httptest.ResponseRecorder {
		b := r.browser("d1")
		first := b.login(a.name, pathsPassword)
		return func() *httptest.ResponseRecorder { return b.verify(first, r.code(), false) }
	},
	"trusted device": func(r *signInRig, a account) func() *httptest.ResponseRecorder {
		b := r.browser("d1")
		b.verify(b.login(a.name, pathsPassword), r.code(), true)
		return func() *httptest.ResponseRecorder { return b.login(a.name, pathsPassword) }
	},
	"SSO": func(r *signInRig, a account) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder { return r.browser("d1").sso(a.sso, a.mail()) }
	},
	"Discord": func(r *signInRig, a account) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder { return r.browser("d1").discord(a.discord, a.mail()) }
	},
	"Discord 2FA code": func(r *signInRig, a account) func() *httptest.ResponseRecorder {
		b := r.browser("d1")
		b.discord(a.discord, a.mail())
		return func() *httptest.ResponseRecorder { return b.verifyDiscord(r.code(), false) }
	},
	"portal": func(r *signInRig, a account) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder { return r.browser("d1").portal(a.portal, a.mail(), false) }
	},
}

// A sign-in that was checked before a change gets no session after it.
func TestNoSignInOutlivesAChange(t *testing.T) {
	changes := map[string]string{
		"password": `password_hash = 'x'`, "2FA": `tfa_enabled = NOT tfa_enabled`, "deactivated": `is_active = false`,
		"SSO": `oidc_sub = oidc_sub||'-other'`, "Discord": `discord_id = discord_id||'0'`, "portal": `portal_subject = portal_subject||'0'`,
	}
	for name, o := range map[string]signInRigOptions{"contexts": {contexts: true, link: "off", portal: true}, "self-hosted": {link: "off"}} {
		r := newSignInRig(t, o)
		n := 0
		for path, start := range overtakenPaths {
			if path == "portal" && !o.portal {
				continue
			}
			for what, change := range changes {
				n++
				tag := string(rune('a'+n/26)) + string(rune('a'+n%26))
				t.Run(name+", "+path+", "+what+" changed", func(t *testing.T) {
					a := account{name: "over" + tag, sso: "sub-" + tag, discord: "9" + tag, portal: "contact:" + tag, twoFactor: pathNeedsTwoFactor[path]}
					id := r.account(a)
					signIn := start(r, a)
					r.exec(`UPDATE user_sessions SET is_revoked = true WHERE user_id = $1`, id)
					if rec := r.midway(id, `UPDATE users SET `+change+` WHERE id = $1`, nil, signIn); isSignedIn(rec) || r.live(id) != "0" {
						t.Errorf("%d %s, %s live sessions", rec.Code, rec.Body, r.live(id))
					}
				})
			}
		}
	}
}

func TestATwoFactorTicketEndsWithTheSignInItCameFrom(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off", portal: true})
	r.account(account{name: "boss", role: "superadmin"})
	admin := r.browser("d0")
	admin.login("boss", pathsPassword)
	post := func(path string, body map[string]any) func(string) *httptest.ResponseRecorder {
		return func(id string) *httptest.ResponseRecorder {
			return admin.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/"+path, body)
		}
	}
	for name, tc := range map[string]struct {
		portal bool
		change func(id string) *httptest.ResponseRecorder
	}{
		"password reset": {false, post("reset-password", map[string]any{"newPassword": pathsNew})},
		"2FA reset":      {false, post("reset-tfa", map[string]any{"password": pathsPassword})},
		"deactivated": {false, func(id string) *httptest.ResponseRecorder {
			return admin.do(http.MethodPut, "/api/v1/auth/admin/users/"+id, map[string]any{"is_active": false})
		}},
		"portal, reset":     {true, post("reset-password", map[string]any{"newPassword": pathsNew})},
		"portal, unlinked":  {true, post("unlink-portal", nil)},
		"nothing":           {false, nil},
		"portal, no change": {true, nil},
	} {
		t.Run(name, func(t *testing.T) {
			tag := string(rune('a' + len(r.value(`SELECT string_agg('x', '') FROM users`))))
			a := account{name: "ticket" + tag, twoFactor: true, portal: "contact:t" + tag}
			id := r.account(a)
			b := r.browser("d1")
			var first *httptest.ResponseRecorder
			if tc.portal {
				first = b.portal(a.portal, a.mail(), false)
			} else {
				first = b.login(a.name, pathsPassword)
			}
			if tc.change != nil {
				if rec := tc.change(id); rec.Code != http.StatusOK {
					t.Fatalf("%d %s", rec.Code, rec.Body)
				}
			}
			rec := b.verify(first, r.code(), false)
			if want := tc.change == nil; isSignedIn(rec) != want || (r.live(id) != "0") != want {
				t.Errorf("signed in %v: %d %s, %s live sessions", isSignedIn(rec), rec.Code, rec.Body, r.live(id))
			}
			if tc.change != nil && rec.Code != http.StatusUnauthorized {
				t.Errorf("status %d", rec.Code)
			}
		})
	}
}
