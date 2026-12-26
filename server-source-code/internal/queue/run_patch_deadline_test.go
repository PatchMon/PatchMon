package queue

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/gorilla/websocket"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

type deadlineFixture struct {
	t    *testing.T
	d    *database.DB
	ctx  context.Context
	runs *store.PatchRunsStore
	reg  *agentregistry.Registry
	h    *RunPatchHandler
}

func newDeadlineFixture(t *testing.T) *deadlineFixture {
	d := pgtest.OpenEmpty(t)
	mr := miniredis.RunT(t)
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	runs := store.NewPatchRunsStore(&hostctx.DBResolver{Default: d})
	reg := agentregistry.New()
	return &deadlineFixture{t: t, d: d, ctx: hostctx.WithDB(context.Background(), d), runs: runs, reg: reg,
		h: NewRunPatchHandler(reg, runs, nil, client, slog.Default())}
}

func (f *deadlineFixture) run(batchID *string, deadline *time.Time) (string, string) {
	f.t.Helper()
	hostID, runID := uuid.NewString(), uuid.NewString()
	if _, err := f.d.Exec(f.ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at)
		VALUES ($1, $1, 'Ubuntu', '24.04', 'active', $1, $1, NOW(), NOW())`, hostID); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.runs.CreateRun(f.ctx, runID, hostID, runID, "patch_all", nil, nil, nil, false, nil, nil, nil, nil,
		&store.CreateRunOpts{BatchID: batchID, DispatchDeadline: deadline}); err != nil {
		f.t.Fatal(err)
	}
	return hostID, runID
}

func (f *deadlineFixture) followsAPolicy(hostID string) {
	f.t.Helper()
	if _, err := f.d.Exec(f.ctx, `INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, '{"version":1,"schedule":{"trigger":"on_available"}}')`, hostID); err != nil {
		f.t.Fatal(err)
	}
}

func (f *deadlineFixture) process(hostID, runID string) {
	f.t.Helper()
	payload, _ := json.Marshal(RunPatchPayload{HostID: hostID, ApiID: hostID, PatchRunID: runID, PatchType: "patch_all"})
	if err := f.h.ProcessTask(f.ctx, asynq.NewTask(TypeRunPatch, payload)); err != nil {
		f.t.Fatal(err)
	}
}

func (f *deadlineFixture) status(runID string) (string, string) {
	f.t.Helper()
	run, err := f.runs.GetByID(f.ctx, runID)
	if err != nil || run == nil {
		f.t.Fatalf("run %s: %v", runID, err)
	}
	msg := ""
	if run.ErrorMessage != nil {
		msg = *run.ErrorMessage
	}
	return run.Status, msg
}

func (f *deadlineFixture) closeWindow(runID string) {
	f.t.Helper()
	if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET dispatch_deadline = LOCALTIMESTAMP - INTERVAL '1 minute' WHERE id = $1`, runID); err != nil {
		f.t.Fatal(err)
	}
}

func TestTheWindowClosesOnARunHeldByAFullBatch(t *testing.T) {
	f := newDeadlineFixture(t)
	batchID := uuid.NewString()
	if err := f.runs.CreateBatch(f.ctx, batchID, nil, 1, 0); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	firstHost, firstRun := f.run(&batchID, &later)
	if err := f.runs.Disrupt(f.ctx, firstHost, func(tx store.DisruptionTx) error {
		_, err := tx.ClaimRun(f.ctx, firstRun, &batchID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	hostID, runID := f.run(&batchID, &later)
	f.reg.Register(hostID, false, "")
	f.process(hostID, runID)
	if st, _ := f.status(runID); st != "queued" {
		t.Fatalf("held run: %s", st)
	}
	f.closeWindow(runID)
	if err := f.h.waitToDisrupt(f.ctx, RunPatchPayload{HostID: hostID, ApiID: hostID, PatchRunID: runID, PolicyBatch: true}, batchFullReason); err != nil {
		t.Fatal(err)
	}
	if st, msg := f.status(runID); st != "timed_out" || msg != store.WindowClosedMessage {
		t.Errorf("held past the deadline: %s %q", st, msg)
	}
	f.closeWindow(firstRun)
	f.process(firstHost, firstRun)
	if st, _ := f.status(firstRun); st != "running" {
		t.Errorf("a run that has started must be left alone: %s", st)
	}
}

func TestTheWindowClosesOnARunForAnOfflineHost(t *testing.T) {
	f := newDeadlineFixture(t)
	later := time.Now().Add(time.Hour)
	hostID, runID := f.run(nil, &later)
	f.process(hostID, runID)
	if st, _ := f.status(runID); st != "queued" {
		t.Fatalf("offline run before the deadline: %s", st)
	}
	f.closeWindow(runID)
	f.process(hostID, runID)
	if st, msg := f.status(runID); st != "timed_out" || msg != store.WindowClosedMessage {
		t.Errorf("offline past the deadline: %s %q", st, msg)
	}

	manualHost, manualRun := f.run(nil, nil)
	if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET created_at = NOW() - INTERVAL '3 hours' WHERE id = $1`, manualRun); err != nil {
		t.Fatal(err)
	}
	f.process(manualHost, manualRun)
	if st, _ := f.status(manualRun); st != "queued" {
		t.Errorf("a manual run has no deadline: %s", st)
	}
}

func TestTheCleanupSweepClosesWindowsItMisses(t *testing.T) {
	f := newDeadlineFixture(t)
	later := time.Now().Add(time.Hour)
	_, runID := f.run(nil, &later)
	_, started := f.run(nil, &later)
	_, manual := f.run(nil, nil)
	f.closeWindow(runID)
	f.closeWindow(started)
	if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET status = 'running', started_at = NOW() WHERE id = $1`, started); err != nil {
		t.Fatal(err)
	}
	if err := NewPatchRunCleanupHandler(f.d, nil, slog.Default(), nil).cleanupDB(f.ctx, f.d, 30, ""); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{runID: "timed_out", started: "running", manual: "queued"} {
		if st, _ := f.status(id); st != want {
			t.Errorf("run %s: %s, want %s", id, st, want)
		}
	}
}

func TestAClosedWindowNotifiesWithoutAContextHost(t *testing.T) {
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	ctx := context.Background()
	dest := uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO notification_destinations (id, channel_type, display_name) VALUES ($1, 'webhook', 'test')`, dest); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO notification_routes (destination_id, event_types) VALUES ($1, '["patch_run_failed"]')`, dest); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(context.Background(), `DELETE FROM notification_destinations WHERE id = $1`, dest)
	})
	runs := store.NewPatchRunsStore(&hostctx.DBResolver{Default: d})
	hostID, runID := uuid.NewString(), uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at)
		VALUES ($1, $1, 'Ubuntu', '24.04', 'active', $1, $1, NOW(), NOW())`, hostID); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Minute)
	if _, err := runs.CreateRun(hostctx.WithDB(ctx, d), runID, hostID, runID, "patch_all", nil, nil, nil, false, nil, nil, nil, nil,
		&store.CreateRunOpts{DispatchDeadline: &past}); err != nil {
		t.Fatal(err)
	}
	h := NewRunPatchHandler(agentregistry.New(), runs, nil, client, slog.Default()).
		WithEmitter(notifications.NewEmitter(client, nil, slog.Default())).WithDefaultDB(d)
	payload, _ := json.Marshal(RunPatchPayload{HostID: hostID, ApiID: hostID, PatchRunID: runID, PatchType: "patch_all"})
	if err := h.ProcessTask(ctx, asynq.NewTask(TypeRunPatch, payload)); err != nil {
		t.Fatal(err)
	}
	if run, err := runs.GetByID(hostctx.WithDB(ctx, d), runID); err != nil || run.Status != "timed_out" {
		t.Fatalf("run %+v %v", run, err)
	}
	queued := 0
	for _, list := range []func(string, ...asynq.ListOption) ([]*asynq.TaskInfo, error){inspector.ListPendingTasks, inspector.ListScheduledTasks} {
		tasks, err := list(notifications.QueueNotifications)
		if err != nil && !errors.Is(err, asynq.ErrQueueNotFound) {
			t.Fatal(err)
		}
		queued += len(tasks)
	}
	if queued == 0 {
		t.Error("no patch_run_failed notification was queued for a single-context install")
	}
}

func connectAgent(t *testing.T, reg *agentregistry.Registry, apiID string, caps ...string) <-chan string {
	t.Helper()
	got := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		go func() {
			defer func() { _ = conn.Close() }()
			for {
				_, data, err := conn.ReadMessage()
				if err != nil {
					return
				}
				got <- string(data)
			}
		}()
	}))
	t.Cleanup(srv.Close)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	reg.Register(apiID, false, "", caps...)
	reg.SetConnection(apiID, conn)
	return got
}

func TestRunOptionsGoOnlyToAgentsThatApplyThem(t *testing.T) {
	f := newDeadlineFixture(t)
	opts := []byte(`{"autoremove":true,"purge":false,"clean_cache":true,"apt_lock_wait_seconds":60}`)
	dispatch := func(snapshot string, caps ...string) (string, string) {
		hostID, runID := uuid.NewString(), uuid.NewString()
		if _, err := f.d.Exec(f.ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at)
			VALUES ($1, $1, 'Ubuntu', '24.04', 'active', $1, $1, NOW(), NOW())`, hostID); err != nil {
			t.Fatal(err)
		}
		f.followsAPolicy(hostID)
		if _, err := f.runs.CreateRun(f.ctx, runID, hostID, runID, "patch_all", nil, nil, nil, false, nil, nil, nil, []byte(snapshot),
			&store.CreateRunOpts{RunOptions: opts}); err != nil {
			t.Fatal(err)
		}
		got := connectAgent(t, f.reg, hostID, caps...)
		payload, _ := json.Marshal(RunPatchPayload{HostID: hostID, ApiID: hostID, PatchRunID: runID, PatchType: "patch_all"})
		if err := f.h.ProcessTask(f.ctx, asynq.NewTask(TypeRunPatch, payload)); err != nil {
			t.Fatal(err)
		}
		select {
		case msg := <-got:
			return runID, msg
		case <-time.After(5 * time.Second):
			t.Fatal("no run_patch message reached the agent")
		}
		return runID, ""
	}
	snapshot := func(runID string) map[string]any {
		var raw []byte
		if err := f.d.RawQueryRow(f.ctx, `SELECT policy_snapshot FROM patch_runs WHERE id = $1`, runID).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		m := map[string]any{}
		_ = json.Unmarshal(raw, &m)
		return m
	}
	old, msg := dispatch(`{"source":"policy"}`)
	if got := snapshot(old)["run_options_ignored"]; got != store.RunOptionsAgentTooOld || strings.Contains(msg, "run_options") {
		t.Errorf("an agent without %s: marker %v, message %s", AgentCapabilityPatchRunOptions, got, msg)
	}
	current, msg := dispatch(`{"source":"policy","run_options_ignored":"agent_too_old"}`, AgentCapabilityPatchRunOptions)
	if got, ok := snapshot(current)["run_options_ignored"]; ok || !strings.Contains(msg, `"run_options"`) {
		t.Errorf("a capable agent: marker %v left, message %s", got, msg)
	}

	run := &db.GetPatchRunByIDRow{RunOptions: opts}
	built := buildRunPatchMessage(RunPatchPayload{PatchRunID: "r", PatchType: "patch_all"}, run, false, nil)
	if raw, ok := built["run_options"].(json.RawMessage); !ok || string(raw) != string(opts) {
		t.Errorf("message run_options = %v", built["run_options"])
	}
	if _, ok := buildRunPatchMessage(RunPatchPayload{PatchRunID: "r", PatchType: "patch_all"}, &db.GetPatchRunByIDRow{}, false, nil)["run_options"]; ok {
		t.Error("a run without options must not send the key")
	}
	if _, ok := buildRunPatchMessage(RunPatchPayload{PatchRunID: "r", PatchType: "patch_all"}, run, true, nil)["run_options"]; ok {
		t.Error("Windows runs never carry run_options")
	}
}

func TestPinnedVersionsGoOnlyToAgentsThatPin(t *testing.T) {
	f := newDeadlineFixture(t)
	versions := []byte(`{"openssl":"3.0.2-0ubuntu1.15"}`)
	dispatch := func(caps ...string) (string, string) {
		hostID, runID := uuid.NewString(), uuid.NewString()
		if _, err := f.d.Exec(f.ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at)
			VALUES ($1, $1, 'Ubuntu', '24.04', 'active', $1, $1, NOW(), NOW())`, hostID); err != nil {
			t.Fatal(err)
		}
		f.followsAPolicy(hostID)
		if _, err := f.runs.CreateRun(f.ctx, runID, hostID, runID, "patch_package", nil, []string{"openssl"}, nil, false, nil, nil, nil, []byte(`{"source":"policy"}`),
			&store.CreateRunOpts{PackageVersions: versions}); err != nil {
			t.Fatal(err)
		}
		got := connectAgent(t, f.reg, hostID, caps...)
		payload, _ := json.Marshal(RunPatchPayload{HostID: hostID, ApiID: hostID, PatchRunID: runID, PatchType: "patch_package", PackageNames: []string{"openssl"}})
		if err := f.h.ProcessTask(f.ctx, asynq.NewTask(TypeRunPatch, payload)); err != nil {
			t.Fatal(err)
		}
		select {
		case msg := <-got:
			return runID, msg
		case <-time.After(time.Second):
		}
		return runID, ""
	}
	state := func(runID string) (string, string) {
		var status string
		var msg *string
		if err := f.d.RawQueryRow(f.ctx, `SELECT status, error_message FROM patch_runs WHERE id = $1`, runID).Scan(&status, &msg); err != nil {
			t.Fatal(err)
		}
		if msg == nil {
			return status, ""
		}
		return status, *msg
	}
	old, msg := dispatch()
	if status, why := state(old); msg != "" || status != "failed" || why != PinnedVersionsAgentTooOld {
		t.Errorf("an agent that cannot pin must not get the run unpinned: sent %q, %s %q", msg, status, why)
	}
	pinned, msg := dispatch(AgentCapabilityPinnedVersions)
	if status, _ := state(pinned); !strings.Contains(msg, `"package_versions":{"openssl":"3.0.2-0ubuntu1.15"}`) || status == "failed" {
		t.Errorf("an agent that pins: %s %s", msg, status)
	}
}

func TestAClaimAfterTheDeadlineIsRefused(t *testing.T) {
	f := newDeadlineFixture(t)
	later := time.Now().Add(time.Hour)
	hostID, runID := f.run(nil, &later)
	f.closeWindow(runID)
	var claimed bool
	if err := f.runs.Disrupt(f.ctx, hostID, func(tx store.DisruptionTx) error {
		var err error
		claimed, err = tx.ClaimRun(f.ctx, runID, nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if claimed {
		t.Fatal("a run was claimed after its dispatch deadline")
	}
	if st, _ := f.status(runID); st != "queued" {
		t.Fatalf("status %s", st)
	}
	noDeadlineHost, noDeadlineRun := f.run(nil, nil)
	if err := f.runs.Disrupt(f.ctx, noDeadlineHost, func(tx store.DisruptionTx) error {
		var err error
		claimed, err = tx.ClaimRun(f.ctx, noDeadlineRun, nil)
		return err
	}); err != nil || !claimed {
		t.Fatalf("a run with no deadline was not claimed: %v %v", claimed, err)
	}
}

func TestADeadlinePassingWhileTheClaimWaitsForALockIsHonoured(t *testing.T) {
	f := newDeadlineFixture(t)
	later := time.Now().Add(time.Hour)
	hostID, runID := f.run(nil, &later)
	f.reg.Register(hostID, false, "")
	if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET dispatch_deadline = (clock_timestamp() AT TIME ZONE 'UTC') + INTERVAL '1 second' WHERE id = $1`, runID); err != nil {
		t.Fatal(err)
	}
	tx, err := f.d.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(f.ctx, `SELECT pg_advisory_xact_lock(hashtextextended('patchmon.disrupt:' || $1::text, 0))`, hostID); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		payload, _ := json.Marshal(RunPatchPayload{HostID: hostID, ApiID: hostID, PatchRunID: runID, PatchType: "patch_all"})
		_ = f.h.ProcessTask(f.ctx, asynq.NewTask(TypeRunPatch, payload))
	}()
	time.Sleep(2 * time.Second)
	if err := tx.Rollback(f.ctx); err != nil {
		t.Fatal(err)
	}
	<-done
	if st, msg := f.status(runID); st != "timed_out" || msg != store.WindowClosedMessage {
		t.Fatalf("a run whose deadline passed while its claim waited: %s %q", st, msg)
	}
}
