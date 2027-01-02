package middleware

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"log/slog"

	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientip"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"golang.org/x/crypto/bcrypt"
)

const ApiTokenKey contextKey = "api_token"

// apiError writes a JSON error response for scoped API (doc parity).
func apiError(w http.ResponseWriter, code int, errorMsg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": errorMsg})
}

// ApiAuth returns a middleware that validates Basic Auth with an API scoped credential
// (auto_enrollment_tokens where metadata.integration_type == "api"), updates last_used_at,
// and attaches the token to the request context.
// Pass a logger for debug-level API auth logging.
func ApiAuth(tokens *store.AutoEnrollmentStore, redis *hostctx.RedisResolver, log *slog.Logger) func(http.Handler) http.Handler {
	return apiAuth(tokens, store.IntegrationTypeAPI, &signInLimit{redis: redis}, log)
}

// ApiAuthForIntegration returns a middleware that validates Basic Auth with an API token
// (auto_enrollment_tokens where metadata.integration_type == integrationType), updates last_used_at,
// and attaches the token to the request context.
// Use for integration-specific endpoints (e.g. "gethomepage").
func ApiAuthForIntegration(tokens *store.AutoEnrollmentStore, integrationType string, log *slog.Logger) func(http.Handler) http.Handler {
	return apiAuth(tokens, integrationType, nil, log)
}

// noSuchSecret has the cost of the stored secrets, so that an unknown key takes as long as a wrong secret.
var noSuchSecret = sync.OnceValue(func() []byte {
	hash, err := bcrypt.GenerateFromPassword([]byte("no such secret"), 10)
	if err != nil {
		panic(err)
	}
	return hash
})

const wrongAPICredentials = "Invalid API key or secret"

func apiAuth(tokens *store.AutoEnrollmentStore, integrationType string, limit *signInLimit, log *slog.Logger) func(http.Handler) http.Handler {
	// A type missing from store.IsIntegrationType would still be allowed to enrol hosts.
	if !store.IsIntegrationType(integrationType) {
		panic("api_auth: unregistered integration type " + integrationType)
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			auth := r.Header.Get("Authorization")
			if auth == "" || !strings.HasPrefix(auth, "Basic ") {
				if log != nil {
					log.Debug("api_auth failed: missing or invalid authorization header", "path", r.URL.Path)
				}
				apiError(w, http.StatusUnauthorized, "Missing or invalid authorization header")
				return
			}
			encoded := strings.TrimSpace(strings.TrimPrefix(auth, "Basic "))
			decoded, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				if log != nil {
					log.Debug("api_auth failed: base64 decode error", "path", r.URL.Path, "error", err)
				}
				apiError(w, http.StatusUnauthorized, "Missing or invalid authorization header")
				return
			}
			parts := strings.SplitN(string(decoded), ":", 2)
			if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
				if log != nil {
					log.Debug("api_auth failed: invalid credentials format", "path", r.URL.Path)
				}
				apiError(w, http.StatusUnauthorized, "Invalid credentials format")
				return
			}
			apiKey, apiSecret := parts[0], parts[1]

			if log != nil {
				log.Debug("api_auth validating", "path", LogPath(r), "api_key", apiKey)
			}
			if !plainText(apiKey) || !plainText(apiSecret) {
				apiError(w, http.StatusUnauthorized, wrongAPICredentials)
				return
			}
			checked := func(bool) {}
			if limit != nil {
				if checked = limit.allow(w, r, apiKey, apiSecret); checked == nil {
					return
				}
			}

			ctx := r.Context()
			token, err := tokens.GetByKey(ctx, apiKey)
			if authfail.Outage(err) {
				checked(false)
				authfail.WriteUnavailable(w, "api_auth", err, "path", LogPath(r))
				return
			}
			hash := []byte(token.TokenSecret)
			if err != nil {
				hash = noSuchSecret()
			}
			if wrong := bcrypt.CompareHashAndPassword(hash, []byte(apiSecret)); err != nil || wrong != nil {
				if log != nil {
					log.Debug("api_auth failed: unknown key or wrong secret", "path", LogPath(r), "api_key", apiKey)
				}
				apiError(w, http.StatusUnauthorized, wrongAPICredentials)
				return
			}
			if !token.IsActive {
				if log != nil {
					log.Debug("api_auth failed: token disabled", "path", LogPath(r), "token_id", token.ID)
				}
				apiError(w, http.StatusUnauthorized, "API key is disabled")
				return
			}

			if token.ExpiresAt.Valid && token.ExpiresAt.Time.Before(time.Now()) {
				if log != nil {
					log.Debug("api_auth failed: token expired", "path", LogPath(r), "token_id", token.ID)
				}
				apiError(w, http.StatusUnauthorized, "API key has expired")
				return
			}
			checked(true)

			if tokenType := store.TokenIntegrationType(token.Metadata); tokenType != integrationType {
				if log != nil {
					log.Debug("api_auth failed: wrong integration type", "path", LogPath(r), "type", tokenType)
				}
				apiError(w, http.StatusUnauthorized, "Invalid API key type")
				return
			}

			if len(token.AllowedIpRanges) > 0 {
				clientIP := clientIPFromRequest(r)
				if !IPAllowed(clientIP, token.AllowedIpRanges) {
					if log != nil {
						log.Debug("api_auth failed: IP not allowed", "path", r.URL.Path, "client_ip", clientIP)
					}
					apiError(w, http.StatusForbidden, "IP address not allowed")
					return
				}
			}

			_ = tokens.UpdateLastUsedAt(ctx, token.ID)

			if log != nil {
				log.Debug("api_auth success", "path", r.URL.Path, "token_id", token.ID)
			}

			ctx = context.WithValue(ctx, ApiTokenKey, &token)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// GetApiToken returns the API token from the request context, or nil.
// Must be called from a handler after ApiAuth middleware.
func GetApiToken(ctx context.Context) *db.AutoEnrollmentToken {
	v := ctx.Value(ApiTokenKey)
	if v == nil {
		return nil
	}
	t, _ := v.(*db.AutoEnrollmentToken)
	return t
}

// clientIPFromRequest returns the client IP resolved by the RealIP middleware.
//
// It must not read X-Forwarded-For directly: the leftmost entry is
// client-supplied, so IP allowlists built on it could be bypassed by sending
// the header.
func clientIPFromRequest(r *http.Request) string {
	if ip := clientip.FromRequest(r); ip != "" {
		return ip
	}
	return r.RemoteAddr
}

// AddressRange reads an entry of an IP allow list as the sign-in check does: one address, or a range in CIDR form.
func AddressRange(entry string) (*net.IPNet, bool) {
	entry = strings.TrimSpace(entry)
	if _, network, err := net.ParseCIDR(entry); err == nil {
		ones, bits := network.Mask.Size()
		if v4 := network.IP.To4(); v4 != nil && bits == 128 {
			return &net.IPNet{IP: v4, Mask: net.CIDRMask(ones-96, 32)}, true
		}
		return network, true
	}
	ip := net.ParseIP(entry)
	if ip == nil {
		return nil, false
	}
	if v4 := ip.To4(); v4 != nil {
		return &net.IPNet{IP: v4, Mask: net.CIDRMask(32, 32)}, true
	}
	return &net.IPNet{IP: ip, Mask: net.CIDRMask(128, 128)}, true
}

// IPAllowed returns true if clientIP matches any of the allowed ranges (exact IP or CIDR).
func IPAllowed(clientIP string, allowedRanges []string) bool {
	client := net.ParseIP(clientIP)
	return client != nil && slices.ContainsFunc(allowedRanges, func(entry string) bool {
		network, ok := AddressRange(entry)
		return ok && network.Contains(client)
	})
}
