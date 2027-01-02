package mcpserver

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestConsentPageLookupFailureIsUnavailable(t *testing.T) {
	serve := func(lookupErr error) *httptest.ResponseRecorder {
		s, err := New(Config{Issuer: "http://localhost:3000", Secret: []byte(strings.Repeat("s", 32)), Clients: []Client{{ID: "test", Name: "Test app", RedirectURIs: []string{"http://127.0.0.1:8089/callback"}}}}, pgtest.Failing(lookupErr), slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil {
			t.Fatal(err)
		}
		q := url.Values{"client_id": {"test"}, "redirect_uri": {"http://127.0.0.1:8089/callback"}, "response_type": {"code"}, "scope": {HostsRead}, "state": {strings.Repeat("state", 8)}, "resource": {"http://localhost:3000" + Endpoint}, "code_challenge": {strings.Repeat("c", 43)}, "code_challenge_method": {"S256"}}
		req := httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil)
		ctx := context.WithValue(req.Context(), middleware.UserIDKey, uuid.NewString())
		ctx = context.WithValue(ctx, middleware.SessionIDKey, uuid.NewString())
		rec := httptest.NewRecorder()
		s.Authorize(rec, req.WithContext(ctx))
		return rec
	}
	rec := serve(errStoreDown)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("status = %d (%s), Retry-After %q, want 503 with Retry-After", rec.Code, strings.TrimSpace(rec.Body.String()), rec.Header().Get("Retry-After"))
	}
	if rec.Header().Get("Location") != "" {
		t.Errorf("an outage redirected to %q", rec.Header().Get("Location"))
	}
	if rec := serve(pgx.ErrNoRows); rec.Code != http.StatusForbidden {
		t.Fatalf("unknown user: status = %d, want 403", rec.Code)
	}
}

func TestConsentPageClientLookupFailureIsUnavailable(t *testing.T) {
	f := newFixture(t)
	q := f.authorizeQuery()
	q.Set("client_id", "registered-in-the-database")
	real := f.s.db
	for n := range int64(3) {
		f.s.db = pgtest.FailingAfter(f.db, n, errStoreDown)
		rec := f.browser(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
			t.Fatalf("lookup %d failing: status = %d (%s), want 503 with Retry-After", n+1, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
	}
	f.s.db = real
	if rec := f.browser(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown client: status = %d, want 400", rec.Code)
	}
}
