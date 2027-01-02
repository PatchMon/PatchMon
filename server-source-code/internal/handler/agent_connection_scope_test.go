package handler

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/sshproxy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/hibiken/asynq"
)

const otherScope = "other.example.test"

func agentReceived(ch <-chan map[string]any, wait time.Duration) (any, bool) {
	select {
	case m := <-ch:
		return m["type"], true
	case <-time.After(wait):
		return nil, false
	}
}

func requestWithParam(ctx context.Context, method, body, key, value string) *http.Request {
	rc := chi.NewRouteContext()
	rc.URLParams.Add(key, value)
	return httptest.NewRequest(method, "/", strings.NewReader(body)).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc))
}

func insertRunningPatchRun(t *testing.T, d *database.DB, hostID string) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := d.Exec(context.Background(), `INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, updated_at, created_at, started_at)
		VALUES ($1, $2, $1, 'patch_all', 'running', NOW(), NOW(), NOW())`, id, hostID); err != nil {
		t.Fatal(err)
	}
	return id
}

func patchRunStatus(t *testing.T, d *database.DB, id string) string {
	t.Helper()
	var status string
	if err := d.RawQueryRow(context.Background(), `SELECT status FROM patch_runs WHERE id = $1`, id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	return status
}

func TestRemediateRuleNeedsTheAgentInThisScope(t *testing.T) {
	d := pgtest.Open(t)
	reg := agentregistry.New()
	h := NewComplianceHandler(store.NewComplianceStore(d), store.NewHostsStore(d), reg, nil, nil, nil, "", nil, nil)
	ctx := hostctx.WithDB(context.Background(), d)
	remediate := func(hostID string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.RemediateRule(rec, requestWithParam(ctx, http.MethodPost, `{"rule_id":"rule_x"}`, "hostId", hostID))
		return rec
	}

	here, elsewhere := insertBulkTestHost(t, d, "apt"), insertBulkTestHost(t, d, "apt")
	hereAgent := connectRecordingAgent(t, reg, here, "")
	elsewhereAgent := connectRecordingAgent(t, reg, elsewhere, otherScope)

	if rec := remediate(here); rec.Code != http.StatusOK {
		t.Fatalf("agent in this scope: %d %s", rec.Code, rec.Body.String())
	}
	if msg, ok := agentReceived(hereAgent, 2*time.Second); !ok || msg != "remediate_rule" {
		t.Fatalf("agent in this scope got %v", msg)
	}
	rec := remediate(elsewhere)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "Agent is not connected") {
		t.Fatalf("agent connected under another scope: %d %s", rec.Code, rec.Body.String())
	}
	if msg, ok := agentReceived(elsewhereAgent, 200*time.Millisecond); ok {
		t.Fatalf("agent connected under another scope was sent %v", msg)
	}
}

func TestStopRunSignalsOnlyTheAgentInThisScope(t *testing.T) {
	d := pgtest.Open(t)
	reg := agentregistry.New()
	h := NewPatchingHandler(store.NewPatchRunsStore(d), store.NewPatchPoliciesStore(d), store.NewPatchPolicyAssignmentsStore(d), store.NewPatchPolicyExclusionsStore(d),
		store.NewHostsStore(d), store.NewSettingsStore(d), &config.Config{}, nil, nil, nil, slog.Default())
	h.SetStreamDependencies(nil, reg)
	ctx := hostctx.WithDB(context.Background(), d)
	stop := func(runID string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		h.StopRun(rec, requestWithParam(ctx, http.MethodPost, "", "id", runID))
		if rec.Code != http.StatusOK {
			t.Fatalf("stop: %d %s", rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		via, _ := body["cancelled_via"].(string)
		return via
	}

	here, elsewhere := insertBulkTestHost(t, d, "apt"), insertBulkTestHost(t, d, "apt")
	hereAgent := connectRecordingAgent(t, reg, here, "")
	elsewhereAgent := connectRecordingAgent(t, reg, elsewhere, otherScope)

	if via := stop(insertRunningPatchRun(t, d, here)); via != "agent_signal" {
		t.Fatalf("agent in this scope: cancelled_via %q", via)
	}
	if msg, ok := agentReceived(hereAgent, 2*time.Second); !ok || msg != "patch_run_stop" {
		t.Fatalf("agent in this scope got %v", msg)
	}
	run := insertRunningPatchRun(t, d, elsewhere)
	if via := stop(run); via != "db_only" {
		t.Fatalf("agent connected under another scope: cancelled_via %q", via)
	}
	if msg, ok := agentReceived(elsewhereAgent, 200*time.Millisecond); ok {
		t.Fatalf("agent connected under another scope was sent %v", msg)
	}
	if status := patchRunStatus(t, d, run); status != "cancelled" {
		t.Fatalf("the run is still cancelled in the database: %q", status)
	}
}

func TestGetIntegrationsReportsTheConnectionInThisScope(t *testing.T) {
	d := pgtest.Open(t)
	reg := agentregistry.New()
	h := NewHostsHandler(store.NewHostsStore(d), store.NewHostGroupsStore(d), store.NewSettingsStore(d), nil, reg, nil, store.NewPendingConfigStore(d), d, nil)
	ctx := hostctx.WithDB(context.Background(), d)
	connected := func(hostID string) any {
		t.Helper()
		rec := httptest.NewRecorder()
		h.GetIntegrations(rec, requestWithParam(ctx, http.MethodGet, "", "hostId", hostID))
		if rec.Code != http.StatusOK {
			t.Fatalf("integrations: %d %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Data["connected"]
	}

	here, elsewhere := insertBulkTestHost(t, d, "apt"), insertBulkTestHost(t, d, "apt")
	reg.Register(here, false, "")
	reg.Register(elsewhere, false, otherScope)

	if got := connected(here); got != true {
		t.Fatalf("agent in this scope: connected %v", got)
	}
	if got := connected(elsewhere); got != false {
		t.Fatalf("agent connected under another scope: connected %v", got)
	}
}

func TestRebootCancelNeedsTheAgentInThisScope(t *testing.T) {
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := hostctx.WithDB(context.Background(), d)
	reboots := store.NewHostRebootsStore(d)
	sentReboot := func() string {
		t.Helper()
		row, err := reboots.Create(ctx, store.NewHostReboot{HostID: newAgentHost(t, d), Source: store.RebootSourceManual})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := reboots.MarkSent(ctx, row.ID, nil); err != nil {
			t.Fatal(err)
		}
		return row.ID
	}
	cancel := func(agents *fakeRebootAgents, rebootID string) int {
		h := NewHostRebootsHandler(reboots, store.NewHostsStore(d), client, nil, slog.Default()).WithAgents(agents)
		rec := httptest.NewRecorder()
		h.Cancel(rec, requestWithParam(ctx, http.MethodPost, "", "rebootId", rebootID))
		return rec.Code
	}

	here := &fakeRebootAgents{connected: true}
	if code := cancel(here, sentReboot()); code != http.StatusAccepted || len(here.sent) != 1 {
		t.Fatalf("agent in this scope: %d, sent %v", code, here.sent)
	}
	elsewhere := &fakeRebootAgents{connected: true, scope: otherScope}
	if code := cancel(elsewhere, sentReboot()); code != http.StatusConflict || len(elsewhere.sent) != 0 {
		t.Fatalf("agent connected under another scope: %d, sent %v", code, elsewhere.sent)
	}
}

func TestAgentDisconnectIgnoresAConnectionInAnotherScope(t *testing.T) {
	d := pgtest.Open(t)
	reg := agentregistry.New()
	onDisconnect := NewAgentDisconnectHandler(d, store.NewHostsStore(d), store.NewPatchRunsStore(d), reg, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx := hostctx.WithDB(context.Background(), d)

	back, gone := insertBulkTestHost(t, d, "apt"), insertBulkTestHost(t, d, "apt")
	backRun, goneRun := insertRunningPatchRun(t, d, back), insertRunningPatchRun(t, d, gone)
	reg.Register(back, false, "")
	reg.Register(gone, false, otherScope)

	onDisconnect(ctx, back)
	if status := patchRunStatus(t, d, backRun); status != "running" {
		t.Fatalf("agent back in this scope: run is %q", status)
	}
	onDisconnect(ctx, gone)
	if status := patchRunStatus(t, d, goneRun); status != "agent_disconnected" {
		t.Fatalf("agent connected only under another scope: run is %q", status)
	}
}

func TestTerminalProxyNeedsTheAgentInThisScope(t *testing.T) {
	reg := agentregistry.New()
	h := &SshTerminalWSHandler{
		registry:   reg,
		proxySess:  sshproxy.NewSessions(),
		log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		pongWait:   5 * time.Second,
		pingPeriod: time.Second,
	}
	agent := connectRecordingAgent(t, reg, "api-elsewhere", otherScope)

	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		h.handleConnection(r.Context(), conn, &models.Host{ID: "host", ApiID: "api-elsewhere"}, &models.User{}, "")
	}))
	t.Cleanup(srv.Close)
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	if err := client.WriteJSON(map[string]any{"type": "connect", "connection_mode": "proxy", "proxy_host": "localhost", "username": "root"}); err != nil {
		t.Fatal(err)
	}
	_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))
	var reply map[string]string
	if err := client.ReadJSON(&reply); err != nil {
		t.Fatal(err)
	}
	if reply["type"] != "error" || !strings.HasPrefix(reply["message"], "Agent not connected") {
		t.Fatalf("agent connected under another scope: %v", reply)
	}
	if msg, ok := agentReceived(agent, 200*time.Millisecond); ok {
		t.Fatalf("agent connected under another scope was sent %v", msg)
	}
}
