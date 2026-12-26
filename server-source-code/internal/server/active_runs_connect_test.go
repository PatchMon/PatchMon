package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	goredis "github.com/redis/go-redis/v9"
)

func TestAnAgentThatConnectsReleasesOnlyTheRunsItDoesNotName(t *testing.T) {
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
	srv := httptest.NewServer(NewRouter(ctx, cfg, d, rdb, agentregistry.New(), nil, nil, nil, nil, nil, nil, nil, nil, nil))
	t.Cleanup(srv.Close)
	runs, reboots := store.NewPatchRunsStore(d), store.NewHostRebootsStore(d)

	disconnectedRun := func() (hostID, runID string) {
		t.Helper()
		hostID, runID = uuid.NewString(), uuid.NewString()
		if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), $1, $1)`, hostID); err != nil {
			t.Fatal(err)
		}
		if _, err := runs.CreateRun(ctx, runID, hostID, runID, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, &store.CreateRunOpts{InitialStatus: "running"}); err != nil {
			t.Fatal(err)
		}
		if n, err := runs.MarkRunsAgentDisconnected(ctx, hostID, "gone"); err != nil || n != 1 {
			t.Fatalf("disconnect: %d %v", n, err)
		}
		return hostID, runID
	}
	connect := func(hostID string, header ...string) {
		t.Helper()
		h := http.Header{"X-Api-Id": {hostID}, "X-Api-Key": {hostID}}
		if len(header) > 0 {
			h["X-Agent-Active-Runs"] = header
		}
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/agents/ws", h)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
	}
	held := func(hostID string) bool {
		t.Helper()
		hold, err := reboots.PatchRunHold(ctx, hostID)
		if err != nil {
			t.Fatal(err)
		}
		return hold != nil
	}

	bystander, _ := disconnectedRun()
	idle, idleRun := disconnectedRun()
	connect(idle, "none")
	for deadline := time.Now().Add(10 * time.Second); held(idle); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the run is still waited for although the agent has no active run")
		}
	}
	if run, err := runs.GetByID(ctx, idleRun); err != nil || run.Status != "agent_disconnected" {
		t.Fatalf("the header changed the run: %+v %v", run, err)
	}
	if !held(bystander) {
		t.Fatal("one agent released another host's run")
	}

	busy, busyRun := disconnectedRun()
	connect(busy, busyRun)
	silent, _ := disconnectedRun()
	connect(silent)
	odd, _ := disconnectedRun()
	connect(odd, "none; DROP")
	time.Sleep(300 * time.Millisecond)
	for name, hostID := range map[string]string{"names the run": busy, "sends no header": silent, "sends something else": odd} {
		if !held(hostID) {
			t.Errorf("an agent that %s must keep the hold", name)
		}
	}
}
