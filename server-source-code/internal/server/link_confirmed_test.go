package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAConfirmedLinkNeedsWhatWasConfirmed(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off", portal: true})
	reset := bcryptHash(t, pathsNew, 12)
	n := 0
	for way, offer := range map[string]func(b *browser, a account, tag string) *httptest.ResponseRecorder{
		"SSO": func(b *browser, a account, tag string) *httptest.ResponseRecorder { return b.sso("sub-"+tag, a.mail()) },
		"portal": func(b *browser, a account, tag string) *httptest.ResponseRecorder {
			return b.portal("contact:"+tag, a.mail(), false)
		},
	} {
		linked := map[string]string{"SSO": `SELECT oidc_sub FROM users WHERE id = $1`, "portal": `SELECT portal_subject FROM users WHERE id = $1`}[way]
		for name, tc := range map[string]struct {
			sql  string
			args []any
			ok   bool
		}{
			"password reset": {`UPDATE users SET password_hash = $2 WHERE id = $1`, []any{reset}, false},
			"2FA turned on":  {`UPDATE users SET tfa_enabled = true, tfa_secret = 's' WHERE id = $1`, nil, false},
			"deactivated":    {`UPDATE users SET is_active = false WHERE id = $1`, nil, false},
			"email changed":  {`UPDATE users SET email = 'moved-'||email WHERE id = $1`, nil, false},
			"name changed":   {`UPDATE users SET first_name = 'New' WHERE id = $1`, nil, true},
		} {
			n++
			tag := string(rune('a' + n))
			t.Run(way+", "+name, func(t *testing.T) {
				a := account{name: "linker" + tag}
				id, b := r.account(a), r.browser("d1")
				if rec := offer(b, a, tag); isSignedIn(rec) {
					t.Fatalf("signed in without the owner: %d %s", rec.Code, rec.Body)
				}
				confirm := func(password string) *httptest.ResponseRecorder {
					return b.do(http.MethodPost, "/api/v1/auth/oidc/link", map[string]any{"password": password})
				}
				rec := r.midway(id, tc.sql, tc.args, func() *httptest.ResponseRecorder { return confirm(pathsPassword) })
				if got := r.value(linked, id); isSignedIn(rec) != tc.ok || (got != "") != tc.ok || (r.live(id) != "0") != tc.ok {
					t.Errorf("%d %s, linked %q, %s live sessions", rec.Code, rec.Body, got, r.live(id))
				}
				if !tc.ok && rec.Code != http.StatusConflict {
					t.Errorf("status %d", rec.Code)
				}
				if name != "password reset" {
					return
				}
				b = r.browser("d2")
				offer(b, a, tag)
				if rec := confirm(pathsNew); !isSignedIn(rec) || r.value(linked, id) == "" {
					t.Errorf("starting again with the new password: %d %s", rec.Code, rec.Body)
				}
			})
		}
	}
}
