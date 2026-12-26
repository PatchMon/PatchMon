package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// taskQueue queues tasks; *asynq.Client satisfies it.
type taskQueue interface {
	EnqueueContext(ctx context.Context, task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error)
}

// errUpgradeWait ends like every expected wait, so that the job is shown as delayed and not as failed.
var errUpgradeWait = fmt.Errorf("%w: %w", hostctx.ErrUpgrading, ErrRetryLater)

// samePayload is t's payload for a copy of it. A report names its run by the task ID, and must not be sent twice.
func samePayload(ctx context.Context, t *asynq.Task) []byte {
	var p ScheduledReportRunPayload
	if t.Type() != TypeScheduledReportRun || json.Unmarshal(t.Payload(), &p) != nil || p.RunID != "" {
		return t.Payload()
	}
	p.RunID, _ = asynq.GetTaskID(ctx)
	b, err := json.Marshal(p)
	if err != nil {
		return t.Payload()
	}
	return b
}

// waitForUpgrade keeps a job from being archived because its context is being upgraded, which asynq does when no retry is
// left. A job without retries ends: whatever queued it queues it again. For one on its last try it queues a copy.
func waitForUpgrade(q taskQueue) asynq.MiddlewareFunc {
	return func(next asynq.Handler) asynq.Handler {
		return asynq.HandlerFunc(func(ctx context.Context, t *asynq.Task) error {
			timeout := time.Duration(0)
			if deadline, ok := ctx.Deadline(); ok {
				timeout = time.Until(deadline).Round(time.Second)
			}
			err := next.ProcessTask(ctx, t)
			if !errors.Is(err, hostctx.ErrUpgrading) {
				return err
			}
			retried, _ := asynq.GetRetryCount(ctx)
			maxRetry, known := asynq.GetMaxRetry(ctx)
			queueName, named := asynq.GetQueueName(ctx)
			err = errUpgradeWait
			switch {
			case !known || !named || retried < maxRetry:
				return err
			case maxRetry == 0:
				return nil
			case q == nil:
				return err
			}
			opts := []asynq.Option{asynq.Queue(queueName), asynq.MaxRetry(maxRetry), asynq.ProcessIn(upgradeRetryDelay)}
			if timeout > 0 {
				opts = append(opts, asynq.Timeout(timeout))
			}
			if _, qerr := q.EnqueueContext(context.WithoutCancel(ctx), asynq.NewTaskWithHeaders(t.Type(), samePayload(ctx, t), t.Headers()), opts...); qerr != nil {
				return errors.Join(err, qerr)
			}
			return nil
		})
	}
}
