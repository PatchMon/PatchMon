package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func statusHandler(t *testing.T, cfg *config.Config) *ServerStatusHandler {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return NewServerStatusHandler(cfg, d, rdb, store.NewSettingsStore(d))
}

func askStatus(t *testing.T, h *ServerStatusHandler, ctx context.Context) (serverStatusResponse, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.Get(rec, httptest.NewRequest(http.MethodGet, "/api/v1/server/status", nil).WithContext(ctx))
	var resp serverStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("%d %s: %v", rec.Code, rec.Body.String(), err)
	}
	return resp, rec.Body.String()
}

func TestServerStatusShowsTheFiguresAndKeepsTheSize(t *testing.T) {
	h := statusHandler(t, &config.Config{Version: "2.2.1"})
	read, asked := h.databaseSize, 0
	h.databaseSize = func(ctx context.Context) (int64, error) { asked++; return read(ctx) }
	resp, body := askStatus(t, h, context.Background())
	if !resp.Available || resp.Version != "2.2.1" || resp.UptimeSeconds == nil || resp.Update == nil || resp.Database == nil || resp.Redis == nil ||
		resp.Database.ResponseMs == nil || resp.Redis.ResponseMs == nil || resp.Database.SizeBytes == nil || *resp.Database.SizeBytes <= 0 {
		t.Fatal(body)
	}
	h.probedAt = time.Now().Add(-serverStatusProbeTTL)
	askStatus(t, h, context.Background())
	if asked != 1 {
		t.Fatalf("read the size %d times", asked)
	}
	h.probedAt, h.sizedAt = time.Now().Add(-serverStatusProbeTTL), time.Now().Add(-serverStatusSizeTTL)
	h.databaseSize = func(context.Context) (int64, error) {
		return 0, errors.New("canceling statement due to statement timeout")
	}
	if resp, body = askStatus(t, h, context.Background()); resp.Database.SizeBytes != nil || resp.Database.ResponseMs == nil {
		t.Fatal(body)
	}
}

func TestServerStatusTellsNothingWhereTheServerIsShared(t *testing.T) {
	ctx := context.Background()
	entry := hostctx.WithEntry(ctx, &hostctx.Entry{ID: "a", Host: "acme.example.test"})
	for _, tc := range []struct {
		name string
		cfg  config.Config
		ctx  context.Context
	}{
		{"managed", config.Config{AdminMode: true}, ctx},
		{"registry", config.Config{RegistryDatabaseURL: "postgres://registry"}, ctx},
		{"context", config.Config{}, entry},
	} {
		tc.cfg.Version = "2.2.1"
		h := &ServerStatusHandler{cfg: &tc.cfg}
		if _, body := askStatus(t, h, tc.ctx); body != "{\"available\":false}\n" {
			t.Errorf("%s: %s", tc.name, body)
		}
	}
}

func TestServerStatusOnAServerWithWorkspaces(t *testing.T) {
	h := statusHandler(t, &config.Config{Version: "2.2.1"})
	ws := hostctxtest.Workspaces(t, nil, nil)
	ctx := context.Background()
	if resp, body := askStatus(t, h, hostctx.WithMain(ctx, ws)); !resp.Available {
		t.Errorf("main: %s", body)
	}
	for name, c := range map[string]context.Context{
		"workspace": hostctx.WithEntry(ctx, &hostctx.Entry{ID: "a", Host: "acme.example.test"}),
		"unmarked":  ctx,
	} {
		if resp, body := askStatus(t, h, c); resp.Available {
			t.Errorf("%s: %s", name, body)
		}
	}
}

func TestVersionState(t *testing.T) {
	now := time.Now()
	fresh, old := now.Add(-time.Hour), now.Add(-versionCheckValidFor-time.Minute)
	latest, empty := "2.2.2", ""
	for _, tc := range []struct {
		name    string
		s       *models.Settings
		current string
		want    string
	}{
		{"no settings", nil, "2.2.1", "not_checked"},
		{"never checked", &models.Settings{LatestVersion: &latest}, "2.2.1", "not_checked"},
		{"nothing found", &models.Settings{LatestVersion: &empty, LastUpdateCheck: &fresh}, "2.2.1", "not_checked"},
		{"checked long ago", &models.Settings{LatestVersion: &latest, LastUpdateCheck: &old}, "2.2.2", "not_checked"},
		{"newer version", &models.Settings{LatestVersion: &latest, LastUpdateCheck: &fresh}, "2.2.1", "available"},
		{"updated since the check", &models.Settings{LatestVersion: &latest, LastUpdateCheck: &fresh, UpdateAvailable: true}, "2.2.2", "current"},
	} {
		if got := versionState(tc.s, tc.current, now); got.State != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got.State, tc.want)
		}
	}
}

func TestUsedMemory(t *testing.T) {
	if got := usedMemory("# Memory\r\nused_memory:14680064\r\nused_memory_human:14.00M\r\n"); got == nil || *got != 14680064 {
		t.Fatal(got)
	}
	if got := usedMemory("# Memory\r\nused_memory_human:14.00M\r\n"); got != nil {
		t.Fatal(*got)
	}
}
