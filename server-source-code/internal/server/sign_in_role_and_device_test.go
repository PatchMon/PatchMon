package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func tokenRole(t *testing.T, b *browser) string {
	t.Helper()
	parts := strings.Split(b.cookies["token"].Value, ".")
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Role string `json:"role"`
	}
	if err != nil || json.Unmarshal(raw, &claims) != nil {
		t.Fatalf("token: %v", err)
	}
	return claims.Role
}

func TestASignInGetsTheRoleAsItIsNow(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off", portal: true})
	r.account(account{name: "boss", role: "superadmin"})
	n := 0
	for path, start := range overtakenPaths {
		n++
		tag := string(rune('a' + n))
		t.Run(path, func(t *testing.T) {
			a := account{name: "role" + tag, role: "superadmin", sso: "sub-" + tag, discord: "8" + tag, portal: "contact:" + tag, twoFactor: path == "2FA code" || path == "trusted device"}
			id := r.account(a)
			rec := r.midway(id, `UPDATE users SET role = 'user' WHERE id = $1`, nil, start(r, a))
			if !isSignedIn(rec) {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			b := r.browser("d1")
			for _, c := range rec.Result().Cookies() {
				b.cookies[c.Name] = c
			}
			if role := tokenRole(t, b); role != "user" {
				t.Errorf("the token says %s", role)
			}
			if rec := b.do(http.MethodGet, "/api/v1/auth/admin/users", nil); rec.Code != http.StatusForbidden {
				t.Errorf("an administrator's page: %d", rec.Code)
			}
			if body := rec.Body.String(); strings.Contains(body, `"role":"superadmin"`) {
				t.Errorf("the answer still names the old role: %s", body)
			}
		})
	}
}

// The reset must wait for a sign-in that is saving its trusted device, or end the device.
func TestAResetAlsoEndsTheDeviceBeingTrusted(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	a := account{name: "device", twoFactor: true}
	id, b := r.account(a), r.browser("d1")
	first := b.login(a.name, pathsPassword)
	reset := []string{
		`UPDATE users SET password_hash = 'reset' WHERE id = $1`,
		`UPDATE user_sessions SET is_revoked = true WHERE user_id = $1`,
		`UPDATE user_trusted_devices SET is_revoked = true WHERE user_id = $1`,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tx, err := r.d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `LOCK TABLE user_trusted_devices IN SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- b.verify(first, r.code(), true) }()
	r.waitForLock(ctx, done)
	// Longer than deadlock_timeout, so that Postgres has already looked for a deadlock and will not end the sign-in.
	time.Sleep(1500 * time.Millisecond)
	for _, sql := range []string{`SAVEPOINT s`, `SET LOCAL lock_timeout = '500ms'`} {
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	_, waits := tx.Exec(ctx, reset[0], id)
	if waits != nil {
		if _, err := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT s`); err != nil {
			t.Fatal(err)
		}
	} else {
		for _, sql := range reset[1:] {
			if _, err := tx.Exec(ctx, sql, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if rec := r.finished(ctx, done); waits != nil && (!isSignedIn(rec) || b.cookies["patchmon_device_trust"] == nil) {
		t.Fatalf("the sign-in the reset waited for failed: %d %s", rec.Code, rec.Body)
	}
	if waits != nil {
		for _, sql := range reset {
			r.exec(sql, id)
		}
	}
	if n := r.value(`SELECT COUNT(*)::text FROM user_trusted_devices WHERE user_id = $1 AND NOT is_revoked`, id); n != "0" || r.live(id) != "0" {
		t.Errorf("%s trusted devices and %s sessions left after the reset", n, r.live(id))
	}
}

func TestARefusedSignInLeavesNothingBehind(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off", portal: true})
	n := 0
	for path, start := range overtakenPaths {
		if path == "trusted device" {
			continue
		}
		n++
		tag := string(rune('a' + n))
		t.Run(path, func(t *testing.T) {
			a := account{name: "refused" + tag, sso: "sub-" + tag, discord: "7" + tag, portal: "contact:" + tag, twoFactor: path == "2FA code"}
			id := r.account(a)
			rec := r.midway(id, `UPDATE users SET password_hash = 'reset' WHERE id = $1`, nil, start(r, a))
			if isSignedIn(rec) {
				t.Errorf("%d %s", rec.Code, rec.Body)
			}
			if left := r.value(`SELECT concat((SELECT COUNT(*) FROM user_trusted_devices WHERE user_id = $1), ' ', (SELECT COUNT(*) FROM user_sessions WHERE user_id = $1), ' ', (SELECT last_login IS NULL FROM users WHERE id = $1))`, id); left != "0 0 t" {
				t.Errorf("devices, sessions, never signed in: %s", left)
			}
			if rec := start(r, account{name: a.name, sso: a.sso, discord: a.discord, portal: a.portal}); path != "password" && path != "2FA code" {
				if !isSignedIn(rec()) || r.value(`SELECT (last_login IS NOT NULL)::text FROM users WHERE id = $1`, id) != "true" {
					t.Error("signing in again failed, or was not recorded")
				}
			}
		})
	}
}
