package authfail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestOutage(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"no rows", pgx.ErrNoRows, false},
		{"wrapped no rows", fmt.Errorf("get host: %w", pgx.ErrNoRows), false},
		{"connection refused", errors.New("failed to connect to `host=db`: dial tcp: connection refused"), true},
		{"invalid byte sequence from input", fmt.Errorf("get host: %w", &pgconn.PgError{Code: "22021"}), false},
		{"server shutting down", &pgconn.PgError{Code: "57P01"}, true},
	}
	for _, c := range cases {
		if got := Outage(c.err); got != c.want {
			t.Errorf("%s: Outage = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestWriteUnavailable(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteUnavailable(rec, "test", errors.New("down"))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != RetryAfterSeconds {
		t.Errorf("Retry-After = %q, want %q", got, RetryAfterSeconds)
	}
	var body map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil || body["error"] != Message {
		t.Errorf("body = %v (%v), want {error: %q}", body, err, Message)
	}
}

func TestWriteUnavailableTruncatesLoggedInput(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(prev)
	WriteUnavailable(httptest.NewRecorder(), "test", errors.New("down"), "api_id", strings.Repeat("x", 100000))
	if buf.Len() > 1024 {
		t.Errorf("log line is %d bytes, want attacker input truncated", buf.Len())
	}
}

func TestWriteUnavailableDoesNotLogACancelledRequest(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(prev)

	rec := httptest.NewRecorder()
	WriteUnavailable(rec, "test", fmt.Errorf("get user: %w", context.Canceled))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if buf.Len() != 0 {
		t.Errorf("a cancelled request was logged: %s", buf.String())
	}

	WriteUnavailable(httptest.NewRecorder(), "test", errors.New("down"))
	if !strings.Contains(buf.String(), "test: lookup failed") {
		t.Errorf("an outage was not logged: %q", buf.String())
	}
}
