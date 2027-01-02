package server

import (
	"context"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	redisclient "github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
)

const minDeliverySecretLen = 32

// deliverySecretRefusal says why LICENSE_DELIVERY_SECRET cannot be used, or "" when it can.
func deliverySecretRefusal(cfg *config.Config) string {
	secret := cfg.LicenseDeliverySecret
	if utf8.RuneCountInString(secret) < minDeliverySecretLen {
		return "LICENSE_DELIVERY_SECRET is shorter than 32 characters"
	}
	if cfg.RegistryReloadSecret != "" && subtle.ConstantTimeCompare([]byte(secret), []byte(cfg.RegistryReloadSecret)) == 1 {
		return "LICENSE_DELIVERY_SECRET must differ from REGISTRY_RELOAD_SECRET"
	}
	return ""
}

type internalRouterDeps struct {
	cfg         *config.Config
	db          *database.DB
	rdb         *redisclient.Client
	registry    *hostctx.Registry
	poolCache   *hostctx.PoolCache
	redisCache  *hostctx.RedisCache
	cfgResolver *hostctx.ConfigResolver
	licence     *handler.LicenseHandler
	log         *slog.Logger
}

func newInternalRouter(d internalRouterDeps) http.Handler {
	if d.registry == nil || d.poolCache == nil || d.cfg.LicenseDeliverySecret == "" {
		return nil
	}
	log := d.log
	if log == nil {
		log = slog.Default()
	}
	if reason := deliverySecretRefusal(d.cfg); reason != "" {
		log.Error("internal listener not built; platform licence delivery is off", "reason", reason)
		return nil
	}
	ir := chi.NewRouter()
	ir.Use(middleware.RequestID())
	ir.Use(internalRequestLog(log, &warnLimiter{every: 10 * time.Second}))
	ir.Use(middleware.Recovery(log))
	ir.Use(hostctx.RequireSecretHeader("X-Licence-Delivery-Secret", d.cfg.LicenseDeliverySecret))
	ir.Use(hostctx.RequireRegisteredHost(d.registry))
	ir.Use(hostctx.PlatformRequest)
	ir.Use(hostctx.Middleware(d.registry, d.poolCache, d.redisCache, d.db, d.rdb, d.cfg.RegistryReloadSecret))
	ir.Use(noteContextHost)
	ir.Use(middleware.Timeout(60 * time.Second))
	ir.Use(middleware.BodyLimitFor(d.cfgResolver, func(rc *config.ResolvedConfig) int64 { return rc.JSONBodyLimitBytes }))
	ir.Post("/api/v1/internal/license/key", d.licence.InternalKey)
	ir.Post("/api/v1/internal/license/refresh", d.licence.InternalRefresh)
	return ir
}

type internalRequest struct {
	contextHost string
}

type internalRequestKey struct{}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

type warnLimiter struct {
	every      time.Duration
	mu         sync.Mutex
	last       time.Time
	suppressed int
}

func (l *warnLimiter) allow(now time.Time) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.last.IsZero() && now.Sub(l.last) < l.every {
		l.suppressed++
		return false, 0
	}
	n := l.suppressed
	l.last, l.suppressed = now, 0
	return true, n
}

// internalRequestLog logs one line per platform request; it never logs headers or bodies.
func internalRequestLog(log *slog.Logger, unauthorised *warnLimiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			info := &internalRequest{}
			sw := &statusWriter{ResponseWriter: w}
			next.ServeHTTP(sw, r.WithContext(context.WithValue(r.Context(), internalRequestKey{}, info)))
			id, _ := r.Context().Value(middleware.RequestIDKey).(string)
			if sw.status == 0 {
				sw.status = http.StatusOK
			}
			attrs := []any{"request_id", id, "remote", r.RemoteAddr, "method", r.Method, "path", r.URL.Path,
				"context", info.contextHost, "status", sw.status, "duration_ms", time.Since(start).Milliseconds()}
			if sw.status == http.StatusUnauthorized {
				if ok, suppressed := unauthorised.allow(time.Now()); ok {
					log.Warn("internal request refused: bad delivery secret", append(attrs, "suppressed_since_last", suppressed)...)
				}
				return
			}
			log.Info("internal request", attrs...)
		})
	}
}

func noteContextHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if info, ok := r.Context().Value(internalRequestKey{}).(*internalRequest); ok {
			info.contextHost = hostctx.TenantHostKey(r.Context())
		}
		next.ServeHTTP(w, r)
	})
}
