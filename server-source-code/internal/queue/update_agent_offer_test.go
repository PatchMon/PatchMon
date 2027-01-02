package queue

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
)

type fakeHostLookup struct {
	host db.Host
	err  error
}

func (f fakeHostLookup) GetHostByApiID(context.Context, string) (db.Host, error) {
	return f.host, f.err
}

func bundles(m map[string]string) func(context.Context, string) string {
	return func(_ context.Context, osName string) string { return m[osName] }
}

func TestAgentOfferStale(t *testing.T) {
	v := func(s string) *string { return &s }
	win := "windows"
	linux := map[string]string{"linux": "2.1.53-e2e.2", "windows": "2.1.53-e2e.1"}
	tests := []struct {
		name    string
		host    db.Host
		bundled map[string]string
		want    bool
	}{
		{"agent updated after the offer was queued", db.Host{Status: store.StatusActive, AgentVersion: v("2.1.53-e2e.2"), OsType: "Debian"}, linux, true},
		{"server downgraded after the offer was queued", db.Host{Status: store.StatusActive, AgentVersion: v("2.1.53-e2e.2"), OsType: "Ubuntu"}, map[string]string{"linux": "2.1.53-e2e.1"}, true},
		{"agent still behind", db.Host{Status: store.StatusActive, AgentVersion: v("2.1.53-e2e.1"), OsType: "Debian"}, linux, false},
		{"compares against the host's own OS bundle", db.Host{Status: store.StatusActive, AgentVersion: v("2.1.53-e2e.1"), ExpectedPlatform: &win}, linux, true},
		{"bundle unreadable", db.Host{Status: store.StatusActive, AgentVersion: v("2.1.50"), OsType: "Debian"}, map[string]string{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stale, _, _, err := agentOfferStale(t.Context(), fakeHostLookup{host: tt.host}, "a", bundles(tt.bundled))
			if err != nil || stale != tt.want {
				t.Fatalf("stale = %v, err = %v; want %v", stale, err, tt.want)
			}
		})
	}

	if stale, _, _, err := agentOfferStale(t.Context(), fakeHostLookup{err: pgx.ErrNoRows}, "a", bundles(linux)); err != nil || stale {
		t.Errorf("unknown host: stale = %v, err = %v; want the worker to record Host not found", stale, err)
	}
	boom := errors.New("connection reset")
	if _, _, _, err := agentOfferStale(t.Context(), fakeHostLookup{err: boom}, "a", bundles(linux)); !errors.Is(err, boom) {
		t.Errorf("lookup error = %v, want it returned so the task retries", err)
	}
}

func TestUpdateAgentWorkerRechecksVersionAtSendTime(t *testing.T) {
	d := pgtest.Open(t)
	ctx := t.Context()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := d.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`UPDATE settings SET auto_update = true`)
	exec(`INSERT INTO settings (id, updated_at, auto_update) SELECT $1, NOW(), true WHERE NOT EXISTS (SELECT 1 FROM settings)`, uuid.NewString())

	mr, client, _ := newMiniredisClient(t)
	h := NewUpdateAgentHandler(agentregistry.New(), d, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	h.bundledVersion = bundles(map[string]string{"linux": "2.1.53-e2e.1"})

	done := make(chan error, 1)
	srv := asynq.NewServer(asynq.RedisClientOpt{Addr: mr.Addr()}, asynq.Config{
		Queues:      map[string]int{QueueAgentCommands: 1},
		Concurrency: 1,
		LogLevel:    asynq.FatalLevel,
	})
	mux := asynq.NewServeMux()
	mux.HandleFunc(TypeUpdateAgent, func(ctx context.Context, task *asynq.Task) error {
		err := h.ProcessTask(ctx, task)
		done <- err
		return err
	})
	if err := srv.Start(mux); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(srv.Shutdown)

	run := func(t *testing.T, agentVersion string, force bool) []string {
		t.Helper()
		apiID := "patchmon_" + uuid.NewString()
		exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, agent_version)
			VALUES ($1, $1, 'Ubuntu', '24.04', NOW(), $2, $2, $3)`, uuid.NewString(), apiID, agentVersion)
		var task *asynq.Task
		var err error
		if force {
			task, err = NewUpdateAgentTask(apiID, "", true)
		} else {
			task, err = NewReconnectAgentUpdateTask(apiID, "", 0)
		}
		if err != nil {
			t.Fatal(err)
		}
		jobID := uuid.NewString()
		if _, err := client.Enqueue(task, asynq.TaskID(jobID)); err != nil {
			t.Fatalf("enqueue: %v", err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("ProcessTask: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("update_agent never ran")
		}
		rows, err := d.Raw(ctx, `SELECT status || ':' || COALESCE(error_message, '') FROM job_history WHERE job_id = $1`, jobID)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	t.Run("reconnect offer to an agent that updated in the meantime is dropped", func(t *testing.T) {
		if got := run(t, "2.1.53-e2e.1", false); len(got) != 0 {
			t.Errorf("job_history = %v, want no row for an offer that was never sent", got)
		}
	})
	t.Run("reconnect offer left over from a newer server is dropped", func(t *testing.T) {
		if got := run(t, "2.1.53-e2e.2", false); len(got) != 0 {
			t.Errorf("job_history = %v, want no row and no update_agent to a newer agent", got)
		}
	})
	t.Run("reconnect offer to an agent still behind proceeds", func(t *testing.T) {
		if got := run(t, "2.1.52", false); len(got) != 1 || got[0] != "failed:Agent not connected" {
			t.Errorf("job_history = %v, want the worker to reach the send step", got)
		}
	})
	t.Run("admin force is not version-gated", func(t *testing.T) {
		if got := run(t, "2.1.53-e2e.2", true); len(got) != 1 || got[0] != "failed:Agent not connected" {
			t.Errorf("job_history = %v, want a forced update to reach the send step", got)
		}
	})
}
