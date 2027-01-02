package context

import (
	stdctx "context"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/redis/go-redis/v9"
)

type contextKey string

const dbContextKey contextKey = "request_db"
const redisContextKey contextKey = "request_rdb"
const entryContextKey contextKey = "host_entry"
const requestHostContextKey contextKey = "request_host"

// WithDB injects the request's database into the context.
func WithDB(ctx stdctx.Context, db *database.DB) stdctx.Context {
	return stdctx.WithValue(ctx, dbContextKey, db)
}

// DBFromContext returns the request's database from the context, or nil if not set.
func DBFromContext(ctx stdctx.Context) *database.DB {
	v := ctx.Value(dbContextKey)
	if v == nil {
		return nil
	}
	db, _ := v.(*database.DB)
	return db
}

// DBResolver resolves the database for a request: DB from context, or default.
// Pass to stores so they use the correct DB per request.
type DBResolver struct {
	Default *database.DB
}

// DB returns the request's database from context, or the default if not set.
func (r *DBResolver) DB(ctx stdctx.Context) *database.DB {
	if r == nil {
		return nil
	}
	if db := DBFromContext(ctx); db != nil {
		return db
	}
	return r.Default
}

// WithRedis injects the request's Redis client into the context.
func WithRedis(ctx stdctx.Context, rdb *redis.Client) stdctx.Context {
	return stdctx.WithValue(ctx, redisContextKey, rdb)
}

// RedisFromContext returns the request's Redis client from the context, or nil if not set.
func RedisFromContext(ctx stdctx.Context) *redis.Client {
	v := ctx.Value(redisContextKey)
	if v == nil {
		return nil
	}
	rdb, _ := v.(*redis.Client)
	return rdb
}

// RedisResolver resolves the Redis client for a request: client from context, or default.
// Pass to stores so they use the correct Redis client per request.
type RedisResolver struct {
	Default *redis.Client
}

// RDB returns the request's Redis client from context, or the default if not set.
func (r *RedisResolver) RDB(ctx stdctx.Context) *redis.Client {
	if r == nil {
		return nil
	}
	if rdb := RedisFromContext(ctx); rdb != nil {
		return rdb
	}
	return r.Default
}

// WithEntry injects the host registry entry into the context.
func WithEntry(ctx stdctx.Context, e *Entry) stdctx.Context {
	return stdctx.WithValue(ctx, entryContextKey, e)
}

// EntryFromContext returns the host registry entry from the context, or nil if not set.
func EntryFromContext(ctx stdctx.Context) *Entry {
	v := ctx.Value(entryContextKey)
	if v == nil {
		return nil
	}
	e, _ := v.(*Entry)
	return e
}

// RequestHost is the hostname the browser used. Never an identity: use TenantHostKey.
func RequestHost(ctx stdctx.Context) string {
	h, _ := ctx.Value(requestHostContextKey).(string)
	return h
}

func ForwardedHostHeader(r *http.Request) string {
	return strings.Join(r.Header.Values("X-Forwarded-Host"), ",")
}

// Rightmost entry of every header line: an appending proxy puts its own value after whatever the client sent.
func ForwardedHost(r *http.Request) string {
	parts := strings.Split(ForwardedHostHeader(r), ",")
	for i := len(parts) - 1; i >= 0; i-- {
		if p := strings.TrimSpace(parts[i]); p != "" {
			return p
		}
	}
	return ""
}

func JobHost(r *http.Request) string {
	if e := EntryFromContext(r.Context()); e != nil && e.Host != "" {
		return e.Host
	}
	if mainWorkspaces(r.Context()) != nil {
		return ""
	}
	return ProxyName(r)
}

// ProxyName is what the proxy says the request was sent to, for display. Never an identity.
func ProxyName(r *http.Request) string {
	return strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
}

func (e *Entry) HasHostname(name string) bool {
	if e == nil || strings.TrimSpace(name) == "" {
		return false
	}
	if SameContextHost(e.Host, name) {
		return true
	}
	for _, a := range e.Aliases {
		if SameContextHost(a, name) {
			return true
		}
	}
	return false
}

// TenantHostKey returns the canonical per-context identifier (the domain/host) for jobs and Redis.
// Empty when not in multi-host context.
func TenantHostKey(ctx stdctx.Context) string {
	e := EntryFromContext(ctx)
	if e == nil {
		return ""
	}
	return e.Host
}

// Identity is the Entry.Identity of ctx's context, empty when ctx has none.
func Identity(ctx stdctx.Context) string { return EntryFromContext(ctx).Identity() }

// ContextID is the registry ID of ctx's context, empty when ctx has none.
func ContextID(ctx stdctx.Context) string {
	if e := EntryFromContext(ctx); e != nil {
		return e.ID
	}
	return ""
}

// Unlike the core module list, an unset, empty or "*" value grants nothing here.
func EntryGrants(e *Entry, key string) bool {
	if e == nil || e.Modules == nil || key == "" || key == "*" {
		return false
	}
	for _, m := range strings.Split(*e.Modules, ",") {
		if strings.TrimSpace(m) == key {
			return true
		}
	}
	return false
}

// SameContextHost reports whether two context host values name one context, matched as the registry
// matches hosts: trimmed and case-insensitive.
func SameContextHost(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// Set once at startup when a registry is configured.
var multiContext atomic.Bool

// EnableMultiContextChecks turns on the unprefixed-key warning in TenantKey.
func EnableMultiContextChecks() { multiContext.Store(true) }

// MultiContextEnabled reports whether this process serves more than one context.
func MultiContextEnabled() bool { return multiContext.Load() }

// TenantKey prefixes a Redis key with the context domain for multi-host isolation.
// In single-context mode (no entry in context), returns the key unchanged.
// Example: TenantKey(ctx, "ssh:ticket:abc") -> "t:ctx1.patchmon.cloud:ssh:ticket:abc"
//
// Redis is shared across contexts, so this prefix is the only boundary there.
// A worker's context carries no entry (only the HTTP middleware sets one), so
// workers must use workerTenantKey with the payload host or inject WithEntry.
func TenantKey(ctx stdctx.Context, key string) string {
	if e := EntryFromContext(ctx); e != nil && e.Host != "" {
		return "t:" + e.Host + ":" + key
	}
	if multiContext.Load() && mainWorkspaces(ctx) == nil {
		caller := "unknown"
		if _, file, line, ok := runtime.Caller(1); ok {
			caller = fmt.Sprintf("%s:%d", filepath.Base(file), line)
		}
		slog.Warn("unprefixed context key in a multi-context process; this lands in the shared keyspace",
			"key_prefix", keyPrefixForLog(key), "caller", caller)
	}
	return key
}

// keyPrefixForLog returns the key namespace, so the warning carries no identifiers.
func keyPrefixForLog(key string) string {
	if i := strings.Index(key, ":"); i > 0 {
		return key[:i]
	}
	return key
}
