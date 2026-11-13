package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"
	"github.com/hibiken/asynq"
)

func connectRecordingAgent(t *testing.T, reg *agentregistry.Registry, apiID, scope string) <-chan map[string]any {
	t.Helper()
	got := make(chan map[string]any, 16)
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
				m := map[string]any{}
				_ = json.Unmarshal(data, &m)
				got <- m
			}
		}()
	}))
	t.Cleanup(srv.Close)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	reg.Register(apiID, false, scope)
	reg.SetConnection(apiID, conn)
	return got
}

func received(ch <-chan map[string]any) []map[string]any {
	var out []map[string]any
	deadline := time.After(300 * time.Millisecond)
	for {
		select {
		case m := <-ch:
			out = append(out, m)
		case <-deadline:
			return out
		}
	}
}

type applyFixture struct {
	t   *testing.T
	d   *database.DB
	h   *HostsHandler
	reg *agentregistry.Registry
	ctx context.Context
}

func newApplyFixture(t *testing.T, d *database.DB, dbp database.DBProvider) *applyFixture {
	reg := agentregistry.New()
	h := &HostsHandler{hosts: store.NewHostsStore(dbp), pendingConfig: store.NewPendingConfigStore(dbp), registry: reg, db: dbp}
	h.WithPolicies(store.NewPoliciesStore(dbp)).WithAudit(store.NewAuditLogsStore(dbp))
	return &applyFixture{t: t, d: d, h: h, reg: reg, ctx: hostctx.WithDB(context.Background(), d)}
}

func (f *applyFixture) host(id string) {
	f.t.Helper()
	if _, err := f.d.Exec(context.Background(), `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), 'api-' || $1, $1)`, id); err != nil {
		f.t.Fatal(err)
	}
}

func (f *applyFixture) pend(id string, fields store.PendingConfigFields) {
	f.t.Helper()
	if err := f.h.pendingConfig.SetPendingConfig(f.ctx, id, fields); err != nil {
		f.t.Fatal(err)
	}
}

func (f *applyFixture) count(sql string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.d.RawQueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *applyFixture) post(fn http.HandlerFunc, body string, params ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	rc := chi.NewRouteContext()
	for i := 0; i+1 < len(params); i += 2 {
		rc.URLParams.Add(params[i], params[i+1])
	}
	req = req.WithContext(context.WithValue(f.ctx, chi.RouteCtxKey, rc))
	rec := httptest.NewRecorder()
	fn(rec, req)
	return rec
}

func TestBulkApplySendsToConnectedAgentsAndQueuesTheRest(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	f := newApplyFixture(t, d, d)
	on := true
	for _, id := range []string{"online", "offline", "clean"} {
		f.host(id)
	}
	f.pend("online", store.PendingConfigFields{DockerEnabled: &on})
	f.pend("offline", store.PendingConfigFields{DockerEnabled: &on})
	msgs := connectRecordingAgent(t, f.reg, "api-online", "")
	rec := f.post(f.h.BulkApplyPending, `{"host_ids":["online","offline","clean","missing"]}`)
	var res BulkApplyResult
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &res) != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if res.Sent != 1 || res.Queued != 1 || res.NothingPending != 2 || res.Failed != 0 || res.HostIDs[applyQueued][0] != "offline" {
		t.Errorf("result %+v", res)
	}
	if got := received(msgs); len(got) != 1 || got[0]["type"] != "apply_config" {
		t.Errorf("online agent got %v", got)
	}
	if f.count(`SELECT count(*) FROM host_pending_config WHERE host_id = 'online'`) != 0 || f.count(`SELECT count(*) FROM hosts WHERE id = 'online' AND docker_enabled`) != 1 {
		t.Error("the sent config was not applied to the host")
	}
	if f.count(`SELECT count(*) FROM host_pending_config WHERE host_id = 'offline' AND apply_requested_at IS NOT NULL`) != 1 {
		t.Error("the offline host's config was not marked for its next check-in")
	}
	if n := f.count(`SELECT count(*) FROM audit_logs WHERE event = 'pending_config_bulk_applied'`); n != 1 {
		t.Errorf("audit rows %d", n)
	}
	if rec := f.post(f.h.BulkApplyPending, `{"host_ids":[]}`); rec.Code != http.StatusBadRequest {
		t.Errorf("empty list: %d", rec.Code)
	}
	big := make([]string, maxBulkApplyHosts+1)
	for i := range big {
		big[i] = "h"
	}
	b, _ := json.Marshal(map[string]any{"host_ids": big})
	if rec := f.post(f.h.BulkApplyPending, string(b)); rec.Code != http.StatusBadRequest {
		t.Errorf("over the cap: %d", rec.Code)
	}
}

func TestAnOfflineHostGetsWhatWasAppliedOnceWhenItReconnects(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	f := newApplyFixture(t, d, d)
	f.host("h")
	on := true
	f.pend("h", store.PendingConfigFields{DockerEnabled: &on})
	rec := f.post(f.h.ApplyPendingConfig, "", "hostId", "h")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"delivery":"queued_for_next_check_in"`) {
		t.Fatalf("apply for an offline host: %d %s", rec.Code, rec.Body.String())
	}
	f.pend("h", store.PendingConfigFields{ComplianceEnabled: &on})
	if f.count(`SELECT count(*) FROM host_pending_config WHERE apply_requested_at IS NOT NULL`) != 1 {
		t.Fatal("a change after Apply must not cancel it")
	}
	msgs := connectRecordingAgent(t, f.reg, "api-h", "")
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() { f.h.DeliverOnReconnect(f.ctx, "api-h") })
	}
	wg.Wait()
	f.h.DeliverOnReconnect(f.ctx, "api-h")
	got := received(msgs)
	if len(got) != 1 {
		t.Fatalf("messages on reconnect: %v", got)
	}
	cfg, _ := got[0]["config"].(map[string]any)
	comp, _ := cfg["compliance"].(map[string]any)
	if cfg["docker"] != true || comp["enabled"] != false {
		t.Errorf("exactly what was applied, not the later change: %v", got[0])
	}
	if f.count(`SELECT count(*) FROM hosts WHERE docker_enabled AND NOT compliance_enabled`) != 1 {
		t.Error("the host must have what was applied")
	}
	if f.count(`SELECT count(*) FROM host_pending_config WHERE compliance_enabled AND docker_enabled IS NULL AND apply_requested_at IS NULL AND apply_snapshot IS NULL`) != 1 {
		t.Error("the later change stays pending for its own Apply")
	}
	if n := f.count(`SELECT count(*) FROM audit_logs WHERE event = 'pending_config_delivered' AND details LIKE '%apply_requested_at%'`); n != 1 {
		t.Errorf("reconnect delivery audit rows %d", n)
	}
	rec = f.post(f.h.ApplyPendingConfig, "", "hostId", "h")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"delivery":"sent"`) {
		t.Errorf("the later change, applied while connected: %d %s", rec.Code, rec.Body.String())
	}
}

func TestALostDeliveryIsMarkedAndRepairedOnReconnect(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	f := newApplyFixture(t, d, d)
	f.host("h")
	on := true
	f.pend("h", store.PendingConfigFields{DockerEnabled: &on})
	f.reg.Register("api-h", false, "")
	for _, sql := range []string{
		`CREATE FUNCTION fail_requeue() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'injected'; END $$ LANGUAGE plpgsql`,
		`CREATE TRIGGER fail_requeue BEFORE INSERT ON host_pending_config FOR EACH ROW EXECUTE FUNCTION fail_requeue()`,
	} {
		if _, err := d.Exec(context.Background(), sql); err != nil {
			t.Fatal(err)
		}
	}
	rec := f.post(f.h.ApplyPendingConfig, "", "hostId", "h")
	if _, err := d.Exec(context.Background(), `DROP TRIGGER fail_requeue ON host_pending_config`); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if body := f.post(f.h.GetIntegrations, "", "hostId", "h").Body.String(); !strings.Contains(body, `"needs_reapply":true`) {
		t.Fatalf("GET integrations: %s", body)
	}
	msgs := connectRecordingAgent(t, f.reg, "api-h", "")
	f.h.DeliverOnReconnect(f.ctx, "api-h")
	got := received(msgs)
	if len(got) != 1 {
		t.Fatalf("repair on reconnect: %v", got)
	}
	if cfg, _ := got[0]["config"].(map[string]any); cfg["docker"] != true {
		t.Errorf("the host's settings are resent: %v", got[0])
	}
	if f.count(`SELECT count(*) FROM hosts WHERE integrations_reapply_at IS NOT NULL`) != 0 {
		t.Error("the mark stays after the repair")
	}
}

func TestDeliveryNeverSendsWhatPolicyYAMLForbids(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	f := newApplyFixture(t, d, d)
	f.host("h")
	if _, err := d.Exec(context.Background(), `UPDATE hosts SET docker_enabled = true, agent_permissions = '{"allow_docker_socket": false, "allow_compliance": false}'`); err != nil {
		t.Fatal(err)
	}
	on := true
	f.pend("h", store.PendingConfigFields{ComplianceEnabled: &on, ComplianceOpenscapEnabled: &on})
	msgs := connectRecordingAgent(t, f.reg, "api-h", "")
	if rec := f.post(f.h.ApplyPendingConfig, "", "hostId", "h"); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	got := received(msgs)
	if len(got) != 1 {
		t.Fatalf("messages %v", got)
	}
	cfg, _ := got[0]["config"].(map[string]any)
	comp, _ := cfg["compliance"].(map[string]any)
	if cfg["docker"] != false || comp["enabled"] != false || comp["openscap_enabled"] != false {
		t.Errorf("sent what policy.yaml forbids: %v", got[0])
	}
	if f.count(`SELECT count(*) FROM hosts WHERE docker_enabled OR compliance_enabled`) != 0 {
		t.Error("the host kept a forbidden integration on")
	}
}

func TestAFailedSendQueuesTheConfigForTheNextConnect(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	f := newApplyFixture(t, d, d)
	f.host("h")
	on := true
	f.pend("h", store.PendingConfigFields{DockerEnabled: &on})
	f.reg.Register("api-h", false, "")
	rec := f.post(f.h.ApplyPendingConfig, "", "hostId", "h")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("send to a connection that cannot take it: %d %s", rec.Code, rec.Body.String())
	}
	if f.count(`SELECT count(*) FROM host_pending_config WHERE apply_snapshot ->> 'docker_enabled' = 'true' AND apply_requested_at IS NOT NULL`) != 1 {
		t.Fatal("the config was not queued again")
	}
	msgs := connectRecordingAgent(t, f.reg, "api-h", "")
	f.h.DeliverOnReconnect(f.ctx, "api-h")
	if got := received(msgs); len(got) != 1 {
		t.Errorf("redelivery on the next connect: %v", got)
	}
}

type taskCapture struct {
	mu    sync.Mutex
	tasks []*asynq.Task
}

func (c *taskCapture) EnqueueContext(_ context.Context, t *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tasks = append(c.tasks, t)
	return &asynq.TaskInfo{}, nil
}

func (c *taskCapture) run(t *testing.T, f *applyFixture) {
	t.Helper()
	for _, task := range c.tasks {
		var p queue.PendingApplyPayload
		if err := json.Unmarshal(task.Payload(), &p); err != nil {
			t.Fatal(err)
		}
		if err := f.h.RunPendingApply(f.ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	c.tasks = nil
}

func TestPolicyApplyPendingCoversTheHostsItWins(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	f := newApplyFixture(t, d, d)
	q := &taskCapture{}
	f.h.WithApplyQueue(q)
	on := true
	for _, id := range []string{"a", "b", "c", "loose"} {
		f.host(id)
		f.pend(id, store.PendingConfigFields{DockerEnabled: &on})
	}
	if _, err := d.Exec(context.Background(), `INSERT INTO policies (id, name, priority, settings) VALUES ('p', 'P', 10, '{"version":1}'), ('q', 'Q', 20, '{"version":1}');
		INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'g', NOW());
		INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m1', 'b', 'g'), ('m2', 'c', 'g');
		INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('p', 'host', 'a'), ('p', 'group', 'g'), ('q', 'host', 'c')`); err != nil {
		t.Fatal(err)
	}
	rec := f.post(f.h.PolicyApplyPending, "", "policyId", "p")
	var resp struct {
		JobID string `json:"job_id"`
		Hosts int    `json:"hosts"`
	}
	if rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || resp.Hosts != 2 || resp.JobID == "" || len(q.tasks) != 1 {
		t.Fatalf("policy apply: %d %s", rec.Code, rec.Body.String())
	}
	var p queue.PendingApplyPayload
	_ = json.Unmarshal(q.tasks[0].Payload(), &p)
	if p.Host != "" || p.JobID != resp.JobID {
		t.Errorf("task payload %+v", p)
	}
	q.run(t, f)
	var meta []byte
	if err := d.RawQueryRow(context.Background(), `SELECT details FROM audit_logs WHERE event = 'pending_config_bulk_applied'`).Scan(&meta); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(meta), `"queued_for_next_check_in": 2`) && !strings.Contains(string(meta), `"queued_for_next_check_in":2`) || !strings.Contains(string(meta), resp.JobID) {
		t.Errorf("audit %s", meta)
	}
	rec = f.post(f.h.PolicyApplyPending, "", "policyId", "policy-default")
	if rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || resp.Hosts != 1 {
		t.Errorf("the default policy covers only the host no other policy wins: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.post(f.h.PolicyApplyPending, "", "policyId", "missing"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown policy: %d", rec.Code)
	}
}

func TestBulkAuditListsHostsAndFailsWhenAnyFailed(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	f := newApplyFixture(t, d, d)
	on := true
	f.host("ok")
	f.host("broken")
	f.pend("ok", store.PendingConfigFields{DockerEnabled: &on})
	f.pend("broken", store.PendingConfigFields{DockerEnabled: &on})
	f.reg.Register("api-broken", false, "")
	f.post(f.h.BulkApplyPending, `{"host_ids":["ok","broken"]}`)
	var success bool
	var meta []byte
	if err := d.RawQueryRow(context.Background(), `SELECT success, details FROM audit_logs WHERE event = 'pending_config_bulk_applied'`).Scan(&success, &meta); err != nil {
		t.Fatal(err)
	}
	if success || !strings.Contains(string(meta), `"broken"`) || !strings.Contains(string(meta), `"ok"`) {
		t.Errorf("success %v, metadata %s", success, meta)
	}
}

func TestReconnectDeliveryStaysInItsContext(t *testing.T) {
	d1, d2 := pgtest.OpenEmpty(t), pgtest.OpenEmpty(t)
	f := newApplyFixture(t, d2, &hostctx.DBResolver{Default: d1})
	f.ctx = hostctx.WithEntry(hostctx.WithDB(context.Background(), d2), &hostctx.Entry{Host: "b.example.com"})
	f.host("h")
	on := true
	f.pend("h", store.PendingConfigFields{DockerEnabled: &on})
	if _, err := d2.Exec(context.Background(), `UPDATE host_pending_config SET apply_requested_at = NOW()`); err != nil {
		t.Fatal(err)
	}
	msgs := connectRecordingAgent(t, f.reg, "api-h", "a.example.com")
	f.h.DeliverOnReconnect(f.ctx, "api-h")
	if got := received(msgs); len(got) != 0 {
		t.Fatalf("an agent connected to another context got %v", got)
	}
	if rec := f.post(f.h.ApplyPendingConfig, "", "hostId", "h"); !strings.Contains(rec.Body.String(), `"delivery":"queued_for_next_check_in"`) {
		t.Errorf("an agent of another context counts as offline: %s", rec.Body.String())
	}
	msgs = connectRecordingAgent(t, f.reg, "api-h", "b.example.com")
	f.h.DeliverOnReconnect(f.ctx, "api-h")
	if got := received(msgs); len(got) != 1 {
		t.Fatalf("messages %v", got)
	}
	var n int
	if err := d2.RawQueryRow(context.Background(), `SELECT count(*) FROM host_pending_config`).Scan(&n); err != nil || n != 0 {
		t.Errorf("pending left in the context: %d %v", n, err)
	}
}

func TestBulkAuditTruncatesCallerIDs(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	f := newApplyFixture(t, d, d)
	long := strings.Repeat("x", 100)
	f.post(f.h.BulkApplyPending, `{"host_ids":["`+long+`"]}`)
	var details string
	if err := d.RawQueryRow(context.Background(), `SELECT details FROM audit_logs WHERE event = 'pending_config_bulk_applied'`).Scan(&details); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(details, long) || !strings.Contains(details, strings.Repeat("x", 60)) {
		t.Errorf("details %s", details)
	}
}

type flakyQueue struct{ calls int }

func (q *flakyQueue) EnqueueContext(context.Context, *asynq.Task, ...asynq.Option) (*asynq.TaskInfo, error) {
	q.calls++
	if q.calls%2 == 0 {
		return nil, context.DeadlineExceeded
	}
	return &asynq.TaskInfo{}, nil
}

func TestAPartlyQueuedPolicyApplySays207(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	f := newApplyFixture(t, d, d)
	f.h.WithApplyQueue(&flakyQueue{})
	if _, err := d.Exec(context.Background(), `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
		SELECT 'h' || i, 'h' || i, 'linux', '1', NOW(), 'h' || i, 'h' || i FROM generate_series(1, 600) i`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(context.Background(), `INSERT INTO host_pending_config (host_id, docker_enabled) SELECT id, true FROM hosts`); err != nil {
		t.Fatal(err)
	}
	rec := f.post(f.h.PolicyApplyPending, "", "policyId", "policy-default")
	var resp struct {
		Tasks    int `json:"tasks"`
		Enqueued int `json:"tasks_enqueued"`
		Hosts    int `json:"hosts_enqueued"`
	}
	if rec.Code != http.StatusMultiStatus || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || resp.Tasks != 2 || resp.Enqueued != 1 || resp.Hosts != 500 {
		t.Errorf("%d %s", rec.Code, rec.Body.String())
	}
	var details string
	var success bool
	if err := d.RawQueryRow(context.Background(), `SELECT details, success FROM audit_logs WHERE event = 'pending_config_apply_requested'`).Scan(&details, &success); err != nil {
		t.Fatal(err)
	}
	if success || !strings.Contains(details, `"dropped_chunks":[2]`) || !strings.Contains(details, `"tasks_enqueued":1`) || !strings.Contains(details, `"tasks":2`) {
		t.Errorf("the request audit: success %v, %s", success, details)
	}
}

func TestDeliveriesOfOneHostAreOrdered(t *testing.T) {
	unlock := lockDelivery("ctx", "h")
	other := lockDelivery("ctx", "other")
	other()
	done := make(chan struct{})
	go func() {
		release := lockDelivery("ctx", "h")
		release()
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("a second delivery of the host ran while the first held it")
	case <-time.After(100 * time.Millisecond):
	}
	unlock()
	<-done
}

func TestADeliveryBlockedInOneContextNeverHoldsUpAnother(t *testing.T) {
	unlock := lockDelivery("a.example.com", "h")
	for _, k := range [][2]string{{"b.example.com", "h"}, {"a.example.com\x00h", ""}, {"a.example.com", "h2"}} {
		done := make(chan struct{})
		go func() {
			lockDelivery(k[0], k[1])()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("a delivery for %q/%q waited on another context's host", k[0], k[1])
		}
	}
	unlock()
	if n := deliveryLocksHeld(); n != 0 {
		t.Errorf("%d delivery locks left after every holder released", n)
	}
	for i := range 10000 {
		lockDelivery("ctx", fmt.Sprintf("host-%d", i))()
	}
	if n := deliveryLocksHeld(); n != 0 {
		t.Errorf("memory grows with hosts seen: %d entries", n)
	}
}

func TestAnAgentThatConnectsWhileApplyIsRecordedStillGetsIt(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	f := newApplyFixture(t, d, d)
	f.host("h")
	on := true
	f.pend("h", store.PendingConfigFields{DockerEnabled: &on})
	var msgs <-chan map[string]any
	beforeApplyRequested = func() {
		msgs = connectRecordingAgent(t, f.reg, "api-h", "")
		f.h.DeliverOnReconnect(f.ctx, "api-h")
	}
	t.Cleanup(func() { beforeApplyRequested = func() {} })
	rec := f.post(f.h.ApplyPendingConfig, "", "hostId", "h")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"delivery":"sent"`) {
		t.Fatalf("an agent connecting right after the Apply was recorded: %d %s", rec.Code, rec.Body.String())
	}
	if got := received(msgs); len(got) != 1 {
		t.Fatalf("the agent gets the config exactly once: %v", got)
	}
	if f.count(`SELECT count(*) FROM host_pending_config`) != 0 || f.count(`SELECT count(*) FROM hosts WHERE docker_enabled`) != 1 {
		t.Error("the Apply is delivered and settled")
	}
}

type recordingApplyQueue struct {
	mu    sync.Mutex
	hosts []string
}

func (q *recordingApplyQueue) EnqueueContext(_ context.Context, t *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	var p queue.PendingApplyPayload
	_ = json.Unmarshal(t.Payload(), &p)
	q.mu.Lock()
	q.hosts = append(q.hosts, p.HostIDs...)
	q.mu.Unlock()
	return &asynq.TaskInfo{}, nil
}

func TestABulkApplyThatRunsOutOfTimeHandsTheRestToTheQueue(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	f := newApplyFixture(t, d, d)
	on := true
	var ids []string
	for i := range 30 {
		id := fmt.Sprintf("h%02d", i)
		f.host(id)
		f.pend(id, store.PendingConfigFields{DockerEnabled: &on})
		ids = append(ids, id)
	}
	q := &recordingApplyQueue{}
	f.h.WithApplyQueue(q)
	saved := bulkApplyBudget
	bulkApplyBudget = time.Nanosecond
	t.Cleanup(func() { bulkApplyBudget = saved })
	b, _ := json.Marshal(map[string]any{"host_ids": ids})
	rec := f.post(f.h.BulkApplyPending, string(b))
	var res BulkApplyResult
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &res) != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if res.Deferred+res.Queued != 30 || res.Deferred == 0 || len(q.hosts) != res.Deferred || len(res.HostIDs[applyDeferred]) != res.Deferred {
		t.Fatalf("hosts past the budget go to the queue: %+v, queued %d", res, len(q.hosts))
	}
	if !strings.Contains(rec.Body.String(), `"deferred":`) || !strings.Contains(rec.Body.String(), `"queued_for_next_check_in":`) {
		t.Errorf("the response keeps its counts and adds deferred: %s", rec.Body.String())
	}
	bulkApplyBudget = saved
	if res, _ := f.h.applyPendingFor(context.Background(), q.hosts, bulkApplyOpts{fromTask: true}); res.Queued != len(q.hosts) || res.Deferred != 0 {
		t.Errorf("the queued task applies them with no budget: %+v", res)
	}
}
