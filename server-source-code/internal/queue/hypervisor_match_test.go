package queue

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

func TestHypervisorMatchRunsHourly(t *testing.T) {
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	scheduler, err := NewScheduler(opt, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := scheduler.Start(); err != nil {
		t.Fatal(err)
	}
	defer scheduler.Shutdown()
	inspector := asynq.NewInspector(opt)
	defer func() { _ = inspector.Close() }()
	for start := time.Now(); time.Since(start) < 15*time.Second; time.Sleep(100 * time.Millisecond) {
		entries, err := inspector.SchedulerEntries()
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Task.Type() == TypeHypervisorMatch {
				if every := time.Until(e.Next); len(e.Task.Payload()) != 0 || every > time.Hour || !strings.HasSuffix(e.Spec, " * * * *") {
					t.Errorf("runs %q, next in %s, with payload %q", e.Spec, every, e.Task.Payload())
				}
				return
			}
		}
	}
	t.Error("matching is not scheduled")
}

func TestHypervisorMatchAfterRemovedHostsNamesTheContext(t *testing.T) {
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client, inspector := asynq.NewClient(opt), asynq.NewInspector(opt)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close(); _ = rdb.Close() })
	ask := NewHypervisorMatchRequest(rdb, nil, client, slog.New(slog.DiscardHandler))
	for _, host := range []string{"", "a.example.com", "a.example.com"} {
		ask(context.Background(), host)
	}
	tasks, err := inspector.ListScheduledTasks(QueueAgentCommands)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("%d runs queued (%v)", len(tasks), err)
	}
	hosts := map[string]bool{}
	for _, task := range tasks {
		var p HypervisorMatchPayload
		_ = json.Unmarshal(task.Payload, &p)
		hosts[p.Host] = task.Type == TypeHypervisorMatch
	}
	if !hosts[""] || !hosts["a.example.com"] {
		t.Errorf("runs for %v", hosts)
	}
}

func TestHypervisorMatchRequestsBecomeOneRun(t *testing.T) {
	d, ctx := pgtest.OpenEmpty(t), context.Background()
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client, inspector := asynq.NewClient(opt), asynq.NewInspector(opt)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close(); _ = rdb.Close() })
	waiting := func() []*asynq.TaskInfo {
		t.Helper()
		all, err := inspector.ListScheduledTasks(QueueAgentCommands)
		if err != nil {
			t.Fatal(err)
		}
		return all
	}
	for range 60 {
		for _, host := range []string{"a.example.com", "b.example.com"} {
			if err := RequestHypervisorMatch(ctx, rdb, client, host); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n := len(waiting()); n != 2 {
		t.Fatalf("%d runs queued for 60 changes in each of two contexts", n)
	}

	h := NewHypervisorMatchHandler(d, nil, rdb, nil, client, nil)
	run := func(p HypervisorMatchPayload) {
		t.Helper()
		b, _ := json.Marshal(p)
		if err := h.ProcessTask(ctx, asynq.NewTask(TypeHypervisorMatch, b)); err != nil {
			t.Fatal(err)
		}
	}
	if err := RequestHypervisorMatch(ctx, rdb, client, ""); err != nil {
		t.Fatal(err)
	}
	run(HypervisorMatchPayload{})
	if err := RequestHypervisorMatch(ctx, rdb, client, ""); err != nil {
		t.Fatal(err)
	}
	if n := len(waiting()); n != 4 {
		t.Errorf("%d runs queued: a change after a run started needs another", n)
	}
	run(HypervisorMatchPayload{})

	if _, err := d.Exec(ctx, `ALTER TABLE host_hypervisor_links RENAME TO broken`); err != nil {
		t.Fatal(err)
	}
	before := len(waiting())
	run(HypervisorMatchPayload{Failures: 2})
	for range 20 {
		if err := RequestHypervisorMatch(ctx, rdb, client, ""); err != nil {
			t.Fatal(err)
		}
	}
	tasks := waiting()
	if len(tasks) != before+1 {
		t.Fatalf("%d more runs after a failure and 20 changes, want one", len(tasks)-before)
	}
	last := tasks[len(tasks)-1]
	var p HypervisorMatchPayload
	_ = json.Unmarshal(last.Payload, &p)
	if wait := time.Until(last.NextProcessAt); p.Failures != 3 || wait < 3*time.Minute || wait > 5*time.Minute {
		t.Errorf("next try after %d failures in %s", p.Failures, wait)
	}
}
