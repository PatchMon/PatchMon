package engine

import (
	"context"
	"encoding/json"
	"fmt"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/hibiken/asynq"
)

// JobMiddleware applies JobEntry to every payload before its handler reads the host, and marks main's jobs.
func (ws *Workspaces) JobMiddleware(next asynq.Handler) asynq.Handler {
	return asynq.HandlerFunc(func(ctx context.Context, t *asynq.Task) error {
		var p struct {
			Host string `json:"host"`
		}
		_ = json.Unmarshal(t.Payload(), &p)
		entry, err := ws.JobEntry(p.Host)
		if err != nil {
			return fmt.Errorf("%s: %w: %w", t.Type(), err, asynq.SkipRetry)
		}
		host := ""
		if entry != nil {
			host = entry.Host
		} else {
			ctx = hostctx.WithMain(ctx, ws)
		}
		if host != p.Host {
			t = queue.WithPayloadHost(t, host)
		}
		return next.ProcessTask(ctx, t)
	})
}

// JobDB is queue.ResolveDBForHost on a server with workspaces.
func (ws *Workspaces) JobDB(ctx context.Context, host string, mainDB *database.DB) (context.Context, *database.DB, error) {
	entry, err := ws.JobEntry(host)
	if err != nil {
		return ctx, nil, fmt.Errorf("resolve database for %q: %w: %w", host, err, asynq.SkipRetry)
	}
	if entry == nil {
		return hostctx.WithMain(ctx, ws), mainDB, nil
	}
	db, err := ws.Pools().ForEntry(ctx, entry)
	if err != nil {
		return ctx, nil, fmt.Errorf("resolve database for %q: %w", host, err)
	}
	if db == nil {
		return ctx, nil, fmt.Errorf("resolve database for %q: %w: %w", host, ErrWorkspaceNotServed, asynq.SkipRetry)
	}
	return hostctx.WithEntry(ctx, entry.JobEntry(entry.Host)), db, nil
}

const (
	jobScanPage  = 500
	jobScanPages = 200
)

// AnyJobNames reports whether a job that has not run yet names address as its host. When a queue is too long to read it answers yes.
func AnyJobNames(ctx context.Context, in *asynq.Inspector, address string) (bool, error) {
	queues, err := in.Queues()
	if err != nil {
		return false, err
	}
	for _, q := range queues {
		for _, list := range []func(string, ...asynq.ListOption) ([]*asynq.TaskInfo, error){in.ListPendingTasks, in.ListScheduledTasks, in.ListRetryTasks, in.ListActiveTasks} {
			for page := 1; ; page++ {
				if err := ctx.Err(); err != nil {
					return false, err
				}
				if page > jobScanPages {
					return true, nil
				}
				tasks, err := list(q, asynq.Page(page), asynq.PageSize(jobScanPage))
				if err != nil {
					return false, err
				}
				for _, t := range tasks {
					var p struct {
						Host string `json:"host"`
					}
					if json.Unmarshal(t.Payload, &p) == nil && p.Host != "" && Hostname(p.Host) == address {
						return true, nil
					}
				}
				if len(tasks) < jobScanPage {
					break
				}
			}
		}
	}
	return false, nil
}
