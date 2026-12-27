package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/hibiken/asynq"
)

const (
	queueFleet = "msp-fleet"
	taskSweep  = "msp-fleet-sweep"
	taskSend   = "msp-fleet-send"

	sendTimeout = 2 * time.Minute
	sendSpread  = 40 * time.Second
)

func (m *module) member(ctx context.Context, d *database.DB, lic *license.Service, enc *util.Encryption, log *slog.Logger) (*member, error) {
	install, err := lic.InstallID(ctx)
	if err != nil {
		return nil, err
	}
	return &member{d: d, lic: lic, ent: lic.Entitlements, enc: enc, client: homeClient{net: m.net}, now: m.now, log: log, install: install}, nil
}

type worker struct {
	m         *module
	lic       *license.Service
	enc       *util.Encryption
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	queue     *asynq.Client
	log       *slog.Logger
}

func (m *module) worker(o queue.MuxOpts, lic *license.Service) worker {
	log := o.Log
	if log == nil {
		log = slog.Default()
	}
	return worker{m: m, lic: lic, enc: o.Enc, defaultDB: o.DB, poolCache: o.PoolCache, queue: o.QueueClient, log: log}
}

// multiContext is false on a server with workspaces, where only main is in a fleet.
func (w *worker) multiContext() bool { return w.poolCache != nil && w.poolCache.Workspaces() == nil }

func (w *worker) contexts() []string {
	if w.lic == nil || !w.m.available(w.multiContext()) {
		return nil
	}
	if w.multiContext() {
		return w.poolCache.ListHosts()
	}
	return []string{""}
}

func (w *worker) open(ctx context.Context, host string) (context.Context, *database.DB, error) {
	ctx, d, err := queue.ResolveDBForHost(ctx, host, w.defaultDB, w.poolCache)
	if err == nil && d == nil {
		err = errors.New("no database")
	}
	if err != nil {
		return ctx, nil, err
	}
	return hostctx.WithDB(ctx, d), d, nil
}

type sweeper struct {
	worker
	envCode *joinCode
}

func (m *module) sweeper(o queue.MuxOpts, lic *license.Service, envCode string) *sweeper {
	s := &sweeper{worker: m.worker(o, lic)}
	switch code, ok := parseJoinCode(envCode); {
	case envCode == "" || s.multiContext():
	case !ok:
		s.log.Warn(EnvJoinCode + " is not a valid join code; it is ignored")
	default:
		s.envCode = &code
	}
	return s
}

// ProcessTask implements asynq.Handler. It only finds what is due; the sending is a task per context, so one slow home holds up nobody else.
func (s *sweeper) ProcessTask(ctx context.Context, _ *asynq.Task) error {
	for _, host := range s.contexts() {
		if ctx.Err() != nil {
			return nil
		}
		hctx, d, err := s.open(ctx, host)
		if err != nil {
			continue
		}
		in := time.Duration(0)
		due, err := s.envCodeWaits(hctx, d)
		if err == nil && !due {
			in = rand.N(sendSpread)
			var rows []db.MspFleetHome
			if rows, err = d.Queries.ListDueFleetHomes(hctx, pgtime.From(s.m.now())); err == nil {
				var releases []db.MspFleetLicenceRequest
				releases, err = d.Queries.ListFleetReleases(hctx)
				due = len(rows)+len(releases) > 0
			}
		}
		if err == nil && due {
			err = enqueueSend(hctx, s.queue, host, in)
		}
		if err == nil {
			if due, err = syncDue(hctx, d, s.m.now()); err == nil && due {
				err = enqueueSync(hctx, s.queue, host)
			}
		}
		if err != nil {
			s.log.Warn("fleet: report not queued", "host", host, "error", err)
		}
	}
	return nil
}

func (s *sweeper) envCodeWaits(ctx context.Context, d *database.DB) (bool, error) {
	if s.envCode == nil {
		return false, nil
	}
	return codeUntried(ctx, d, *s.envCode)
}

type sendPayload struct {
	Host string `json:"host"`
}

func enqueueSend(ctx context.Context, q *asynq.Client, host string, in time.Duration) error {
	return enqueue(ctx, q, taskSend, host, asynq.Unique(sendTimeout+sendSpread), asynq.Timeout(sendTimeout), asynq.ProcessIn(in))
}

func enqueueSync(ctx context.Context, q *asynq.Client, host string) error {
	return enqueue(ctx, q, taskSync, host, asynq.Unique(syncLease), asynq.Timeout(syncTimeout+10*time.Second))
}

// enqueue adds one task for one context; a task that is already waiting or running is enough.
func enqueue(ctx context.Context, q *asynq.Client, task, host string, opts ...asynq.Option) error {
	if q == nil {
		return nil
	}
	payload, err := json.Marshal(sendPayload{Host: host})
	if err != nil {
		return err
	}
	_, err = q.EnqueueContext(ctx, asynq.NewTask(task, payload), append(opts, asynq.Queue(queueFleet), asynq.MaxRetry(0))...)
	if errors.Is(err, asynq.ErrDuplicateTask) || errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	return err
}

type sender struct {
	worker
	envCode string
}

// ProcessTask implements asynq.Handler.
func (s *sender) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p sendPayload
	if json.Unmarshal(t.Payload(), &p) != nil {
		return asynq.SkipRetry
	}
	if s.lic == nil || !s.m.available(s.multiContext()) || (s.multiContext() && p.Host == "") {
		return nil
	}
	ctx, d, err := s.open(ctx, p.Host)
	if err != nil {
		return err
	}
	m, err := s.m.member(ctx, d, s.lic, s.enc, s.log)
	if err != nil {
		return err
	}
	m.ent = func(ctx context.Context) license.Entitlements { return s.lic.ForHost(ctx, p.Host) }
	code := s.envCode
	if s.multiContext() {
		code = ""
	}
	if code != "" {
		if err := m.joinFromEnv(ctx, code); err != nil {
			return err
		}
	}
	return m.work(ctx, code)
}
