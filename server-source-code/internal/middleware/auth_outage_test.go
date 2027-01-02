package middleware

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

var errDBDown = errors.New("failed to connect to `host=database`: dial tcp: connect: connection refused")

var reached = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

func checkUnavailable(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d (%s), want 503", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("503 has no Retry-After")
	}
}

func TestSessionLookupFailureIsUnavailable(t *testing.T) {
	cfg := &config.Config{JWTSecret: "outage-test-secret-0123456789abcd"}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": "u1", "role": "admin", "sessionId": "s1", "typ": tokenTypeAccess,
	}).SignedString([]byte(cfg.JWTSecret))
	if err != nil {
		t.Fatal(err)
	}
	serve := func(lookupErr error) *httptest.ResponseRecorder {
		mw := AuthWithSessionCheck(cfg, store.NewSessionsStore(pgtest.Failing(lookupErr)), nil, nil)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/hosts", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		mw(reached).ServeHTTP(rec, req)
		return rec
	}
	checkUnavailable(t, serve(errDBDown))
	if rec := serve(pgx.ErrNoRows); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session: status = %d, want 401", rec.Code)
	}
}

func TestPermissionLookupFailureIsUnavailable(t *testing.T) {
	serve := func(lookupErr error) *httptest.ResponseRecorder {
		mw := RequirePermission("can_view_hosts", store.NewPermissionsStore(pgtest.Failing(lookupErr)))
		req := httptest.NewRequest(http.MethodGet, "/api/v1/hosts", nil)
		req = req.WithContext(context.WithValue(req.Context(), UserRoleKey, "admin"))
		rec := httptest.NewRecorder()
		mw(reached).ServeHTTP(rec, req)
		return rec
	}
	checkUnavailable(t, serve(errDBDown))
	if rec := serve(pgx.ErrNoRows); rec.Code != http.StatusForbidden {
		t.Fatalf("unknown role: status = %d, want 403", rec.Code)
	}
}

func TestAPICredentialLookupFailureIsUnavailable(t *testing.T) {
	serve := func(lookupErr error) *httptest.ResponseRecorder {
		mw := ApiAuth(store.NewAutoEnrollmentStore(pgtest.Failing(lookupErr)), nil, nil)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/api/hosts", nil)
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("key:secret")))
		rec := httptest.NewRecorder()
		mw(reached).ServeHTTP(rec, req)
		return rec
	}
	checkUnavailable(t, serve(errDBDown))
	if rec := serve(pgx.ErrNoRows); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unknown key: status = %d, want 401", rec.Code)
	}
}
