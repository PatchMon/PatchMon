package queue

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

type autoPatchEnv struct {
	*testing.T
	ctx       context.Context
	d         *database.DB
	policies  *store.PatchPoliciesStore
	runs      *store.PatchRunsStore
	dispatch  *AutoPatchDispatchHandler
	run       *RunPatchHandler
	inspector *asynq.Inspector
	client    *asynq.Client
	policy    string
	slot      time.Time
}

func newAutoPatchEnv(t *testing.T) *autoPatchEnv {
	t.Helper()
	// Either variable overrides the timezone setting.
	t.Setenv("TZ", "")
	t.Setenv("TIMEZONE", "")
	ctx := context.Background()
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	e := &autoPatchEnv{
		T: t, ctx: ctx, d: d,
		policies: store.NewPatchPoliciesStore(d), runs: store.NewPatchRunsStore(d),
		client: asynq.NewClient(opt), inspector: asynq.NewInspector(opt),
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e.dispatch = NewAutoPatchDispatchHandler(e.policies, e.runs, d, nil, e.client, log)
	e.run = NewRunPatchHandler(agentregistry.New(), e.runs, e.policies, nil, e.client, log)

	// The schedule is set one minute ahead and the clock moved there.
	e.slot = time.Now().UTC().Truncate(time.Minute).Add(time.Minute)
	e.dispatch.now = func() time.Time { return e.slot }
	on, days, clock, gap := true, "0,1,2,3,4,5,6", e.slot.Format("15:04"), int32(15)
	p, err := e.policies.Create(ctx, store.PatchPolicyFields{Name: "ap-" + uuid.NewString(), PatchDelayType: "immediate"},
		store.AutoPatchChange{Enabled: &on, Days: &days, Time: &clock, StaggerMinutes: &gap, AutoReboot: &on})
	if err != nil {
		t.Fatal(err)
	}
	e.policy = p.ID
	e.exec(`UPDATE settings SET timezone = 'UTC'`)
	t.Cleanup(func() {
		_ = e.policies.Delete(ctx, e.policy)
		_ = e.client.Close()
		_ = e.inspector.Close()
	})
	return e
}

func (e *autoPatchEnv) exec(sql string, args ...any) {
	e.Helper()
	if _, err := e.d.Exec(e.ctx, sql, args...); err != nil {
		e.Fatal(err)
	}
}

func (e *autoPatchEnv) host(name, osType string, allowed bool) string {
	e.Helper()
	id, machine := uuid.NewString(), uuid.NewString()
	h := &models.Host{ID: id, MachineID: &machine, FriendlyName: name, OSType: osType, OSVersion: "1", Status: "active", ApiID: "api-" + id, ApiKey: "k-" + id}
	if err := store.NewHostsStore(e.d).Create(e.ctx, h); err != nil {
		e.Fatal(err)
	}
	e.Cleanup(func() { _, _ = e.d.Exec(e.ctx, `DELETE FROM hosts WHERE id = $1`, id) })
	e.assign("host", id)
	if allowed {
		e.allow(id, true)
	}
	return id
}

func (e *autoPatchEnv) allow(id string, allowed bool) {
	e.Helper()
	if _, err := e.policies.SetAutoPatchHostAllowed(e.ctx, id, allowed, nil); err != nil {
		e.Fatal(err)
	}
}

func (e *autoPatchEnv) assign(kind, id string) {
	e.Helper()
	if _, err := store.NewPatchPolicyAssignmentsStore(e.d).Create(e.ctx, e.policy, kind, id); err != nil {
		e.Fatal(err)
	}
}

func (e *autoPatchEnv) tick() {
	e.Helper()
	if err := e.dispatch.dispatch(e.ctx, e.d, ""); err != nil {
		e.Fatal(err)
	}
}

type queued struct {
	RunPatchPayload
	at time.Time
}

func (e *autoPatchEnv) tasks() []queued {
	e.Helper()
	list, _ := e.inspector.ListScheduledTasks(QueuePatching)
	pending, _ := e.inspector.ListPendingTasks(QueuePatching)
	var out []queued
	for _, ti := range append(list, pending...) {
		q := queued{at: ti.NextProcessAt}
		if err := json.Unmarshal(ti.Payload, &q.RunPatchPayload); err != nil {
			e.Fatal(err)
		}
		out = append(out, q)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	return out
}

func (e *autoPatchEnv) process(p RunPatchPayload) {
	e.Helper()
	task, err := NewRunPatchTask(p)
	if err != nil {
		e.Fatal(err)
	}
	if err := e.run.ProcessTask(e.ctx, task); err != nil {
		e.Fatal(err)
	}
}

func (e *autoPatchEnv) status(runID string) (status, message string) {
	e.Helper()
	if err := e.d.RawQueryRow(e.ctx, `SELECT status, COALESCE(error_message, '') FROM patch_runs WHERE id = $1`, runID).Scan(&status, &message); err != nil {
		e.Fatal(err)
	}
	return
}

func TestAutoPatchDispatch(t *testing.T) {
	e := newAutoPatchEnv(t)
	a := e.host("a", "ubuntu", true)
	b := e.host("b", "debian", true)
	e.host("not allowed", "ubuntu", false)
	e.host("windows", "windows", true)
	excluded := e.host("excluded", "ubuntu", true)
	if _, err := store.NewPatchPolicyExclusionsStore(e.d).Create(e.ctx, e.policy, excluded); err != nil {
		t.Fatal(err)
	}

	e.dispatch.now = func() time.Time { return e.slot.Add(-time.Second) }
	e.tick()
	if n := len(e.tasks()); n != 0 {
		t.Fatalf("%d runs started early", n)
	}
	e.dispatch.now = func() time.Time { return e.slot }
	e.tick()
	e.dispatch.now = func() time.Time { return e.slot.Add(time.Minute) }
	e.tick()

	got := e.tasks()
	if len(got) != 2 || got[0].HostID != a || got[1].HostID != b {
		t.Fatalf("tasks = %+v, want one each for a and b", got)
	}
	if gap := got[1].at.Sub(got[0].at); gap < 14*time.Minute || gap > 16*time.Minute {
		t.Fatalf("hosts start %v apart, want 15m", gap)
	}
	for _, q := range got {
		if q.PatchType != "patch_all" || q.DryRun || !q.RebootIfRequired || q.AutoPatchPolicyID != e.policy {
			t.Fatalf("payload %+v", q.RunPatchPayload)
		}
		if st, _ := e.status(q.PatchRunID); st != "scheduled" {
			t.Fatalf("run status %q", st)
		}
	}

	// The next day a host whose run is still waiting does not get a second one.
	e.exec(`UPDATE patch_policies SET auto_patch_last_slot = NULL WHERE id = $1`, e.policy)
	e.tick()
	if n := len(e.tasks()); n != 2 {
		t.Fatalf("%d runs, want 2", n)
	}
}

func TestAutoPatchDispatchFailsClosed(t *testing.T) {
	e := newAutoPatchEnv(t)
	e.host("a", "ubuntu", true)
	e.exec(`INSERT INTO settings (id, timezone, updated_at) SELECT 'ap', 'UTC', NOW() WHERE NOT EXISTS (SELECT 1 FROM settings)`)
	e.exec(`UPDATE settings SET timezone = 'Not/AZone'`)
	t.Cleanup(func() { _, _ = e.d.Exec(e.ctx, `UPDATE settings SET timezone = 'UTC'`) })
	if err := e.dispatch.dispatch(e.ctx, e.d, ""); err == nil || len(e.tasks()) != 0 {
		t.Fatalf("an unknown timezone was accepted: %v, %d runs", err, len(e.tasks()))
	}
	// The setting decides what 03:00 means: the same clock time elsewhere is not due.
	e.exec(`UPDATE settings SET timezone = 'Asia/Tokyo'`)
	e.tick()
	if n := len(e.tasks()); n != 0 {
		t.Fatalf("%d runs at the wrong local time", n)
	}
	// A slot missed by more than the tolerance is not made up for.
	e.exec(`UPDATE settings SET timezone = 'UTC'`)
	e.dispatch.now = func() time.Time { return e.slot.Add(autoPatchTolerance + time.Second) }
	e.tick()
	if n := len(e.tasks()); n != 0 {
		t.Fatalf("%d runs of a missed slot", n)
	}
}

func TestAutoPatchUnqueuedRunIsCancelled(t *testing.T) {
	e := newAutoPatchEnv(t)
	id := e.host("a", "ubuntu", true)
	_ = e.client.Close()
	e.tick()
	var status string
	if err := e.d.RawQueryRow(e.ctx, `SELECT status FROM patch_runs WHERE host_id = $1`, id).Scan(&status); err != nil || status != "cancelled" {
		t.Fatalf("status %q, err %v", status, err)
	}
}

func TestAutoPatchIsCheckedAgainWhenItStarts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(e *autoPatchEnv, host, run string)
		want   string
	}{
		{"unchanged", func(*autoPatchEnv, string, string) {}, ""},
		{"host no longer allowed", func(e *autoPatchEnv, host, _ string) { e.allow(host, false) }, autoPatchSkippedHost},
		{"schedule switched off", func(e *autoPatchEnv, _, _ string) {
			e.exec(`UPDATE patch_policies SET auto_patch_enabled = false WHERE id = $1`, e.policy)
		}, autoPatchSkippedPolicy},
		{"policy deleted", func(e *autoPatchEnv, _, _ string) { _ = e.policies.Delete(e.ctx, e.policy) }, autoPatchSkippedPolicy},
		{"unassigned", func(e *autoPatchEnv, _, _ string) {
			e.exec(`DELETE FROM patch_policy_assignments WHERE patch_policy_id = $1`, e.policy)
		}, autoPatchSkippedPolicy},
		{"excluded", func(e *autoPatchEnv, host, _ string) {
			if _, err := store.NewPatchPolicyExclusionsStore(e.d).Create(e.ctx, e.policy, host); err != nil {
				e.Fatal(err)
			}
		}, autoPatchSkippedPolicy},
		{"now Windows", func(e *autoPatchEnv, host, _ string) {
			e.exec(`UPDATE hosts SET os_type = 'windows' WHERE id = $1`, host)
		}, autoPatchSkippedWindows},
		{"too late", func(e *autoPatchEnv, _, run string) {
			e.exec(`UPDATE patch_runs SET scheduled_at = $2 WHERE id = $1`, run, time.Now().UTC().Add(-autoPatchTolerance-time.Minute))
		}, autoPatchSkippedLate},
		{"host busy with a manual run", func(e *autoPatchEnv, host, _ string) {
			id := uuid.NewString()
			if _, err := e.runs.CreateRun(e.ctx, id, host, "j-"+id, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, nil); err != nil {
				e.Fatal(err)
			}
		}, scheduledRunSkippedReason},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newAutoPatchEnv(t)
			host := e.host("a", "ubuntu", true)
			e.tick()
			q := e.tasks()
			if len(q) != 1 {
				t.Fatalf("%d runs", len(q))
			}
			tc.change(e, host, q[0].PatchRunID)
			e.process(q[0].RunPatchPayload)
			status, msg := e.status(q[0].PatchRunID)
			if tc.want == "" {
				// The agent is offline, so a run that may start waits for it.
				if status != "queued" {
					t.Fatalf("status %q %q, want queued", status, msg)
				}
				return
			}
			if status != "cancelled" || msg != tc.want {
				t.Fatalf("status %q, message %q, want %q", status, msg, tc.want)
			}
		})
	}
}

// A run waiting for an offline agent is bounded too, and takes the withdrawal of the
// host with it.
func TestAutoPatchOfflineHostDoesNotGetASecondRun(t *testing.T) {
	e := newAutoPatchEnv(t)
	e.host("offline", "ubuntu", true)
	e.tick()
	p := e.tasks()[0].RunPatchPayload
	e.process(p)
	if status, _ := e.status(p.PatchRunID); status != "queued" {
		t.Fatalf("status %q, want queued while the agent is offline", status)
	}
	e.exec(`UPDATE patch_policies SET auto_patch_last_slot = NULL WHERE id = $1`, e.policy)
	e.tick()
	for _, q := range e.tasks() {
		if q.PatchRunID != p.PatchRunID {
			t.Fatalf("second run %s queued while the first waits", q.PatchRunID)
		}
	}
}

func TestAutoPatchRetryIsCheckedAgain(t *testing.T) {
	e := newAutoPatchEnv(t)
	host := e.host("a", "ubuntu", true)
	e.tick()
	p := e.tasks()[0].RunPatchPayload
	e.process(p)
	var retry *RunPatchPayload
	for _, q := range e.tasks() {
		if q.at.After(time.Now().Add(3 * time.Minute)) {
			retry = &q.RunPatchPayload
		}
	}
	if retry == nil || retry.AutoPatchPolicyID != e.policy {
		t.Fatalf("retry %+v lost its policy", retry)
	}
	e.allow(host, false)
	e.process(*retry)
	if status, msg := e.status(p.PatchRunID); status != "cancelled" || msg != autoPatchSkippedHost {
		t.Fatalf("status %q %q", status, msg)
	}
}

func TestAutoPatchRestartNeedsTheCurrentPolicy(t *testing.T) {
	e := newAutoPatchEnv(t)
	e.host("a", "ubuntu", true)
	e.tick()
	p := e.tasks()[0].RunPatchPayload
	if ok, err := e.run.checkAutoPatch(e.ctx, &p); err != nil || !ok || !p.RebootIfRequired {
		t.Fatalf("ok %v, reboot %v, err %v", ok, p.RebootIfRequired, err)
	}
	e.exec(`UPDATE patch_policies SET auto_reboot = false WHERE id = $1`, e.policy)
	if ok, err := e.run.checkAutoPatch(e.ctx, &p); err != nil || !ok || p.RebootIfRequired {
		t.Fatalf("ok %v, reboot %v, err %v", ok, p.RebootIfRequired, err)
	}
	// Switched on after the run was created: the run keeps what it was created with.
	p.RebootIfRequired = false
	e.exec(`UPDATE patch_policies SET auto_reboot = true WHERE id = $1`, e.policy)
	if _, err := e.run.checkAutoPatch(e.ctx, &p); err != nil || p.RebootIfRequired {
		t.Fatalf("reboot %v, err %v", p.RebootIfRequired, err)
	}
	// A host in REBOOT_BLOCKED_HOST_IDS is still patched, never rebooted.
	p.RebootIfRequired = true
	e.run.WithRebootBlocked([]string{strings.ToUpper(p.HostID)})
	if ok, err := e.run.checkAutoPatch(e.ctx, &p); err != nil || !ok || p.RebootIfRequired {
		t.Fatalf("blocked host: ok %v, reboot %v, err %v", ok, p.RebootIfRequired, err)
	}
}

// Retained finished ticks must not hold the unique lock, or only every second one would run.
func TestAutoPatchTickIsUniqueOnlyWhileRunning(t *testing.T) {
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	defer func() { _ = client.Close() }()
	opts := []asynq.Option{asynq.Queue(QueuePatching), asynq.Retention(time.Hour), asynq.MaxRetry(0), asynq.Unique(autoPatchUniqueWindow)}
	task := asynq.NewTask(TypeAutoPatchDispatch, nil)
	if _, err := client.Enqueue(task, opts...); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Enqueue(task, opts...); err == nil {
		t.Fatal("a second tick was queued behind the first")
	}
	done := make(chan struct{}, 2)
	srv := asynq.NewServer(opt, asynq.Config{Queues: map[string]int{QueuePatching: 1}, Concurrency: 1, LogLevel: asynq.FatalLevel})
	if err := srv.Start(asynq.HandlerFunc(func(context.Context, *asynq.Task) error { done <- struct{}{}; return nil })); err != nil {
		t.Fatal(err)
	}
	defer srv.Shutdown()
	<-done
	for range 50 {
		if _, err := client.Enqueue(task, opts...); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("a finished tick blocks the next one")
}

// Taking the module away stops runs already queued.
func TestAutoPatchNeedsTheModuleWhenItStarts(t *testing.T) {
	e := newAutoPatchEnv(t)
	e.host("a", "ubuntu", true)
	e.tick()
	p := e.tasks()[0].RunPatchPayload
	p.Host = "unknown.example"
	if ok, err := e.run.checkAutoPatch(e.ctx, &p); err != nil || ok {
		t.Fatalf("ok %v, err %v", ok, err)
	}
	if status, msg := e.status(p.PatchRunID); status != "cancelled" || msg != autoPatchSkippedDisabled {
		t.Fatalf("status %q %q", status, msg)
	}
}

// A duplicate or late task must not touch a run that has already started or ended.
func TestAutoPatchOnlyStartsARunThatIsWaiting(t *testing.T) {
	e := newAutoPatchEnv(t)
	e.host("a", "ubuntu", true)
	e.tick()
	p := e.tasks()[0].RunPatchPayload
	for _, status := range []string{"running", "completed", "failed", "cancelled"} {
		e.exec(`UPDATE patch_runs SET status = $2 WHERE id = $1`, p.PatchRunID, status)
		if ok, err := e.run.checkAutoPatch(e.ctx, &p); err != nil || ok {
			t.Fatalf("%s: ok %v, err %v", status, ok, err)
		}
		if got, _ := e.status(p.PatchRunID); got != status {
			t.Fatalf("a %s run became %s", status, got)
		}
	}
}

// A host moved to another policy with automatic patching keeps to that policy's times.
func TestAutoPatchRunDoesNotCarryOverToAnotherPolicy(t *testing.T) {
	e := newAutoPatchEnv(t)
	host := e.host("a", "ubuntu", true)
	e.tick()
	p := e.tasks()[0].RunPatchPayload
	on, days, clock := true, "1", "03:00"
	other, err := e.policies.Create(e.ctx, store.PatchPolicyFields{Name: "other-" + uuid.NewString(), PatchDelayType: "immediate"},
		store.AutoPatchChange{Enabled: &on, Days: &days, Time: &clock})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.policies.Delete(e.ctx, other.ID) })
	e.exec(`DELETE FROM patch_policy_assignments WHERE patch_policy_id = $1`, e.policy)
	if _, err := store.NewPatchPolicyAssignmentsStore(e.d).Create(e.ctx, other.ID, "host", host); err != nil {
		t.Fatal(err)
	}
	e.process(p)
	if status, msg := e.status(p.PatchRunID); status != "cancelled" || msg != autoPatchSkippedPolicy {
		t.Fatalf("status %q %q", status, msg)
	}
}

// Two servers can read the policy before either claims the slot. Only one starts it.
func TestAutoPatchSlotStartsOnceAcrossServers(t *testing.T) {
	e := newAutoPatchEnv(t)
	e.host("a", "ubuntu", true)
	list, err := e.policies.ListAutoPatchEnabled(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := range list {
		if list[i].ID != e.policy {
			continue
		}
		for range 2 {
			if err := e.dispatch.startSlot(e.ctx, &list[i], e.slot, ""); err != nil {
				t.Fatal(err)
			}
			// The waiting run must not be what holds the second start back.
			e.exec(`UPDATE patch_runs SET status = 'completed' WHERE policy_id = $1`, e.policy)
		}
	}
	if n := len(e.tasks()); n != 1 {
		t.Fatalf("%d runs, want 1", n)
	}
}

func TestAutoPatchDispatchNeedsTheModule(t *testing.T) {
	for _, tc := range []struct {
		modules string
		want    int
	}{{"docker", 0}, {"docker,patching_policies", 1}} {
		t.Run(tc.modules, func(t *testing.T) {
			e := newAutoPatchEnv(t)
			e.host("tenant-host", "ubuntu", true)

			// The default database has nothing due; only the registered context does.
			def := pgtest.OpenEmpty(t)
			e.exec(`CREATE TABLE tenants (id text, slug text, host text, database_url text, backend_url text, status text,
				max_db_connections int, min_db_connections int, max_users int, max_hosts int, modules text,
				created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now())`)
			t.Cleanup(func() { _, _ = e.d.Exec(e.ctx, `DROP TABLE tenants`) })
			e.exec(`INSERT INTO tenants (id, slug, host, database_url, backend_url, status, modules)
				VALUES ('t', 't', 'tenant.example', $1, '', 'active', $2)`, pgtest.URL(t), tc.modules)
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			registry, err := hostctx.NewRegistry(e.ctx, pgtest.URL(t), time.Hour, log)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(registry.Close)
			cache := hostctx.NewPoolCache(registry, &config.Config{DBConnectTimeout: 5}, 1, log)
			t.Cleanup(func() { cache.Evict("tenant.example") })
			resolver := &hostctx.DBResolver{Default: def}
			e.dispatch = NewAutoPatchDispatchHandler(store.NewPatchPoliciesStore(resolver), store.NewPatchRunsStore(resolver), def, cache, e.client, log)
			e.dispatch.now = func() time.Time { return e.slot }

			if err := e.dispatch.ProcessTask(e.ctx, nil); err != nil {
				t.Fatal(err)
			}
			got := e.tasks()
			if len(got) != tc.want {
				t.Fatalf("queued %d runs, want %d", len(got), tc.want)
			}
			if len(got) > 0 && got[0].Host != "tenant.example" {
				t.Errorf("context host %q", got[0].Host)
			}
		})
	}
}
