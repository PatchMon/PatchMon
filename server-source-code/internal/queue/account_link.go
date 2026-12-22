package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/hibiken/asynq"
)

const (
	// TypeAccountLinkSweep spreads one maintenance task per context over an hour.
	TypeAccountLinkSweep = "account-link-sweep"
	// TypeAccountLinkOutbox queues one task per context that has portal grants to revoke.
	TypeAccountLinkOutbox = "account-link-outbox"
	// TypeAccountLinkContext runs one of the two for one context.
	TypeAccountLinkContext = "account-link-context"
	// QueueAccountLink is the queue for account link tasks.
	QueueAccountLink = "account-link"

	accountLinkSpread        = time.Hour
	accountLinkOutboxMinutes = 5
	accountLinkTaskTimeout   = 5 * time.Minute

	accountLinkWorkSweep  = "sweep"
	accountLinkWorkAgain  = "again"
	accountLinkWorkOutbox = "outbox"
)

// AccountLinkWorker does one context's account link work; ctx carries that context's entry and database.
type AccountLinkWorker interface {
	Sweep(ctx context.Context) (again time.Duration, err error)
	OutboxDue(ctx context.Context) bool
	Outbox(ctx context.Context) error
}

type accountLinkPayload struct {
	Host string `json:"host"`
	Work string `json:"work"`
}

// AccountLinkHandler runs the account link's background work. A nil worker, the switch being off, does nothing.
type AccountLinkHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	worker    AccountLinkWorker
	queue     TaskEnqueuer
	log       *slog.Logger
	now       func() time.Time
}

// NewAccountLinkHandler creates the account link handler.
func NewAccountLinkHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, worker AccountLinkWorker, queue TaskEnqueuer, log *slog.Logger) *AccountLinkHandler {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &AccountLinkHandler{defaultDB: defaultDB, poolCache: poolCache, worker: worker, queue: queue, log: log, now: time.Now}
}

// ProcessTask implements asynq.Handler.
func (h *AccountLinkHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if h.worker == nil || h.poolCache == nil {
		return nil
	}
	switch t.Type() {
	case TypeAccountLinkSweep:
		h.eachContext(ctx, func(_ context.Context, host string) {
			h.enqueue(ctx, host, accountLinkWorkSweep, h.now().UTC().Format("2006-01-02"), spreadOver(host, accountLinkSpread))
		})
	case TypeAccountLinkOutbox:
		h.eachContext(ctx, func(hctx context.Context, host string) {
			if h.worker.OutboxDue(hctx) {
				h.enqueue(ctx, host, accountLinkWorkOutbox, h.slot(accountLinkOutboxMinutes*time.Minute), 0)
			}
		})
	case TypeAccountLinkContext:
		h.runContext(ctx, t)
	}
	return nil
}

func (h *AccountLinkHandler) eachContext(ctx context.Context, fn func(context.Context, string)) {
	forEachDB(ctx, h.defaultDB, h.poolCache, func(ctx context.Context, d *database.DB, host string) {
		if host == "" {
			return
		}
		defer h.recovered(host)
		fn(hostctx.WithDB(ctx, d), host)
	})
}

func (h *AccountLinkHandler) recovered(host string) {
	if p := recover(); p != nil {
		h.log.Error("account link work panicked", "host", host, "panic", p)
	}
}

func (h *AccountLinkHandler) runContext(ctx context.Context, t *asynq.Task) {
	var p accountLinkPayload
	if json.Unmarshal(t.Payload(), &p) != nil || p.Host == "" {
		return
	}
	defer h.recovered(p.Host)
	hctx, d, err := resolveDBForHost(ctx, p.Host, h.defaultDB, h.poolCache)
	if err != nil || d == nil {
		h.log.Warn("account link context not available", "host", p.Host, "error", err)
		return
	}
	hctx = hostctx.WithDB(hctx, d)
	if p.Work == accountLinkWorkOutbox {
		err = h.worker.Outbox(hctx)
	} else {
		var again time.Duration
		if again, err = h.worker.Sweep(hctx); again > 0 {
			h.enqueue(ctx, p.Host, accountLinkWorkAgain, h.slot(time.Hour), again)
		}
	}
	if err != nil {
		h.log.Warn("account link work failed", "host", p.Host, "work", p.Work, "error", err)
	}
}

func (h *AccountLinkHandler) slot(d time.Duration) string {
	return fmt.Sprint(h.now().Unix() / int64(d/time.Second))
}

// The slot in the task id drops a second copy, and a task left in the archive never blocks a later slot.
func (h *AccountLinkHandler) enqueue(ctx context.Context, host, work, slot string, delay time.Duration) {
	if h.queue == nil {
		return
	}
	payload, err := json.Marshal(accountLinkPayload{Host: host, Work: work})
	if err != nil {
		return
	}
	_, err = h.queue.EnqueueContext(ctx, asynq.NewTask(TypeAccountLinkContext, payload),
		asynq.Queue(QueueAccountLink), asynq.TaskID("account-link-"+work+":"+host+":"+slot),
		asynq.ProcessIn(delay), asynq.MaxRetry(0), asynq.Timeout(accountLinkTaskTimeout))
	if err != nil && !errors.Is(err, asynq.ErrTaskIDConflict) {
		h.log.Warn("account link task not queued", "host", host, "work", work, "error", err)
	}
}

func spreadOver(host string, window time.Duration) time.Duration {
	f := fnv.New32a()
	_, _ = f.Write([]byte(host))
	return time.Duration(f.Sum32()%uint32(window/time.Second)) * time.Second
}

// ScheduleAccountLink registers the periodic account link tasks. Only call it when the account link is switched on.
func ScheduleAccountLink(scheduler *asynq.Scheduler) error {
	if _, err := scheduler.Register("40 4 * * *", asynq.NewTask(TypeAccountLinkSweep, nil),
		asynq.Queue(QueueAccountLink), asynq.MaxRetry(0), asynq.Unique(accountLinkSpread), asynq.Retention(AutomationRetention)); err != nil {
		return err
	}
	_, err := scheduler.Register(minutesToCron(accountLinkOutboxMinutes), asynq.NewTask(TypeAccountLinkOutbox, nil),
		asynq.Queue(QueueAccountLink), asynq.MaxRetry(0), asynq.Unique((accountLinkOutboxMinutes-1)*time.Minute))
	return err
}
