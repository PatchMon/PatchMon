package queue

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/hibiken/asynq"
)

var (
	// criticalJobLimit and criticalSweepLimit are how long a job of the critical pool may hold its worker.
	criticalJobLimit   = time.Minute
	criticalSweepLimit = 2 * time.Minute
	// sweepContextLimit is one context's part of a sweep.
	sweepContextLimit = 20 * time.Second
	// undoLimit is how long a dispatch that failed may take to return its run, on top of the job's own limit.
	undoLimit = 30 * time.Second
)

const sweepConcurrency = 20

// limitCriticalJobs ends a job through its context instead of asynq.Timeout: asynq would queue the job again while the
// handler still runs, and jobs already in Redis would not have the limit.
func limitCriticalJobs(next asynq.Handler) asynq.Handler {
	return asynq.HandlerFunc(func(ctx context.Context, t *asynq.Task) error {
		limit := criticalJobLimit
		switch t.Type() {
		case TypeHostStatusMonitor, TypePatchRunCleanup, TypeLicenseSweep:
			limit = criticalSweepLimit
		}
		ctx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		return next.ProcessTask(ctx, t)
	})
}

// sweepContexts runs fn for the default database and then for every context, sweepConcurrency at a time and each within
// sweepContextLimit, so a context with a busy database holds up nobody else.
func sweepContexts(ctx context.Context, name string, defaultDB *database.DB, poolCache *hostctx.PoolCache, log *slog.Logger, fn func(context.Context, *database.DB, string)) int {
	if poolCache == nil {
		fn(ctx, defaultDB, "")
		return 1
	}
	one := func(ctx context.Context, d *database.DB, host string) {
		ctx, cancel := context.WithTimeout(ctx, sweepContextLimit)
		defer cancel()
		fn(ctx, d, host)
		if ctx.Err() != nil && log != nil {
			log.Warn("sweep: a context ran out of time", "sweep", name, "context", host)
		}
	}
	one(ctx, defaultDB, "")
	hosts := poolCache.ListHosts()
	var upgrading atomic.Int64
	turns := make(chan struct{}, sweepConcurrency)
	var wg sync.WaitGroup
	for _, host := range hosts {
		turns <- struct{}{}
		wg.Go(func() {
			defer func() { <-turns }()
			if ctx.Err() != nil {
				return
			}
			hctx, d, err := resolveDBForHost(ctx, host, nil, poolCache)
			if errors.Is(err, hostctx.ErrUpgrading) {
				upgrading.Add(1)
			}
			if d != nil {
				one(hctx, d, host)
			}
		})
	}
	wg.Wait()
	if n := upgrading.Load(); n > 0 && log != nil {
		log.Info("sweep: left out contexts that are being upgraded; the next round includes them", "sweep", name, "contexts", n)
	}
	return len(hosts) + 1
}

// detached outlives the job's time limit, for a write that must follow what the job has already done.
func detached(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), undoLimit)
}
