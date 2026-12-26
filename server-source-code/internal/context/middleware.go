package context

import (
	stdctx "context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/redis/go-redis/v9"
)

const reloadSecretHeader = "X-Registry-Reload-Secret"

// secureCompare performs a constant-time comparison to prevent timing attacks on secrets.
func secureCompare(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// RequireSecretHeader admits only requests whose header carries the configured secret; an empty secret admits none.
func RequireSecretHeader(header, secret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if secret == "" || !secureCompare(r.Header.Get(header), secret) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireRegisteredHost answers 404 unknown_context unless X-Forwarded-Host names an active context in the registry.
func RequireRegisteredHost(registry *Registry) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if registry.GetByHost(ForwardedHost(r)) == nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "No context matches this host", "code": "unknown_context"})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RegistryReloadHandler returns a handler for POST /api/v1/internal/reload-registry-map.
// Triggers an immediate refresh of the registry cache. Used by the provisioner
// after creating a host so new hosts are visible without waiting for the 5-min poll.
func RegistryReloadHandler(registry *Registry, reloadSecret string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if reloadSecret != "" && !secureCompare(r.Header.Get(reloadSecretHeader), reloadSecret) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if registry != nil {
			_ = registry.Reload(r.Context())
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}
}

// Middleware returns a middleware that resolves the host from X-Forwarded-Host,
// injects the host's database and Redis client into context, and returns 503 if the host is not found.
// When X-Forwarded-Host is absent (e.g. health checks, direct connections), defaultDB and defaultRDB are injected if non-nil.
func Middleware(registry *Registry, poolCache *PoolCache, redisCache *RedisCache, defaultDB *database.DB, defaultRDB *redis.Client, reloadSecret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		serveDefault := func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			if defaultDB != nil {
				ctx = WithDB(ctx, defaultDB)
			}
			if defaultRDB != nil {
				ctx = WithRedis(ctx, defaultRDB)
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.TrimSpace(ForwardedHostHeader(r)) == "" {
				serveDefault(w, r)
				return
			}

			if registry == nil || poolCache == nil {
				next.ServeHTTP(w, r)
				return
			}

			host := ForwardedHost(r)
			entry := registry.GetByHost(host)
			db, release, err := poolCache.acquire(withPatience(r.Context(), requestPatience(r)), entry)
			if errors.Is(err, ErrUpgrading) {
				if r.URL.Path == healthPath {
					serveDefault(w, r)
					return
				}
				writeUpgrading(w, r)
				return
			}
			if err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]string{
					"error": "service temporarily unavailable",
					"code":  "db_error",
				})
				return
			}
			if db == nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]string{
					"error": "host not found or suspended",
					"code":  "host_not_found",
				})
				return
			}

			defer release()

			ctx := WithDB(r.Context(), db)
			ctx = WithEntry(ctx, entry)
			ctx = stdctx.WithValue(ctx, requestHostContextKey, host)

			// Resolve per-host Redis; falls back to defaultRDB if no Redis credentials in registry.
			if redisCache != nil {
				rdb, rdbErr := redisCache.GetOrCreate(r.Context(), host)
				if rdbErr != nil {
					// Log but don't block - fall back to default Redis rather than returning 503.
					rdb = redisCache.Default()
				}
				if rdb != nil {
					ctx = WithRedis(ctx, rdb)
				}
			} else if defaultRDB != nil {
				ctx = WithRedis(ctx, defaultRDB)
			}

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// HostEvictor is a per-context cache dropped when a context changes out of band.
// New caches should implement this and be passed to ReloadHandler.
type HostEvictor interface {
	EvictHost(host string)
}

// ReloadHandler returns a handler for POST /internal/reload that evicts a host from the pool and Redis caches.
// Requires X-Registry-Reload-Secret header to match reloadSecret.
// Query param: host (the host to evict).
// extra receives any additional per-context caches to evict for the same host.
func ReloadHandler(poolCache *PoolCache, redisCache *RedisCache, reloadSecret string, extra ...HostEvictor) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if reloadSecret != "" && !secureCompare(r.Header.Get(reloadSecretHeader), reloadSecret) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		host := r.URL.Query().Get("host")
		if host == "" {
			http.Error(w, "host query param required", http.StatusBadRequest)
			return
		}
		host = poolCache.CanonicalHost(host)
		if poolCache != nil {
			poolCache.Evict(host)
		}
		if redisCache != nil {
			redisCache.Evict(host)
		}
		for _, e := range extra {
			if e != nil {
				e.EvictHost(host)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}
}

// Historical note: a /api/v1/internal/migrate-tenant handler lived here
// until the legacy-import control plane was redrawn. It let the manager
// force a tenant DB through migrate.Run synchronously after a pg_restore
// so schema failures would surface in the import wizard instead of on
// first-user-login.
//
// That endpoint has been removed deliberately:
//
//   - Schema migrations are already run lazily under the per-host lock in
//     PoolCache.GetOrCreate (see pool_cache.go) on the first real
//     request to a tenant. For a legacy import that means the
//     provisioner finishes pg_restore, flips the tenant to `active`,
//     and the first HTTP request to the tenant host lazy-migrates via
//     the normal middleware path.
//   - The old synchronous handler existed *only* for wizard-UI visibility
//     and had no business logic of its own. Its removal lets the manager
//     stop talking to this server directly — the manager now only
//     speaks to each region's provisioner, which is the architectural
//     boundary we actually want.
//
// If synchronous visibility ever becomes a product need again, the
// right place for it is a passthrough on the provisioner, not a second
// internal route on this server.
