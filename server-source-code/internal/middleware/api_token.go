package middleware

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

// UserApiTokenPrefix starts every user API token.
const UserApiTokenPrefix = "patchmon_at_"

const (
	apiTokenRoutePrefix      = "/api/v1"
	apiTokenLastUsedInterval = time.Minute
)

type apiTokenScopesKey struct{}

// ApiTokenScopes are the permissions a user API token may be granted. Accounts,
// settings, notification destinations, remote access and billing are never
// grantable: they lead to credentials or to wider access than the token has.
var ApiTokenScopes = []string{
	"can_view_dashboard",
	"can_view_hosts",
	"can_manage_hosts",
	"can_view_packages",
	"can_view_reports",
	"can_view_notification_logs",
	"can_manage_patching",
	"can_manage_compliance",
	"can_manage_docker",
	"can_manage_alerts",
	"can_manage_automation",
}

// HashUserApiToken returns the digest under which a token is stored.
func HashUserApiToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func apiTokenScopes(ctx context.Context) ([]string, bool) {
	scopes, ok := ctx.Value(apiTokenScopesKey{}).([]string)
	return scopes, ok
}

func intersect(a, b []string) []string {
	var out []string
	for _, v := range a {
		if slices.Contains(b, v) {
			out = append(out, v)
		}
	}
	return out
}

// AuthWithUserApiToken authenticates bearer tokens carrying UserApiTokenPrefix
// against user_api_tokens and leaves every other request to the session check.
// Only the Authorization header is considered, so a token is never ambient.
func AuthWithUserApiToken(
	cfg *config.Config,
	sessionsStore *store.SessionsStore,
	cfgResolver *hostctx.ConfigResolver,
	apiTokens *store.UserApiTokenStore,
	log *slog.Logger,
) func(http.Handler) http.Handler {
	sessionAuth := AuthWithSessionCheck(cfg, sessionsStore, cfgResolver, log)
	return func(next http.Handler) http.Handler {
		viaSession := sessionAuth(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, source := extractToken(r)
			if source != "header" || !strings.HasPrefix(token, UserApiTokenPrefix) {
				viaSession.ServeHTTP(w, r)
				return
			}
			serveWithApiToken(apiTokens, log, next, w, r, token)
		})
	}
}

func serveWithApiToken(tokens *store.UserApiTokenStore, log *slog.Logger, next http.Handler, w http.ResponseWriter, r *http.Request, rawToken string) {
	row, err := tokens.GetByHash(r.Context(), HashUserApiToken(rawToken))
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSONError(w, http.StatusUnauthorized, "Invalid API token")
		return
	}
	if err != nil {
		if log != nil {
			log.Error("api token lookup failed", "path", r.URL.Path, "error", err)
		}
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is temporarily unavailable")
		return
	}
	now := time.Now()
	if row.ExpiresAt.Valid && !now.Before(row.ExpiresAt.Time) {
		writeJSONError(w, http.StatusUnauthorized, "API token expired")
		return
	}
	if !row.UIsActive {
		writeJSONError(w, http.StatusUnauthorized, "User account is inactive")
		return
	}
	if row.PasswordChangePending {
		writeAccountSetupRequired(w, PasswordChangeRequiredCode, "Password change required")
		return
	}
	if row.TfaEnrolmentPending {
		writeAccountSetupRequired(w, TfaEnrolmentRequiredCode, "Two-factor enrolment required")
		return
	}
	// Middleware on a chi group runs after routing, so the pattern is complete here.
	pattern := strings.TrimPrefix(chi.RouteContext(r.Context()).RoutePattern(), apiTokenRoutePrefix)
	if !ApiTokenRouteAllowed(r.Method, pattern) {
		writeJSONError(w, http.StatusForbidden, "This endpoint is not available to API tokens")
		return
	}
	if !row.LastUsedAt.Valid || now.Sub(row.LastUsedAt.Time) >= apiTokenLastUsedInterval {
		if err := tokens.UpdateLastUsed(r.Context(), row.ID); err != nil && log != nil {
			log.Warn("api token last_used_at update failed", "token_id", row.ID, "error", err)
		}
	}

	ctx := context.WithValue(r.Context(), UserIDKey, row.UID)
	ctx = context.WithValue(ctx, UserRoleKey, row.URole)
	ctx = context.WithValue(ctx, apiTokenScopesKey{}, row.Scopes)
	next.ServeHTTP(w, r.WithContext(ctx))
}
