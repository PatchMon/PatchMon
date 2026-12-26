package queue

import (
	"context"
	"errors"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/hibiken/asynq"
)

const upgradeRetryDelay = 30 * time.Second

var startupRoundPause = upgradeRetryDelay

// onceForEachContext runs fn once for every registered context, and comes back for those that are being upgraded. Work
// that is done only at the start of the server uses it, because no later round would include them.
func onceForEachContext(ctx context.Context, poolCache *hostctx.PoolCache, fn func(ctx context.Context, d *database.DB, host string)) {
	for left := poolCache.ListHosts(); len(left) > 0; {
		var later []string
		for _, host := range left {
			lctx, release := hostctx.LeasePools(ctx)
			d, err := poolCache.GetOrCreate(lctx, host)
			if errors.Is(err, hostctx.ErrUpgrading) {
				later = append(later, host)
			} else if err == nil && d != nil {
				fn(lctx, d, host)
			}
			release()
		}
		if left = later; len(left) == 0 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(startupRoundPause):
		}
	}
}

// isFailure keeps a job from using up its retries while its context's database is being upgraded.
func isFailure(err error) bool { return err != nil && !errors.Is(err, hostctx.ErrUpgrading) }

// skipUpgrading ends a job that has no retries when its context is being upgraded: whatever queued it queues it again,
// and asynq would otherwise archive it.
func skipUpgrading(next asynq.Handler) asynq.Handler {
	return asynq.HandlerFunc(func(ctx context.Context, t *asynq.Task) error {
		err := next.ProcessTask(ctx, t)
		if maxRetry, ok := asynq.GetMaxRetry(ctx); ok && maxRetry == 0 && errors.Is(err, hostctx.ErrUpgrading) {
			return nil
		}
		return err
	})
}
