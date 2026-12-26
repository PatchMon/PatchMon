package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestPasswordsThatConfirmAnActionHaveTheirOwnLimit(t *testing.T) {
	const limit, requests = 3, 12
	queueForBcrypt(t)
	ctx := context.Background()
	d := pgtest.Open(t)
	x := newTfaResetHarness(t, d, d)
	for _, tc := range []struct {
		name  string
		wrong int
		call  func(a *AuthHandler, u, target *tfaTestUser, password string) *httptest.ResponseRecorder
	}{
		{"turn off 2FA", http.StatusUnauthorized, func(a *AuthHandler, u, _ *tfaTestUser, password string) *httptest.ResponseRecorder {
			h := (&TfaHandler{users: x.users}).WithPasswordChecks(a)
			return asUser(h.Disable, u.ID, `{"password":"`+password+`"}`)
		}},
		{"change password", http.StatusUnauthorized, func(a *AuthHandler, u, _ *tfaTestUser, password string) *httptest.ResponseRecorder {
			return asUser(a.ChangePassword, u.ID, `{"currentPassword":"`+password+`","newPassword":"Another-Horse-9!"}`)
		}},
		{"reset someone's 2FA", http.StatusForbidden, func(a *AuthHandler, u, target *tfaTestUser, password string) *httptest.ResponseRecorder {
			return x.post(ctx, u, target.ID, map[string]string{"password": password})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lockout, _ := parallelLockout(t, limit)
			a := &AuthHandler{cfg: &config.Config{JWTSecret: "own-password-test-0123456789abcdef"}, users: x.users, sessions: x.sessions, loginLockout: lockout}
			x.h.WithPasswordChecks(a)
			u, target := x.mkUser(ctx, "superadmin", true), x.mkUser(ctx, "user", true)
			var checked, refused atomic.Int32
			parallel(requests, func() {
				switch rec := tc.call(a, u, target, "wrong"); rec.Code {
				case tc.wrong:
					checked.Add(1)
				case http.StatusTooManyRequests:
					refused.Add(1)
					if rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), `"error":"Too many wrong passwords`) {
						t.Errorf("%v %s", rec.Header(), rec.Body)
					}
				default:
					t.Errorf("%d %s", rec.Code, rec.Body)
				}
			})
			if checked.Load() != limit-1 || refused.Load() != requests-limit+1 {
				t.Errorf("%d answered as wrong, %d refused", checked.Load(), refused.Load())
			}
			if rec := tc.call(a, u, target, tfaResetTestPassword); rec.Code != http.StatusTooManyRequests {
				t.Errorf("the right password while locked: %d %s", rec.Code, rec.Body)
			}
			if locked, _ := lockout.IsLocked(ctx, lockout.Identifier("198.51.100.7", u.Username)); locked {
				t.Error("the owner is locked out of signing in")
			}
			if n, ok := lockout.Reserve(ctx, lockout.Identifier("198.51.100.7", u.Username)); n != 1 || !ok {
				t.Errorf("the sign-in count is %d", n)
			}
			other := x.mkUser(ctx, "superadmin", true)
			if rec := tc.call(a, other, target, "wrong"); rec.Code != tc.wrong {
				t.Errorf("another user: %d", rec.Code)
			}
		})
	}
}

func TestOnlyAnAdministratorsPasswordResetClearsTheOwnPasswordCount(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	x := newTfaResetHarness(t, d, d)
	lockout, _ := parallelLockout(t, 3)
	a := &AuthHandler{cfg: &config.Config{JWTSecret: "own-password-test-0123456789abcdef"}, users: x.users, sessions: x.sessions, loginLockout: lockout, permissions: x.perms}
	x.h.WithPasswordChecks(a)
	admin, u := x.mkUser(ctx, "superadmin", false), x.mkUser(ctx, "superadmin", true)
	lockedOut := func(of *tfaTestUser) bool {
		locked, _ := lockout.IsLocked(ctx, ownPasswordKey(of.ID))
		return locked
	}
	useUp := func(of *tfaTestUser) {
		t.Helper()
		for range 3 {
			asUser(a.ChangePassword, of.ID, `{"currentPassword":"wrong","newPassword":"Another-Horse-9!"}`)
		}
		if !lockedOut(of) {
			t.Fatal("not locked")
		}
	}
	reset := func(by, of *tfaTestUser) *httptest.ResponseRecorder {
		req := roleCallerRequest(t, d, http.MethodPost, "", by.Role, `{"newPassword":"Another-Horse-9!"}`)
		rc := chi.NewRouteContext()
		rc.URLParams.Add("userId", of.ID)
		c := context.WithValue(context.WithValue(req.Context(), chi.RouteCtxKey, rc), middleware.UserIDKey, by.ID)
		c = context.WithValue(c, middleware.SessionIDKey, x.mkSession(ctx, by.ID))
		rec := httptest.NewRecorder()
		x.h.ResetPassword(rec, req.WithContext(c))
		return rec
	}

	useUp(u)
	if rec := postLogin(a, u.Username, tfaResetTestPassword); rec.Code == http.StatusTooManyRequests {
		t.Errorf("sign-in is locked: %s", rec.Body)
	}
	session := x.mkSession(ctx, u.ID)
	req := httptest.NewRequest(http.MethodDelete, "/", nil)
	c := context.WithValue(context.WithValue(ctx, middleware.UserIDKey, u.ID), middleware.SessionIDKey, session)
	rec := httptest.NewRecorder()
	a.RevokeAllSessions(rec, req.WithContext(c))
	if rec.Code != http.StatusOK {
		t.Fatalf("ending sessions: %d %s", rec.Code, rec.Body)
	}
	if !lockedOut(u) {
		t.Error("signing in or ending sessions cleared the count")
	}
	if rec := reset(u, u); rec.Code != http.StatusBadRequest {
		t.Fatalf("resetting your own password: %d %s", rec.Code, rec.Body)
	}
	if !lockedOut(u) {
		t.Error("resetting your own password cleared the count")
	}
	if rec := reset(admin, u); rec.Code != http.StatusOK {
		t.Fatalf("reset by an administrator: %d %s", rec.Code, rec.Body)
	}
	if lockedOut(u) {
		t.Error("a reset by an administrator did not clear the count")
	}

	for _, temporary := range []bool{false, true} {
		v := x.mkUser(ctx, "user", true)
		useUp(v)
		body := map[string]string{"password": tfaResetTestPassword}
		if temporary {
			body["newPassword"] = "Another-Horse-9!"
		}
		if rec := x.post(ctx, admin, v.ID, body); rec.Code != http.StatusOK {
			t.Fatalf("2FA reset: %d %s", rec.Code, rec.Body)
		}
		if lockedOut(v) == temporary {
			t.Errorf("2FA reset, temporary password %v: locked %v", temporary, lockedOut(v))
		}
	}
}

func asUser(h http.HandlerFunc, id, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.RemoteAddr = "198.51.100.7:40000"
	rec := httptest.NewRecorder()
	h(rec, req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, id)))
	return rec
}
