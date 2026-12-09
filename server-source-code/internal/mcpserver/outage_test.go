package mcpserver

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestTokenStoreFailureIsUnavailable(t *testing.T) {
	serve := func(lookupErr error) *httptest.ResponseRecorder {
		s, err := New(Config{Issuer: "http://localhost:3000", Secret: []byte(strings.Repeat("s", 32))}, pgtest.Failing(lookupErr), slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, Endpoint, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer ory_at_abc.def")
		rec := httptest.NewRecorder()
		s.MCP(rec, req)
		return rec
	}
	rec := serve(errors.New("failed to connect to `host=database`: dial tcp: connect: connection refused"))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("status = %d, Retry-After %q, want 503 with Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}
	if rec := serve(pgx.ErrNoRows); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unknown token: status = %d, want 401", rec.Code)
	}
	if rec := serve(&pgconn.PgError{Code: "22021"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("token the database rejects: status = %d, want 401", rec.Code)
	}
}
