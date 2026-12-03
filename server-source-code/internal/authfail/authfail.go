// Package authfail tells a credential that does not match from a lookup that
// could not run, so an outage is answered 503 rather than as a failed sign-in.
package authfail

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// RetryAfterSeconds is the Retry-After value sent with every 503 from this package.
const RetryAfterSeconds = "5"

// Message is the error text sent with every 503 from this package.
const Message = "Temporarily unavailable, try again shortly"

// Outage reports whether err is a failed lookup rather than a missing row.
func Outage(err error) bool {
	return err != nil && !errors.Is(err, pgx.ErrNoRows)
}

// WriteUnavailable logs err against what and answers 503 with Retry-After.
func WriteUnavailable(w http.ResponseWriter, what string, err error, attrs ...any) {
	slog.Error(what+": lookup failed", append([]any{"error", err}, attrs...)...)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Retry-After", RetryAfterSeconds)
	w.WriteHeader(http.StatusServiceUnavailable)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": Message})
}
