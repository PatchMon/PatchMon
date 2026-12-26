package server

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	goredis "github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
)

func TestHypervisorLinksThroughTheRealRouterAndQueue(t *testing.T) {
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
	d := pgtest.OpenEmpty(t)
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	log := slog.New(slog.DiscardHandler)
	reg := agentregistry.New()
	srv := queue.NewServer(opt, reg, d, log)
	if err := srv.Start(queue.Mux(queue.MuxOpts{Registry: reg, DB: d, RDB: rdb, QueueClient: client, Log: log})); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Shutdown(); _ = client.Close(); _ = rdb.Close() })
	h := NewRouter(ctx, cfg, d, rdb, reg, client, nil, nil, nil, nil, nil, log, nil, nil)
	node, vm := uuid.NewString(), uuid.NewString()
	for _, id := range []string{node, vm} {
		if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), $1, $1)`, id); err != nil {
			t.Fatal(err)
		}
	}
	post := func(path, as, body string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1"+path, strings.NewReader(body))
		req.Header.Set("X-API-ID", as)
		req.Header.Set("X-API-KEY", as)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	links := func(when string, want int) {
		t.Helper()
		n := -1
		for start := time.Now(); time.Since(start) < 30*time.Second; time.Sleep(50 * time.Millisecond) {
			if err := d.RawQueryRow(ctx, `SELECT count(*) FROM host_hypervisor_links WHERE host_id = $1 AND guest_id IS NOT NULL`, vm).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n == want {
				return
			}
		}
		t.Fatalf("%s: %d links, want %d", when, n, want)
	}
	report := func(machineID string) {
		t.Helper()
		post("/hosts/update", vm, `{"packages":[{"name":"bash","currentVersion":"5"}],"hostname":"h","osType":"debian","osVersion":"13","machineId":"`+machineID+`","networkInterfaces":[{"name":"eth0","type":"ethernet","macAddress":"02:00:00:00:00:77","addresses":[]}]}`)
	}
	inspector := asynq.NewInspector(opt)
	defer func() { _ = inspector.Close() }()
	// The list asked for a match of its own, which must not be the one that links the host.
	settled := func() {
		t.Helper()
		for start := time.Now(); time.Since(start) < 30*time.Second; time.Sleep(50 * time.Millisecond) {
			q, err := inspector.GetQueueInfo(queue.QueueAgentCommands)
			if err == nil && q.Scheduled+q.Pending+q.Active == 0 && q.Processed > 0 {
				return
			}
		}
		t.Fatal("the guest list was not matched")
	}
	inventory, err := os.ReadFile("../hypervisor/testdata/inventory.json")
	if err != nil {
		t.Fatal(err)
	}
	report(uuid.NewString())
	post("/hosts/guests", node, string(inventory))
	settled()
	links("before the host reported the guest's UUID", 0)
	report("5b0c0f5e-0d0b-4f0e-9a55-3f1f4c1f7f10")
	links("after the host reported the guest's UUID", 1)
	if _, err := d.Exec(ctx, `DELETE FROM host_hypervisor_links`); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Enqueue(asynq.NewTask(queue.TypeHypervisorMatch, nil, asynq.Queue(queue.QueueAgentCommands))); err != nil {
		t.Fatal(err)
	}
	links("after the hourly run", 1)
}
