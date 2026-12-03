// Package authfail tells a credential that does not match from a lookup that
// could not run, so an outage is answered 503 rather than as a failed sign-in.
package authfail

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// RetryAfterSeconds is the Retry-After value sent with every 503 from this package.
const RetryAfterSeconds = "5"

// Message is the error text sent with every 503 from this package.
const Message = "Temporarily unavailable, try again shortly"

// Outage reports whether err is a failed lookup rather than a missing row.
// A data exception (SQLSTATE class 22) comes from the caller's input, so it is not an outage.
func Outage(err error) bool {
	if err == nil || errors.Is(err, pgx.ErrNoRows) {
		return false
	}
	var pgErr *pgconn.PgError
	return !errors.As(err, &pgErr) || len(pgErr.Code) < 2 || pgErr.Code[:2] != "22"
}

const maxLoggedValue = 64

// WriteUnavailable logs err against what and answers 503 with Retry-After.
func WriteUnavailable(w http.ResponseWriter, what string, err error, attrs ...any) {
	if !errors.Is(err, context.Canceled) {
		logged := make([]any, 0, len(attrs)+2)
		logged = append(logged, "error", err)
		for _, a := range attrs {
			if v, ok := a.(string); ok && len(v) > maxLoggedValue {
				a = strings.ToValidUTF8(v[:maxLoggedValue], "") + "..."
			}
			logged = append(logged, a)
		}
		slog.Error(what+": lookup failed", logged...)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Retry-After", RetryAfterSeconds)
	w.WriteHeader(http.StatusServiceUnavailable)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": Message})
}
