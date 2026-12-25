package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

const discordLinkPath = "/api/v1/auth/discord/link"

func (b *browser) wantCode(status int, code string, body any) {
	b.r.t.Helper()
	rec := b.do(http.MethodPost, discordLinkPath, body)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != status || (code != "" && out["code"] != code) || b.cookies["discord_state"] != nil {
		b.r.t.Errorf("link: %d %s, want %d %s", rec.Code, rec.Body, status, code)
	}
}

func (b *browser) startLink(body any) string {
	b.r.t.Helper()
	rec := b.do(http.MethodPost, discordLinkPath, body)
	to, err := url.Parse(jsonField(b.r.t, rec, "url"))
	if err != nil || to.Host != "discord.com" || to.Query().Get("state") == "" {
		b.r.t.Fatalf("link: %d %s", rec.Code, rec.Body)
	}
	return to.Query().Get("state")
}

func (b *browser) backFromDiscord(state string) string {
	b.r.t.Helper()
	return b.do(http.MethodGet, "/api/v1/auth/discord/callback?code=c&state="+state, nil).Header().Get("Location")
}

func (r *signInRig) discordOf(id string) string {
	return r.value(`SELECT discord_id FROM users WHERE id = $1`, id)
}

func (r *signInRig) signedIn(a account) (string, *browser) {
	r.t.Helper()
	id, b := r.account(a), r.browser("d1")
	var rec *httptest.ResponseRecorder
	switch {
	case a.sso != "":
		rec = b.sso(a.sso, a.mail())
	case a.twoFactor:
		rec = b.verify(b.login(a.name, pathsPassword), pathsBackup, false)
	default:
		rec = b.login(a.name, pathsPassword)
	}
	if !isSignedIn(rec) {
		r.t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	return id, b
}

const (
	discordLinkedPage = "/settings/profile?discord_linked=true"
	discordFailedPage = "/settings/profile?discord_linked=false"
)

var withPassword = map[string]any{"currentPassword": pathsPassword}

func TestLinkingDiscordAsksWhoIsThere(t *testing.T) {
	for name, o := range map[string]signInRigOptions{"contexts": {contexts: true, link: "off"}, "self-hosted": {link: "off"}} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("PASSWORD_RATE_LIMIT_MAX", "1000")
			r := newSignInRig(t, o)
			r.discord.as("55", "elsewhere@example.test")
			t.Run("password", func(t *testing.T) {
				id, b := r.signedIn(account{name: "plain"})
				b.wantCode(http.StatusBadRequest, "password_required", nil)
				b.wantCode(http.StatusBadRequest, "invalid_password", map[string]any{"currentPassword": "guess"})
				if to := b.backFromDiscord(b.startLink(withPassword)); to != discordLinkedPage || r.discordOf(id) != "55" {
					t.Fatalf("%s, linked %q", to, r.discordOf(id))
				}
				if n := r.value(`SELECT COUNT(*)::text FROM audit_logs WHERE event = 'user_discord_linked' AND user_id = $1 AND success`, id); n != "1" {
					t.Errorf("%s audit rows", n)
				}
				if rec := r.browser("d2").discord("55", "elsewhere@example.test"); !isSignedIn(rec) {
					t.Errorf("signing in with it: %d %s", rec.Code, rec.Header().Get("Location"))
				}
				b.wantCode(http.StatusConflict, "discord_linked", withPassword)
				if rec := b.do(http.MethodPost, "/api/v1/auth/discord/unlink", nil); rec.Code != http.StatusOK {
					t.Fatalf("unlink: %d %s", rec.Code, rec.Body)
				}
				r.discord.as("56", "elsewhere@example.test")
				if to := b.backFromDiscord(b.startLink(withPassword)); to != discordLinkedPage || r.discordOf(id) != "56" {
					t.Errorf("another one after the unlink: %s, linked %q", to, r.discordOf(id))
				}
			})
			t.Run("password failures lock", func(t *testing.T) {
				_, b := r.signedIn(account{name: "guess"})
				for range 4 {
					b.wantCode(http.StatusBadRequest, "invalid_password", map[string]any{"currentPassword": "guess"})
				}
				b.wantCode(http.StatusTooManyRequests, "", map[string]any{"currentPassword": "guess"})
				b.wantCode(http.StatusTooManyRequests, "", withPassword)
			})
			t.Run("2FA", func(t *testing.T) {
				r.discord.as("57", "elsewhere@example.test")
				id, b := r.signedIn(account{name: "tfa", twoFactor: true})
				b.wantCode(http.StatusBadRequest, "tfa_required", withPassword)
				b.wantCode(http.StatusBadRequest, "password_required", map[string]any{"token": r.code()})
				b.wantCode(http.StatusBadRequest, "invalid_password", map[string]any{"token": r.code(), "currentPassword": "guess"})
				b.wantCode(http.StatusBadRequest, "invalid_tfa_code", map[string]any{"token": "000000", "currentPassword": pathsPassword})
				if to := b.backFromDiscord(b.startLink(map[string]any{"token": r.code(), "currentPassword": pathsPassword})); to != discordLinkedPage || r.discordOf(id) != "57" {
					t.Errorf("%s, linked %q", to, r.discordOf(id))
				}
			})
			t.Run("neither", func(t *testing.T) {
				r.discord.as("58", "elsewhere@example.test")
				id, b := r.signedIn(account{name: "sso", noPassword: true, sso: "sub-1"})
				r.exec(`UPDATE user_sessions SET authenticated_at = NOW() - interval '16 minutes' WHERE user_id = $1`, id)
				b.wantCode(http.StatusForbidden, "reauth_required", nil)
				b.sso("sub-1", "sso@example.test")
				if to := b.backFromDiscord(b.startLink(nil)); to != discordLinkedPage || r.discordOf(id) != "58" {
					t.Errorf("%s, linked %q", to, r.discordOf(id))
				}
			})
			t.Run("old sign-in with the password", func(t *testing.T) {
				id, b := r.signedIn(account{name: "old"})
				r.exec(`UPDATE user_sessions SET authenticated_at = NOW() - interval '16 minutes' WHERE user_id = $1`, id)
				b.wantCode(http.StatusForbidden, "reauth_required", withPassword)
			})
		})
	}
}

func TestDiscordIsLinkedOnlyToTheSessionThatAsked(t *testing.T) {
	t.Setenv("PASSWORD_RATE_LIMIT_MAX", "1000")
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	r.account(account{name: "holder", discord: "61"})
	for name, tc := range map[string]struct {
		change string
		as     string
		want   string
		linked string
	}{
		"session ended":          {`UPDATE user_sessions SET is_revoked = true WHERE user_id = $1`, "60", discordFailedPage + "&error=session_ended", ""},
		"deactivated":            {`UPDATE users SET is_active = false WHERE id = $1`, "60", discordFailedPage + "&error=session_ended", ""},
		"another linked by then": {`UPDATE users SET discord_id = '62' WHERE id = $1`, "60", discordFailedPage + "&error=unlink_first", "62"},
		"somebody else's":        {`UPDATE users SET updated_at = NOW() WHERE id = $1`, "61", discordFailedPage + "&error=already_linked", ""},
	} {
		t.Run(name, func(t *testing.T) {
			id, b := r.signedIn(account{name: strings.ReplaceAll(strings.ReplaceAll(name, " ", ""), "'", "")})
			state := b.startLink(withPassword)
			r.exec(tc.change, id)
			r.discord.as(tc.as, "elsewhere@example.test")
			if to := b.backFromDiscord(state); to != tc.want || r.discordOf(id) != tc.linked {
				t.Errorf("%s, linked %q", to, r.discordOf(id))
			}
			r.exec(`UPDATE users SET discord_id = NULL WHERE id = $1`, id)
		})
	}
	t.Run("another browser", func(t *testing.T) {
		id, b := r.signedIn(account{name: "here"})
		r.discord.as("63", "elsewhere@example.test")
		if to := r.browser("d9").backFromDiscord(b.startLink(withPassword)); !strings.HasPrefix(to, "/login?error=") || r.discordOf(id) != "" {
			t.Errorf("%s, linked %q", to, r.discordOf(id))
		}
	})
	t.Run("signed out", func(t *testing.T) {
		if rec := r.browser("d9").do(http.MethodPost, discordLinkPath, nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%d", rec.Code)
		}
	})
}

func TestLinkingDiscordStartsWhereDiscordComesBack(t *testing.T) {
	t.Setenv("PASSWORD_RATE_LIMIT_MAX", "1000")
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off", ssoHost: pathsAlias})
	_, b := r.signedIn(account{name: "plain"})
	b.wantCode(http.StatusConflict, "use_other_address", withPassword)
	b.host = pathsAlias
	if to := b.backFromDiscord(b.startLink(withPassword)); to != discordLinkedPage {
		t.Error(to)
	}
}

func TestAdminUnlinksDiscord(t *testing.T) {
	t.Setenv("PASSWORD_RATE_LIMIT_MAX", "1000")
	for name, o := range map[string]signInRigOptions{"contexts": {contexts: true, link: "off"}, "self-hosted": {link: "off"}} {
		t.Run(name, func(t *testing.T) {
			r := newSignInRig(t, o)
			_, admin := r.signedIn(account{name: "boss", role: "admin"})
			unlink := func(b *browser, id string) int {
				t.Helper()
				return b.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/unlink-discord", nil).Code
			}
			t.Run("needs can_manage_users", func(t *testing.T) {
				id := r.account(account{name: "target", discord: "80"})
				_, b := r.signedIn(account{name: "member"})
				if code := unlink(b, id); code != http.StatusForbidden || r.discordOf(id) != "80" {
					t.Errorf("member: %d, linked %q", code, r.discordOf(id))
				}
				if code := unlink(r.browser("d9"), id); code != http.StatusUnauthorized || r.discordOf(id) != "80" {
					t.Errorf("signed out: %d, linked %q", code, r.discordOf(id))
				}
			})
			t.Run("the Discord account no longer signs in", func(t *testing.T) {
				id := r.account(account{name: "taken", discord: "81"})
				b := r.browser("d2")
				if rec := b.discord("81", "elsewhere@example.test"); !isSignedIn(rec) {
					t.Fatalf("before: %d %s", rec.Code, rec.Header().Get("Location"))
				}
				if code := unlink(admin, id); code != http.StatusOK || r.discordOf(id) != "" || r.live(id) != "0" {
					t.Fatalf("unlink: %d, linked %q, %s live sessions", code, r.discordOf(id), r.live(id))
				}
				if rec := b.do(http.MethodGet, "/api/v1/auth/profile", nil); rec.Code != http.StatusUnauthorized {
					t.Errorf("open session: %d", rec.Code)
				}
				if rec := r.browser("d2").discord("81", "taken@example.test"); isSignedIn(rec) || r.discordOf(id) != "" {
					t.Errorf("after: signed in %v, linked %q", isSignedIn(rec), r.discordOf(id))
				}
			})
			t.Run("an SSO user links with the password an admin reset", func(t *testing.T) {
				id, b := r.signedIn(account{name: "ssopw", sso: "sub-pw"})
				b.wantCode(http.StatusBadRequest, "password_required", nil)
				if rec := admin.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/reset-password", map[string]any{"newPassword": pathsNew}); rec.Code != http.StatusOK {
					t.Fatalf("reset: %d %s", rec.Code, rec.Body)
				}
				if rec := b.sso("sub-pw", "ssopw@example.test"); !isSignedIn(rec) {
					t.Fatalf("SSO after the reset: %d %s", rec.Code, rec.Header().Get("Location"))
				}
				b.wantCode(http.StatusBadRequest, "invalid_password", withPassword)
				r.discord.as("84", "elsewhere@example.test")
				if to := b.backFromDiscord(b.startLink(map[string]any{"currentPassword": pathsNew})); to != discordLinkedPage || r.discordOf(id) != "84" {
					t.Errorf("%s, linked %q", to, r.discordOf(id))
				}
			})
			t.Run("a link waiting on Discord does not complete", func(t *testing.T) {
				id, b := r.signedIn(account{name: "waiting"})
				state := b.startLink(withPassword)
				r.exec(`UPDATE users SET discord_id = '82' WHERE id = $1`, id)
				if code := unlink(admin, id); code != http.StatusOK {
					t.Fatalf("unlink: %d", code)
				}
				r.discord.as("83", "elsewhere@example.test")
				if to := b.backFromDiscord(state); to != discordFailedPage+"&error=session_ended" || r.discordOf(id) != "" {
					t.Errorf("%s, linked %q", to, r.discordOf(id))
				}
			})
		})
	}
}

func TestOvertakenDiscordSignInLeavesTheProfile(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	id := r.account(account{name: "overtaken", discord: "93"})
	r.midway(id, `UPDATE users SET discord_id = NULL, discord_username = NULL, discord_avatar = NULL, discord_linked_at = NULL WHERE id = $1`, nil,
		func() *httptest.ResponseRecorder { return r.browser("d3").discord("93", "elsewhere@example.test") })
	if got := r.value(`SELECT concat_ws(' ', discord_id, discord_username, discord_avatar, last_login) FROM users WHERE id = $1`, id); got != "" {
		t.Errorf("written back: %q", got)
	}
}

// The user row is held until the unlink and then the sign-in are both waiting for it, and they get it in that order.
func TestADiscordSignInOvertakenByAnUnlinkGetsNoSession(t *testing.T) {
	for name, o := range map[string]signInRigOptions{"contexts": {contexts: true, link: "off"}, "self-hosted": {link: "off"}} {
		t.Run(name, func(t *testing.T) {
			r := newSignInRig(t, o)
			_, admin := r.signedIn(account{name: "boss", role: "superadmin"})
			id, b := r.account(account{name: "overtaken", discord: "95"}), r.browser("d2")
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			tx, err := r.d.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
			if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, id); err != nil {
				t.Fatal(err)
			}
			queue := func(waiting string, request func() *httptest.ResponseRecorder) <-chan *httptest.ResponseRecorder {
				done := make(chan *httptest.ResponseRecorder, 1)
				go func() { done <- request() }()
				for r.value(`SELECT COUNT(*)::text FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) != waiting {
					select {
					case rec := <-done:
						t.Fatalf("did not wait for the user row: %d %s", rec.Code, rec.Body)
					case <-ctx.Done():
						t.Fatal("never reached the user row")
					case <-time.After(10 * time.Millisecond):
					}
				}
				return done
			}
			unlinked := queue("1", func() *httptest.ResponseRecorder {
				return admin.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/unlink-discord", nil)
			})
			signIn := queue("2", func() *httptest.ResponseRecorder { return b.discord("95", "overtaken@example.test") })
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if rec := r.finished(ctx, unlinked); rec.Code != http.StatusOK {
				t.Errorf("unlink: %d %s", rec.Code, rec.Body)
			}
			if rec := r.finished(ctx, signIn); isSignedIn(rec) || r.live(id) != "0" {
				t.Errorf("sign-in: %d %s, %s live sessions", rec.Code, rec.Header().Get("Location"), r.live(id))
			}
			if got := r.value(`SELECT concat_ws(' ', discord_id, discord_username, discord_avatar, last_login) FROM users WHERE id = $1`, id); got != "" {
				t.Errorf("written back: %q", got)
			}
		})
	}
}

func TestAdminUnlinkIsDecidedUnderTheLock(t *testing.T) {
	t.Setenv("PASSWORD_RATE_LIMIT_MAX", "1000")
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	r.account(account{name: "owner", role: "superadmin"})
	unlink := func(b *browser, id string) *httptest.ResponseRecorder {
		return b.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/unlink-discord", nil)
	}
	refused := func(t *testing.T, rec *httptest.ResponseRecorder, id, discord, reason string) {
		t.Helper()
		if rec.Code != http.StatusConflict || r.discordOf(id) != discord {
			t.Errorf("%d %s, linked %q", rec.Code, rec.Body, r.discordOf(id))
		}
		if got := r.value(`SELECT string_agg(success::text||' '||details, '; ') FROM audit_logs WHERE event = 'user_discord_unlink' AND target_user_id = $1`, id); got != `false {"reason":"`+reason+`"}` {
			t.Errorf("audit %q", got)
		}
	}

	t.Run("Discord only, then a password reset", func(t *testing.T) {
		_, admin := r.signedIn(account{name: "boss", role: "admin"})
		id, b := r.account(account{name: "only", noPassword: true, discord: "90"}), r.browser("d2")
		if rec := b.discord("90", "only@example.test"); !isSignedIn(rec) {
			t.Fatalf("before: %d %s", rec.Code, rec.Header().Get("Location"))
		}
		rec := unlink(admin, id)
		refused(t, rec, id, "90", "no_other_sign_in")
		if !strings.Contains(rec.Body.String(), `"no_other_sign_in"`) || r.live(id) != "1" {
			t.Errorf("%s, %s live sessions", rec.Body, r.live(id))
		}
		if rec := admin.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/reset-password", map[string]any{"newPassword": pathsNew}); rec.Code != http.StatusOK {
			t.Fatalf("reset: %d %s", rec.Code, rec.Body)
		}
		if rec := unlink(admin, id); rec.Code != http.StatusOK || r.discordOf(id) != "" {
			t.Fatalf("unlink after the reset: %d %s", rec.Code, rec.Body)
		}
		if rec := r.browser("d2").discord("90", "only@example.test"); isSignedIn(rec) || r.discordOf(id) != "" || r.live(id) != "0" {
			t.Errorf("Discord afterwards: signed in %v, linked %q, %s live sessions", isSignedIn(rec), r.discordOf(id), r.live(id))
		}
	})
	t.Run("the user gets back in after their email and 2FA were changed", func(t *testing.T) {
		_, admin := r.signedIn(account{name: "boss3", role: "admin"})
		id, other := r.account(account{name: "casey", noPassword: true, discord: "94"}), r.browser("d2")
		if rec := other.discord("94", "casey@example.test"); !isSignedIn(rec) {
			t.Fatalf("Discord: %d %s", rec.Code, rec.Header().Get("Location"))
		}
		must := func(b *browser, method, path string, body any) *httptest.ResponseRecorder {
			t.Helper()
			rec := b.do(method, "/api/v1"+path, body)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
			}
			return rec
		}
		setUp2FA := func(b *browser) {
			t.Helper()
			code, err := totp.GenerateCode(jsonField(t, must(b, http.MethodGet, "/tfa/setup", nil), "secret"), time.Now().UTC())
			if err != nil {
				t.Fatal(err)
			}
			must(b, http.MethodPost, "/tfa/verify-setup", map[string]any{"token": code})
		}
		must(other, http.MethodPut, "/auth/profile", map[string]any{"email": "changed@example.test"})
		setUp2FA(other)

		user := "/auth/admin/users/" + id
		refused(t, unlink(admin, id), id, "94", "no_other_sign_in")
		must(admin, http.MethodPost, user+"/reset-password", map[string]any{"newPassword": pathsNew})
		must(admin, http.MethodPost, user+"/unlink-discord", nil)
		must(admin, http.MethodPut, user, map[string]any{"email": "casey@example.test"})
		must(admin, http.MethodPost, user+"/reset-tfa", map[string]any{"password": pathsPassword})
		if rec := other.do(http.MethodGet, "/api/v1/auth/profile", nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("the earlier session: %d", rec.Code)
		}
		for _, mail := range []string{"casey@example.test", "changed@example.test"} {
			r.browser("d2").discord("94", mail)
			if r.live(id) != "0" || r.discordOf(id) != "" {
				t.Errorf("Discord as %s: %s live sessions, linked %q", mail, r.live(id), r.discordOf(id))
			}
		}

		b := r.browser("d3")
		if rec := b.login("casey@example.test", pathsNew); !isSignedIn(rec) {
			t.Fatalf("new password: %d %s", rec.Code, rec.Body)
		}
		const pending = "TFA_ENROLMENT_REQUIRED"
		if rec := b.do(http.MethodGet, "/api/v1/hosts", nil); !strings.Contains(rec.Body.String(), pending) {
			t.Errorf("before setting up 2FA: %d %s", rec.Code, rec.Body)
		}
		setUp2FA(b)
		if rec := b.do(http.MethodGet, "/api/v1/hosts", nil); rec.Code == http.StatusUnauthorized || strings.Contains(rec.Body.String(), pending) {
			t.Errorf("after setting up 2FA: %d %s", rec.Code, rec.Body)
		}
	})
	t.Run("the password goes meanwhile", func(t *testing.T) {
		_, admin := r.signedIn(account{name: "boss2", role: "admin"})
		id := r.account(account{name: "lost", discord: "91"})
		rec := r.midway(id, `UPDATE users SET password_hash = NULL WHERE id = $1`, nil, func() *httptest.ResponseRecorder { return unlink(admin, id) })
		refused(t, rec, id, "91", "no_other_sign_in")
	})
	t.Run("the caller is signed out meanwhile", func(t *testing.T) {
		callerID, admin := r.signedIn(account{name: "signedout", role: "admin"})
		id := r.account(account{name: "ofsignedout", discord: "96"})
		rec := r.during(callerID, `UPDATE user_sessions SET is_revoked = true WHERE user_id = $1`, nil, func() *httptest.ResponseRecorder { return unlink(admin, id) })
		refused(t, rec, id, "96", "caller_changed")
	})
	for name, change := range map[string]string{
		"demoted":     `UPDATE users SET role = 'user' WHERE id = $1`,
		"deactivated": `UPDATE users SET is_active = false WHERE id = $1`,
	} {
		t.Run("the caller is "+name+" meanwhile", func(t *testing.T) {
			callerID, admin := r.signedIn(account{name: name, role: "admin"})
			id := r.account(account{name: "of" + name, discord: "92" + name})
			rec := r.midway(callerID, change, nil, func() *httptest.ResponseRecorder { return unlink(admin, id) })
			refused(t, rec, id, "92"+name, "caller_changed")
		})
	}
}
