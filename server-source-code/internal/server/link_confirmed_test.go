package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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

func TestALinkThatCannotBeSavedIsAnErrorNotAConflict(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off", portal: true})
	confirm := func(b *browser) *httptest.ResponseRecorder {
		return b.do(http.MethodPost, "/api/v1/auth/oidc/link", map[string]any{"password": pathsPassword})
	}
	refusals := func(id string) string {
		return r.value(`SELECT COUNT(*)::text FROM audit_logs WHERE target_user_id = $1 AND NOT success AND details LIKE '%account_changed%'`, id)
	}
	for way, offer := range map[string]func(b *browser, a account) *httptest.ResponseRecorder{
		"SSO": func(b *browser, a account) *httptest.ResponseRecorder { return b.sso("sub-"+a.name, a.mail()) },
		"portal": func(b *browser, a account) *httptest.ResponseRecorder {
			return b.portal("contact:"+a.name, a.mail(), false)
		},
	} {
		t.Run(way, func(t *testing.T) {
			a := account{name: "broken" + strings.ToLower(way)}
			id, b := r.account(a), r.browser("d1")
			offer(b, a)
			r.exec(`ALTER TABLE users ADD CONSTRAINT no_links CHECK (oidc_sub IS NULL AND portal_subject IS NULL) NOT VALID`)
			rec := confirm(b)
			r.exec(`ALTER TABLE users DROP CONSTRAINT no_links`)
			time.Sleep(300 * time.Millisecond)
			if rec.Code != http.StatusInternalServerError || isSignedIn(rec) || r.live(id) != "0" || refusals(id) != "0" {
				t.Errorf("%d %s, %s live sessions, %s refusals", rec.Code, rec.Body, r.live(id), refusals(id))
			}
			offer(b, a)
			if rec := confirm(b); !isSignedIn(rec) {
				t.Errorf("starting again: %d %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestAnIdentityTakenWhileConfirmingIsAConflict(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off", portal: true})
	r.account(account{name: "holder"})
	for way, tc := range map[string]struct {
		offer func(b *browser, a account) *httptest.ResponseRecorder
		take  string
	}{
		"SSO": {func(b *browser, a account) *httptest.ResponseRecorder { return b.sso("sub-taken", a.mail()) },
			`UPDATE users SET oidc_sub = 'sub-taken' WHERE username = 'holder' AND id <> $1`},
		"portal": {func(b *browser, a account) *httptest.ResponseRecorder {
			return b.portal("contact:taken", a.mail(), false)
		},
			`UPDATE users SET portal_subject = 'contact:taken' WHERE username = 'holder' AND id <> $1`},
	} {
		t.Run(way, func(t *testing.T) {
			a := account{name: "late" + strings.ToLower(way)}
			id, b := r.account(a), r.browser("d1")
			tc.offer(b, a)
			rec := r.during(id, tc.take, nil, func() *httptest.ResponseRecorder {
				return b.do(http.MethodPost, "/api/v1/auth/oidc/link", map[string]any{"password": pathsPassword})
			})
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "another PatchMon account") || r.live(id) != "0" {
				t.Errorf("%d %s, %s live sessions", rec.Code, rec.Body, r.live(id))
			}
		})
	}
}

// Signing in takes the lock on the administrators between linking and making the session, so holding it leaves room for a change there.
func TestASessionRefusedAfterLinkingAsksToSignInAgain(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off", portal: true})
	const adminSet = `SELECT pg_advisory_xact_lock(7262616101) WHERE $1::text <> ''`
	confirm := func(b *browser) *httptest.ResponseRecorder {
		return b.do(http.MethodPost, "/api/v1/auth/oidc/link", map[string]any{"password": pathsPassword})
	}
	for name, tc := range map[string]struct {
		a     account
		start func(b *browser, a account) func() *httptest.ResponseRecorder
	}{
		"SSO link confirmed": {account{name: "aone"}, func(b *browser, a account) func() *httptest.ResponseRecorder {
			b.sso("sub-one", a.mail())
			return func() *httptest.ResponseRecorder { return confirm(b) }
		}},
		"portal link confirmed": {account{name: "atwo"}, func(b *browser, a account) func() *httptest.ResponseRecorder {
			b.portal("contact:two", a.mail(), false)
			return func() *httptest.ResponseRecorder { return confirm(b) }
		}},
		"portal": {account{name: "athree", portal: "contact:three"}, func(b *browser, a account) func() *httptest.ResponseRecorder {
			return func() *httptest.ResponseRecorder { return b.portal(a.portal, a.mail(), false) }
		}},
	} {
		t.Run(name, func(t *testing.T) {
			id, b := r.account(tc.a), r.browser("d1")
			rec := r.holding(adminSet, id, `UPDATE users SET password_hash = 'reset' WHERE id = $1`, nil, tc.start(b, tc.a))
			if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Your sign-in details changed. Please sign in again") || isSignedIn(rec) || r.live(id) != "0" {
				t.Errorf("%d %s, %s live sessions", rec.Code, rec.Body, r.live(id))
			}
		})
	}
}
