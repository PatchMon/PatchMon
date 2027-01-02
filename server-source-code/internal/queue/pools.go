package queue

import (
	"context"
	"errors"
	"maps"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/hibiken/asynq"
)

// Pool is a set of workers with its own queues. A job never waits for a job of another pool.
type Pool string

const (
	// PoolCritical serves jobs that must start on time and end within seconds.
	PoolCritical Pool = "critical"
	// PoolSlow serves everything that can wait, or that waits for something itself.
	PoolSlow Pool = "slow"
)

// QueueContextWork is for jobs that go through many hosts of one context and can take a minute.
const QueueContextWork = "context-work"

var poolWorkers = map[Pool]int{PoolCritical: 10, PoolSlow: 10}

type queueSettings struct {
	pool   Pool
	weight int
}

// queueTable is the only place that puts a queue in a pool; a module's own queue names its pool in ModuleTask.
var queueTable = map[string]queueSettings{
	QueuePolicyScheduler: {PoolCritical, 1},
	QueuePolicyHostCheck: {PoolCritical, 1},
	QueuePatching:        {PoolCritical, 2},
	QueuePatchRunCleanup: {PoolCritical, 1},
	QueueAgentCommands:   {PoolCritical, 3},
	QueueHostStatus:      {PoolCritical, 3},
	QueueLicense:         {PoolCritical, 1},

	QueueContextWork:                 {PoolSlow, 2},
	QueueCompliance:                  {PoolSlow, 2},
	QueueComplianceScanCleanup:       {PoolSlow, 1},
	QueueSSGUpdateCheck:              {PoolSlow, 1},
	QueueScheduledReports:            {PoolSlow, 1},
	notifications.QueueNotifications: {PoolSlow, 2},
	QueueUpdateThresholdMonitor:      {PoolSlow, 1},
	QueueCalendar:                    {PoolSlow, 1},
	QueueAccountLink:                 {PoolSlow, 1},
	QueueAlertCleanup:                {PoolSlow, 1},
	QueueSessionCleanup:              {PoolSlow, 1},
	QueueOrphanedRepoCleanup:         {PoolSlow, 1},
	QueueOrphanedPkgCleanup:          {PoolSlow, 1},
	QueueDockerInvCleanup:            {PoolSlow, 1},
	QueueSystemStatistics:            {PoolSlow, 1},
	QueueVersionUpdateCheck:          {PoolSlow, 1},
	QueueAgentReportsCleanup:         {PoolSlow, 1},
	QueuePackageStatsRefresh:         {PoolSlow, 1},
	QueueMetricsSend:                 {PoolSlow, 1},
}

// PoolQueues returns the queues pool serves and their weights.
func PoolQueues(pool Pool) map[string]int {
	all := maps.Clone(queueTable)
	for _, t := range moduleTasks {
		if _, core := queueTable[t.Queue]; core || t.Queue == "" {
			continue
		}
		q, seen := all[t.Queue]
		if !seen {
			q.pool = t.pool()
		}
		q.weight = max(q.weight, t.Weight, 1)
		all[t.Queue] = q
	}
	out := map[string]int{}
	for name, q := range all {
		if q.pool == pool {
			out[name] = q.weight
		}
	}
	return out
}

// Workers runs every pool on the same handlers.
type Workers struct {
	servers map[Pool]*asynq.Server
	closing chan struct{}
	close   sync.Once
}

// NewWorkers creates the pools; register module tasks first.
func NewWorkers(opts asynq.RedisClientOpt) *Workers {
	w := &Workers{servers: map[Pool]*asynq.Server{}, closing: make(chan struct{})}
	places := 0
	if multiContextEnabled() {
		places = waitingPlaces + sparePlaces
	}
	for pool, workers := range poolWorkers {
		w.servers[pool] = asynq.NewServer(opts, asynq.Config{
			Concurrency:              workers + places,
			RetryDelayFunc:           retryDelay,
			IsFailure:                isFailure,
			DelayedTaskCheckInterval: time.Second,
			Queues:                   PoolQueues(pool),
		})
	}
	return w
}

// Start starts every pool, with the share of a context counted in each. It does not listen for signals: the caller must call Shutdown before the process ends.
func (w *Workers) Start(h asynq.Handler) error {
	var errs []error
	for pool, srv := range w.servers {
		handler := h
		if pool == PoolCritical {
			handler = limitCriticalJobs(h)
		}
		errs = append(errs, srv.Start(shareWorkers(newPoolLine(poolWorkers[pool], PoolQueues(pool), w.closing), w.tellStopping(handler))))
	}
	return errors.Join(errs...)
}

type stoppingKey struct{}

func (w *Workers) tellStopping(next asynq.Handler) asynq.Handler {
	return asynq.HandlerFunc(func(ctx context.Context, t *asynq.Task) error {
		return next.ProcessTask(context.WithValue(ctx, stoppingKey{}, w.closing), t)
	})
}

// Stopping is closed when the server begins to stop. A long job that ends then can go back to its queue in an orderly way, before asynq
// takes it off its worker.
func Stopping(ctx context.Context) <-chan struct{} {
	c, _ := ctx.Value(stoppingKey{}).(chan struct{})
	return c
}

// Shutdown stops every pool taking jobs and waits for running ones at the same time in all of them; a job that
// does not end in time goes back to its queue.
func (w *Workers) Shutdown() {
	w.close.Do(func() { close(w.closing) })
	var wg sync.WaitGroup
	for _, srv := range w.servers {
		wg.Go(srv.Shutdown)
	}
	wg.Wait()
}
