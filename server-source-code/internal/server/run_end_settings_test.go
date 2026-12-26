package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	goredis "github.com/redis/go-redis/v9"
)

func TestWaitingSettingsAreSentWhenTheAgentReportsTheEndOfTheRun(t *testing.T) {
	waitingSettingsAreSent(t, func(ctx context.Context, d *database.DB, hostID string) (string, string, error) {
		runID := uuid.NewString()
		_, err := store.NewPatchRunsStore(d).CreateRun(ctx, runID, hostID, runID, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, &store.CreateRunOpts{InitialStatus: "running"})
		return "/api/v1/patching/runs/" + runID + "/output", `{"stage":"failed","error_message":"dpkg error"}`, err
	})
}

func TestWaitingSettingsAreSentWhenTheAgentReportsARefusedReboot(t *testing.T) {
	waitingSettingsAreSent(t, func(ctx context.Context, d *database.DB, hostID string) (string, string, error) {
		row, err := store.NewHostRebootsStore(d).Create(ctx, store.NewHostReboot{HostID: hostID, Source: store.RebootSourceManual, Status: store.RebootStatusSent})
		if err != nil {
			return "", "", err
		}
		return "/api/v1/hosts/reboots/" + row.ID + "/status", `{"status":"refused","error":"not allowed"}`, nil
	})
}

func waitingSettingsAreSent(t *testing.T, hold func(ctx context.Context, d *database.DB, hostID string) (path, report string, err error)) {
	t.Helper()
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", pgtest.URL(t))
	t.Setenv("JWT_SECRET", "router-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "router-test-encryption-key-0123456")
	t.Setenv("APP_ENV", "development")
	t.Setenv("CORS_ORIGIN", "http://example.com")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	d := pgtest.Open(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	hostID := uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), $1, $1)`, hostID); err != nil {
		t.Fatal(err)
	}
	path, report, err := hold(ctx, d, hostID)
	if err != nil {
		t.Fatal(err)
	}
	on := true
	pending := store.NewPendingConfigStore(d)
	if err := pending.SetPendingConfig(ctx, hostID, store.PendingConfigFields{DockerEnabled: &on}); err != nil {
		t.Fatal(err)
	}
	if queued, err := pending.RequestApply(ctx, hostID); err != nil || !queued {
		t.Fatalf("request apply: %v %v", queued, err)
	}

	got := make(chan string, 4)
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var m struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal(data, &m)
			got <- m.Type
		}
	}))
	t.Cleanup(agent.Close)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(agent.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	registry := agentregistry.New()
	registry.Register(hostID, false, "")
	registry.SetConnection(hostID, conn)

	h := NewRouter(ctx, cfg, d, rdb, registry, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(report))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-ID", hostID)
	req.Header.Set("X-API-KEY", hostID)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("report: %d %s", rec.Code, rec.Body.String())
	}
	select {
	case kind := <-got:
		if kind != "apply_config" {
			t.Fatalf("sent %q", kind)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the waiting settings were not sent")
	}
}
