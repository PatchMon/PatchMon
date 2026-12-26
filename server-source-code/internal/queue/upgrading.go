package queue

import (
	"context"
	"errors"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/hibiken/asynq"
)

const upgradeRetryDelay = 30 * time.Second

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
