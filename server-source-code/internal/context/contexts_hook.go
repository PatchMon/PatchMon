package context

import (
	stdctx "context"
	"log/slog"
	"net/http"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

// Workspaces serves workspaces beside main. The engine is an Enterprise module in ee; here it is nil on PatchMon Cloud and on a plain install.
type Workspaces interface {
	// Middleware takes the place of Middleware: it picks the context of a request, or refuses it.
	Middleware(mainDB *database.DB, rdb *redis.Client) func(http.Handler) http.Handler
	// JobEntry returns the workspace that the host in a job's payload belongs to, nil for main, or an error when the job must not run.
	JobEntry(payloadHost string) (*Entry, error)
	// JobMiddleware applies JobEntry to every payload before its handler reads the host, and marks main's jobs.
	JobMiddleware(next asynq.Handler) asynq.Handler
	// JobDB opens the database of the context that host belongs to.
	JobDB(ctx stdctx.Context, host string, mainDB *database.DB) (stdctx.Context, *database.DB, error)
	// InOrigins is the first address in a CORS_ORIGIN value that a workspace has or had, or "".
	InOrigins(origins string) string
	// Suspended is Registry.Suspended for workspaces.
	Suspended(ctx stdctx.Context) ([]*Entry, error)
	// OnStop adds f, called for every workspace that stopped or moved.
	OnStop(f func(old *Entry))
}

// Workspaces is nil on PatchMon Cloud and on a plain install.
func (c *PoolCache) Workspaces() Workspaces {
	if c == nil || c.registry == nil {
		return nil
	}
	return c.registry.workspaces
}

// WorkspaceInOrigins is Workspaces.InOrigins. ctx must be main's.
func WorkspaceInOrigins(ctx stdctx.Context, origins string) string {
	ws := mainWorkspaces(ctx)
	if ws == nil {
		return ""
	}
	return ws.InOrigins(origins)
}

// PayloadHost is the payload's host as the request in ctx compares it with its own TenantHostKey: on main, any name JobEntry gives to main is "".
func PayloadHost(ctx stdctx.Context, payloadHost string) string {
	ws := mainWorkspaces(ctx)
	if ws == nil || EntryFromContext(ctx) != nil {
		return payloadHost
	}
	if e, err := ws.JobEntry(payloadHost); e != nil || err != nil {
		return payloadHost
	}
	return ""
}

// NormalDB resolves the context's own database for code shared by all its users, such as licence checks. On main it is
// always mainDB: the connection in ctx may be a client user's, which sees only that client.
func NormalDB(mainDB *database.DB) database.DBProvider {
	return mainDBResolver{DBResolver{Default: mainDB}}
}

type mainDBResolver struct{ DBResolver }

func (r mainDBResolver) DB(ctx stdctx.Context) *database.DB {
	if KindOf(ctx) == KindMain {
		return r.Default
	}
	return r.DBResolver.DB(ctx)
}

// NewWorkspacePools loads src once and returns the registry and the pools of ws. open gets the usual way to open a pool.
func NewWorkspacePools(ctx stdctx.Context, ws Workspaces, src RegistrySource, cfg *config.Config, log *slog.Logger,
	open func(ctx stdctx.Context, e *Entry, usual func(stdctx.Context, *Entry) (*database.DB, error)) (*database.DB, error)) (*Registry, *PoolCache, error) {
	reg, err := NewRegistryFromSource(ctx, src, log)
	if err != nil {
		return nil, nil, err
	}
	reg.workspaces = ws
	pools := NewPoolCache(reg, cfg, cfg.HostCacheTTLMin, log)
	pools.open = func(ctx stdctx.Context, e *Entry) (*database.DB, error) { return open(ctx, e, pools.openPool) }
	return reg, pools, nil
}

// AcquireFor returns entry's pool for r and a function that says r is done with it. It waits for an upgrade as long as such a request does.
func (c *PoolCache) AcquireFor(ctx stdctx.Context, r *http.Request, entry *Entry) (*database.DB, func(), error) {
	return c.acquire(withPatience(ctx, requestPatience(r)), entry)
}

// EvictStopped evicts twice: an open that began before the reload may still store its pool after the first time.
func (c *PoolCache) EvictStopped(host string) {
	c.Evict(host)
	lock := c.hostLock(host)
	go func() {
		lock <- struct{}{}
		defer func() { <-lock }()
		c.Evict(host)
	}()
}

func IsHealthCheck(r *http.Request) bool { return r.URL.Path == healthPath }

// WriteUpgrading answers r while its context's database is being upgraded.
func WriteUpgrading(w http.ResponseWriter, r *http.Request) { writeUpgrading(w, r) }

// WithRequestHost sets what RequestHost returns.
func WithRequestHost(ctx stdctx.Context, host string) stdctx.Context {
	return stdctx.WithValue(ctx, requestHostContextKey, host)
}

// ValidHostname reports whether name can be a context's address: a lower-case hostname with a dot, no IP address.
func ValidHostname(name string) bool { return validAliasName(name) }
