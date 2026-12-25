package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func parallelLockout(t *testing.T, limit int) (*store.LoginLockoutStore, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr(), PoolSize: 40, MaxRetries: -1})
	t.Cleanup(func() { _ = rdb.Close() })
	return store.NewLoginLockoutStore(&hostctx.RedisResolver{Default: rdb}, nil, limit, 15), mr
}

func queueForBcrypt(t *testing.T) {
	t.Helper()
	wait := bcryptGateWait
	bcryptGateWait = 2 * time.Minute
	t.Cleanup(func() { bcryptGateWait = wait })
}

func loginRequest(ctx context.Context, username, password string) *http.Request {
	body, _ := json.Marshal(map[string]string{"username": username, "password": password})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(body)).WithContext(ctx)
	req.RemoteAddr = "198.51.100.7:40000"
	return req
}

func TestParallelPasswordsStayWithinTheLimit(t *testing.T) {
	const limit, requests = 5, 30
	queueForBcrypt(t)
	f := newSSOFallbackFixture(t, 1000)
	f.h.WithLocalAuthPolicy(fixedLocalAuthPolicy{})
	f.h.loginLockout, _ = parallelLockout(t, limit)
	for name, reason := range map[string]string{f.active: "invalid_password", "nobody-here": "user_not_found", f.ssoOnly: "no_password_set"} {
		f.logs.Reset()
		var refused atomic.Int32
		parallel(requests, func() {
			switch rec := postLogin(f.h, name, "wrong"); rec.Code {
			case http.StatusUnauthorized:
			case http.StatusTooManyRequests:
				refused.Add(1)
				if rec.Header().Get("Retry-After") != "900" || !strings.Contains(rec.Body.String(), "Too many failed login attempts") {
					t.Errorf("%s: %v %s", reason, rec.Header(), rec.Body)
				}
			default:
				t.Errorf("%s: %d %s", reason, rec.Code, rec.Body)
			}
		})
		if n := strings.Count(f.logs.String(), "reason="+reason); n != limit {
			t.Errorf("%s: %d passwords were checked, want %d", reason, n, limit)
		}
		if n := refused.Load(); n != requests-limit+1 {
			t.Errorf("%s: %d answers of 429, want %d", reason, n, requests-limit+1)
		}
	}
	if rec := postLogin(f.h, f.active, hardeningPassword); rec.Code != http.StatusTooManyRequests {
		t.Errorf("the right password while locked out: %d", rec.Code)
	}
	req := loginRequest(context.Background(), f.active, hardeningPassword)
	req.RemoteAddr = "203.0.113.50:40000"
	rec := httptest.NewRecorder()
	f.h.Login(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("another address is locked out too: %d %s", rec.Code, rec.Body)
	}
}

func TestADroppedLoginUsesUpItsAttempt(t *testing.T) {
	f := newLoginFixture(t, 1000)
	f.h.loginLockout, _ = parallelLockout(t, 3)
	for range 3 {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			f.h.Login(httptest.NewRecorder(), loginRequest(ctx, f.active, "wrong"))
		}()
		for len(loginBcrypt) == 0 {
			time.Sleep(time.Millisecond)
		}
		cancel()
		<-done
	}
	if rec := postLogin(f.h, f.active, hardeningPassword); rec.Code != http.StatusTooManyRequests {
		t.Errorf("after three dropped wrong passwords: %d, want 429", rec.Code)
	}
}

func TestAnUncheckedPasswordDoesNotUseUpAnAttempt(t *testing.T) {
	f := newLoginFixture(t, 1000)
	f.h.loginLockout, _ = parallelLockout(t, 2)
	wait := bcryptGateWait
	bcryptGateWait = 20 * time.Millisecond
	for range cap(loginBcrypt) {
		loginBcrypt <- struct{}{}
	}
	for range 4 {
		for _, name := range []string{f.active, f.ssoOnly, "nobody"} {
			if rec := postLogin(f.h, name, hardeningPassword); rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s while busy: %d", name, rec.Code)
			}
		}
	}
	for range cap(loginBcrypt) {
		<-loginBcrypt
	}
	bcryptGateWait = wait
	if rec := postLogin(f.h, f.active, hardeningPassword); rec.Code != http.StatusOK {
		t.Errorf("after busy answers: %d %s", rec.Code, rec.Body)
	}
}

func TestARightPasswordSentTwiceDoesNotLockOut(t *testing.T) {
	f := newLoginFixture(t, 1000)
	lockout, mr := parallelLockout(t, 5)
	f.h.loginLockout = lockout
	ctx, id := context.Background(), lockout.Identifier("198.51.100.7", f.active)
	for n := 1; n <= 5; n++ {
		if got, ok := lockout.Reserve(ctx, id); got != n || !ok {
			t.Fatalf("attempt %d %v, want %d", got, ok, n)
		}
	}
	if _, ok := lockout.Reserve(ctx, id); ok {
		t.Error("a sixth attempt is allowed while five are being checked")
	}
	lockout.ClearLockout(ctx, id)
	if lockout.Fail(ctx, id, 5) {
		t.Error("a wrong copy locks after the sign-in")
	}

	mr.FlushAll()
	for range 4 {
		if rec := postLogin(f.h, f.active, "wrong"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("wrong password: %d", rec.Code)
		}
	}
	var in atomic.Int32
	parallel(2, func() {
		if postLogin(f.h, f.active, hardeningPassword).Code == http.StatusOK {
			in.Add(1)
		}
	})
	if in.Load() == 0 {
		t.Error("neither copy signed in")
	}
	if locked, _ := lockout.IsLocked(ctx, id); locked {
		t.Error("a right password sent twice locks out")
	}
	if n, ok := lockout.Reserve(ctx, id); n != 1 || !ok {
		t.Errorf("the count is not cleared: %d %v", n, ok)
	}
}

func TestPasswordsAreStillCheckedWithoutRedis(t *testing.T) {
	f := newLoginFixture(t, 1000)
	var mr *miniredis.Miniredis
	f.h.loginLockout, mr = parallelLockout(t, 2)
	mr.Close()
	for range 3 {
		if rec := postLogin(f.h, f.active, "wrong"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("wrong password: %d", rec.Code)
		}
	}
	if rec := postLogin(f.h, f.active, hardeningPassword); rec.Code != http.StatusOK {
		t.Errorf("right password: %d %s", rec.Code, rec.Body)
	}
}

func TestParallelLinkPasswordsStayWithinTheLimit(t *testing.T) {
	const limit, requests = 3, 20
	queueForBcrypt(t)
	f := newFirstLinkFixture(t)
	a := f.oh.auth
	logs := &bytes.Buffer{}
	a.log = slog.New(slog.NewTextHandler(logs, nil))
	u := f.create("owner", "owner@corp.test", true, true, true)
	_, _, cookie := f.signIn("owner-sub", "owner@corp.test")
	dh := &DiscordHandler{auth: a}
	for reason, try := range map[string]func() int{
		"sso_link_invalid_password": func() int {
			return f.call(http.MethodPost, cookie, map[string]string{"password": "wrong"}).Code
		},
		"discord_link_invalid_password": func() int {
			rec := httptest.NewRecorder()
			if dh.linkPasswordFits(rec, httptest.NewRequest(http.MethodPost, "/", nil), u, "wrong") {
				t.Error("a wrong password fits")
			}
			return rec.Code
		},
	} {
		a.loginLockout, _ = parallelLockout(t, limit)
		var refused atomic.Int32
		parallel(requests, func() {
			if try() == http.StatusTooManyRequests {
				refused.Add(1)
			}
		})
		if n := strings.Count(logs.String(), "reason="+reason); n != limit {
			t.Errorf("%s: %d passwords were checked, want %d", reason, n, limit)
		}
		if n := refused.Load(); n != requests-limit+1 {
			t.Errorf("%s: %d answers of 429, want %d", reason, n, requests-limit+1)
		}
	}

	a.loginLockout, _ = parallelLockout(t, limit)
	for n := range 2 {
		if rec := f.call(http.MethodPost, cookie, map[string]string{"password": hardeningPassword, "token": "000000"}); rec.Code != http.StatusUnauthorized {
			t.Fatalf("right password, wrong code: %d %s", rec.Code, rec.Body)
		}
		if got, _ := a.loginLockout.Reserve(f.ctx, a.loginLockout.Identifier("198.51.100.20", u.Username)); got != n+1 {
			t.Errorf("a wrong code used up a password attempt: %d", got)
		}
	}
}
