package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

const newCodesPath = "/api/v1/tfa/regenerate-backup-codes"

func codesIn(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	var out struct {
		Codes []string `json:"backupCodes"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusOK || len(out.Codes) == 0 {
		t.Fatalf("no codes: %d %s", rec.Code, rec.Body)
	}
	return out.Codes
}

func (b *browser) wantNewCodesRefused(id string, status int, code string, body any) {
	b.r.t.Helper()
	const stored = `SELECT tfa_backup_codes FROM users WHERE id = $1`
	before := b.r.value(stored, id)
	rec := b.do(http.MethodPost, newCodesPath, body)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != status || out["code"] != code || out["backupCodes"] != nil {
		b.r.t.Errorf("%v: %d %s, want %d %s", body, rec.Code, rec.Body, status, code)
	}
	if b.r.value(stored, id) != before {
		b.r.t.Errorf("%v: the stored codes changed", body)
	}
}

func TestNewBackupCodesNeedThePasswordOrACode(t *testing.T) {
	t.Setenv("PASSWORD_RATE_LIMIT_MAX", "1000")
	for name, contexts := range map[string]bool{"contexts": true, "self-hosted": false} {
		t.Run(name, func(t *testing.T) {
			r := newSignInRig(t, signInRigOptions{contexts: contexts, link: "off"})
			t.Run("password", func(t *testing.T) {
				r.t = t
				id, b := r.signedIn(account{name: "both", twoFactor: true})
				b.wantNewCodesRefused(id, http.StatusBadRequest, "password_required", nil)
				b.wantNewCodesRefused(id, http.StatusBadRequest, "password_required", map[string]any{"password": " "})
				b.wantNewCodesRefused(id, http.StatusBadRequest, "password_required", map[string]any{"token": r.code()})
				b.wantNewCodesRefused(id, http.StatusUnauthorized, "invalid_password", map[string]any{"password": "guess", "token": r.code()})
				old := codesIn(t, b.do(http.MethodPost, newCodesPath, map[string]any{"password": pathsPassword}))
				codes := codesIn(t, b.do(http.MethodPost, newCodesPath, map[string]any{"password": pathsPassword}))
				other := r.browser("d2")
				if rec := other.verify(other.login("both", pathsPassword), old[0], false); isSignedIn(rec) {
					t.Errorf("an old backup code: %d %s", rec.Code, rec.Body)
				}
				if rec := other.verify(other.login("both", pathsPassword), codes[0], false); !isSignedIn(rec) {
					t.Errorf("a new backup code: %d %s", rec.Code, rec.Body)
				}
			})
			t.Run("wrong passwords lock", func(t *testing.T) {
				r.t = t
				id, b := r.signedIn(account{name: "guess", twoFactor: true})
				for range 4 {
					b.wantNewCodesRefused(id, http.StatusUnauthorized, "invalid_password", map[string]any{"password": "guess"})
				}
				b.wantNewCodesRefused(id, http.StatusTooManyRequests, "password_locked", map[string]any{"password": "guess"})
				b.wantNewCodesRefused(id, http.StatusTooManyRequests, "password_locked", map[string]any{"password": pathsPassword})
				if rec := r.browser("d2").login("guess", pathsPassword); rec.Code != http.StatusOK {
					t.Errorf("the owner's sign-in: %d %s", rec.Code, rec.Body)
				}
			})
			t.Run("no password", func(t *testing.T) {
				r.t = t
				id := r.account(account{name: "codeonly", noPassword: true, twoFactor: true, discord: "70"})
				b := r.browser("d1")
				b.discord("70", "codeonly@example.test")
				if rec := b.verifyDiscord(r.code(), false); !isSignedIn(rec) {
					t.Fatalf("sign-in: %d %s", rec.Code, rec.Body)
				}
				b.wantNewCodesRefused(id, http.StatusBadRequest, "tfa_required", nil)
				b.wantNewCodesRefused(id, http.StatusBadRequest, "tfa_required", map[string]any{"password": pathsPassword})
				b.wantNewCodesRefused(id, http.StatusBadRequest, "invalid_tfa_code", map[string]any{"token": "000000"})
				codes := codesIn(t, b.do(http.MethodPost, newCodesPath, map[string]any{"token": pathsBackup}))
				b.wantNewCodesRefused(id, http.StatusBadRequest, "invalid_tfa_code", map[string]any{"token": pathsBackup})
				codesIn(t, b.do(http.MethodPost, newCodesPath, map[string]any{"token": codes[0]}))
				b.wantNewCodesRefused(id, http.StatusBadRequest, "invalid_tfa_code", map[string]any{"token": codes[0]})
			})
		})
	}
}

func TestASessionAloneAddsNoWayIn(t *testing.T) {
	t.Setenv("PASSWORD_RATE_LIMIT_MAX", "1000")
	r := newSignInRig(t, signInRigOptions{contexts: true, portal: true, link: "off"})
	r.discord.as("77", "elsewhere@example.test")

	t.Run("2FA and a password", func(t *testing.T) {
		r.t = t
		id, b := r.signedIn(account{name: "both", twoFactor: true})
		b.wantNewCodesRefused(id, http.StatusBadRequest, "password_required", nil)
		b.wantCode(http.StatusBadRequest, "password_required", map[string]any{"token": r.code()})
		if got := r.discordOf(id); got != "" {
			t.Errorf("linked %q", got)
		}
	})
	t.Run("a password, 2FA turned on with the session", func(t *testing.T) {
		r.t = t
		id, b := r.signedIn(account{name: "plain"})
		secret := jsonField(t, b.do(http.MethodGet, "/api/v1/tfa/setup", nil), "secret")
		code, err := totp.GenerateCode(secret, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		codes := codesIn(t, b.do(http.MethodPost, "/api/v1/tfa/verify-setup", map[string]any{"token": code}))
		b.wantCode(http.StatusBadRequest, "password_required", map[string]any{"token": codes[0]})
		b.wantCode(http.StatusBadRequest, "invalid_password", map[string]any{"token": codes[0], "currentPassword": "guess"})
		if to := b.backFromDiscord(b.startLink(map[string]any{"token": codes[0], "currentPassword": pathsPassword})); to != discordLinkedPage || r.discordOf(id) != "77" {
			t.Errorf("the owner, with a code that a wrong password had not used up: %s, linked %q", to, r.discordOf(id))
		}
	})
	t.Run("a portal account with 2FA", func(t *testing.T) {
		r.t = t
		id := r.account(account{name: "portal", noPassword: true, twoFactor: true, portal: "contact:9"})
		b := r.browser("d1")
		if rec := b.verify(b.portal("contact:9", "portal@example.test", false), r.code(), false); !isSignedIn(rec) {
			t.Fatalf("sign-in: %d %s", rec.Code, rec.Body)
		}
		b.wantNewCodesRefused(id, http.StatusBadRequest, "tfa_required", nil)
		if rec := b.do(http.MethodPut, "/api/v1/auth/change-password", map[string]any{"newPassword": pathsNew}); rec.Code != http.StatusBadRequest || r.value(`SELECT password_hash FROM users WHERE id = $1`, id) != "" {
			t.Errorf("first password without a code: %d %s", rec.Code, rec.Body)
		}
	})
}

func TestTheAdminResetIsNotForYourOwnPassword(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, portal: true, link: "off"})
	for _, a := range []account{
		{name: "boss", role: "superadmin"},
		{name: "adam", role: "admin"},
		{name: "ssoadmin", role: "admin", noPassword: true, sso: "sso-admin"},
	} {
		id, b := r.signedIn(a)
		const now = `SELECT COALESCE(password_hash, '') FROM users WHERE id = $1`
		before := r.value(now, id)
		rec := b.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/reset-password", map[string]any{"newPassword": pathsNew})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Use My Profile") || r.value(now, id) != before || r.live(id) != "1" {
			t.Errorf("%s, own account: %d %s, %s live sessions", a.name, rec.Code, rec.Body, r.live(id))
		}
		other := r.account(account{name: "of" + a.name})
		if rec := b.do(http.MethodPost, "/api/v1/auth/admin/users/"+other+"/reset-password", map[string]any{"newPassword": pathsNew}); rec.Code != http.StatusOK {
			t.Errorf("%s, somebody else: %d %s", a.name, rec.Code, rec.Body)
		}
		if rec := r.browser("d5").login("of"+a.name, pathsNew); !isSignedIn(rec) {
			t.Errorf("%s, sign-in with the new password: %d %s", a.name, rec.Code, rec.Body)
		}
	}
}

func TestConfirmingAnActionNeverLocksTheSignIn(t *testing.T) {
	t.Setenv("PASSWORD_RATE_LIMIT_MAX", "1000")
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	t.Run("wrong codes for new backup codes", func(t *testing.T) {
		r.t = t
		id := r.account(account{name: "codeonly", noPassword: true, twoFactor: true, discord: "70"})
		b := r.browser("d1")
		b.discord("70", "codeonly@example.test")
		if rec := b.verifyDiscord(pathsBackup, false); !isSignedIn(rec) {
			t.Fatalf("sign-in: %d %s", rec.Code, rec.Body)
		}
		for range 4 {
			b.wantNewCodesRefused(id, http.StatusBadRequest, "invalid_tfa_code", map[string]any{"token": "000000"})
		}
		b.wantNewCodesRefused(id, http.StatusTooManyRequests, "rate_limited", map[string]any{"token": "000000"})
		b.wantNewCodesRefused(id, http.StatusTooManyRequests, "rate_limited", map[string]any{"token": r.code()})
		owner := r.browser("d2")
		owner.discord("70", "codeonly@example.test")
		if rec := owner.verifyDiscord(r.code(), false); !isSignedIn(rec) {
			t.Errorf("the owner's sign-in: %d %s", rec.Code, rec.Body)
		}
	})
	t.Run("wrong codes for a first password", func(t *testing.T) {
		r.t = t
		r.account(account{name: "firstpw", role: "admin", noPassword: true, twoFactor: true, discord: "71"})
		b := r.browser("d1")
		b.discord("71", "firstpw@example.test")
		if rec := b.verifyDiscord(pathsBackup, false); !isSignedIn(rec) {
			t.Fatalf("sign-in: %d %s", rec.Code, rec.Body)
		}
		for n := 1; n <= 6; n++ {
			want := http.StatusBadRequest
			if n > 4 {
				want = http.StatusTooManyRequests
			}
			if rec := b.do(http.MethodPut, "/api/v1/auth/change-password", map[string]any{"newPassword": pathsNew, "token": "000000"}); rec.Code != want {
				t.Errorf("attempt %d: %d %s", n, rec.Code, rec.Body)
			}
		}
		owner := r.browser("d2")
		owner.discord("71", "firstpw@example.test")
		if rec := owner.verifyDiscord(r.code(), false); !isSignedIn(rec) {
			t.Errorf("the owner's sign-in: %d %s", rec.Code, rec.Body)
		}
	})
	t.Run("wrong passwords for the Discord link", func(t *testing.T) {
		r.t = t
		id, b := r.signedIn(account{name: "both", twoFactor: true})
		for range 4 {
			b.wantCode(http.StatusBadRequest, "invalid_password", map[string]any{"currentPassword": "guess", "token": "000000"})
		}
		b.wantCode(http.StatusTooManyRequests, "password_locked", map[string]any{"currentPassword": "guess", "token": "000000"})
		b.wantNewCodesRefused(id, http.StatusTooManyRequests, "password_locked", map[string]any{"password": pathsPassword})
		owner := r.browser("d2")
		if rec := owner.verify(owner.login("both", pathsPassword), r.code(), false); !isSignedIn(rec) {
			t.Errorf("the owner's sign-in: %d %s", rec.Code, rec.Body)
		}
	})
}

func TestNewBackupCodesAreForTheAccountAsItWasChecked(t *testing.T) {
	t.Setenv("PASSWORD_RATE_LIMIT_MAX", "1000")
	r := newSignInRig(t, signInRigOptions{link: "off"})
	const stored = `SELECT COALESCE(tfa_backup_codes, '') FROM users WHERE id = $1`
	for i, c := range []struct {
		meanwhile, change string
		code              int
	}{
		{"nothing relevant", `UPDATE users SET first_name = 'Ana' WHERE id = $1`, http.StatusOK},
		{"the password was changed", `UPDATE users SET password_hash = 'other' WHERE id = $1`, http.StatusConflict},
		{"the password was removed", `UPDATE users SET password_hash = NULL WHERE id = $1`, http.StatusConflict},
		{"the session ended", `UPDATE user_sessions SET is_revoked = true WHERE user_id = $1`, http.StatusUnauthorized},
		{"the user was deactivated", `UPDATE users SET is_active = false WHERE id = $1`, http.StatusUnauthorized},
		{"2FA was turned off", `UPDATE users SET tfa_enabled = false WHERE id = $1`, http.StatusConflict},
		{"2FA was set up again", `UPDATE users SET tfa_secret = 'other' WHERE id = $1`, http.StatusConflict},
	} {
		id, b := r.signedIn(account{name: "owner" + string(rune('a'+i)), twoFactor: true})
		before := r.value(stored, id)
		rec := r.during(id, c.change, nil, func() *httptest.ResponseRecorder {
			return b.do(http.MethodPost, newCodesPath, map[string]any{"password": pathsPassword})
		})
		if rec.Code != c.code || (r.value(stored, id) == before) != (c.code != http.StatusOK) || strings.Contains(rec.Body.String(), "backupCodes") != (c.code == http.StatusOK) {
			t.Errorf("%s: %d %s", c.meanwhile, rec.Code, rec.Body)
		}
	}
}

func TestAnAdministratorSetsAFirstPasswordAfterAFreshSignIn(t *testing.T) {
	t.Setenv("PASSWORD_RATE_LIMIT_MAX", "1000")
	for name, contexts := range map[string]bool{"contexts": true, "self-hosted": false} {
		t.Run(name, func(t *testing.T) {
			r := newSignInRig(t, signInRigOptions{contexts: contexts, link: "off"})
			for i, c := range []struct {
				account
				allowed bool
			}{
				{account{role: "superadmin", sso: "sub"}, true},
				{account{role: "admin", sso: "sub"}, true},
				{account{role: "superadmin", discord: "7"}, true},
				{account{role: "superadmin", sso: "sub", twoFactor: true}, true},
				{account{role: "user", sso: "sub"}, false},
				{account{role: "host_manager", discord: "7"}, false},
			} {
				a, n := c.account, string(rune('a'+i))
				a.name, a.noPassword = "first"+n, true
				b := r.browser("d1")
				signIn := func() {
					t.Helper()
					rec := b.discord(a.discord, a.mail())
					if a.sso != "" {
						rec = b.sso(a.sso, a.mail())
					}
					if !isSignedIn(rec) {
						t.Fatalf("%s sign-in: %d %s", a.name, rec.Code, rec.Header().Get("Location"))
					}
				}
				if a.sso != "" {
					a.sso += n
				} else {
					a.discord += string(rune('0' + i))
				}
				id := r.account(a)
				signIn()
				set := func(token string) *httptest.ResponseRecorder {
					return b.do(http.MethodPut, "/api/v1/auth/change-password", map[string]any{"newPassword": pathsNew, "token": token})
				}
				has := func() bool { return r.value(`SELECT password_hash FROM users WHERE id = $1`, id) != "" }
				if shown := strings.Contains(b.do(http.MethodGet, "/api/v1/auth/profile", nil).Body.String(), `"can_set_first_password":true`); shown != c.allowed {
					t.Errorf("%s, %s: offered %v", a.name, a.role, shown)
				}
				if !c.allowed {
					if rec := set(""); rec.Code != http.StatusBadRequest || has() {
						t.Errorf("%s, %s: %d %s", a.name, a.role, rec.Code, rec.Body)
					}
					continue
				}
				r.exec(`UPDATE user_sessions SET authenticated_at = NOW() - interval '16 minutes' WHERE user_id = $1`, id)
				if rec := set(""); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reauth_required") || has() {
					t.Errorf("%s, sign-in 16 minutes old: %d %s", a.name, rec.Code, rec.Body)
				}
				signIn()
				code := ""
				if a.twoFactor {
					if rec := set(""); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "tfa_required") || has() {
						t.Errorf("%s, without the code: %d %s", a.name, rec.Code, rec.Body)
					}
					code = pathsBackup
				}
				if rec := set(code); rec.Code != http.StatusOK || !has() {
					t.Errorf("%s: %d %s", a.name, rec.Code, rec.Body)
				}
				if rec := set(code); rec.Code != http.StatusBadRequest {
					t.Errorf("%s, a second time without the current one: %d %s", a.name, rec.Code, rec.Body)
				}
				other := r.browser("d2")
				rec := other.login(a.name, pathsNew)
				if a.twoFactor {
					rec = other.verify(rec, r.code(), false)
				}
				if !isSignedIn(rec) {
					t.Errorf("%s, sign-in with it: %d %s", a.name, rec.Code, rec.Body)
				}
				signIn()
			}
		})
	}
}

func TestARefreshIsNoRecentSignIn(t *testing.T) {
	t.Setenv("PASSWORD_RATE_LIMIT_MAX", "1000")
	r := newSignInRig(t, signInRigOptions{contexts: true, portal: true, link: "off"})
	id := r.account(account{name: "portal", noPassword: true, portal: "contact:9"})
	b := r.browser("d1")
	signIn := func() {
		t.Helper()
		if rec := b.portal("contact:9", "portal@example.test", false); !isSignedIn(rec) {
			t.Fatalf("sign-in: %d %s", rec.Code, rec.Body)
		}
	}
	set := func(b *browser) *httptest.ResponseRecorder {
		return b.do(http.MethodPut, "/api/v1/auth/change-password", map[string]any{"newPassword": pathsNew})
	}
	refresh := func(b *browser) {
		t.Helper()
		if rec := b.do(http.MethodPost, "/api/v1/auth/refresh", nil); !isSignedIn(rec) {
			t.Fatalf("refresh: %d %s", rec.Code, rec.Body)
		}
	}
	signIn()
	other := r.browser("d1")
	for name, c := range b.cookies {
		other.cookies[name] = c
	}
	refresh(other)
	signIn()
	if rec := set(other); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reauth_required") {
		t.Errorf("first password after a refresh: %d %s", rec.Code, rec.Body)
	}
	other.wantCode(http.StatusForbidden, "reauth_required", nil)
	if got := r.value(`SELECT password_hash FROM users WHERE id = $1`, id); got != "" {
		t.Error("a password was set")
	}
	if rec := other.do(http.MethodGet, "/api/v1/auth/profile", nil); rec.Code != http.StatusOK {
		t.Errorf("the refreshed session: %d %s", rec.Code, rec.Body)
	}
	signIn()
	if rec := set(b); rec.Code != http.StatusOK {
		t.Errorf("first password after a sign-in: %d %s", rec.Code, rec.Body)
	}
}

func TestAFirstPasswordIsDecidedUnderTheLock(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	for name, c := range map[string]struct {
		change string
		code   int
	}{
		"still an administrator": {`UPDATE users SET first_name = 'Ana' WHERE id = $1`, http.StatusOK},
		"no longer one":          {`UPDATE users SET role = 'user' WHERE id = $1`, http.StatusConflict},
	} {
		sub := strings.ReplaceAll(name, " ", "")
		id, b := r.signedIn(account{name: sub, role: "admin", noPassword: true, sso: sub})
		rec := r.during(id, c.change, nil, func() *httptest.ResponseRecorder {
			return b.do(http.MethodPut, "/api/v1/auth/change-password", map[string]any{"newPassword": pathsNew})
		})
		if rec.Code != c.code || (r.value(`SELECT password_hash FROM users WHERE id = $1`, id) != "") != (c.code == http.StatusOK) {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}
