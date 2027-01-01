package handler

import (
	"bufio"
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	redisclient "github.com/PatchMon/PatchMon/server-source-code/internal/redis"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const (
	serverStatusProbeTTL     = 30 * time.Second
	serverStatusSizeTTL      = 10 * time.Minute
	serverStatusProbeTimeout = 2 * time.Second
	// The version check runs once a day.
	versionCheckValidFor = 48 * time.Hour
)

type databaseFigures struct {
	ResponseMs *float64 `json:"response_ms"`
	SizeBytes  *int64   `json:"size_bytes"`
}

type redisFigures struct {
	ResponseMs      *float64 `json:"response_ms"`
	UsedMemoryBytes *int64   `json:"used_memory_bytes"`
}

type updateFigures struct {
	State         string  `json:"state"`
	LatestVersion *string `json:"latest_version"`
}

type serverStatusResponse struct {
	Available     bool             `json:"available"`
	Version       string           `json:"version,omitempty"`
	UptimeSeconds *int64           `json:"uptime_seconds,omitempty"`
	Update        *updateFigures   `json:"update,omitempty"`
	Database      *databaseFigures `json:"database,omitempty"`
	Redis         *redisFigures    `json:"redis,omitempty"`
}

// ServerStatusHandler answers with figures about this server, its database and its Redis.
type ServerStatusHandler struct {
	cfg      *config.Config
	db       database.DBProvider
	rdb      *redis.Client
	settings *store.SettingsStore
	started  time.Time

	databaseSize func(context.Context) (int64, error)

	probes singleflight.Group

	mu     sync.Mutex
	latest probedFigures

	// Only the running probe uses these.
	sizedAt time.Time
	size    *int64
}

type probedFigures struct {
	at       time.Time
	database databaseFigures
	redis    redisFigures
}

// NewServerStatusHandler counts the uptime from now.
func NewServerStatusHandler(cfg *config.Config, db database.DBProvider, rdb *redis.Client, settings *store.SettingsStore) *ServerStatusHandler {
	return &ServerStatusHandler{cfg: cfg, db: db, rdb: rdb, settings: settings, started: time.Now(),
		databaseSize: func(ctx context.Context) (int64, error) { return store.DatabaseSize(ctx, db, serverStatusProbeTimeout) }}
}

// Get handles GET /server/status. Contexts that share this server get no figures.
func (h *ServerStatusHandler) Get(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if managedServer(ctx, h.cfg) || !hostctx.KindOf(ctx).RunsInstall() {
		JSON(w, http.StatusOK, serverStatusResponse{})
		return
	}
	uptime := int64(time.Since(h.started).Seconds())
	resp := serverStatusResponse{Available: true, Version: h.cfg.Version, UptimeSeconds: &uptime}
	s, err := h.settings.GetFirst(ctx)
	if err != nil {
		s = nil
	}
	update := versionState(s, h.cfg.Version, time.Now())
	resp.Update = &update
	f := h.figures(ctx)
	resp.Database, resp.Redis = &f.database, &f.redis
	JSON(w, http.StatusOK, resp)
}

func versionState(s *models.Settings, current string, now time.Time) updateFigures {
	if s == nil || current == "" || s.LatestVersion == nil || !util.ValidConfigVersion(*s.LatestVersion) {
		return updateFigures{State: "not_checked"}
	}
	if util.CompareVersions(*s.LatestVersion, current) > 0 {
		return updateFigures{State: "available", LatestVersion: s.LatestVersion}
	}
	if s.LastUpdateCheck == nil || now.Sub(*s.LastUpdateCheck) > versionCheckValidFor {
		return updateFigures{State: "not_checked"}
	}
	return updateFigures{State: "current", LatestVersion: s.LatestVersion}
}

func (h *ServerStatusHandler) figures(ctx context.Context) probedFigures {
	if f := h.probed(); !f.at.IsZero() && time.Since(f.at) < serverStatusProbeTTL {
		return f
	}
	done := h.probes.DoChan("", func() (any, error) {
		f := h.probe(context.WithoutCancel(ctx))
		h.mu.Lock()
		defer h.mu.Unlock()
		h.latest = f
		return nil, nil
	})
	select {
	case <-done:
	case <-ctx.Done():
	}
	return h.probed()
}

func (h *ServerStatusHandler) probed() probedFigures {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.latest
}

func (h *ServerStatusHandler) probe(ctx context.Context) probedFigures {
	var f probedFigures
	var wg sync.WaitGroup
	wg.Go(func() { f.redis = h.probeRedis(ctx) })
	f.database.ResponseMs = timed(ctx, h.db.DB(ctx).Health)
	if f.database.ResponseMs != nil {
		f.database.SizeBytes = h.cachedSize(ctx)
	}
	wg.Wait()
	f.at = time.Now()
	return f
}

func (h *ServerStatusHandler) probeRedis(ctx context.Context) (f redisFigures) {
	if h.rdb == nil {
		return f
	}
	ctx, cancel, rdb := redisclient.Within(ctx, h.rdb, serverStatusProbeTimeout)
	defer cancel()
	if f.ResponseMs = timed(ctx, func(ctx context.Context) error { return rdb.Ping(ctx).Err() }); f.ResponseMs == nil {
		return f
	}
	if info, err := rdb.Info(ctx, "memory").Result(); err == nil {
		f.UsedMemoryBytes = usedMemory(info)
	}
	return f
}

func timed(ctx context.Context, probe func(context.Context) error) *float64 {
	ctx, cancel := context.WithTimeout(ctx, serverStatusProbeTimeout)
	defer cancel()
	start := time.Now()
	if probe(ctx) != nil {
		return nil
	}
	ms := float64(time.Since(start).Microseconds()) / 1000
	return &ms
}

func (h *ServerStatusHandler) cachedSize(ctx context.Context) *int64 {
	if !h.sizedAt.IsZero() && time.Since(h.sizedAt) < serverStatusSizeTTL {
		return h.size
	}
	ctx, cancel := context.WithTimeout(ctx, 2*serverStatusProbeTimeout)
	defer cancel()
	h.size = nil
	if size, err := h.databaseSize(ctx); err == nil {
		h.size = &size
	}
	h.sizedAt = time.Now()
	return h.size
}

func usedMemory(info string) *int64 {
	lines := bufio.NewScanner(strings.NewReader(info))
	for lines.Scan() {
		if v, ok := strings.CutPrefix(lines.Text(), "used_memory:"); ok {
			if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
				return &n
			}
		}
	}
	return nil
}
