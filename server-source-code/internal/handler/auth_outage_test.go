package handler

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

var errDBDown = errors.New("failed to connect to `host=database`: dial tcp: connect: connection refused")

func wantUnavailable(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d (%s), want 503", rec.Code, strings.TrimSpace(rec.Body.String()))
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("503 has no Retry-After")
	}
	if got := errorMessage(t, rec); got != authfail.Message {
		t.Errorf("error = %q, want %q", got, authfail.Message)
	}
}

func agentRequest(method, path string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.Header.Set("X-API-ID", "patchmon_"+uuid.NewString())
	req.Header.Set("X-API-KEY", "key")
	return req
}

func TestAgentCredentialLookupFailureIsUnavailable(t *testing.T) {
	routes := []struct {
		name  string
		serve func(*store.HostsStore, http.ResponseWriter, *http.Request)
	}{
		{"websocket upgrade", func(h *store.HostsStore, w http.ResponseWriter, r *http.Request) {
			(&AgentWSHandler{hosts: h}).ServeWS(w, r)
		}},
		{"patch output", func(h *store.HostsStore, w http.ResponseWriter, r *http.Request) {
			(&PatchingHandler{hosts: h}).ServePatchOutput(w, r)
		}},
		{"update interval", func(h *store.HostsStore, w http.ResponseWriter, r *http.Request) {
			NewInstallHandler(h, nil, nil, nil, nil).ServeUpdateInterval(w, r)
		}},
		{"ping", func(h *store.HostsStore, w http.ResponseWriter, r *http.Request) {
			NewInstallHandler(h, nil, nil, nil, nil).ServePing(w, r)
		}},
	}
	for _, rt := range routes {
		t.Run(rt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			rt.serve(store.NewHostsStore(pgtest.Failing(errDBDown)), rec, agentRequest(http.MethodPost, "/"))
			wantUnavailable(t, rec)

			for _, notFound := range []error{pgx.ErrNoRows, &pgconn.PgError{Code: "22021"}} {
				rec = httptest.NewRecorder()
				rt.serve(store.NewHostsStore(pgtest.Failing(notFound)), rec, agentRequest(http.MethodPost, "/"))
				if rec.Code != http.StatusUnauthorized {
					t.Fatalf("unknown or malformed API ID (%v): status = %d, want 401", notFound, rec.Code)
				}
			}
		})
	}
}

func outageLockout(t *testing.T, maxAttempts int) *store.LoginLockoutStore {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return store.NewLoginLockoutStore(&hostctx.RedisResolver{Default: rdb}, nil, maxAttempts, 15)
}

func TestLoginLookupFailureIsUnavailableAndNotCounted(t *testing.T) {
	lockout := outageLockout(t, 1)
	h := &AuthHandler{cfg: &config.Config{JWTSecret: "outage-test-secret-0123456789abcd"}, users: store.NewUsersStore(pgtest.Failing(errDBDown)), loginLockout: lockout}

	for range 3 {
		wantUnavailable(t, postLogin(h, "alice", hardeningPassword))
	}
	id := lockout.Identifier("198.51.100.7", "alice")
	if locked, _ := lockout.IsLocked(context.Background(), id); locked {
		t.Fatal("an outage counted toward the login lockout")
	}

	h.users = store.NewUsersStore(pgtest.Failing(pgx.ErrNoRows))
	if rec := postLogin(h, "alice", hardeningPassword); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("unknown user at the lockout limit: status = %d, want 429", rec.Code)
	}
}

func TestLoginOutageStillSpendsAPasswordCheck(t *testing.T) {
	h := &AuthHandler{cfg: &config.Config{JWTSecret: "outage-test-secret-0123456789abcd"}, users: store.NewUsersStore(pgtest.Failing(errDBDown))}
	start := time.Now()
	wantUnavailable(t, postLogin(h, "alice", hardeningPassword))
	if elapsed := time.Since(start); elapsed < 20*time.Millisecond {
		t.Errorf("outage answered in %v, faster than a bcrypt comparison", elapsed)
	}
}

func refreshRequest(t *testing.T, secret, userID string) *http.Request {
	t.Helper()
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": userID, "typ": tokenTypeRefresh, "exp": time.Now().Add(time.Hour).Unix(),
	}).SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	req.AddCookie(&http.Cookie{Name: "refresh_token", Value: tok})
	return req
}

func TestRefreshLookupFailureKeepsTheSession(t *testing.T) {
	const secret = "outage-test-secret-0123456789abcd"
	h := &AuthHandler{cfg: &config.Config{JWTSecret: secret}, sessions: store.NewSessionsStore(pgtest.Failing(errDBDown))}
	rec := httptest.NewRecorder()
	h.Refresh(rec, refreshRequest(t, secret, uuid.NewString()))
	wantUnavailable(t, rec)
	if cookies := rec.Result().Cookies(); len(cookies) > 0 {
		t.Errorf("an outage cleared cookies: %v", cookies)
	}

	h.sessions = store.NewSessionsStore(pgtest.Failing(pgx.ErrNoRows))
	rec = httptest.NewRecorder()
	h.Refresh(rec, refreshRequest(t, secret, uuid.NewString()))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session: status = %d, want 401", rec.Code)
	}
}

func TestProfileLookupFailureIsUnavailable(t *testing.T) {
	h := &AuthHandler{users: store.NewUsersStore(pgtest.Failing(errDBDown))}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/profile", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.NewString()))
	rec := httptest.NewRecorder()
	h.Profile(rec, req)
	wantUnavailable(t, rec)
}

func TestAutoEnrollmentTokenLookupFailureIsUnavailable(t *testing.T) {
	enroll := func(err error) *httptest.ResponseRecorder {
		h := &AutoEnrollmentHandler{tokens: store.NewAutoEnrollmentStore(pgtest.Failing(err))}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auto-enrollment/enroll", strings.NewReader("{}"))
		req.Header.Set("X-Auto-Enrollment-Key", "patchmon_ae_x")
		req.Header.Set("X-Auto-Enrollment-Secret", "secret")
		rec := httptest.NewRecorder()
		h.Enroll(rec, req)
		return rec
	}
	wantUnavailable(t, enroll(errDBDown))
	if rec := enroll(pgx.ErrNoRows); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unknown token: status = %d, want 401", rec.Code)
	}
}

func TestCalendarFeedLookupFailureIsUnavailable(t *testing.T) {
	serve := func(err error) *httptest.ResponseRecorder {
		h := &CalendarHandler{store: store.NewCalendarStore(pgtest.Failing(err))}
		secret := base64.RawURLEncoding.EncodeToString(make([]byte, feedSecretBytes))
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("feedId", uuid.NewString())
		rctx.URLParams.Add("secret", secret)
		req := httptest.NewRequest(http.MethodGet, "/calendar-feed/x/y.ics", nil)
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		rec := httptest.NewRecorder()
		h.ServeFeed(rec, req)
		return rec
	}
	wantUnavailable(t, serve(errDBDown))
	if rec := serve(pgx.ErrNoRows); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown feed: status = %d, want 404", rec.Code)
	}
}
