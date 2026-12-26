package database

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	contextConnIdle     = 5 * time.Minute
	defaultHostCacheTTL = 10 * time.Minute // as in hostctx.NewPoolCache
)

var jitWarning sync.Once

// WithoutJIT switches Postgres's JIT compiler off on every connection of the pool: a connection that has compiled one
// query keeps about 20 MB. It is a statement and not a startup parameter, because PgBouncer refuses unknown ones.
func WithoutJIT(cfg *pgxpool.Config) {
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET jit = off")
		if err != nil && conn.IsClosed() {
			return err
		}
		if err != nil {
			jitWarning.Do(func() {
				slog.Warn("Postgres did not accept SET jit = off; its connections may use more memory", "error", err)
			})
		}
		return nil
	}
}

// limitContextConns lets a context's connections live as long as its cache time, plus up to a fifth, so that many pools
// do not reconnect together. A cache time of zero or less counts as the default, as it does for the cache itself.
func limitContextConns(poolCfg *pgxpool.Config, cfg *config.Config) {
	lifetime := time.Duration(cfg.HostCacheTTLMin) * time.Minute
	if lifetime <= 0 {
		lifetime = defaultHostCacheTTL
	}
	poolCfg.MaxConnIdleTime = contextConnIdle
	poolCfg.MaxConnLifetime = lifetime
	poolCfg.MaxConnLifetimeJitter = lifetime / 5
}
