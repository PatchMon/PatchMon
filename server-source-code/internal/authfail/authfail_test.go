package authfail

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5"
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
