package engine

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/redis/go-redis/v9"
)

// Middleware is hostctx.Middleware for a server with workspaces. A workspace's address gets its database, a suspended
// or deleted one gets 503, and everything else is main, served as on a plain install.
func (ws *Workspaces) Middleware(mainDB *database.DB, rdb *redis.Client) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if check := ws.check.Load(); check != nil && strings.HasPrefix(r.URL.Path, AddressCheckPath) && check.Open() {
				check.Answer(w, r)
				return
			}
			ctx := hostctx.WithRedis(r.Context(), rdb)
			serveMain := func() { next.ServeHTTP(w, r.WithContext(hostctx.WithDB(hostctx.WithMain(ctx, ws), mainDB))) }
			entry, refused := ws.request(r)
			if refused {
				notAvailable(w, r)
				return
			}
			if entry == nil {
				serveMain()
				return
			}
			ctx, done := ws.within(ctx, entry)
			defer done()
			db, release, err := ws.pools.AcquireFor(ctx, r, entry)
			if errors.Is(err, hostctx.ErrUpgrading) {
				if hostctx.IsHealthCheck(r) {
					serveMain()
					return
				}
				hostctx.WriteUpgrading(w, r)
				return
			}
			if err != nil {
				serviceUnavailable(w, "service temporarily unavailable", "db_error")
				return
			}
			if db == nil {
				notAvailable(w, r)
				return
			}
			defer release()
			ctx = hostctx.WithEntry(hostctx.WithDB(ctx, db), entry)
			next.ServeHTTP(w, r.WithContext(hostctx.WithRequestHost(ctx, requestedHost(r))))
		})
	}
}

const notAvailablePage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Not available</title>
<style>body{font-family:system-ui,sans-serif;display:grid;place-items:center;min-height:100vh;margin:0;background:#f8fafc;color:#0f172a}
main{text-align:center;padding:2rem}@media(prefers-color-scheme:dark){body{background:#0f172a;color:#f8fafc}}</style></head>
<body><main><h1>Not available</h1><p>This workspace is not available. Ask your provider.</p></main></body></html>
`

// notAvailable says the same for every workspace that is closed, so that nobody learns which one was here or why.
func notAvailable(w http.ResponseWriter, r *http.Request) {
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && strings.Contains(r.Header.Get("Accept"), "text/html") {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(notAvailablePage))
		return
	}
	serviceUnavailable(w, "host not found or suspended", "host_not_found")
}

func serviceUnavailable(w http.ResponseWriter, msg, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg, "code": code})
}
