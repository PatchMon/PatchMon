package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/netip"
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

func (m *module) allowedAddresses(multiContext bool) func(netip.Addr) bool {
	if multiContext {
		return publicOnly
	}
	return privateOrPublic
}

func (m *module) member(ctx context.Context, d *database.DB, lic *license.Service, enc *util.Encryption, multiContext bool, log *slog.Logger) (*member, error) {
	install, err := lic.InstallID(ctx)
	if err != nil {
		return nil, err
	}
	return &member{d: d, ent: lic.Entitlements, enc: enc, client: homeClient{net: m.net, allow: m.allowedAddresses(multiContext)}, now: m.now, log: log, install: install}, nil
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

func (w *worker) multiContext() bool { return w.poolCache != nil }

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
	case envCode == "":
	case s.multiContext():
		s.log.Warn(EnvJoinCode + " is ignored on a server with a context registry")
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
			rows, err = d.Queries.ListDueFleetHomes(hctx, pgtime.From(s.m.now()))
			due = len(rows) > 0
		}
		if err == nil && due {
			err = enqueueSend(hctx, s.queue, host, in)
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
	if q == nil {
		return nil
	}
	payload, err := json.Marshal(sendPayload{Host: host})
	if err != nil {
		return err
	}
	_, err = q.EnqueueContext(ctx, asynq.NewTask(taskSend, payload), asynq.Queue(queueFleet), asynq.Unique(sendTimeout+sendSpread), asynq.MaxRetry(0), asynq.Timeout(sendTimeout), asynq.ProcessIn(in))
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
	m, err := s.m.member(ctx, d, s.lic, s.enc, s.multiContext(), s.log)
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
