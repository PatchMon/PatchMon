package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/hibiken/asynq"
)

const (
	blockAction    = `[{"phase":"pre","kind":"guest_snapshot","on_failure":"block","keep_days":3}]`
	continueAction = `[{"phase":"pre","kind":"guest_snapshot","on_failure":"continue","keep_days":3}]`
)

type stepAgent struct {
	id   string
	msgs chan map[string]any
	conn *websocket.Conn
	stop func()
}

// stepLab is a node and a guest with fake agents on real connections, and a server that can be restarted.
type stepLab struct {
	t     *testing.T
	ctx   context.Context
	d     *database.DB
	reg   *agentregistry.Registry
	h     *RunStepsHandler
	patch *RunPatchHandler
	node  *stepAgent
	guest *stepAgent
	now   time.Time
	queue *asynq.Client
	tasks *asynq.Inspector
	emit  *notifications.Emitter
	// address is the own workspace that d belongs to, on a server that serves pools and has main as its own database.
	address string
	pools   *hostctx.PoolCache
	main    *database.DB
}

func newStepLab(t *testing.T) *stepLab {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	return (&stepLab{t: t, d: d, main: d}).open()
}

func (l *stepLab) open() *stepLab {
	l.t.Helper()
	t := l.t
	l.ctx, l.now = hostctx.WithDB(context.Background(), l.d), time.Now().UTC().Truncate(time.Millisecond)
	l.reg = agentregistry.New()
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	l.queue, l.tasks = asynq.NewClient(opt), asynq.NewInspector(opt)
	l.emit = notifications.NewEmitter(l.queue, nil, slog.New(slog.DiscardHandler))
	t.Cleanup(func() { _ = l.queue.Close(); _ = l.tasks.Close() })
	l.restart()
	l.node, l.guest = l.host("pve1"), l.host("db-01")
	l.connect(l.node, hypervisor.CapabilityGuestJobs)
	l.connect(l.guest, hypervisor.CapabilityGuestProof)
	l.exec(`UPDATE hosts SET machine_id = '5b0c0f5e-0d0b-4f0e-9a55-3f1f4c1f7f10' WHERE id = $1`, l.guest.id)
	l.inventory(71)
	l.exec(`UPDATE host_hypervisor_links SET trust = 'verified', verified_by = 'proof', verified_at = NOW(), proved_guest_id = guest_id WHERE host_id = $1`, l.guest.id)
	return l
}

// restart replaces every server object, as a new process would.
func (l *stepLab) restart() {
	l.patch = NewRunPatchHandler(l.reg, store.NewPatchRunsStore(&hostctx.DBResolver{Default: l.main}), l.pools, l.queue, slog.New(slog.DiscardHandler))
	l.h = NewRunStepsHandler(l.main, l.pools, l.reg, l.patch, l.emit, slog.New(slog.DiscardHandler))
	l.h.now = func() time.Time { return l.now }
}

func (l *stepLab) host(name string) *stepAgent {
	l.t.Helper()
	id := uuid.NewString()
	if err := store.NewHostsStore(l.d).Create(l.ctx, &models.Host{ID: id, FriendlyName: name, OSType: "debian", OSVersion: "13", Status: "active", ApiID: id, ApiKey: id}); err != nil {
		l.t.Fatal(err)
	}
	return &stepAgent{id: id, msgs: make(chan map[string]any, 100)}
}

func (l *stepLab) connect(a *stepAgent, caps ...string) {
	l.t.Helper()
	up := websocket.Upgrader{}
	ready := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err == nil {
			ready <- c
		}
	}))
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		l.t.Fatal(err)
	}
	a.conn = <-ready
	l.reg.Register(a.id, true, l.address, caps...)
	l.reg.SetConnection(a.id, a.conn)
	go func() {
		for {
			var m map[string]any
			if client.ReadJSON(&m) != nil {
				return
			}
			a.msgs <- m
		}
	}()
	a.stop = func() {
		l.reg.Unregister(a.id)
		_ = client.Close()
		_ = a.conn.Close()
		srv.Close()
	}
	l.t.Cleanup(a.stop)
}

func (l *stepLab) exec(sql string, args ...any) {
	l.t.Helper()
	if _, err := l.d.Exec(l.ctx, sql, args...); err != nil {
		l.t.Fatalf("%s: %v", sql, err)
	}
}

func (l *stepLab) text(sql string, args ...any) string {
	l.t.Helper()
	var v *string
	if err := l.d.RawQueryRow(l.ctx, sql, args...).Scan(&v); err != nil {
		l.t.Fatalf("%s: %v", sql, err)
	}
	if v == nil {
		return ""
	}
	return *v
}

func (l *stepLab) inventory(used float64) {
	l.t.Helper()
	l.list(l.node, true, used)
}

// list sends a node's guest list, a little later than anything before it.
func (l *stepLab) list(node *stepAgent, hasGuest bool, used float64) {
	l.t.Helper()
	l.now = l.now.Add(hypervisor.MinInventoryGap)
	limit := int32(85)
	id := "5b0c0f5e-0d0b-4f0e-9a55-3f1f4c1f7f10"
	inv := &hypervisor.Inventory{Platform: "testhv", PlatformName: "Test", Version: "1", IDLabel: "ID", ClusterKey: "id:1", NodeName: "pve1", InventoryAllowed: true,
		Capabilities: hypervisor.Capabilities{List: true, Identify: true, Snapshot: true, Delete: true}, Snapshots: hypervisor.SnapshotSettings{Allowed: true, MaxUsedPercent: &limit},
		Guests: []hypervisor.ReportedGuest{{ExternalID: "104", Kind: "vm", Name: "db-01", State: "running", HardwareUUID: &id, MACs: []string{"bc:24:11:aa:bb:cc"},
			Snapshot: &hypervisor.GuestSnapshot{Supported: true, Storage: []hypervisor.Storage{{Name: "thin", Type: "lvmthin", UsedPercent: &used}}}}}}
	if !hasGuest {
		inv.Guests = nil
	}
	links := store.NewHypervisorsStore(l.d)
	if _, _, err := links.SaveInventory(l.ctx, node.id, inv, l.now); err != nil {
		l.t.Fatal(err)
	}
	if err := links.Match(l.ctx, l.now, nil); err != nil {
		l.t.Fatal(err)
	}
}

// run creates a queued run and hands it to the dispatcher.
func (l *stepLab) run(hostID, actions string) string {
	l.t.Helper()
	id := uuid.NewString()
	var raw any
	if actions != "" {
		raw = actions
	}
	l.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, actions, created_at, updated_at) VALUES ($1, $2, $1, 'patch_all', 'queued', $3::jsonb, NOW(), NOW())`, id, hostID, raw)
	l.dispatch(id, hostID)
	return id
}

func (l *stepLab) dispatch(runID, hostID string) {
	l.t.Helper()
	payload, _ := json.Marshal(RunPatchPayload{HostID: hostID, Host: l.address, ApiID: hostID, PatchRunID: runID, PatchType: "patch_all"})
	if l.pools != nil {
		l.process(l.patch, TypeRunPatch, payload)
		return
	}
	if err := l.patch.ProcessTask(l.ctx, asynq.NewTask(TypeRunPatch, payload)); err != nil {
		l.t.Fatal(err)
	}
}

// process runs a task as the queue does, which has nothing but the payload to find the context.
func (l *stepLab) process(h asynq.Handler, typ string, payload []byte) {
	l.t.Helper()
	if err := canonicalPayloadHost(l.pools)(h).ProcessTask(context.Background(), asynq.NewTask(typ, payload)); err != nil {
		l.t.Fatal(err)
	}
}

// tick moves time on, restarts the server and sweeps twice, so each step is also proved to be repeatable.
func (l *stepLab) tick(after time.Duration) {
	l.t.Helper()
	l.now = l.now.Add(after)
	for range 2 {
		l.restart()
		if l.pools != nil {
			l.process(l.h, TypeAdvanceRunSteps, nil)
			continue
		}
		if err := l.h.Sweep(l.ctx, l.d, ""); err != nil {
			l.t.Fatal(err)
		}
	}
}

func (a *stepAgent) next() map[string]any {
	select {
	case m := <-a.msgs:
		return m
	case <-time.After(200 * time.Millisecond):
		return nil
	}
}

func (l *stepLab) job(op string) map[string]any {
	l.t.Helper()
	m := l.node.next()
	if m == nil || m["op"] != op {
		l.t.Fatalf("node got %v, want %s", m, op)
	}
	if extra := l.node.next(); extra != nil {
		l.t.Fatalf("node also got %v", extra)
	}
	return m
}

func (l *stepLab) quiet() {
	l.t.Helper()
	if m := l.node.next(); m != nil {
		l.t.Fatalf("node got %v, want nothing", m)
	}
	l.noPatch()
}

func (l *stepLab) noPatch() {
	l.t.Helper()
	for m := l.guest.next(); m != nil; m = l.guest.next() {
		if m["type"] == "run_patch" {
			l.t.Fatal("the guest was told to patch")
		}
	}
}

func (l *stepLab) answer(job map[string]any, status string, result map[string]any, code string) error {
	l.t.Helper()
	raw, _ := json.Marshal(result)
	r := store.GuestJobResult{Status: status, Result: raw}
	if code != "" {
		r.Code = &code
	}
	if status == "failed" {
		said := "agent said: storage thin on pve1 for db-01"
		r.Error = &said
	}
	_, err := store.NewGuestSnapshotsStore(l.d).Finish(l.ctx, job["job_id"].(string), l.node.id, r, l.now)
	return err
}

func (l *stepLab) ok(job map[string]any, result map[string]any) {
	l.t.Helper()
	if err := l.answer(job, "succeeded", result, ""); err != nil {
		l.t.Fatal(err)
	}
	if err := l.answer(job, "succeeded", result, ""); err != store.ErrJobNotActive {
		l.t.Fatalf("a repeated result: %v", err)
	}
}

func (l *stepLab) prove() {
	l.t.Helper()
	l.tick(0)
	p := l.guest.next()
	if p == nil || p["type"] != "guest_proof" {
		l.t.Fatalf("guest got %v, want a proof", p)
	}
	l.ok(l.job("read_proof"), map[string]any{"proof": p["proof"]})
}

func (l *stepLab) toCreate() map[string]any {
	l.t.Helper()
	l.prove()
	l.tick(time.Second)
	l.ok(l.job("check"), map[string]any{"ready": true})
	l.tick(time.Second)
	return l.job("snapshot_create")
}

func (l *stepLab) created(job map[string]any) {
	l.t.Helper()
	name := job["snapshot"].(map[string]any)["name"]
	l.ok(job, map[string]any{"ref": name, "taken_at": l.now.Format(time.RFC3339), "frozen": true})
}

func (l *stepLab) patched(runID string) {
	l.t.Helper()
	m := l.guest.next()
	for m != nil && m["type"] == "guest_proof" {
		m = l.guest.next()
	}
	if m == nil || m["type"] != "run_patch" || m["patch_run_id"] != runID {
		l.t.Fatalf("guest got %v, want run_patch", m)
	}
	if extra := l.guest.next(); extra != nil {
		l.t.Fatalf("the guest was told twice: %v", extra)
	}
}

// noNames checks what people who may not see hypervisors can read on a run.
func (l *stepLab) noNames(runID string) {
	l.t.Helper()
	seen := l.text(`SELECT COALESCE(error_message, '') || ' ' || shell_output FROM patch_runs WHERE id = $1`, runID)
	for _, name := range []string{"pve1", "db-01", "104", "thin", "agent said"} {
		if strings.Contains(seen, name) {
			l.t.Errorf("the run names %q: %s", name, seen)
		}
	}
}

func (l *stepLab) want(runID, status, phase, steps, snapshot string) {
	l.t.Helper()
	got := l.text(`SELECT status || ' ' || COALESCE(phase, '-') || ' ' || (SELECT string_agg(st.status, ',' ORDER BY ordinal) FROM patch_run_steps st WHERE st.patch_run_id = pr.id)
		FROM patch_runs pr WHERE id = $1`, runID)
	if want := status + " " + phase + " " + steps; got != want {
		l.t.Errorf("run is %q (%s), want %q", got, l.text(`SELECT error_message FROM patch_runs WHERE id = $1`, runID), want)
	}
	if s := l.text(`SELECT COALESCE((SELECT state FROM guest_snapshots WHERE run_id = $1), '-')`, runID); s != snapshot {
		l.t.Errorf("snapshot is %s, want %s", s, snapshot)
	}
}

// finish ends the run as the agent would and sends the report after it.
func (l *stepLab) finish(runID, status string) {
	l.t.Helper()
	at := l.now
	l.exec(`UPDATE patch_runs SET status = $2, started_at = $3, completed_at = $3 WHERE id = $1`, runID, status, at)
	l.exec(`UPDATE hosts SET last_full_report_at = $2 WHERE id = $1`, l.guest.id, at.Add(time.Second))
	l.now = l.now.Add(2 * time.Second)
}

func TestRunStepsHappyPath(t *testing.T) {
	newStepLab(t).snapshotFromStartToEnd()
}

func (l *stepLab) snapshotFromStartToEnd() {
	l.t.Helper()
	t := l.t
	id := l.run(l.guest.id, blockAction)
	l.noPatch()
	job := l.toCreate()
	if job["guest"].(map[string]any)["external_id"] != "104" || job["timeout_seconds"] != 600.0 || !strings.HasPrefix(job["snapshot"].(map[string]any)["name"].(string), "patchmon-") {
		t.Errorf("job = %v", job)
	}
	l.quiet()
	l.want(id, "running", "pre", "succeeded,running,pending", "creating")
	l.created(job)
	l.tick(time.Second)
	l.patched(id)
	l.want(id, "running", "patch", "succeeded,succeeded,pending", "present")
	l.tick(5 * time.Minute)
	l.quiet()
	l.finish(id, "completed")
	l.tick(time.Second)
	l.want(id, "completed", "post", "succeeded,succeeded,succeeded", "present")
	if h := l.text(`SELECT healthy::text FROM guest_snapshots`); h != "true" {
		t.Errorf("healthy = %q", h)
	}
	l.quiet()
	l.inventoryLater(3*24*time.Hour + time.Minute)
	del := l.job("snapshot_delete")
	if s := del["snapshot"].(map[string]any); s["ref"] != s["name"] || s["taken_at"] == nil || s["run_id"] != id {
		t.Errorf("delete job = %v", s)
	}
	l.ok(del, map[string]any{"deleted": true})
	l.tick(time.Minute)
	l.want(id, "completed", "post", "succeeded,succeeded,succeeded", "deleted")
	l.quiet()
	for event, want := range map[string]string{store.AuditGuestSnapshotCreated: "1", store.AuditGuestSnapshotDeleted: "1", store.AuditPatchedWithoutSnapshot: "0"} {
		if n := l.text(`SELECT count(*)::text FROM audit_logs WHERE event = $1`, event); n != want {
			t.Errorf("%s audited %s times, want %s", event, n, want)
		}
	}
}

func (l *stepLab) inventoryLater(after time.Duration) {
	l.t.Helper()
	l.now = l.now.Add(after)
	l.inventory(71)
	l.tick(0)
}

func TestRunStepsRunWithoutActionsIsUnchanged(t *testing.T) {
	l := newStepLab(t)
	id := l.run(l.guest.id, "")
	l.patched(id)
	if got := l.text(`SELECT status || COALESCE(phase, '-') || (SELECT count(*) FROM patch_run_steps) FROM patch_runs WHERE id = $1`, id); got != "running-0" {
		t.Errorf("run = %q", got)
	}
	l.tick(time.Minute)
	l.quiet()
	n, err := store.NewPatchRunsStore(l.d).MarkRunsAgentDisconnected(l.ctx, l.guest.id, "gone")
	if err != nil || n != 1 {
		t.Errorf("disconnect ended %d runs (%v)", n, err)
	}
	stale := l.run(l.guest.id, "")
	l.exec(`UPDATE patch_runs SET updated_at = NOW() - INTERVAL '2 hours' WHERE id = $1`, stale)
	l.sweepStalled()
	if s := l.text(`SELECT status FROM patch_runs WHERE id = $1`, stale); s != "timed_out" {
		t.Errorf("stalled run is %s", s)
	}
}

func (l *stepLab) sweepStalled() {
	l.t.Helper()
	h := NewPatchRunCleanupHandler(l.d, nil, slog.New(slog.DiscardHandler), func() int { return 30 })
	if err := h.cleanupDB(l.ctx, l.d, 30, ""); err != nil {
		l.t.Fatal(err)
	}
}

func TestRunStepsSweepsLeavePreAlone(t *testing.T) {
	l := newStepLab(t)
	id := l.run(l.guest.id, blockAction)
	l.toCreate()
	l.exec(`UPDATE patch_runs SET updated_at = NOW() - INTERVAL '2 hours' WHERE id = $1`, id)
	l.sweepStalled()
	if n, err := store.NewPatchRunsStore(l.d).MarkRunsAgentDisconnected(l.ctx, l.guest.id, "gone"); err != nil || n != 0 {
		t.Errorf("disconnect ended %d runs (%v)", n, err)
	}
	runs := store.NewPatchRunsStore(l.d)
	for _, stage := range []string{"started", "completed", "failed", "cancelled"} {
		if _, err := runs.UpdateOutput(l.ctx, id, "debian", stage, "x", "x"); err != nil {
			t.Fatal(err)
		}
		l.want(id, "running", "pre", "succeeded,running,pending", "creating")
	}
}

func TestRunStepsLostCreateResult(t *testing.T) {
	for _, action := range []string{blockAction, continueAction} {
		for _, state := range []string{"ready", "absent", "failed"} {
			t.Run(strings.Split(action, `"`)[11]+" "+state, func(t *testing.T) {
				l := newStepLab(t)
				id := l.run(l.guest.id, action)
				create := l.toCreate()
				l.tick(10 * time.Minute)
				l.quiet()
				l.tick(2 * time.Minute)
				status := l.job("snapshot_status")
				if err := l.answer(create, "succeeded", map[string]any{"ref": "x", "taken_at": l.now}, ""); err != store.ErrJobNotActive {
					t.Errorf("late result: %v", err)
				}
				l.ok(status, map[string]any{"state": "creating"})
				l.quiet()
				l.tick(2 * time.Minute)
				l.ok(l.job("snapshot_status"), map[string]any{"state": state, "taken_at": l.now})
				l.tick(time.Second)
				switch {
				case state == "ready":
					l.patched(id)
					l.want(id, "running", "patch", "succeeded,succeeded,pending", "present")
				case action == blockAction:
					l.noPatch()
					l.want(id, "failed", "pre", "succeeded,failed,skipped", "failed")
				default:
					l.patched(id)
					l.want(id, "running", "patch", "succeeded,warned,pending", "failed")
					if n := l.text(`SELECT count(*)::text FROM audit_logs WHERE event = $1`, store.AuditPatchedWithoutSnapshot); n != "1" {
						t.Errorf("patched without a snapshot audited %s times", n)
					}
				}
			})
		}
	}
}

func TestRunStepsNeverPatchWhileUnknown(t *testing.T) {
	l := newStepLab(t)
	id := l.run(l.guest.id, continueAction)
	l.toCreate()
	l.tick(12 * time.Minute)
	for range 40 {
		if m := l.node.next(); m != nil && m["op"] != "snapshot_status" {
			t.Fatalf("node got %v", m)
		}
		l.noPatch()
		l.now = l.now.Add(2 * time.Minute)
		l.inventory(71)
		l.tick(0)
	}
	l.want(id, "failed", "pre", "succeeded,failed,skipped", "creating")
	for m := l.node.next(); m != nil; m = l.node.next() {
	}
	var status map[string]any
	for tries := 0; status == nil && tries < 3; tries++ {
		l.tick(12 * time.Minute)
		status = l.node.next()
	}
	if status == nil || status["op"] != "snapshot_status" {
		t.Fatalf("node got %v, want to be asked again", status)
	}
	l.ok(status, map[string]any{"state": "ready", "taken_at": l.now})
	l.tick(time.Second)
	l.ok(l.job("snapshot_delete"), map[string]any{"deleted": true})
	l.want(id, "failed", "pre", "succeeded,failed,skipped", "deleted")
}

func TestRunStepsRefusals(t *testing.T) {
	for _, tc := range []struct {
		name  string
		drive func(l *stepLab)
		code  string
	}{
		{"wrong proof", func(l *stepLab) {
			l.tick(0)
			if err := l.answer(l.job("read_proof"), "succeeded", map[string]any{"proof": strings.Repeat("0", 64)}, ""); err != nil {
				l.t.Fatal(err)
			}
		}, hypervisor.ProofFailed},
		{"no proof in time", func(l *stepLab) { l.tick(0); l.job("read_proof"); l.tick(2 * time.Minute) }, hypervisor.NodeNoAnswer},
		{"guest agent offline", func(l *stepLab) { l.guest.stop(); l.tick(0); l.tick(2 * time.Minute) }, hypervisor.GuestOffline},
		{"identity changed", func(l *stepLab) {
			l.tick(0)
			if err := l.answer(l.job("read_proof"), "failed", nil, hypervisor.IdentityChanged); err != nil {
				l.t.Fatal(err)
			}
		}, hypervisor.LinkChanged},
		{"locked", func(l *stepLab) {
			l.prove()
			l.tick(0)
			l.ok(l.job("check"), map[string]any{"ready": false, "code": "guest_locked"})
		}, hypervisor.GuestLocked},
		{"storage filled before create", func(l *stepLab) {
			if err := l.answer(l.toCreate(), "failed", nil, hypervisor.StorageTooFull); err != nil {
				l.t.Fatal(err)
			}
		}, hypervisor.StorageTooFull},
	} {
		for _, action := range []string{blockAction, continueAction} {
			t.Run(tc.name+" "+strings.Split(action, `"`)[11], func(t *testing.T) {
				l := newStepLab(t)
				id := l.run(l.guest.id, action)
				tc.drive(l)
				l.tick(time.Second)
				code := l.text(`SELECT code FROM patch_run_steps WHERE patch_run_id = $1 AND status IN ('failed', 'warned') ORDER BY ordinal LIMIT 1`, id)
				if code != tc.code {
					t.Errorf("code %q, want %q", code, tc.code)
				}
				l.noNames(id)
				status := l.text(`SELECT status || ' ' || phase FROM patch_runs WHERE id = $1`, id)
				switch {
				case action == blockAction:
					l.noPatch()
					if status != "failed pre" {
						t.Errorf("run is %q", status)
					}
				case tc.code == hypervisor.GuestOffline:
					l.tick(16 * time.Minute)
					if s := l.text(`SELECT status || ' ' || phase FROM patch_runs WHERE id = $1`, id); s != "failed pre" {
						t.Errorf("run is %q with the guest offline", s)
					}
					l.noNames(id)
					if c := l.text(`SELECT code FROM patch_run_steps WHERE patch_run_id = $1 AND status = 'failed'`, id); c != hypervisor.GuestOffline {
						t.Errorf("no step says why: %q", c)
					}
				default:
					l.patched(id)
				}
				if tc.code == hypervisor.LinkChanged {
					if s := l.text(`SELECT trust || ' ' || problem FROM host_hypervisor_links WHERE host_id = $1`, l.guest.id); s != "linked changed" {
						t.Errorf("link is %q", s)
					}
				}
			})
		}
	}
}

func TestRunStepsNotReadyAtStart(t *testing.T) {
	l := newStepLab(t)
	l.inventory(91)
	id := l.run(l.guest.id, blockAction)
	l.tick(0)
	l.quiet()
	l.want(id, "failed", "pre", "failed,skipped,skipped", "-")
	if m := l.text(`SELECT error_message FROM patch_runs WHERE id = $1`, id); m != noSnapshotMessage {
		t.Errorf("error = %q", m)
	}
	if m := l.text(`SELECT detail || ' ' || (params->>'node') || ' ' || (params->>'n') || ' ' || (params->>'m') FROM patch_run_steps WHERE patch_run_id = $1 AND ordinal = 1`, id); m != "The storage for db-01 is 91% full. The limit on pve1 is 85%. pve1 91 85" {
		t.Errorf("step = %q", m)
	}
}

func TestRunStepsStopAndWindow(t *testing.T) {
	for name, stop := range map[string]func(l *stepLab, id string){
		"stop": func(l *stepLab, id string) {
			if n, err := store.NewPatchRunsStore(l.d).Cancel(l.ctx, id, "Cancelled by user"); err != nil || n != 1 {
				l.t.Fatalf("cancel: %d %v", n, err)
			}
		},
		"window": func(l *stepLab, id string) {
			l.exec(`UPDATE patch_runs SET dispatch_deadline = $2 WHERE id = $1`, id, l.now.Add(-time.Second))
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newStepLab(t)
			id := l.run(l.guest.id, blockAction)
			job := l.toCreate()
			stop(l, id)
			l.tick(time.Second)
			l.quiet()
			if s := l.text(`SELECT status FROM patch_runs WHERE id = $1`, id); s != map[string]string{"stop": "cancelled", "window": "timed_out"}[name] {
				t.Errorf("run is %s", s)
			}
			l.created(job)
			l.tick(time.Second)
			l.noPatch()
			l.ok(l.job("snapshot_delete"), map[string]any{"deleted": true})
			if s := l.text(`SELECT state FROM guest_snapshots`); s != "deleted" {
				t.Errorf("snapshot is %s", s)
			}
		})
	}
}

func TestRunStepsSecondRun(t *testing.T) {
	for _, first := range []string{"completed", "failed"} {
		t.Run(first, func(t *testing.T) {
			l := newStepLab(t)
			a := l.run(l.guest.id, blockAction)
			l.created(l.toCreate())
			l.tick(time.Second)
			l.patched(a)
			l.finish(a, first)
			l.tick(time.Second)
			if h := l.text(`SELECT healthy::text || ' ' || (delete_after > $1::timestamptz + INTERVAL '6 days')::text FROM guest_snapshots`, l.now); h != map[string]string{"completed": "true false", "failed": "false true"}[first] {
				t.Errorf("healthy and kept = %q", h)
			}
			b := l.run(l.guest.id, blockAction)
			l.prove()
			l.tick(time.Second)
			l.ok(l.job("check"), map[string]any{"ready": true})
			l.tick(time.Second)
			l.noPatch()
			if first == "completed" {
				l.ok(l.job("snapshot_delete"), map[string]any{"deleted": true})
				l.tick(time.Second)
				l.created(l.job("snapshot_create"))
			} else {
				l.ok(l.job("snapshot_status"), map[string]any{"state": "ready", "taken_at": l.now})
			}
			l.tick(time.Second)
			l.patched(b)
			if n := l.text(`SELECT count(*)::text FROM guest_snapshots WHERE state = 'present'`); n != "1" {
				t.Errorf("%s snapshots present", n)
			}
		})
	}
}

func TestRunStepsDeleteRetriesThenWarns(t *testing.T) {
	l := newStepLab(t)
	id := l.run(l.guest.id, blockAction)
	l.created(l.toCreate())
	l.tick(time.Second)
	l.patched(id)
	l.finish(id, "completed")
	l.tick(time.Second)
	l.inventoryLater(3*24*time.Hour + time.Minute)
	for _, wait := range []time.Duration{5 * time.Minute, 15 * time.Minute, time.Hour, 6 * time.Hour} {
		if err := l.answer(l.job("snapshot_delete"), "failed", nil, hypervisor.NotOurSnapshot); err != nil {
			t.Fatal(err)
		}
		l.tick(wait - time.Minute)
		l.quiet()
		l.tick(2 * time.Minute)
	}
	l.job("snapshot_delete")
	if o, err := store.NewGuestSnapshotsStore(l.d).OverdueSnapshots(l.ctx, l.now); err != nil || len(o) != 0 {
		t.Errorf("%d overdue early (%v)", len(o), err)
	}
	if o, err := store.NewGuestSnapshotsStore(l.d).OverdueSnapshots(l.ctx, l.now.Add(24*time.Hour)); err != nil || len(o) != 1 {
		t.Errorf("%d overdue after a day (%v)", len(o), err)
	}
}

func TestRunStepsHealthWaits(t *testing.T) {
	l := newStepLab(t)
	id := l.run(l.guest.id, blockAction)
	l.exec(`UPDATE patch_runs SET reboot_policy = 'always' WHERE id = $1`, id)
	l.created(l.toCreate())
	l.tick(time.Second)
	l.patched(id)
	l.finish(id, "completed")
	l.exec(`INSERT INTO host_reboots (id, host_id, status, source, patch_run_id) VALUES ('r', $1, 'rebooting', 'patch_run', $2)`, l.guest.id, id)
	l.tick(40 * time.Minute)
	l.want(id, "completed", "post", "succeeded,succeeded,running", "present")
	l.exec(`UPDATE host_reboots SET status = 'completed', completed_at = $1 WHERE id = 'r'`, l.now)
	l.tick(time.Second)
	l.want(id, "completed", "post", "succeeded,succeeded,succeeded", "present")
}

func TestRunStepsNodeAndGuestTakeTurns(t *testing.T) {
	l := newStepLab(t)
	id := l.run(l.guest.id, blockAction)
	node := l.run(l.node.id, "")
	if s := l.text(`SELECT status FROM patch_runs WHERE id = $1`, node); s != "queued" {
		t.Errorf("the node's run is %s while its guest is being patched", s)
	}
	if n, err := store.NewPatchRunsStore(l.d).Cancel(l.ctx, id, "x"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	l.dispatch(node, l.node.id)
	if s := l.text(`SELECT status FROM patch_runs WHERE id = $1`, node); s != "running" {
		t.Errorf("the node's run is %s", s)
	}
	again := l.run(l.guest.id, blockAction)
	if s := l.text(`SELECT status || COALESCE(phase, '-') FROM patch_runs WHERE id = $1`, again); s != "queued-" {
		t.Errorf("the guest's run is %s while its node is being patched", s)
	}
	l.exec(`UPDATE patch_runs SET status = 'cancelled' WHERE id = $1`, again)
	plain := l.run(l.guest.id, "")
	if s := l.text(`SELECT status FROM patch_runs WHERE id = $1`, plain); s != "running" {
		t.Errorf("a guest's run without actions is %s", s)
	}
}

func TestRunStepsOnlyAVerifiedLinkMakesTheOtherWait(t *testing.T) {
	status := func(l *stepLab, id string) string {
		return l.text(`SELECT status FROM patch_runs WHERE id = $1`, id)
	}
	for trust, want := range map[string]string{"linked": "running", "verified": "queued"} {
		t.Run(trust, func(t *testing.T) {
			l := newStepLab(t)
			l.run(l.guest.id, blockAction)
			l.exec(`UPDATE host_hypervisor_links SET trust = $1`, trust)
			if s := status(l, l.run(l.node.id, "")); s != want {
				t.Errorf("the node's run is %s, want %s", s, want)
			}
			l.exec(`UPDATE patch_runs SET status = 'cancelled'`)
			l.run(l.node.id, "")
			if s := status(l, l.run(l.guest.id, continueAction)); s != want {
				t.Errorf("the guest's run is %s, want %s", s, want)
			}
		})
	}
	for age, want := range map[string]string{"5 hours": "queued", "7 hours": "running"} {
		t.Run("a run of "+age, func(t *testing.T) {
			l := newStepLab(t)
			l.run(l.guest.id, blockAction)
			l.tick(0)
			l.exec(`UPDATE patch_run_steps SET started_at = NOW() - $1::interval WHERE started_at IS NOT NULL`, age)
			if s := status(l, l.run(l.node.id, "")); s != want {
				t.Errorf("the node's run is %s, want %s", s, want)
			}
			l.exec(`UPDATE patch_runs SET status = 'cancelled'`)
			l.exec(`UPDATE patch_runs SET started_at = NOW() - $2::interval WHERE id = $1`, l.run(l.node.id, ""), age)
			if s := status(l, l.run(l.guest.id, blockAction)); s != want {
				t.Errorf("the guest's run is %s, want %s", s, want)
			}
		})
	}
}

func TestRunStepsSnapshotRemovedAsARunTakesItOver(t *testing.T) {
	l := newStepLab(t)
	l.patchedOnce("failed")
	id := l.run(l.guest.id, continueAction)
	l.prove()
	l.tick(time.Second)
	removal, err := l.d.Begin(l.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = removal.Rollback(l.ctx) }()
	if _, err := removal.Exec(l.ctx, `UPDATE guest_snapshots SET state = 'deleting'`); err != nil {
		t.Fatal(err)
	}
	l.ok(l.job("check"), map[string]any{"ready": true})
	swept := make(chan error, 1)
	go func() { swept <- l.h.Sweep(l.ctx, l.d, "") }()
	select {
	case err := <-swept:
		t.Fatalf("the run did not wait for the removal (%v)", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := removal.Commit(l.ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-swept; err != nil {
		t.Fatal(err)
	}
	l.quiet()
	if s := l.text(`SELECT status || ' ' || (job_id IS NULL)::text FROM patch_run_steps WHERE patch_run_id = $1 AND kind = 'guest_snapshot'`, id); s != "running true" {
		t.Errorf("the step is %s, want it to wait for the removal", s)
	}
}

func TestRunStepsNoPatchOnceTheSnapshotIsGone(t *testing.T) {
	for _, state := range []string{"missing", "deleted", "failed"} {
		t.Run(state, func(t *testing.T) {
			l := newStepLab(t)
			id := l.run(l.guest.id, blockAction)
			l.created(l.toCreate())
			l.exec(`UPDATE patch_run_steps SET status = 'succeeded', finished_at = $1 WHERE kind = 'guest_snapshot'`, l.now)
			l.exec(`UPDATE guest_snapshots SET state = $1`, state)
			l.tick(time.Second)
			l.noPatch()
			l.want(id, "running", "pre", "succeeded,succeeded,pending", state)
			l.tick(31 * time.Minute)
			l.noPatch()
			if s := l.text(`SELECT status FROM patch_runs WHERE id = $1`, id); s != "failed" {
				t.Errorf("the run is %s", s)
			}
		})
	}
}

func TestRunStepsNodeRestartResends(t *testing.T) {
	l := newStepLab(t)
	id := l.run(l.guest.id, blockAction)
	l.node.stop()
	l.tick(0)
	if s := l.text(`SELECT code FROM patch_run_steps WHERE patch_run_id = $1 AND ordinal = 1`, id); s != hypervisor.NodeOffline {
		t.Errorf("code = %q", s)
	}

	l = newStepLab(t)
	id = l.run(l.guest.id, continueAction)
	l.prove()
	l.tick(0)
	l.ok(l.job("check"), map[string]any{"ready": true})
	l.node.stop()
	l.tick(time.Second)
	l.noPatch()
	l.want(id, "running", "pre", "succeeded,running,pending", "creating")
	l.connect(l.node, hypervisor.CapabilityGuestJobs)
	l.tick(time.Minute)
	l.created(l.job("snapshot_create"))
	l.tick(time.Second)
	l.patched(id)
}

func TestRunStepsAgentComesBackAfterADisconnect(t *testing.T) {
	l := newStepLab(t)
	id := l.run(l.guest.id, blockAction)
	l.created(l.toCreate())
	l.tick(time.Second)
	l.patched(id)
	runs := store.NewPatchRunsStore(l.d)
	if n, err := runs.MarkRunsAgentDisconnected(l.ctx, l.guest.id, "gone"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	l.tick(time.Second)
	l.want(id, "agent_disconnected", "post", "succeeded,succeeded,running", "present")
	if _, err := runs.UpdateOutput(l.ctx, id, "debian", "started", "", ""); err != nil {
		t.Fatal(err)
	}
	l.tick(time.Minute)
	l.want(id, "running", "post", "succeeded,succeeded,running", "present")
	l.finish(id, "completed")
	l.tick(time.Second)
	l.want(id, "completed", "post", "succeeded,succeeded,succeeded", "present")
}

func TestRunStepsUnhealthyAfterSilence(t *testing.T) {
	l := newStepLab(t)
	id := l.run(l.guest.id, blockAction)
	l.created(l.toCreate())
	l.tick(time.Second)
	l.patched(id)
	l.exec(`UPDATE patch_runs SET status = 'completed', completed_at = $2 WHERE id = $1`, id, l.now)
	l.tick(29 * time.Minute)
	l.want(id, "completed", "post", "succeeded,succeeded,running", "present")
	l.tick(2 * time.Minute)
	l.want(id, "completed", "post", "succeeded,succeeded,failed", "present")
	if h := l.text(`SELECT healthy::text || (delete_after > $1::timestamptz + INTERVAL '6 days')::text FROM guest_snapshots`, l.now); h != "falsetrue" {
		t.Errorf("healthy and kept = %q", h)
	}
}

// sent counts the notifications of one type that were queued for delivery.
func (l *stepLab) sent(event string) (n int) { return l.sentText(`"` + event + `"`) }

func (l *stepLab) sentText(text string) (n int) {
	l.t.Helper()
	queues, err := l.tasks.Queues()
	if err != nil {
		l.t.Fatal(err)
	}
	for _, q := range queues {
		tasks, err := l.tasks.ListPendingTasks(q, asynq.PageSize(500))
		if err != nil {
			l.t.Fatal(err)
		}
		for _, task := range tasks {
			if task.Type == notifications.TypeNotificationDeliver && strings.Contains(string(task.Payload), text) {
				n++
			}
		}
	}
	return n
}

func TestRunStepsAlerts(t *testing.T) {
	l := newStepLab(t)
	l.exec(`DELETE FROM notification_routes`)
	l.exec(`INSERT INTO notification_destinations (id, channel_type, display_name) VALUES ('d', 'webhook', 'test')`)
	l.exec(`INSERT INTO notification_routes (destination_id, event_types) VALUES ('d', '["guest_snapshot_overdue", "guest_storage_high", "patch_run_failed"]')`)
	id := l.run(l.guest.id, blockAction)
	l.created(l.toCreate())
	l.tick(time.Second)
	l.patched(id)
	l.finish(id, "completed")
	l.inventory(89)
	l.tick(time.Second)
	if n := l.sent("guest_storage_high"); n != 0 {
		t.Errorf("%d storage alerts at 89%%", n)
	}
	l.inventory(90)
	l.tick(time.Second)
	l.tick(time.Minute)
	if n := l.sent("guest_storage_high"); n != 1 {
		t.Errorf("%d storage alerts at 90%%, want 1", n)
	}
	l.exec(`INSERT INTO alerts (id, type, severity, title, message, metadata, is_active, created_at, updated_at)
		VALUES ('a', 'guest_storage_high', 'warning', 't', 'm', $1::jsonb, true, NOW(), NOW())`, `{"alert_key":"`+l.node.id+`/thin"}`)
	open := func() string { return l.text(`SELECT is_active::text FROM alerts WHERE id = 'a'`) }
	l.inventory(88)
	l.tick(time.Second)
	if open() != "true" {
		t.Error("the storage alert cleared at 88%")
	}
	l.inventory(87)
	l.tick(time.Second)
	if open() != "false" {
		t.Error("the storage alert is still open at 87%")
	}
	l.node.stop()
	l.tick(4*24*time.Hour + time.Hour)
	l.tick(time.Minute)
	if n := l.sent("guest_snapshot_overdue"); n != 1 {
		t.Errorf("%d overdue alerts, want 1", n)
	}
}

func TestStorageAlertsOfInventedNamesEnd(t *testing.T) {
	l := newStepLab(t)
	l.exec(`DELETE FROM notification_routes`)
	l.exec(`INSERT INTO notification_destinations (id, channel_type, display_name) VALUES ('d', 'webhook', 'test')`)
	l.exec(`INSERT INTO notification_routes (destination_id, event_types) VALUES ('d', '["guest_storage_high"]')`)
	l.run(l.guest.id, blockAction)
	l.created(l.toCreate())
	l.exec(`INSERT INTO hypervisor_guests (id, node_host_id, external_id, name, kind, state, first_seen_at, last_seen_at) VALUES ('second', $1, '105', 'x', 'vm', 'running', NOW(), NOW())`, l.node.id)
	l.exec(`INSERT INTO guest_snapshots (id, run_id, host_name, node_host_id, node_name, external_id, kind, platform, id_label, identity, name, state, delete_after, created_at)
		SELECT 'second', 'second', 'second', node_host_id, node_name, '105', kind, platform, id_label, identity, name || '-2', 'present', delete_after, created_at FROM guest_snapshots`)
	report := func(guest, prefix string, n int, used float64) {
		t.Helper()
		l.exec(`UPDATE hypervisor_guests SET snapshot = jsonb_build_object('supported', true, 'storage', (SELECT jsonb_agg(jsonb_build_object('name', $2 || lpad(i::text, 3, '0'), 'used_percent', $4::float8)) FROM generate_series(1, $3::int) i))
			WHERE external_id = $1`, guest, prefix, n, used)
	}
	leases := func() string {
		return l.text(`SELECT count(*)::text FROM policy_scheduler_leases WHERE name LIKE 'alert:guest_storage_high:%'`)
	}

	report("104", "real", 1, 91)
	report("105", "real", 1, 97)
	rows, err := store.NewGuestSnapshotsStore(l.d).SnapshotStorage(l.ctx, storageClearPercent, storagesPerNode, maxStorages)
	if err != nil || len(rows) != 1 || rows[0].Used != 97 || rows[0].HostName != "second" {
		t.Fatalf("one storage of two guests: %+v %v", rows, err)
	}
	l.tick(time.Second)
	if n := l.sent("guest_storage_high"); n != 1 || leases() != "1" {
		t.Fatalf("%d alerts, %s leases", n, leases())
	}
	for _, prefix := range []string{"a", "b", "c"} {
		report("104", prefix, 120, 99)
		l.tick(time.Second)
	}
	if n := l.sent("guest_storage_high"); n != storagesPerNode || leases() != strconv.Itoa(storagesPerNode) {
		t.Errorf("%d alerts and %s leases of invented names, want %d", n, leases(), storagesPerNode)
	}
	l.exec(`UPDATE policy_scheduler_leases SET expires_at = NOW() - interval '1 minute' WHERE name LIKE 'alert:guest_storage_high:%'`)
	report("104", "real", 1, 91)
	l.tick(time.Second)
	if n := l.sent("guest_storage_high"); n != storagesPerNode+1 || leases() != "1" {
		t.Errorf("a day later: %d alerts, %s leases", n, leases())
	}
}

func TestStorageAlertsStayOpenWhileTheListIsAtItsLimit(t *testing.T) {
	l := newStepLab(t)
	l.run(l.guest.id, blockAction)
	l.created(l.toCreate())
	report := func(n int, used float64) {
		t.Helper()
		l.exec(`UPDATE hypervisor_guests SET snapshot = jsonb_build_object('supported', true, 'storage', (SELECT jsonb_agg(jsonb_build_object('name', 'full' || i, 'used_percent', $2::float8)) FROM generate_series(1, $1::int) i))
			WHERE external_id = '104'`, n, used)
	}
	alert := func(id, node string) {
		t.Helper()
		l.exec(`INSERT INTO alerts (id, type, severity, title, message, metadata, is_active, created_at, updated_at)
			VALUES ($1, 'guest_storage_high', 'warning', 't', 'm', jsonb_build_object('alert_key', $2::text || '/beyond'), true, NOW(), NOW())`, id, node)
	}
	open := func() string {
		return l.text(`SELECT string_agg(id || '=' || is_active, ',' ORDER BY id) FROM alerts WHERE id IN ('a', 'b')`)
	}
	alert("a", l.node.id)
	alert("b", "another-node")
	report(storagesPerNode, 99)
	l.tick(time.Second)
	if got := open(); got != "a=true,b=false" {
		t.Errorf("a node at its limit: %s", got)
	}
	report(storagesPerNode-1, 99)
	l.tick(time.Second)
	if got := open(); got != "a=false,b=false" {
		t.Errorf("a node below its limit: %s", got)
	}

	l.exec(`UPDATE alerts SET is_active = true WHERE id = 'b'`)
	l.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) SELECT 'many' || i, 'n', 'linux', '1', NOW(), 'many' || i, 'many' || i FROM generate_series(1, 21) i`)
	l.exec(`INSERT INTO hypervisors (host_id, platform, platform_name, version, id_label, node_name, cluster_key, clustered, inventory_allowed, snapshots_allowed, capabilities, reported_at)
		SELECT 'many' || i, 'x', 'x', '1', 'ID', 'n', 'many' || i, false, true, true, '{}', NOW() FROM generate_series(1, 21) i`)
	l.exec(`INSERT INTO hypervisor_guests (id, node_host_id, external_id, name, kind, state, first_seen_at, last_seen_at, snapshot)
		SELECT 'many' || i, 'many' || i, '1', 'x', 'vm', 'running', NOW(), NOW(), (SELECT jsonb_set(snapshot, '{storage}', (snapshot->'storage') || '[{"name":"one-more","used_percent":100}]') FROM hypervisor_guests WHERE external_id = '104') FROM generate_series(1, 21) i`)
	l.exec(`INSERT INTO guest_snapshots (id, run_id, host_name, node_host_id, node_name, external_id, kind, platform, id_label, identity, name, state, delete_after, created_at)
		SELECT 'many' || i, 'many' || i, 'x', 'many' || i, 'n', '1', kind, platform, id_label, identity, name || i, 'present', delete_after, created_at FROM guest_snapshots, generate_series(1, 21) i WHERE external_id = '104'`)
	rows, err := store.NewGuestSnapshotsStore(l.d).SnapshotStorage(l.ctx, storageClearPercent, storagesPerNode, maxStorages)
	if err != nil || len(rows) != maxStorages {
		t.Fatalf("%d storages, want %d (%v)", len(rows), maxStorages, err)
	}
	for i, r := range rows[:21] {
		if r.Storage != "one-more" {
			t.Fatalf("storage %d is %s at %v%%, want the fullest first", i, r.Storage, r.Used)
		}
	}
	l.tick(time.Second)
	if got := open(); got != "a=false,b=true" {
		t.Errorf("a list at its limit: %s", got)
	}
}

func TestRunStepsOverdueAlertSaysWhy(t *testing.T) {
	l := newStepLab(t)
	l.exec(`DELETE FROM notification_routes`)
	l.exec(`INSERT INTO notification_destinations (id, channel_type, display_name) VALUES ('d', 'webhook', 'test')`)
	l.exec(`INSERT INTO notification_routes (destination_id, event_types) VALUES ('d', '["guest_snapshot_overdue"]')`)
	id := l.run(l.guest.id, blockAction)
	l.created(l.toCreate())
	l.tick(time.Second)
	l.patched(id)
	l.finish(id, "completed")
	l.tick(time.Second)
	l.inventoryLater(4*24*time.Hour + time.Hour)
	if err := l.answer(l.job("snapshot_delete"), "failed", nil, hypervisor.RefusedByPolicy); err != nil {
		t.Fatal(err)
	}
	l.exec(`DELETE FROM policy_scheduler_leases`)
	before := l.sentText("allow_guest_snapshots is off")
	l.tick(time.Second)
	if n := l.sentText("allow_guest_snapshots is off"); before != 0 || n != 1 {
		t.Errorf("%d alerts say why", n)
	}
}

func TestRunStepsStayInTheirContext(t *testing.T) {
	l := newStepLab(t)
	setMultiContext(t, true)
	l.reg.Register(l.node.id, true, "other.example.com", hypervisor.CapabilityGuestJobs)
	in := l.h.agentsIn("mine.example.com")
	if in.Online(l.node.id) || in.HasCapability(l.node.id, hypervisor.CapabilityGuestJobs) {
		t.Error("a node connected to another context counts as online")
	}
	id := uuid.NewString()
	l.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, actions, phase, created_at, updated_at) VALUES ($1, $2, $1, 'patch_all', 'running', $3::jsonb, 'pre', NOW(), NOW())`, id, l.guest.id, blockAction)
	l.exec(`INSERT INTO patch_run_steps (id, patch_run_id, ordinal, kind) VALUES ('1', $1, 1, 'guest_check'), ('2', $1, 2, 'guest_snapshot'), ('3', $1, 3, 'health_check')`, id)
	if err := l.h.Sweep(l.ctx, l.d, "mine.example.com"); err != nil {
		t.Fatal(err)
	}
	l.quiet()
	if c := l.text(`SELECT code FROM patch_run_steps WHERE id = '1'`); c != hypervisor.NodeOffline {
		t.Errorf("code = %q", c)
	}
}

func TestRunStepsBusyNode(t *testing.T) {
	l := newStepLab(t)
	id := l.run(l.guest.id, blockAction)
	job := l.toCreate()
	for range 3 {
		if err := l.answer(job, "failed", nil, hypervisor.ProviderBusy); err != nil {
			t.Fatal(err)
		}
		l.quiet()
		l.want(id, "running", "pre", "succeeded,running,pending", "creating")
		l.tick(2 * time.Minute)
		job = l.job("snapshot_create")
	}
	if n := l.text(`SELECT count(*)::text FROM guest_snapshots`); n != "1" {
		t.Errorf("%s snapshot records", n)
	}
	l.created(job)
	l.tick(time.Second)
	l.patched(id)

	l = newStepLab(t)
	id = l.run(l.guest.id, blockAction)
	job = l.toCreate()
	for range 20 {
		if err := l.answer(job, "failed", nil, hypervisor.ProviderBusy); err != nil {
			t.Fatal(err)
		}
		l.inventoryLater(2 * time.Minute)
		if job = l.node.next(); job == nil {
			break
		}
	}
	l.tick(time.Second)
	l.want(id, "failed", "pre", "succeeded,failed,skipped", "failed")
	if n := l.text(`SELECT count(*)::text FROM audit_logs WHERE event = $1`, store.AuditGuestSnapshotFailed); n != "1" {
		t.Errorf("%s failures audited", n)
	}
	l.noNames(id)
}

func TestRunStepsStopWhileTheNodeIsBusy(t *testing.T) {
	l := newStepLab(t)
	id := l.run(l.guest.id, blockAction)
	if err := l.answer(l.toCreate(), "failed", nil, hypervisor.ProviderBusy); err != nil {
		t.Fatal(err)
	}
	if n, err := store.NewPatchRunsStore(l.d).Cancel(l.ctx, id, "Cancelled by user"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	l.tick(2 * time.Minute)
	l.quiet()
	if s := l.text(`SELECT state FROM guest_snapshots`); s != "failed" {
		t.Errorf("snapshot is %s", s)
	}
}

func TestRunStepsTimeoutFromTheAgentIsUnknown(t *testing.T) {
	l := newStepLab(t)
	id := l.run(l.guest.id, continueAction)
	if err := l.answer(l.toCreate(), "failed", nil, hypervisor.SnapshotTimeout); err != nil {
		t.Fatal(err)
	}
	l.tick(time.Second)
	l.noPatch()
	l.ok(l.job("snapshot_status"), map[string]any{"state": "ready", "taken_at": l.now, "uncovered_mounts": 2})
	l.tick(time.Second)
	l.patched(id)
	l.want(id, "running", "patch", "succeeded,succeeded,pending", "present")
	if n := l.text(`SELECT uncovered_mounts::text FROM guest_snapshots`); n != "2" {
		t.Errorf("uncovered mounts = %q", n)
	}
}

func TestRunStepsOlderUnknownSnapshotEndsTheWait(t *testing.T) {
	l := newStepLab(t)
	first := l.run(l.guest.id, blockAction)
	l.toCreate()
	if n, err := store.NewPatchRunsStore(l.d).Cancel(l.ctx, first, "Cancelled by user"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	l.node.stop()
	l.tick(12 * time.Minute)
	id := l.run(l.guest.id, continueAction)
	l.tick(time.Second)
	l.tick(nodeAwayLimit)
	l.noPatch()
	l.want(id, "running", "pre", "warned,skipped,pending", "-")
	l.tick(29 * time.Minute)
	l.noPatch()
	l.tick(2 * time.Minute)
	l.noPatch()
	l.want(id, "failed", "pre", "warned,skipped,failed", "-")
	l.noNames(id)
}

func TestRunStepsWindowClosesWhileTheSnapshotIsUnknown(t *testing.T) {
	for _, action := range []string{blockAction, continueAction} {
		l := newStepLab(t)
		id := l.run(l.guest.id, action)
		l.toCreate()
		l.tick(12 * time.Minute)
		status := l.job("snapshot_status")
		l.exec(`UPDATE patch_runs SET dispatch_deadline = $2 WHERE id = $1`, id, l.now.Add(30*time.Second))
		l.now = l.now.Add(time.Minute)
		l.ok(status, map[string]any{"state": "ready", "taken_at": l.now})
		l.tick(time.Second)
		l.noPatch()
		l.want(id, "timed_out", "pre", "succeeded,failed,skipped", "deleting")
		if c := l.text(`SELECT code FROM patch_run_steps WHERE patch_run_id = $1 AND status = 'failed'`, id); c != hypervisor.WindowClosed {
			t.Errorf("code = %q", c)
		}
		l.ok(l.job("snapshot_delete"), map[string]any{"deleted": true})
	}
}

// secondNode connects another node of the same cluster. It has no guest yet.
func (l *stepLab) secondNode() *stepAgent {
	l.t.Helper()
	b := l.host("pve2")
	l.connect(b, hypervisor.CapabilityGuestJobs)
	l.list(b, false, 71)
	return b
}

// migrate moves the guest to another node, which is l.node from then on.
func (l *stepLab) migrate(to *stepAgent) (from *stepAgent) {
	l.t.Helper()
	from = l.node
	l.list(from, false, 71)
	l.list(to, true, 71)
	l.node = to
	return from
}

func (l *stepLab) idle(a *stepAgent) {
	l.t.Helper()
	if m := a.next(); m != nil {
		l.t.Fatalf("the other node got %v", m)
	}
}

func (l *stepLab) code(runID string) string {
	l.t.Helper()
	return l.text(`SELECT code FROM patch_run_steps WHERE patch_run_id = $1 AND status IN ('failed', 'warned') ORDER BY ordinal LIMIT 1`, runID)
}

func (l *stepLab) refuse(job map[string]any, code string) {
	l.t.Helper()
	if err := l.answer(job, "failed", nil, code); err != nil {
		l.t.Fatal(err)
	}
}

func TestRunStepsProveTheGuestAgainAfterAMove(t *testing.T) {
	for name, before := range map[string]func(l *stepLab){
		"after the proof": func(l *stepLab) { l.prove() },
		"after the check": func(l *stepLab) {
			l.prove()
			l.tick(time.Second)
			l.ok(l.job("check"), map[string]any{"ready": true})
		},
		"while the proof is read": func(l *stepLab) {
			l.tick(0)
			l.guest.next()
			l.refuse(l.job("read_proof"), hypervisor.GuestGone)
			l.tick(time.Minute)
			l.quiet()
		},
		"before the snapshot is made": func(l *stepLab) {
			l.refuse(l.toCreate(), hypervisor.GuestGone)
			l.tick(time.Minute)
			l.quiet()
		},
		"while the snapshot waits for its turn": func(l *stepLab) {
			l.prove()
			l.tick(time.Second)
			l.ok(l.job("check"), map[string]any{"ready": true})
			l.node.stop()
			l.tick(time.Second)
			l.noPatch()
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newStepLab(t)
			b := l.secondNode()
			id := l.run(l.guest.id, continueAction)
			before(l)
			a := l.migrate(b)
			l.tick(time.Second)
			p := l.guest.next()
			if p == nil || p["type"] != "guest_proof" {
				t.Fatalf("guest got %v, want a new proof", p)
			}
			l.ok(l.job("read_proof"), map[string]any{"proof": p["proof"]})
			l.tick(time.Second)
			l.ok(l.job("check"), map[string]any{"ready": true})
			l.tick(time.Second)
			l.created(l.job("snapshot_create"))
			l.tick(time.Second)
			l.patched(id)
			l.idle(a)
			if got := l.text(`SELECT string_agg(st.status, ',' ORDER BY ordinal) FROM patch_run_steps st WHERE patch_run_id = $1`, id); got != "succeeded,succeeded,pending" {
				t.Errorf("steps = %s", got)
			}
			if got := l.text(`SELECT string_agg(node_name, ',') FROM guest_snapshots WHERE state = 'present'`); got != "pve2" {
				t.Errorf("snapshots on %s", got)
			}
		})
	}
}

func TestRunStepsGuestThatLeftItsNodeIsNotPatched(t *testing.T) {
	l := newStepLab(t)
	id := l.run(l.guest.id, blockAction)
	l.refuse(l.toCreate(), hypervisor.GuestGone)
	l.tick(time.Second)
	l.tick(19 * time.Minute)
	l.quiet()
	l.want(id, "running", "pre", "succeeded,running,pending", "failed")
	l.tick(2 * time.Minute)
	l.quiet()
	l.want(id, "failed", "pre", "succeeded,failed,skipped", "failed")
	if c := l.code(id); c != hypervisor.GuestGone {
		t.Errorf("code = %q", c)
	}
	l.noNames(id)
}

func TestRunStepsGuestThatKeepsMovingIsNotPatched(t *testing.T) {
	l := newStepLab(t)
	other := l.secondNode()
	id := l.run(l.guest.id, blockAction)
	for range 6 {
		l.prove()
		other = l.migrate(other)
		l.tick(5 * time.Minute)
		if l.text(`SELECT status FROM patch_runs WHERE id = $1`, id) != "running" {
			break
		}
		if p := l.guest.next(); p != nil {
			l.node.next()
			l.exec(`UPDATE guest_jobs SET status = 'queued', sent_at = NULL, deadline_at = $1 WHERE status = 'sent'`, l.now.Add(time.Minute))
		}
	}
	l.noPatch()
	l.want(id, "failed", "pre", "failed,skipped,skipped", "-")
}

func TestRunStepsACopiedNodeFailsTheProof(t *testing.T) {
	for _, action := range []string{blockAction, continueAction} {
		t.Run(strings.Split(action, `"`)[11], func(t *testing.T) {
			l := newStepLab(t)
			l.migrate(l.secondNode())
			if s := l.text(`SELECT trust FROM host_hypervisor_links`); s != "verified" {
				t.Fatalf("link is %s after the move", s)
			}
			id := l.run(l.guest.id, action)
			l.tick(0)
			l.guest.next()
			l.refuse(l.job("read_proof"), hypervisor.ProofFailed)
			l.tick(time.Second)
			if s := l.text(`SELECT trust || ' ' || COALESCE(verified_by, '-') FROM host_hypervisor_links`); s != "linked -" {
				t.Errorf("link is %q", s)
			}
			if n := l.text(`SELECT count(*)::text FROM audit_logs WHERE event = $1 AND details::jsonb->>'code' = 'proof_failed'`, store.AuditHypervisorLinkProblem); n != "1" {
				t.Errorf("%s lost links audited", n)
			}
			if c := l.code(id); c != hypervisor.ProofFailed {
				t.Errorf("code = %q", c)
			}
			if action == blockAction {
				l.quiet()
				return
			}
			l.patched(id)
			if d := l.text(`SELECT detail FROM patch_run_steps WHERE patch_run_id = $1 AND status = 'warned'`, id); !strings.Contains(d, "could not confirm that guest 104 is db-01") {
				t.Errorf("warning = %q", d)
			}
		})
	}
}

func TestRunStepsAClaimedGuestIsStillSnapshotted(t *testing.T) {
	l := newStepLab(t)
	l.exec(`UPDATE host_hypervisor_links SET problem = 'ambiguous'`)
	id := l.run(l.guest.id, blockAction)
	l.created(l.toCreate())
	l.tick(time.Second)
	l.patched(id)
	l.want(id, "running", "patch", "succeeded,succeeded,pending", "present")

	l = newStepLab(t)
	l.exec(`UPDATE host_hypervisor_links SET problem = 'ambiguous'`)
	id = l.run(l.guest.id, blockAction)
	l.tick(0)
	l.guest.next()
	l.refuse(l.job("read_proof"), hypervisor.ProofFailed)
	l.tick(time.Second)
	l.quiet()
	if c, s := l.code(id), l.text(`SELECT trust || ' ' || problem FROM host_hypervisor_links`); c != hypervisor.ProofFailed || s != "linked ambiguous" {
		t.Errorf("code %q, link %q", c, s)
	}
}

func TestRunStepsClosedSnapshotEndsTheOverdueAlert(t *testing.T) {
	l := newStepLab(t)
	l.alertsTo("guest_snapshot_overdue")
	l.patchedOnce("completed")
	l.now = l.now.Add(3*24*time.Hour + time.Minute)
	l.list(l.node, false, 71)
	l.tick(0)
	l.refuse(l.job("snapshot_delete"), hypervisor.GuestNotHere)
	l.now = l.now.Add(25 * time.Hour)
	l.list(l.node, false, 71)
	l.tick(0)
	l.refuse(l.job("snapshot_delete"), hypervisor.GuestNotHere)
	if n := l.sentText("delete the snapshot in PatchMon to close this alert"); n != 1 {
		t.Errorf("%d alerts say how to close it", n)
	}
	snap := l.text(`SELECT id FROM guest_snapshots`)
	l.exec(`INSERT INTO alerts (id, type, severity, title, message, metadata, is_active, created_at, updated_at)
		VALUES ('a', 'guest_snapshot_overdue', 'warning', 't', 'm', jsonb_build_object('alert_key', $1::text), true, NOW(), NOW())`, snap)
	if state, err := store.NewGuestSnapshotsStore(l.d).Remove(l.ctx, snap, store.AuditEntry{}, l.now); err != nil || state != "missing" {
		t.Fatalf("closing: %q %v", state, err)
	}
	l.tick(time.Second)
	l.quiet()
	if s := l.text(`SELECT is_active::text FROM alerts WHERE id = 'a'`); s != "false" {
		t.Error("the overdue alert is still open")
	}
}

func TestRunStepsOverdueAlertSaysThatTheDeletionFailed(t *testing.T) {
	for code, says := range map[string]string{
		hypervisor.SnapshotFailed: "Deleting it on pve1 failed.", hypervisor.NotOurSnapshot: "It was changed outside PatchMon.", hypervisor.GuestLocked: "is busy with another task",
	} {
		t.Run(code, func(t *testing.T) {
			l := newStepLab(t)
			l.alertsTo("guest_snapshot_overdue")
			l.patchedOnce("completed")
			l.exec(`UPDATE guest_snapshots SET last_code = $1, attempts = 3, next_attempt_at = $2, delete_after = $3`, code, l.now.Add(100*time.Hour), l.now.Add(-25*time.Hour))
			l.tick(time.Second)
			if n := l.sentText(says); n != 1 {
				t.Errorf("%d alerts say %q", n, says)
			}
		})
	}
}

// The agent never had a run that still waits for its snapshot, so nothing waits for that agent.
func TestRunStepsWaitingRunIsNotHeldForItsAgent(t *testing.T) {
	for phase, held := range map[string]string{"pre": "false", "patch": "true"} {
		t.Run(phase, func(t *testing.T) {
			l := newStepLab(t)
			id := l.run(l.guest.id, blockAction)
			create := l.toCreate()
			if phase == "patch" {
				l.created(create)
				l.tick(time.Second)
			} else if n, err := l.d.Queries.UpdatePatchRunCutOff(l.ctx, db.UpdatePatchRunCutOffParams{ID: id}); err != nil || n != 0 {
				t.Errorf("%d runs cut off while waiting (%v)", n, err)
			}
			if s := l.text(`SELECT phase FROM patch_runs`); s != phase {
				t.Fatalf("phase %s", s)
			}
			if n, err := l.d.Queries.MarkPatchRunCancelledByUser(l.ctx, db.MarkPatchRunCancelledByUserParams{ID: id}); err != nil || n != 1 {
				t.Fatal(n, err)
			}
			if s := l.text(`SELECT agent_end_pending::text FROM patch_runs`); s != held {
				t.Errorf("held for the agent: %s, want %s", s, held)
			}
		})
	}
}

func TestRunStepsAFailedProofWithoutAMoveKeepsTheTrust(t *testing.T) {
	l := newStepLab(t)
	l.run(l.guest.id, blockAction)
	l.tick(0)
	l.guest.next()
	l.refuse(l.job("read_proof"), hypervisor.ProofFailed)
	if s := l.text(`SELECT trust FROM host_hypervisor_links`); s != "verified" {
		t.Errorf("link is %s", s)
	}
}

// patchedOnce is a run that ended, with its snapshot still there.
func (l *stepLab) patchedOnce(status string) string {
	l.t.Helper()
	id := l.run(l.guest.id, blockAction)
	l.created(l.toCreate())
	l.tick(time.Second)
	l.patched(id)
	l.finish(id, status)
	l.tick(time.Second)
	return id
}

func TestRunStepsSnapshotMovesWithItsGuest(t *testing.T) {
	l := newStepLab(t)
	b := l.secondNode()
	id := l.patchedOnce("completed")
	a := l.migrate(b)
	l.inventoryLater(3*24*time.Hour + time.Minute)
	p := l.guest.next()
	if p == nil || p["type"] != "guest_proof" {
		t.Fatalf("guest got %v, want a proof before the removal", p)
	}
	l.ok(l.job("read_proof"), map[string]any{"proof": p["proof"]})
	l.tick(time.Second)
	del := l.job("snapshot_delete")
	if s := del["snapshot"].(map[string]any); s["run_id"] != id || s["taken_at"] == nil || s["ref"] != s["name"] {
		t.Errorf("delete job = %v", s)
	}
	l.ok(del, map[string]any{"deleted": true})
	l.want(id, "completed", "post", "succeeded,succeeded,succeeded", "deleted")
	l.idle(a)
}

func TestRunStepsSnapshotStaysOpenWithoutAProofOnTheNewNode(t *testing.T) {
	l := newStepLab(t)
	b := l.secondNode()
	l.patchedOnce("completed")
	a := l.migrate(b)
	l.inventoryLater(3*24*time.Hour + time.Minute)
	l.guest.next()
	l.refuse(l.job("read_proof"), hypervisor.ProofFailed)
	state := func() string {
		return l.text(`SELECT state || ' ' || node_name || ' ' || COALESCE(last_code, '-') || ' ' || attempts FROM guest_snapshots`)
	}
	if s := state(); s != "present pve1 proof_failed 1" {
		t.Errorf("after the failed proof: %s", s)
	}
	l.inventoryLater(6 * time.Minute)
	l.idle(b)
	l.node = a
	l.refuse(l.job("snapshot_delete"), hypervisor.GuestNotHere)
	if s := state(); s != "present pve1 guest_not_here 2" {
		t.Errorf("after the old node answered: %s", s)
	}
	if o, err := store.NewGuestSnapshotsStore(l.d).OverdueSnapshots(l.ctx, l.now.Add(24*time.Hour)); err != nil || len(o) != 1 {
		t.Errorf("%d overdue after a day (%v)", len(o), err)
	}
	if n := l.text(`SELECT count(*)::text FROM audit_logs WHERE event = $1`, store.AuditGuestSnapshotDeleted); n != "0" {
		t.Errorf("%s removals audited", n)
	}
}

func TestRunStepsUnknownSnapshotIsAskedForOnTheNewNode(t *testing.T) {
	l := newStepLab(t)
	b := l.secondNode()
	id := l.run(l.guest.id, continueAction)
	l.toCreate()
	l.tick(12 * time.Minute)
	l.refuse(l.job("snapshot_status"), hypervisor.GuestNotHere)
	a := l.migrate(b)
	l.tick(time.Minute)
	p := l.guest.next()
	if p == nil || p["type"] != "guest_proof" {
		t.Fatalf("guest got %v, want a proof", p)
	}
	l.ok(l.job("read_proof"), map[string]any{"proof": p["proof"]})
	l.tick(time.Second)
	l.ok(l.job("snapshot_status"), map[string]any{"state": "ready", "taken_at": l.now})
	l.tick(time.Second)
	l.patched(id)
	l.idle(a)
	if s := l.text(`SELECT state || ' ' || node_name FROM guest_snapshots`); s != "present pve2" {
		t.Errorf("snapshot is %s", s)
	}
}

func TestRunStepsReuseNeedsTheSnapshotToBeThere(t *testing.T) {
	for state, want := range map[string]string{"ready": "", "absent": "", "creating": hypervisor.GuestLocked, "failed": hypervisor.SnapshotFailed} {
		for _, moves := range []bool{false, true} {
			t.Run(fmt.Sprint(state, " moved ", moves), func(t *testing.T) {
				l := newStepLab(t)
				b := l.secondNode()
				first := l.patchedOnce("failed")
				if moves {
					l.migrate(b)
				}
				id := l.run(l.guest.id, blockAction)
				l.prove()
				l.tick(time.Second)
				l.ok(l.job("check"), map[string]any{"ready": true})
				l.tick(time.Second)
				l.noPatch()
				status := l.job("snapshot_status")
				if status["snapshot"].(map[string]any)["run_id"] != first {
					t.Errorf("asked about %v", status["snapshot"])
				}
				l.ok(status, map[string]any{"state": state, "taken_at": l.now})
				l.tick(time.Second)
				if want != "" {
					l.quiet()
					if c := l.code(id); c != want {
						t.Errorf("code = %q, want %q", c, want)
					}
					return
				}
				if state == "absent" {
					l.noPatch()
					l.created(l.job("snapshot_create"))
					l.tick(time.Second)
				}
				l.patched(id)
				if got := l.text(`SELECT string_agg(state, ',' ORDER BY created_at) FROM guest_snapshots`); got != map[string]string{"ready": "present", "absent": "missing,present"}[state] {
					t.Errorf("snapshots are %s", got)
				}
			})
		}
	}
}

// stuck answers twice, a minute apart, and checks that the first answer only makes the run wait.
func (l *stepLab) stuck(job map[string]any, state, problem string) {
	l.t.Helper()
	l.ok(job, map[string]any{"state": state, "taken_at": nil, "problem": problem})
	l.tick(time.Second)
	l.quiet()
	if n := l.sent("guest_snapshot_stuck"); n != 0 {
		l.t.Errorf("%d alerts after one answer", n)
	}
	l.tick(time.Minute)
	l.ok(l.job("snapshot_status"), map[string]any{"state": state, "taken_at": nil, "problem": problem})
}

func leftCode(problem string) string {
	return map[string]string{hypervisor.GuestLocked: hypervisor.GuestLeftLocked, hypervisor.GuestPaused: hypervisor.GuestLeftPaused}[problem]
}

func (l *stepLab) alertsTo(events ...string) {
	l.t.Helper()
	raw, _ := json.Marshal(events)
	l.exec(`DELETE FROM notification_routes`)
	l.exec(`INSERT INTO notification_destinations (id, channel_type, display_name) VALUES ('d', 'webhook', 'test')`)
	l.exec(`INSERT INTO notification_routes (destination_id, event_types) VALUES ('d', $1::jsonb)`, string(raw))
}

func TestRunStepsInterruptedCreateStopsTheRunAndAlerts(t *testing.T) {
	for _, action := range []string{blockAction, continueAction} {
		for problem, says := range map[string]string{hypervisor.GuestLocked: "on pve1) locked", hypervisor.GuestPaused: "on pve1) paused"} {
			t.Run(strings.Split(action, `"`)[11]+" "+problem, func(t *testing.T) {
				l := newStepLab(t)
				l.alertsTo("guest_snapshot_stuck")
				id := l.run(l.guest.id, action)
				l.refuse(l.toCreate(), hypervisor.SnapshotTimeout)
				l.tick(time.Second)
				l.stuck(l.job("snapshot_status"), "failed", problem)
				l.tick(time.Second)
				l.noPatch()
				l.want(id, "failed", "pre", "succeeded,failed,skipped", "creating")
				if c := l.code(id); c != leftCode(problem) {
					t.Errorf("code = %q", c)
				}
				l.noNames(id)
				if n := l.sentText(says); n != 1 {
					t.Errorf("%d alerts say %q, want 1", n, says)
				}
				if n := l.sentText(stuckGuideURL); n != 1 || l.sentText(`"severity":"critical"`) != 1 {
					t.Errorf("%d alerts link to the guide", n)
				}

				l.now = l.now.Add(time.Minute)
				l.exec(`UPDATE policy_scheduler_leases SET expires_at = NOW() - INTERVAL '1 second'`)
				l.exec(`INSERT INTO alerts (id, type, severity, title, message, metadata, is_active, created_at, updated_at)
					SELECT 'a', 'guest_snapshot_stuck', 'critical', 't', 'm', jsonb_build_object('alert_key', id || '/' || extract(epoch FROM stuck_at)::bigint), true, NOW(), NOW() FROM guest_snapshots`)
				l.tick(0)
				if n := l.sent("guest_snapshot_stuck"); n != 2 {
					t.Errorf("%d alerts after the hour, want 2", n)
				}
				l.ok(l.job("snapshot_status"), map[string]any{"state": "creating", "taken_at": nil, "problem": problem})
				if n := l.text(`SELECT count(*)::text FROM audit_logs WHERE event = $1`, store.AuditGuestSnapshotFailed); n != "1" {
					t.Errorf("audited %s times", n)
				}

				again := l.run(l.guest.id, continueAction)
				l.tick(0)
				l.quiet()
				if c := l.code(again); c != leftCode(problem) {
					t.Errorf("a new run says %q", c)
				}

				l.tick(2 * time.Minute)
				l.ok(l.job("snapshot_status"), map[string]any{"state": "absent", "taken_at": nil, "problem": nil})
				l.tick(time.Second)
				if s := l.text(`SELECT state || COALESCE(stuck_code, '-') FROM guest_snapshots`); s != "failed-" {
					t.Errorf("snapshot is %s after the repair", s)
				}
				if s := l.text(`SELECT is_active::text FROM alerts WHERE id = 'a'`); s != "false" {
					t.Error("the alert is still open after the repair")
				}
				l.quiet()
				last := l.run(l.guest.id, blockAction)
				l.created(l.toCreate())
				l.tick(time.Second)
				l.patched(last)
			})
		}
	}
}

func TestRunStepsInterruptedDelete(t *testing.T) {
	for name, fail := range map[string]func(l *stepLab, job map[string]any){
		"no answer": func(l *stepLab, _ map[string]any) { l.tick(12 * time.Minute) },
		"failed":    func(l *stepLab, job map[string]any) { l.refuse(job, hypervisor.SnapshotFailed); l.tick(time.Second) },
		"locked":    func(l *stepLab, job map[string]any) { l.refuse(job, hypervisor.GuestLocked); l.tick(time.Second) },
	} {
		t.Run(name, func(t *testing.T) {
			l := newStepLab(t)
			l.alertsTo("guest_snapshot_stuck")
			l.patchedOnce("completed")
			id := l.run(l.guest.id, continueAction)
			l.prove()
			l.tick(time.Second)
			l.ok(l.job("check"), map[string]any{"ready": true})
			l.tick(time.Second)
			fail(l, l.job("snapshot_delete"))
			l.noPatch()
			l.want(id, "running", "pre", "succeeded,running,pending", "-")
			l.stuck(l.job("snapshot_status"), "failed", hypervisor.GuestPaused)
			l.tick(time.Second)
			l.quiet()
			l.want(id, "failed", "pre", "succeeded,failed,skipped", "-")
			if c := l.code(id); c != hypervisor.GuestLeftPaused || l.sent("guest_snapshot_stuck") != 1 {
				t.Errorf("code = %q, %d alerts", c, l.sent("guest_snapshot_stuck"))
			}
			if _, err := store.NewGuestSnapshotsStore(l.d).Remove(l.ctx, l.text(`SELECT id FROM guest_snapshots`), store.AuditEntry{}, l.now); err != store.ErrSnapshotInUse {
				t.Errorf("removing it while the guest is stuck: %v", err)
			}
			l.inventoryLater(4 * 24 * time.Hour)
			l.ok(l.job("snapshot_status"), map[string]any{"state": "ready", "taken_at": l.now})
			l.tick(time.Second)
			l.ok(l.job("snapshot_delete"), map[string]any{"deleted": true})
			if s := l.text(`SELECT state || COALESCE(stuck_code, '-') FROM guest_snapshots`); s != "deleted-" {
				t.Errorf("snapshot is %s", s)
			}
		})
	}
}

func TestRunStepsAnotherTasksLockIsNotAnAlert(t *testing.T) {
	l := newStepLab(t)
	l.alertsTo("guest_snapshot_stuck")
	l.patchedOnce("completed")
	l.inventoryLater(3*24*time.Hour + time.Minute)
	l.refuse(l.job("snapshot_delete"), hypervisor.GuestLocked)
	l.tick(time.Second)
	l.ok(l.job("snapshot_status"), map[string]any{"state": "creating", "taken_at": nil, "problem": nil})
	l.tick(time.Minute)
	l.quiet()
	if n := l.sent("guest_snapshot_stuck"); n != 0 {
		t.Errorf("%d alerts", n)
	}
	l.tick(5 * time.Minute)
	l.ok(l.job("snapshot_delete"), map[string]any{"deleted": true})
}

func TestRunStepsOneLockedAnswerIsNotAnAlert(t *testing.T) {
	for _, state := range []string{"ready", "absent"} {
		l := newStepLab(t)
		l.alertsTo("guest_snapshot_stuck")
		id := l.run(l.guest.id, continueAction)
		l.refuse(l.toCreate(), hypervisor.SnapshotFailed)
		l.tick(time.Second)
		l.ok(l.job("snapshot_status"), map[string]any{"state": "failed", "taken_at": nil, "problem": hypervisor.GuestLocked})
		l.tick(time.Second)
		l.noPatch()
		l.want(id, "running", "pre", "succeeded,running,pending", "creating")
		l.tick(time.Minute)
		l.ok(l.job("snapshot_status"), map[string]any{"state": state, "taken_at": l.now, "problem": nil})
		l.tick(time.Second)
		l.patched(id)
		if n := l.sent("guest_snapshot_stuck"); n != 0 {
			t.Errorf("%s: %d alerts", state, n)
		}
	}
}

func TestRunStepsPausedGuestIsNeverPatched(t *testing.T) {
	l := newStepLab(t)
	id := l.run(l.guest.id, continueAction)
	l.prove()
	l.tick(time.Second)
	l.ok(l.job("check"), map[string]any{"ready": false, "code": hypervisor.GuestPaused})
	l.tick(time.Second)
	l.quiet()
	l.want(id, "failed", "pre", "failed,skipped,skipped", "-")
}

func TestRunStepsEndWhenTheNodeIsRemoved(t *testing.T) {
	for name, before := range map[string]func(l *stepLab){
		"proof":  func(l *stepLab) { l.tick(0); l.guest.next(); l.job("read_proof") },
		"check":  func(l *stepLab) { l.prove(); l.tick(time.Second); l.job("check") },
		"create": func(l *stepLab) { l.toCreate() },
	} {
		t.Run(name, func(t *testing.T) {
			l := newStepLab(t)
			id := l.run(l.guest.id, blockAction)
			before(l)
			if err := store.NewHostsStore(l.d).Delete(l.ctx, l.node.id); err != nil {
				t.Fatal(err)
			}
			l.tick(time.Second)
			l.noPatch()
			if s := l.text(`SELECT status || ' ' || phase FROM patch_runs WHERE id = $1`, id); s != "failed pre" {
				t.Errorf("run is %q", s)
			}
			if c := l.code(id); c != hypervisor.NodeOffline {
				t.Errorf("code = %q", c)
			}
		})
	}
}

func TestSnapshotStatusFixtures(t *testing.T) {
	for file, stuck := range map[string]string{"result_snapshot_status.json": "", "result_snapshot_status_stuck.json": "guest_locked guest_paused guest_locked task_hanging guest_frozen"} {
		raw, err := os.ReadFile("../hypervisor/testdata/" + file)
		if err != nil {
			t.Fatal(err)
		}
		var answers []store.GuestJobResult
		if err := json.Unmarshal(raw, &answers); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, a := range answers {
			l := newStepLab(t)
			l.run(l.guest.id, blockAction)
			l.refuse(l.toCreate(), hypervisor.SnapshotTimeout)
			l.tick(time.Second)
			if _, err := store.NewGuestSnapshotsStore(l.d).Finish(l.ctx, l.job("snapshot_status")["job_id"].(string), l.node.id, a, l.now); err != nil {
				t.Fatal(err)
			}
			if c := l.text(`SELECT stuck_code FROM guest_snapshots`); c != "" {
				got = append(got, c)
			}
		}
		if strings.Join(got, " ") != stuck {
			t.Errorf("%s: stuck %v, want %q", file, got, stuck)
		}
	}
}

// jobs returns what the node was sent, by operation.
func (l *stepLab) jobs(want ...string) map[string]map[string]any {
	l.t.Helper()
	got := map[string]map[string]any{}
	for m := l.node.next(); m != nil; m = l.node.next() {
		got[m["op"].(string)] = m
	}
	for _, op := range want {
		if got[op] == nil {
			l.t.Fatalf("node got %v, want %s", got, op)
		}
	}
	if len(got) != len(want) {
		l.t.Fatalf("node got %d jobs, want %v", len(got), want)
	}
	return got
}

func (l *stepLab) guests() *store.GuestSnapshotsStore { return store.NewGuestSnapshotsStore(l.d) }

// verify is a person's Verify that succeeds.
func (l *stepLab) verify() {
	l.t.Helper()
	if _, err := l.guests().Verify(l.ctx, l.guest.id, "", l.now); err != nil {
		l.t.Fatal(err)
	}
	l.prove()
}

func TestRunStepsWaitForABusyNodeHasALimit(t *testing.T) {
	for action, want := range map[string]string{blockAction: "failed", continueAction: "warned"} {
		t.Run(want, func(t *testing.T) {
			l := newStepLab(t)
			l.run(l.node.id, "")
			id := l.run(l.guest.id, action)
			waiting, err := l.tasks.ListScheduledTasks(QueuePatching)
			if err != nil || len(waiting) != 1 {
				t.Fatal(len(waiting), err)
			}
			var p RunPatchPayload
			if err := json.Unmarshal(waiting[0].Payload, &p); err != nil || p.PatchRunID != id || p.NodeBusySince == 0 {
				t.Fatalf("the waiting run is %+v (%v)", p, err)
			}
			for _, waited := range []time.Duration{nodeBusyWait - time.Minute, nodeBusyWait} {
				if s := l.text(`SELECT status FROM patch_runs WHERE id = $1`, id); s != "queued" {
					t.Fatalf("the run is %s before %s", s, waited)
				}
				p.NodeBusySince = time.Now().Add(-waited).Unix()
				payload, _ := json.Marshal(p)
				if err := l.patch.ProcessTask(l.ctx, asynq.NewTask(TypeRunPatch, payload)); err != nil {
					t.Fatal(err)
				}
			}
			l.tick(0)
			if c := l.code(id); c != hypervisor.NodeBusy {
				t.Errorf("code = %q", c)
			}
			if d := l.text(`SELECT detail FROM patch_run_steps WHERE patch_run_id = $1 AND status = $2`, id, want); !strings.Contains(d, "pve1 is still being patched or restarted") {
				t.Errorf("detail = %q", d)
			}
			l.noNames(id)
			if want == "warned" {
				l.patched(id)
				return
			}
			l.noPatch()
			l.want(id, "failed", "pre", "failed,skipped,skipped", "-")
		})
	}
}

func TestRunStepsNewNetworkCardOfAContainer(t *testing.T) {
	for _, uid := range []any{nil, "uid-1"} {
		for name, last := range map[string]string{"is reused": "failed", "is replaced": "completed"} {
			t.Run(fmt.Sprint(name, " uid ", uid), func(t *testing.T) {
				l := newStepLab(t)
				l.exec(`UPDATE hypervisor_guests SET kind = 'container', hardware_uuid = NULL, platform_uid = $1::text`, uid)
				l.exec(`UPDATE host_hypervisor_links SET pinned_uuid = NULL, pinned_uid = $1::text`, uid)
				l.patchedOnce(last)
				l.exec(`UPDATE hypervisor_guests SET macs = '{bc:24:11:00:00:99}'`)
				mac := func(job map[string]any) {
					t.Helper()
					if m := fmt.Sprint(job["guest"].(map[string]any)["macs"]); m != "[bc:24:11:00:00:99]" {
						t.Errorf("%s compares %s", job["op"], m)
					}
				}
				id := l.run(l.guest.id, blockAction)
				l.prove()
				l.tick(time.Second)
				l.ok(l.job("check"), map[string]any{"ready": true})
				l.tick(time.Second)
				if last == "failed" {
					job := l.job("snapshot_status")
					mac(job)
					l.ok(job, map[string]any{"state": "ready", "taken_at": l.now})
				} else {
					job := l.job("snapshot_delete")
					mac(job)
					l.ok(job, map[string]any{"deleted": true})
					l.tick(time.Second)
					l.created(l.job("snapshot_create"))
				}
				l.tick(time.Second)
				l.patched(id)
			})
		}
	}
	t.Run("removed by a person after Verify", func(t *testing.T) {
		l := newStepLab(t)
		l.exec(`UPDATE hypervisor_guests SET kind = 'container', hardware_uuid = NULL`)
		l.exec(`UPDATE host_hypervisor_links SET pinned_uuid = NULL`)
		l.patchedOnce("failed")
		l.exec(`UPDATE hypervisor_guests SET macs = '{bc:24:11:00:00:99}'`)
		l.tick(7*24*time.Hour + time.Minute)
		l.refuse(l.job("snapshot_delete"), hypervisor.IdentityChanged)
		l.tick(time.Second)
		l.quiet()
		l.verify()
		l.tick(time.Second)
		l.ok(l.job("snapshot_delete"), map[string]any{"deleted": true})
		if s := l.text(`SELECT state FROM guest_snapshots`); s != "deleted" {
			t.Errorf("snapshot is %s", s)
		}
	})
}

// lockedOnA is a guest with a snapshot whose removal failed on pve1, which then says twice that the guest is locked.
func (l *stepLab) lockedOnA() {
	l.t.Helper()
	l.alertsTo("guest_snapshot_stuck")
	l.patchedOnce("completed")
	l.inventoryLater(3*24*time.Hour + time.Minute)
	l.refuse(l.job("snapshot_delete"), hypervisor.SnapshotFailed)
	l.tick(time.Second)
	l.stuck(l.job("snapshot_status"), "failed", hypervisor.GuestLocked)
	l.tick(time.Second)
	if n := l.sent("guest_snapshot_stuck"); n != 1 {
		l.t.Fatalf("%d alerts, want 1", n)
	}
}

func (l *stepLab) stuckNow() (alerts int, stops bool) {
	l.t.Helper()
	rows, err := l.guests().StuckSnapshots(l.ctx)
	if err != nil {
		l.t.Fatal(err)
	}
	s, err := store.StuckSnapshotOf(l.ctx, l.d.Queries, l.guest.id)
	if err != nil {
		l.t.Fatal(err)
	}
	return len(rows), s != nil
}

func TestRunStepsAFormerNodeCannotStopTheGuest(t *testing.T) {
	for _, action := range []string{blockAction, continueAction} {
		t.Run(strings.Split(action, `"`)[11], func(t *testing.T) {
			l := newStepLab(t)
			b := l.secondNode()
			l.lockedOnA()
			if n, stops := l.stuckNow(); n != 1 || !stops {
				t.Fatalf("before the move: %d alerts, stops %v", n, stops)
			}
			a := l.migrate(b)
			if n, stops := l.stuckNow(); n != 1 || !stops {
				t.Errorf("before a proof on pve2: %d alerts, stops %v", n, stops)
			}
			id := l.run(l.guest.id, action)
			l.prove()
			if n, stops := l.stuckNow(); n != 0 || stops {
				t.Errorf("after the proof: %d alerts, stops %v", n, stops)
			}
			if s := l.text(`SELECT node_name || COALESCE(stuck_code, '-') || (ask_at IS NOT NULL)::text FROM guest_snapshots`); s != "pve2-true" {
				t.Errorf("the snapshot after the proof on pve2: %s", s)
			}
			l.tick(time.Second)
			jobs := l.jobs("check", "snapshot_status")
			l.ok(jobs["snapshot_status"], map[string]any{"state": "ready", "taken_at": l.now, "problem": nil})
			l.ok(jobs["check"], map[string]any{"ready": true})
			l.tick(time.Second)
			l.ok(l.job("snapshot_delete"), map[string]any{"deleted": true})
			l.tick(time.Second)
			l.created(l.job("snapshot_create"))
			l.tick(time.Second)
			l.patched(id)
			l.idle(a)
		})
	}
}

func TestRunStepsTheOldNodesLateAnswerIsNotUsed(t *testing.T) {
	l := newStepLab(t)
	b := l.secondNode()
	l.patchedOnce("completed")
	l.inventoryLater(3*24*time.Hour + time.Minute)
	l.refuse(l.job("snapshot_delete"), hypervisor.SnapshotFailed)
	l.tick(time.Second)
	late := l.job("snapshot_status")
	a := l.migrate(b)
	l.verify()
	l.node = a
	l.ok(late, map[string]any{"state": "ready", "taken_at": l.now, "problem": hypervisor.GuestLocked})
	if s := l.text(`SELECT node_name || COALESCE(stuck_code, '-') || (ask_at IS NOT NULL)::text FROM guest_snapshots`); s != "pve2-true" {
		t.Errorf("snapshot is %s", s)
	}
}

func TestRunStepsStuckGuestWithAnUnverifiedLink(t *testing.T) {
	for state, want := range map[string]string{"present": "failed pre", "creating": "failed pre", "deleting": "failed pre"} {
		t.Run(state, func(t *testing.T) {
			l := newStepLab(t)
			l.lockedOnA()
			l.exec(`UPDATE guest_snapshots SET state = $1, ask_at = CASE WHEN $1 = 'present' THEN ask_at END, next_attempt_at = $2`, state, l.now.Add(time.Hour))
			l.exec(`UPDATE host_hypervisor_links SET trust = 'linked', verified_by = NULL`)
			id := l.run(l.guest.id, continueAction)
			l.tick(0)
			l.tick(31 * time.Minute)
			if s := l.text(`SELECT status || ' ' || phase FROM patch_runs WHERE id = $1`, id); s != want {
				t.Errorf("the run is %q, want %q", s, want)
			}
		})
	}
}

func TestSnapshotOfAGuestThatIsProvedElsewhere(t *testing.T) {
	remove := func(l *stepLab) string {
		l.t.Helper()
		state, err := l.guests().Remove(l.ctx, l.text(`SELECT id FROM guest_snapshots WHERE node_name = 'pve1'`), store.AuditEntry{}, l.now)
		if err != nil {
			l.t.Fatal(err)
		}
		return state
	}
	t.Run("is removed there", func(t *testing.T) {
		l := newStepLab(t)
		b := l.secondNode()
		l.lockedOnA()
		a := l.migrate(b)
		if s := remove(l); s != "deleting" {
			t.Errorf("state = %s", s)
		}
		l.prove()
		l.tick(time.Second)
		l.ok(l.job("snapshot_status"), map[string]any{"state": "ready", "taken_at": l.now, "problem": nil})
		l.tick(time.Second)
		l.ok(l.job("snapshot_delete"), map[string]any{"deleted": true})
		l.idle(a)
	})
	t.Run("is closed when that node has another on record", func(t *testing.T) {
		l := newStepLab(t)
		b := l.secondNode()
		l.lockedOnA()
		l.migrate(b)
		l.exec(`INSERT INTO guest_snapshots (id, host_id, node_host_id, run_id, host_name, node_name, external_id, kind, platform, id_label, identity, name, state, delete_after, created_at)
			SELECT 'on-b', host_id, $1, run_id, host_name, 'pve2', external_id, kind, platform, id_label, identity, 'other', 'present', $2, created_at FROM guest_snapshots`, b.id, l.now.Add(time.Hour))
		l.verify()
		if s := remove(l); s != "missing" {
			t.Errorf("state = %s", s)
		}
		if s := l.text(`SELECT string_agg(node_name || ' ' || state, ',' ORDER BY node_name) FROM guest_snapshots`); s != "pve1 missing,pve2 present" {
			t.Errorf("snapshots are %s", s)
		}
		if n := l.text(`SELECT count(*)::text FROM audit_logs WHERE event = $1`, store.AuditGuestSnapshotClosed); n != "1" {
			t.Errorf("audited %s times", n)
		}
	})
}

func (l *stepLab) stuckIs(want string) {
	l.t.Helper()
	if s := l.text(`SELECT state || ' ' || COALESCE(stuck_code, '-') || ' ' || stuck_answers FROM guest_snapshots`); s != want {
		l.t.Errorf("snapshot is %q, want %q", s, want)
	}
}

func TestRunStepsAFrozenGuestIsNotPatched(t *testing.T) {
	frozen := map[string]any{"state": "ready", "taken_at": time.Now().UTC(), "problem": hypervisor.GuestFrozen, "since": nil}
	for _, action := range []string{blockAction, continueAction} {
		for name, freeze := range map[string]func(l *stepLab) string{
			"the snapshot is refused": func(l *stepLab) string {
				id := l.run(l.guest.id, action)
				l.refuse(l.toCreate(), hypervisor.GuestFrozen)
				return id
			},
			"the snapshot timed out": func(l *stepLab) string {
				id := l.run(l.guest.id, action)
				l.refuse(l.toCreate(), hypervisor.SnapshotTimeout)
				l.tick(time.Second)
				l.ok(l.job("snapshot_status"), frozen)
				return id
			},
			"an older snapshot is reused": func(l *stepLab) string {
				l.patchedOnce("failed")
				id := l.run(l.guest.id, action)
				l.prove()
				l.tick(time.Second)
				l.ok(l.job("check"), map[string]any{"ready": true})
				l.tick(time.Second)
				l.ok(l.job("snapshot_status"), frozen)
				return id
			},
		} {
			t.Run(strings.Split(action, `"`)[11]+" "+name, func(t *testing.T) {
				l := newStepLab(t)
				l.alertsTo("guest_snapshot_stuck")
				id := freeze(l)
				l.tick(time.Second)
				l.noPatch()
				if s := l.text(`SELECT status || ' ' || phase FROM patch_runs WHERE id = $1`, id); s != "failed pre" {
					t.Errorf("the run is %q", s)
				}
				if c := l.code(id); c != hypervisor.GuestFrozen {
					t.Errorf("code = %q", c)
				}
				l.noNames(id)
				if n := l.sentText("the file systems of db-01 (ID 104 on pve1) may still be frozen"); n != 1 || l.sentText(`"severity":"critical"`) != 1 {
					t.Errorf("%d alerts, %d critical", n, l.sentText(`"severity":"critical"`))
				}
				if n := l.text(`SELECT count(*)::text FROM audit_logs WHERE event = $1`, store.AuditGuestSnapshotFailed); n != "1" {
					t.Errorf("audited %s times", n)
				}
				for range 5 {
					l.tick(11 * time.Minute)
					l.ok(l.job("snapshot_status"), frozen)
					l.quiet()
				}
				again := l.run(l.guest.id, continueAction)
				l.tick(0)
				l.quiet()
				if c := l.code(again); c != hypervisor.GuestFrozen {
					t.Errorf("a new run an hour later says %q", c)
				}
				l.tick(11 * time.Minute)
				for _, silent := range []map[string]any{{"state": "ready", "problem": nil}, {"state": "ready", "problem": nil, "thawed": nil}} {
					silent["taken_at"] = l.now
					l.ok(l.job("snapshot_status"), silent)
					if _, stops := l.stuckNow(); !stops {
						t.Fatalf("%v ended the alert", silent)
					}
					l.tick(11 * time.Minute)
				}
				l.ok(l.job("snapshot_status"), map[string]any{"state": "ready", "taken_at": l.now, "problem": nil, "since": nil, "thawed": true})
				l.stuckIs("present - 0")
				if n, stops := l.stuckNow(); n != 0 || stops {
					t.Errorf("after the thaw: %d alerts, stops %v", n, stops)
				}
			})
		}
	}
}

func TestRunStepsAHangingTaskIsAnAlertAtOnce(t *testing.T) {
	for name, c := range map[string]struct {
		since func(now time.Time) any
		at    func(now time.Time) time.Time
	}{
		"its own start":       {func(now time.Time) any { return now.Add(-2 * time.Minute) }, func(now time.Time) time.Time { return now.Add(-2 * time.Minute) }},
		"no start":            {func(time.Time) any { return nil }, func(now time.Time) time.Time { return now }},
		"in the future":       {func(now time.Time) any { return now.Add(time.Hour) }, func(now time.Time) time.Time { return now }},
		"before the snapshot": {func(now time.Time) any { return now.Add(-24 * time.Hour) }, func(now time.Time) time.Time { return now }},
	} {
		t.Run(name, func(t *testing.T) {
			l := newStepLab(t)
			l.now = l.now.Truncate(time.Second)
			l.alertsTo("guest_snapshot_stuck")
			id := l.run(l.guest.id, continueAction)
			l.toCreate()
			l.tick(12 * time.Minute)
			at := c.at(l.now)
			since := at.UTC().Format("2 Jan 2006, 15:04 UTC")
			l.ok(l.job("snapshot_status"), map[string]any{"state": "creating", "taken_at": nil, "problem": hypervisor.TaskHanging, "since": c.since(l.now)})
			l.stuckIs("creating task_hanging 2")
			l.tick(time.Second)
			l.quiet()
			l.want(id, "failed", "pre", "succeeded,failed,skipped", "creating")
			if c := l.code(id); c != hypervisor.TaskHanging {
				t.Errorf("code = %q", c)
			}
			if s := l.text(`SELECT params->>'since' FROM patch_run_steps WHERE patch_run_id = $1 AND status = 'failed'`, id); s != at.Format(time.RFC3339Nano) {
				t.Errorf("since = %s, want %s", s, at.Format(time.RFC3339Nano))
			}
			if n := l.sentText("A snapshot task for db-01 (ID 104 on pve1) has been running since " + since); n != 1 {
				t.Errorf("%d alerts with the start of the task", n)
			}
		})
	}
}

func TestRunStepsCodesOfANewerNode(t *testing.T) {
	l := newStepLab(t)
	l.alertsTo("guest_snapshot_stuck")
	id := l.run(l.guest.id, blockAction)
	l.refuse(l.toCreate(), "something_new")
	l.tick(time.Second)
	l.ok(l.job("snapshot_status"), map[string]any{"state": "ready", "taken_at": l.now, "problem": "something_new"})
	l.tick(time.Second)
	l.patched(id)
	if n := l.sent("guest_snapshot_stuck"); n != 0 {
		t.Errorf("%d alerts", n)
	}
}

func TestRunStepsAsksLessOftenAboutALastingState(t *testing.T) {
	for problem, name := range map[any]string{nil: "unknown", hypervisor.GuestPaused: "paused"} {
		t.Run(name, func(t *testing.T) {
			l := newStepLab(t)
			l.run(l.guest.id, blockAction)
			l.refuse(l.toCreate(), hypervisor.SnapshotTimeout)
			l.now = l.now.Add(time.Second)
			asked := 0
			for range 120 {
				l.tick(time.Minute)
				for m := l.node.next(); m != nil; m = l.node.next() {
					asked++
					l.ok(m, map[string]any{"state": "creating", "taken_at": nil, "problem": problem})
				}
			}
			if asked < 35 || asked > 42 {
				t.Errorf("asked %d times in two hours", asked)
			}
		})
	}
}

// checks queues reads for the node, a second apart, and returns their IDs.
func (l *stepLab) checks(n int) (ids []string) {
	l.t.Helper()
	for i := range n {
		id := uuid.NewString()
		ids = append(ids, id)
		at := l.now.Add(time.Duration(i-n) * time.Second)
		l.exec(`INSERT INTO guest_jobs (id, node_host_id, host_id, op, request, status, deadline_at, created_at)
			VALUES ($1, $2, $3, 'check', jsonb_build_object('type', 'guest_job', 'job_id', $1::text, 'op', 'check'), 'queued', $4, $5)`, id, l.node.id, l.guest.id, at.Add(time.Minute), at)
	}
	return ids
}

func (l *stepLab) received() (ids []string) {
	for m := l.node.next(); m != nil; m = l.node.next() {
		ids = append(ids, m["job_id"].(string))
	}
	return ids
}

func TestNodeIsAskedForAFewThingsAtATime(t *testing.T) {
	status := func(l *stepLab, id string) string {
		return l.text(`SELECT status || ' ' || COALESCE(code, '-') FROM guest_jobs WHERE id = $1`, id)
	}
	t.Run("the others wait for their turn", func(t *testing.T) {
		l := newStepLab(t)
		ids := l.checks(10)
		l.tick(0)
		if got := l.received(); fmt.Sprint(got) != fmt.Sprint(ids[:4]) {
			t.Fatalf("node got %v, want the first 4 of %v", got, ids)
		}
		run := l.run(l.guest.id, blockAction)
		for i, id := range ids[:4] {
			l.tick(25 * time.Second)
			l.ok(map[string]any{"job_id": id}, map[string]any{"ready": true})
			l.tick(0)
			got := l.received()
			if i == 0 {
				if len(got) != 1 || got[0] != l.text(`SELECT id FROM guest_jobs WHERE patch_run_id = $1`, run) {
					t.Fatalf("node got %v, want the job of the run first", got)
				}
				continue
			}
			if fmt.Sprint(got) != fmt.Sprint(ids[i+3:i+4]) {
				t.Fatalf("node got %v, want %s", got, ids[i+3])
			}
		}
		for range 3 {
			l.tick(time.Minute)
			l.received()
		}
		for _, id := range ids {
			if s := status(l, id); strings.Contains(s, hypervisor.NodeOffline) {
				t.Errorf("%s is %q", id, s)
			}
		}
	})
	t.Run("not for ever", func(t *testing.T) {
		l := newStepLab(t)
		ids := l.checks(5)
		l.tick(0)
		for range 65 {
			l.exec(`UPDATE guest_jobs SET deadline_at = $1 WHERE status = 'sent'`, l.now.Add(time.Hour))
			l.tick(2 * time.Minute)
		}
		if s := status(l, ids[4]); s != "timed_out provider_busy" {
			t.Errorf("the fifth is %q", s)
		}
	})
	t.Run("node goes away", func(t *testing.T) {
		l := newStepLab(t)
		ids := l.checks(5)
		l.tick(0)
		l.node.stop()
		l.tick(4 * time.Minute)
		if s := status(l, ids[4]); s != "timed_out node_offline" {
			t.Errorf("the fifth is %q", s)
		}
	})
}

func TestOneProofOfAHostAtATime(t *testing.T) {
	l := newStepLab(t)
	first, err := l.d.Begin(l.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Rollback(l.ctx) }()
	g, err := hypervisor.GuestToProve(l.ctx, l.d.Queries, l.guest.id)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := store.StartProof(l.ctx, l.d.Queries.WithTx(first), l.now, g, store.ProofFor{}); err != nil || id == "" {
		t.Fatal(id, err)
	}
	second := make(chan error, 1)
	go func() {
		_, err := l.guests().Verify(l.ctx, l.guest.id, "", l.now)
		second <- err
	}()
	time.Sleep(200 * time.Millisecond)
	if err := first.Commit(l.ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != store.ErrVerifyRunning {
		t.Errorf("a second proof at the same time: %v", err)
	}
	if n := l.text(`SELECT count(*)::text FROM guest_jobs WHERE op = 'read_proof'`); n != "1" {
		t.Errorf("%s proofs", n)
	}
}

func TestRunStepsImplausibleAnswersAreNotStored(t *testing.T) {
	for name, wrong := range map[string]map[string]any{
		"another name":    {"ref": "someone-elses"},
		"an old time":     {"taken_at": "1970-01-01T00:00:00Z"},
		"a later time":    {"taken_at": "2090-01-01T00:00:00Z"},
		"negative mounts": {"uncovered_mounts": -1},
	} {
		t.Run(name, func(t *testing.T) {
			l := newStepLab(t)
			id := l.run(l.guest.id, blockAction)
			create := l.toCreate()
			result := map[string]any{"ref": create["snapshot"].(map[string]any)["name"], "taken_at": l.now, "frozen": true, "uncovered_mounts": 0}
			for k, v := range wrong {
				result[k] = v
			}
			l.ok(create, result)
			l.tick(time.Second)
			l.noPatch()
			job := l.job("snapshot_status")
			if at := wrong["taken_at"]; at != nil {
				l.ok(job, map[string]any{"state": "ready", "taken_at": at})
				l.tick(time.Second)
				l.noPatch()
				l.tick(time.Minute)
				job = l.job("snapshot_status")
			}
			l.ok(job, map[string]any{"state": "ready", "taken_at": l.now, "note": strings.Repeat("x", 50_000)})
			l.tick(time.Second)
			l.patched(id)
			if s := l.text(`SELECT (ref = name)::text FROM guest_snapshots`); s != "true" {
				t.Error("the ref is not the name")
			}
			if s := l.text(`SELECT result::text FROM guest_jobs WHERE id = $1`, job["job_id"]); s != `{"state": "ready"}` {
				t.Errorf("stored %.80s", s)
			}
		})
	}
}

func TestRunStepsEndARunWithoutASnapshotAction(t *testing.T) {
	for _, actions := range []string{`[]`, `[{"phase":"post","kind":"other"}]`, `{}`} {
		l := newStepLab(t)
		id := l.run(l.guest.id, actions)
		l.tick(0)
		l.quiet()
		l.want(id, "failed", "pre", "failed,skipped,skipped", "-")
		if d := l.text(`SELECT detail FROM patch_run_steps WHERE patch_run_id = $1 AND status = 'failed'`, id); !strings.Contains(d, "hold no snapshot") {
			t.Errorf("%s: %q", actions, d)
		}
	}
}

func TestRunStepsShowTheSnapshotThatIsInTheWay(t *testing.T) {
	for _, action := range []string{blockAction, continueAction} {
		t.Run(strings.Split(action, `"`)[11], func(t *testing.T) {
			l := newStepLab(t)
			l.patchedOnce("failed")
			l.exec(`UPDATE guest_snapshots SET host_id = NULL, id = 'older'`)
			id := l.run(l.guest.id, action)
			l.prove()
			l.tick(time.Second)
			l.ok(l.job("check"), map[string]any{"ready": true})
			l.tick(time.Second)
			if c := l.code(id); c != hypervisor.SnapshotExists {
				t.Errorf("code = %q", c)
			}
			if _, snap, err := l.guests().RunSteps(l.ctx, id); err != nil || snap == nil || snap.ID != "older" {
				t.Errorf("the run shows %v (%v)", snap, err)
			}
			if action == continueAction {
				l.patched(id)
			} else {
				l.noPatch()
			}
		})
	}
}

func TestRunStepsAMoveWithoutAProofFreesNobody(t *testing.T) {
	for _, state := range []string{"creating", "locked"} {
		t.Run(state, func(t *testing.T) {
			l := newStepLab(t)
			b := l.secondNode()
			if state == "locked" {
				l.lockedOnA()
			} else {
				first := l.run(l.guest.id, blockAction)
				l.refuse(l.toCreate(), hypervisor.SnapshotTimeout)
				if _, err := store.NewPatchRunsStore(l.d).Cancel(l.ctx, first, "x"); err != nil {
					t.Fatal(err)
				}
			}
			l.migrate(b)
			l.run(l.guest.id, continueAction)
			for range 40 {
				l.tick(time.Minute)
				l.node.next()
				l.noPatch()
			}
			if state == "locked" {
				if n, stops := l.stuckNow(); n != 1 || !stops {
					t.Errorf("%d alerts, stops %v", n, stops)
				}
			}
		})
	}
}

func TestRunStepsAPersonsWordCountsOnlyWhereItWasGiven(t *testing.T) {
	l := newStepLab(t)
	b := l.secondNode()
	l.lockedOnA()
	l.exec(`UPDATE host_hypervisor_links SET verified_by = 'person'`)
	l.migrate(b)
	if n, stops := l.stuckNow(); n != 1 || !stops {
		t.Errorf("after the move: %d alerts, stops %v", n, stops)
	}
	l.exec(`UPDATE hosts SET machine_id = '5b0c0f5e-0d0b-4f0e-9a55-3f1f4c1f7f10' WHERE id = $1`, l.guest.id)
	if err := l.guests().Confirm(l.ctx, l.guest.id, l.text(`SELECT guest_id FROM host_hypervisor_links`), "104", store.AuditEntry{}, l.now); err != nil {
		t.Fatal(err)
	}
	if n, stops := l.stuckNow(); n != 0 || stops {
		t.Errorf("after confirming it on pve2: %d alerts, stops %v", n, stops)
	}
	l.exec(`UPDATE guest_snapshots SET stuck_code = 'guest_frozen', thaw_needed = true`)
	if n, stops := l.stuckNow(); n != 1 || !stops {
		t.Errorf("a frozen guest whose link a person confirmed: %d alerts, stops %v", n, stops)
	}
	run := l.run(l.guest.id, continueAction)
	l.tick(0)
	l.noPatch()
	if c := l.code(run); c != hypervisor.GuestFrozen {
		t.Errorf("code = %q", c)
	}
}

func TestRunStepsLostCreateNeedsAThawedGuest(t *testing.T) {
	for name, c := range map[string]struct {
		answer map[string]any
		frozen bool
	}{
		"thawed":       {map[string]any{"state": "ready", "thawed": true}, false},
		"not known":    {map[string]any{"state": "ready", "thawed": nil}, true},
		"still frozen": {map[string]any{"state": "ready", "thawed": false}, true},
		"older agent":  {map[string]any{"state": "ready"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			l := newStepLab(t)
			id := l.run(l.guest.id, continueAction)
			l.refuse(l.toCreate(), hypervisor.SnapshotTimeout)
			l.tick(time.Second)
			c.answer["taken_at"] = l.now
			l.ok(l.job("snapshot_status"), c.answer)
			l.tick(time.Second)
			if !c.frozen {
				l.patched(id)
				return
			}
			l.noPatch()
			if got := l.code(id); got != hypervisor.GuestFrozen {
				t.Errorf("code = %q", got)
			}
			plain := l.run(l.guest.id, "")
			l.noPatch()
			if s := l.text(`SELECT status || ' ' || error_message FROM patch_runs WHERE id = $1`, plain); s != "failed "+stuckHostMessage {
				t.Errorf("a run without a snapshot is %q", s)
			}
			err := l.guests().ConfirmThawed(l.ctx, l.text(`SELECT id FROM guest_snapshots`), store.AuditEntry{}, l.now)
			if c.answer["thawed"] == false {
				if err != store.ErrNotToConfirm {
					t.Errorf("confirming a guest its node calls frozen: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			l.tick(time.Second)
			l.ok(l.job("snapshot_status"), map[string]any{"state": "ready", "taken_at": l.now, "thawed": nil})
			l.stuckIs("present - 0")
			if n := l.text(`SELECT count(*)::text FROM audit_logs WHERE event = $1`, store.AuditGuestThawConfirmed); n != "1" {
				t.Errorf("audited %s times", n)
			}
		})
	}
}

func TestSnapshotOfADeletedHostAndNodeIsClosed(t *testing.T) {
	l := newStepLab(t)
	l.alertsTo("guest_snapshot_overdue")
	l.patchedOnce("failed")
	hosts := store.NewHostsStore(l.d)
	if err := hosts.Delete(l.ctx, l.guest.id); err != nil {
		t.Fatal(err)
	}
	l.tick(0)
	if s := l.text(`SELECT state FROM guest_snapshots`); s != "present" {
		t.Errorf("with its node still here: %s", s)
	}
	if err := hosts.Delete(l.ctx, l.node.id); err != nil {
		t.Fatal(err)
	}
	l.tick(30 * 24 * time.Hour)
	if s := l.text(`SELECT state FROM guest_snapshots`); s != "missing" {
		t.Errorf("with both gone: %s", s)
	}
	if n := l.sent("guest_snapshot_overdue"); n != 0 {
		t.Errorf("%d alerts", n)
	}
	if s := l.text(`SELECT string_agg(concat_ws(' ', details::jsonb->>'host_name', details::jsonb->>'node_name', (details::jsonb->>'snapshot' <> '')::text), ',') FROM audit_logs WHERE event = $1`, store.AuditGuestSnapshotClosed); s != "db-01 pve1 true" {
		t.Errorf("audited %q", s)
	}
}

func TestNoSnapshotIsDeletedWhileItsGuestMayBeStuck(t *testing.T) {
	person := func(l *stepLab) {
		if _, err := l.guests().Remove(l.ctx, l.text(`SELECT id FROM guest_snapshots`), store.AuditEntry{}, l.now); err != store.ErrSnapshotInUse {
			l.t.Errorf("a person's delete: %v", err)
		}
		l.tick(time.Second)
	}
	for state, set := range map[string]string{
		"locked, one answer": `stuck_code = 'guest_locked', stuck_answers = 1, stuck_at = $1, ask_at = $1`,
		"paused":             `stuck_code = 'guest_paused', stuck_answers = 2, stuck_at = $1, ask_at = $1`,
		"task hanging":       `stuck_code = 'task_hanging', stuck_answers = 2, stuck_at = $1, ask_at = $1`,
		"frozen":             `stuck_code = 'guest_frozen', stuck_answers = 2, stuck_at = $1, ask_at = $1, thaw_needed = true`,
		"thaw not known":     `thaw_needed = true, delete_after = $1`,
		"not asked yet":      `ask_at = $1`,
	} {
		for way, remove := range map[string]func(l *stepLab){
			"by a person":    person,
			"when it is due": func(l *stepLab) { l.tick(4 * 24 * time.Hour) },
			"by the next run": func(l *stepLab) {
				l.run(l.guest.id, continueAction)
				l.tick(0)
				if p := l.guest.next(); p != nil && p["type"] == "guest_proof" {
					want := []string{"read_proof"}
					if l.text(`SELECT ask_at::text FROM guest_snapshots`) != "" {
						want = append(want, "snapshot_status")
					}
					l.ok(l.jobs(want...)["read_proof"], map[string]any{"proof": p["proof"]})
					l.tick(time.Second)
					l.ok(l.job("check"), map[string]any{"ready": true})
					l.tick(time.Second)
				}
			},
			"by the clean-up after a run": func(l *stepLab) {
				l.exec(`UPDATE guest_snapshots SET healthy = NULL, delete_after = $1`, l.now.Add(24*time.Hour))
				if _, err := l.d.Queries.ReleaseUnusedRunSnapshot(l.ctx, db.ReleaseUnusedRunSnapshotParams{PatchRunID: ptrText(l.text(`SELECT patch_run_id FROM guest_snapshots`)), Now: tz(l.now)}); err != nil {
					l.t.Fatal(err)
				}
				l.tick(time.Second)
			},
		} {
			t.Run(state+" "+way, func(t *testing.T) {
				l := newStepLab(t)
				l.patchedOnce("completed")
				if strings.Contains(set, "$1") {
					l.exec(`UPDATE guest_snapshots SET `+set, l.now)
				}
				remove(l)
				for m := l.node.next(); m != nil; m = l.node.next() {
					if m["op"] == "snapshot_delete" {
						t.Fatal("the node was told to delete the snapshot")
					}
				}
				if n := l.text(`SELECT count(*)::text FROM guest_jobs WHERE op = 'snapshot_delete'`); n != "0" {
					t.Errorf("%s deletes queued", n)
				}
				if s := l.text(`SELECT state FROM guest_snapshots ORDER BY created_at LIMIT 1`); s != "present" {
					t.Errorf("snapshot is %s", s)
				}
				l.noPatch()
			})
		}
	}
}

func ptrText(s string) *string { return &s }

func TestOnlyAThawEndsAFrozenGuest(t *testing.T) {
	for name, answer := range map[string]func(l *stepLab, job map[string]any){
		"ready": func(l *stepLab, job map[string]any) {
			l.ok(job, map[string]any{"state": "ready", "taken_at": l.now, "thawed": nil})
		},
		"absent":   func(l *stepLab, job map[string]any) { l.ok(job, map[string]any{"state": "absent", "thawed": nil}) },
		"failed":   func(l *stepLab, job map[string]any) { l.ok(job, map[string]any{"state": "failed", "thawed": nil}) },
		"creating": func(l *stepLab, job map[string]any) { l.ok(job, map[string]any{"state": "creating", "thawed": nil}) },
		"locked meanwhile": func(l *stepLab, job map[string]any) {
			l.ok(job, map[string]any{"state": "ready", "taken_at": l.now, "problem": hypervisor.GuestLocked, "thawed": nil})
			l.tick(11 * time.Minute)
			l.ok(l.job("snapshot_status"), map[string]any{"state": "ready", "taken_at": l.now, "thawed": nil})
		},
		"identity changed": func(l *stepLab, job map[string]any) { l.refuse(job, hypervisor.IdentityChanged) },
		"not here":         func(l *stepLab, job map[string]any) { l.refuse(job, hypervisor.GuestNotHere) },
	} {
		for _, state := range []string{"creating", "present"} {
			t.Run(name+" "+state, func(t *testing.T) {
				l := newStepLab(t)
				l.run(l.guest.id, blockAction)
				l.refuse(l.toCreate(), hypervisor.GuestFrozen)
				l.exec(`UPDATE guest_snapshots SET state = $1, taken_at = created_at, ref = name, ask_at = CASE WHEN $1 = 'present' THEN next_attempt_at END`, state)
				l.tick(11 * time.Minute)
				answer(l, l.job("snapshot_status"))
				if n, stops := l.stuckNow(); n != 1 || !stops {
					t.Errorf("%d alerts, stops %v", n, stops)
				}
			})
		}
	}
}

func TestRunStepsLostCreateOfAGuestThatCannotFreeze(t *testing.T) {
	type values = map[string]any
	off, on, missing := values{"can_freeze": false}, values{"can_freeze": true}, values{}
	for name, c := range map[string]struct {
		check, status values
		answer        values
		change        string
		frozen        bool
	}{
		"off and off, taken":      {off, off, values{"state": "ready", "thawed": nil}, "", false},
		"off and off, failed":     {off, off, values{"state": "failed", "thawed": nil}, "", false},
		"off and off, absent":     {off, off, values{"state": "absent", "thawed": nil}, "", false},
		"missing after, absent":   {off, missing, values{"state": "absent", "thawed": nil}, "", true},
		"off and on":              {off, on, values{"state": "ready", "thawed": nil}, "", true},
		"on and off":              {on, off, values{"state": "ready", "thawed": nil}, "", true},
		"missing before":          {missing, off, values{"state": "ready", "thawed": nil}, "", true},
		"missing after":           {off, missing, values{"state": "ready", "thawed": nil}, "", true},
		"still frozen":            {off, off, values{"state": "ready", "thawed": false}, "", true},
		"unknown problem":         {off, off, values{"state": "ready", "thawed": nil, "problem": "something_new"}, "", true},
		"unknown problem, thawed": {on, on, values{"state": "ready", "thawed": true, "problem": "something_new"}, "", false},
		"was frozen before":       {off, off, values{"state": "ready", "thawed": nil}, `UPDATE guest_snapshots SET thaw_needed = true`, true},
		"on, thawed":              {on, on, values{"state": "ready", "thawed": true}, "", false},
		"check of another run":    {off, off, values{"state": "ready", "thawed": nil}, `UPDATE guest_jobs SET patch_run_id = NULL WHERE op = 'check'`, true},
		"check on another node":   {off, off, values{"state": "ready", "thawed": nil}, `UPDATE guest_jobs SET node_host_id = host_id WHERE op = 'check'`, true},
		"older agent, not taken":  {missing, missing, values{"state": "absent"}, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			l := newStepLab(t)
			id := l.run(l.guest.id, blockAction)
			l.prove()
			l.tick(time.Second)
			c.answer["taken_at"] = l.now
			check := values{"ready": true}
			for k, v := range c.check {
				check[k] = v
			}
			for k, v := range c.status {
				c.answer[k] = v
			}
			l.ok(l.job("check"), check)
			if strings.Contains(c.change, "guest_jobs") {
				l.stepDone(c.change)
			}
			l.tick(time.Second)
			create := l.job("snapshot_create")
			if strings.Contains(c.change, "guest_snapshots") {
				l.exec(c.change)
			}
			l.refuse(create, hypervisor.SnapshotTimeout)
			l.tick(time.Second)
			l.ok(l.job("snapshot_status"), c.answer)
			l.tick(time.Second)
			if _, stops := l.stuckNow(); stops != c.frozen {
				t.Errorf("stops %v, want %v", stops, c.frozen)
			}
			if !c.frozen && c.answer["state"] == "ready" {
				l.patched(id)
				return
			}
			l.noPatch()
			want := hypervisor.SnapshotTimeout
			if c.frozen {
				want = hypervisor.GuestFrozen
			}
			if got := l.code(id); got != want {
				t.Errorf("code = %q, want %q", got, want)
			}
		})
	}
}

// stepDone ends the first step on its own and then runs sql, before the snapshot step reads the check.
func (l *stepLab) stepDone(sql string) {
	l.t.Helper()
	l.exec(`UPDATE patch_run_steps SET status = 'succeeded', finished_at = NOW() WHERE kind = 'guest_check'`)
	l.exec(sql)
}

func TestTheSnapshotSweepVisitsEachContextOnce(t *testing.T) {
	const a, b = "a.example.test", "b.example.test"
	entries := []*hostctx.Entry{{ID: "ca", Host: a, DatabaseURL: "postgresql://u:p@127.0.0.1:1/a"}, {ID: "cb", Host: b, DatabaseURL: "postgresql://u:p@127.0.0.1:1/b"}}
	for name, tc := range map[string]struct {
		pools func(t *testing.T, dbs map[string]*database.DB) *hostctx.PoolCache
		all   bool
	}{
		"plain": {func(*testing.T, map[string]*database.DB) *hostctx.PoolCache { return nil }, false},
		"cloud": {func(t *testing.T, dbs map[string]*database.DB) *hostctx.PoolCache {
			setMultiContext(t, true)
			return hostctxtest.PoolCache(hostctxtest.Registry(t, entries...), dbs)
		}, true},
		"own workspaces": {func(t *testing.T, dbs map[string]*database.DB) *hostctx.PoolCache {
			return hostctxtest.Workspaces(t, dbs, nil, workspaceEntry("a", a), workspaceEntry("b", b)).Pools()
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			dbs := map[string]*database.DB{"": pgtest.OpenEmpty(t), a: pgtest.OpenEmpty(t), b: pgtest.OpenEmpty(t)}
			for host, d := range dbs {
				for _, sql := range []string{
					`INSERT INTO install_state (id, setup_completed_at) VALUES (1, NOW()) ON CONFLICT DO NOTHING`,
					`CREATE TABLE visits (n INT)`,
					`CREATE FUNCTION visited() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO visits VALUES (1); RETURN NULL; END $$`,
					`CREATE TRIGGER visited AFTER UPDATE ON guest_snapshots FOR EACH STATEMENT EXECUTE FUNCTION visited()`,
				} {
					if _, err := d.Exec(t.Context(), sql); err != nil {
						t.Fatalf("%q: %v", host, err)
					}
				}
			}
			reg := agentregistry.New()
			h := NewRunStepsHandler(dbs[""], tc.pools(t, dbs), reg, nil, nil, slog.New(slog.DiscardHandler))
			if err := h.ProcessTask(t.Context(), asynq.NewTask(TypeAdvanceRunSteps, nil)); err != nil {
				t.Fatal(err)
			}
			for host, d := range dbs {
				var n, want int
				if err := d.RawQueryRow(t.Context(), `SELECT count(*) FROM visits`).Scan(&n); err != nil {
					t.Fatal(err)
				}
				if host == "" || tc.all {
					want = 1
				}
				if n != want {
					t.Errorf("%q was visited %d times, want %d", host, n, want)
				}
			}
		})
	}
}

func TestASnapshotStaysInItsOwnWorkspace(t *testing.T) {
	const a, b = "a.example.test", "b.example.test"
	dbs := map[string]*database.DB{"": pgtest.OpenEmpty(t), a: pgtest.OpenEmpty(t), b: pgtest.OpenEmpty(t)}
	for _, d := range dbs {
		if _, err := d.Exec(t.Context(), `INSERT INTO install_state (id, setup_completed_at) VALUES (1, NOW()) ON CONFLICT DO NOTHING`); err != nil {
			t.Fatal(err)
		}
	}
	ws := hostctxtest.Workspaces(t, dbs, nil, workspaceEntry("a", a), workspaceEntry("b", b))
	l := (&stepLab{t: t, d: dbs[a], main: dbs[""], address: a, pools: ws.Pools()}).open()

	// Main and b know hosts with the same IDs and have a question for that node, so work in the wrong context would show.
	others := map[string]*database.DB{"main": dbs[""], "b": dbs[b]}
	for name, d := range others {
		for _, host := range []*stepAgent{l.node, l.guest} {
			if err := store.NewHostsStore(d).Create(hostctx.WithDB(t.Context(), d), &models.Host{ID: host.id, FriendlyName: name, OSType: "debian", OSVersion: "13", Status: "active", ApiID: host.id, ApiKey: host.id}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := d.Exec(t.Context(), `INSERT INTO guest_jobs (id, node_host_id, host_id, op, request, status, deadline_at, created_at)
			VALUES ('other', $1, $2, 'check', '{"type": "guest_job", "op": "other"}', 'queued', $3, $4)`, l.node.id, l.guest.id, l.now.Add(365*24*time.Hour), l.now.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	state := func(d *database.DB) (s string) {
		t.Helper()
		if err := d.RawQueryRow(t.Context(), `SELECT concat_ws(' ', (SELECT count(*) FROM patch_runs), (SELECT count(*) FROM patch_run_steps), (SELECT count(*) FROM guest_snapshots), (SELECT count(*) FROM hypervisors),
			(SELECT count(*) FROM hypervisor_guests), (SELECT count(*) FROM host_hypervisor_links), (SELECT count(*) FROM audit_logs), (SELECT count(*) FROM alerts),
			(SELECT string_agg(to_jsonb(j)::text, ' ') FROM guest_jobs j), (SELECT string_agg(to_jsonb(h)::text, ' ' ORDER BY h.id) FROM hosts h))`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := map[string]string{}
	for name, d := range others {
		before[name] = state(d)
	}
	l.snapshotFromStartToEnd()
	for name, d := range others {
		if after := state(d); after != before[name] {
			t.Errorf("%s changed:\n%s\n%s", name, before[name], after)
		}
	}
}

func TestRunStepsOnAHypervisorThatIsTooOld(t *testing.T) {
	for _, action := range []string{blockAction, continueAction} {
		for op, refuse := range map[string]func(l *stepLab){
			"check": func(l *stepLab) {
				l.prove()
				l.tick(time.Second)
				l.ok(l.job("check"), map[string]any{"ready": false, "code": hypervisor.HypervisorTooOld})
			},
			"create": func(l *stepLab) { l.refuse(l.toCreate(), hypervisor.HypervisorTooOld) },
		} {
			t.Run(op+" "+strings.Split(action, `"`)[11], func(t *testing.T) {
				l := newStepLab(t)
				id := l.run(l.guest.id, action)
				refuse(l)
				l.tick(time.Second)
				if c := l.code(id); c != hypervisor.HypervisorTooOld {
					t.Errorf("code = %q", c)
				}
				if m := l.node.next(); m != nil {
					t.Errorf("the node was asked again: %v", m)
				}
				if action == continueAction {
					l.patched(id)
				} else {
					l.noPatch()
				}
			})
		}
	}
}

func TestADeleteByAPersonIsTriedAgainWhenItFails(t *testing.T) {
	for name, due := range map[string]time.Duration{"before its time": 3 * 24 * time.Hour, "long due": -48 * time.Hour} {
		t.Run(name, func(t *testing.T) {
			l := newStepLab(t)
			l.patchedOnce("completed")
			l.exec(`UPDATE guest_snapshots SET delete_after = $1, next_attempt_at = $2`, l.now.Add(due), l.now.Add(time.Hour))
			if _, err := l.guests().Remove(l.ctx, l.text(`SELECT id FROM guest_snapshots`), store.AuditEntry{}, l.now); err != nil {
				t.Fatal(err)
			}
			if late := l.text(`SELECT (delete_after > $1)::text FROM guest_snapshots`, l.now.Add(min(due, 0))); late != "false" {
				t.Error("the snapshot counts as due later than before")
			}
			for _, wait := range []time.Duration{5 * time.Minute, 15 * time.Minute} {
				l.tick(time.Second)
				l.refuse(l.job("snapshot_delete"), hypervisor.SnapshotTimeout)
				l.tick(time.Second)
				l.ok(l.job("snapshot_status"), map[string]any{"state": "deleting", "taken_at": l.now, "problem": nil})
				l.tick(wait - 10*time.Second)
				l.quiet()
				l.tick(10 * time.Second)
			}
			l.ok(l.job("snapshot_delete"), map[string]any{"deleted": true})
			if s := l.text(`SELECT state FROM guest_snapshots`); s != "deleted" {
				t.Errorf("snapshot is %s", s)
			}
		})
	}
}

func TestTheHealthCheckDoesNotPutOffADelete(t *testing.T) {
	for name, deleted := range map[string]bool{"deleted by a person": true, "not deleted": false} {
		t.Run(name, func(t *testing.T) {
			l := newStepLab(t)
			id := l.run(l.guest.id, blockAction)
			l.created(l.toCreate())
			l.tick(time.Second)
			l.patched(id)
			l.finish(id, "completed")
			l.exec(`UPDATE hosts SET last_full_report_at = NULL WHERE id = $1`, l.guest.id)
			l.tick(time.Second)
			if deleted {
				if _, err := l.guests().Remove(l.ctx, l.text(`SELECT id FROM guest_snapshots`), store.AuditEntry{}, l.now); err != nil {
					t.Fatal(err)
				}
				l.tick(time.Second)
				l.refuse(l.job("snapshot_delete"), hypervisor.SnapshotTimeout)
				l.tick(time.Second)
				l.ok(l.job("snapshot_status"), map[string]any{"state": "ready", "taken_at": l.now, "problem": nil})
				l.exec(`UPDATE guest_snapshots SET next_attempt_at = $1`, l.now.Add(40*time.Minute))
			}
			l.tick(31 * time.Minute)
			if h := l.text(`SELECT healthy::text FROM guest_snapshots`); h != "false" {
				t.Fatalf("healthy = %q", h)
			}
			if due := l.text(`SELECT (delete_after <= $1)::text FROM guest_snapshots`, l.now); (due == "true") != deleted {
				t.Errorf("the snapshot is due: %s", due)
			}
			l.tick(10 * time.Minute)
			if deleted {
				l.ok(l.job("snapshot_delete"), map[string]any{"deleted": true})
			}
			l.quiet()
		})
	}
}

func TestRunStepsSendNoPatchWithoutTheCredential(t *testing.T) {
	l := newStepLab(t)
	l.exec(`INSERT INTO users (id, username, email, role, is_active, updated_at) VALUES ('owner', 'owner', 'o@example.com', 'patcher', true, NOW())`)
	l.exec(`INSERT INTO role_permissions (id, role, can_manage_patching, updated_at) VALUES ('patcher', 'patcher', true, NOW())`)
	l.exec(`INSERT INTO auto_enrollment_tokens (id, token_name, token_key, token_secret, created_by_user_id, is_active, allowed_ip_ranges, metadata, scopes, updated_at)
		VALUES ('key', 'nightly', 'k', 's', 'owner', true, '{}', '{"integration_type":"api"}', '{"patching":["run"]}', NOW())`)
	id := l.run(l.guest.id, blockAction)
	l.exec(`UPDATE patch_runs SET api_credential_id = 'key', api_credential_name = 'nightly' WHERE id = $1`, id)
	job := l.toCreate()
	l.exec(`UPDATE role_permissions SET can_manage_patching = false WHERE role = 'patcher'`)
	l.created(job)
	l.tick(time.Second)
	l.noPatch()
	if got := l.text(`SELECT status || ': ' || error_message FROM patch_runs WHERE id = $1`, id); got != `cancelled: The API key "nightly" has an owner whose role no longer has the permission Manage Patching, so this run did not start` {
		t.Errorf("the run: %s", got)
	}
}
