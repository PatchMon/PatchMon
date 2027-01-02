package handler

import (
	"bytes"
	"context"
	"encoding/json"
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
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

func TestRebootRefusedByHost(t *testing.T) {
	cases := []struct {
		name  string
		perms string
		want  bool
	}{
		{"never reported", "", false},
		{"allowed", `{"mode":"full","allow_reboot":true}`, false},
		{"refused", `{"mode":"security-only","allow_reboot":false}`, true},
		{"key missing", `{"mode":"full"}`, false},
		{"malformed", `{`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := rebootRefusedByHost(&models.Host{AgentPermissions: models.JSON(tc.perms)}); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestHostPermissionsNormalised(t *testing.T) {
	if (*models.HostPermissions)(nil).Normalised() != nil {
		t.Fatal("nil permissions must store nothing")
	}
	if (&models.HostPermissions{Mode: "root"}).Normalised() != nil {
		t.Fatal("an unknown mode must store nothing")
	}
	b := (&models.HostPermissions{Mode: "full", AllowReboot: true, Privsep: true}).Normalised()
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"mode", "privsep", "allow_reboot", "allow_package_cleanup", "allow_hooks", "hooks_remote_managed", "forced"} {
		if _, ok := got[k]; !ok {
			t.Errorf("stored permissions lack %q: %s", k, b)
		}
	}
	for _, k := range []string{"allow_compliance", "allow_docker_socket", "allow_vuln_inventory"} {
		if _, ok := got[k]; ok {
			t.Errorf("an agent that did not report %q must not store it: %s", k, b)
		}
	}
	no := false
	b = (&models.HostPermissions{Mode: "full", AllowDockerSocket: &no}).Normalised()
	got = nil
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if v, ok := got["allow_docker_socket"]; !ok || v != false {
		t.Errorf("reported allow_docker_socket: false was not stored: %s", b)
	}
}

func TestTriggerBodyValidate(t *testing.T) {
	b := triggerBody{PatchType: "patch_all"}
	if e := b.validate(); e != nil || b.RebootPolicy != store.RebootPolicyNever {
		t.Fatalf("default reboot_policy: %v %q", e, b.RebootPolicy)
	}
	for _, bad := range []triggerBody{
		{PatchType: "patch_everything"},
		{PatchType: "patch_all", DryRun: true, PendingApproval: true},
		{PatchType: "patch_all", RebootPolicy: "sometimes"},
	} {
		if e := bad.validate(); e == nil || e.Status != http.StatusBadRequest {
			t.Errorf("%+v: got %v, want 400", bad, e)
		}
	}
}

func TestUniqueHostIDs(t *testing.T) {
	a, b := uuid.NewString(), uuid.NewString()
	got, e := uniqueHostIDs([]string{a, b, a}, 5)
	if e != nil || len(got) != 2 {
		t.Fatalf("got %v %v", got, e)
	}
	if _, e := uniqueHostIDs(nil, 5); e == nil {
		t.Fatal("empty host_ids must be refused")
	}
	if _, e := uniqueHostIDs([]string{"not-a-uuid"}, 5); e == nil {
		t.Fatal("a malformed id must be refused")
	}
	if _, e := uniqueHostIDs([]string{a, b}, 1); e == nil {
		t.Fatal("more hosts than the limit must be refused")
	}
}

func insertBulkTestHost(t *testing.T, d *database.DB, packageManager string) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := d.Exec(context.Background(), `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, package_manager, created_at, updated_at)
		VALUES ($1, $1, 'Ubuntu', '24.04', 'active', $1, $1, $2, NOW(), NOW())`, id, packageManager); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestTriggerBulkCreatesAndSkips(t *testing.T) {
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })

	runs := store.NewPatchRunsStore(d)
	h := NewPatchingHandler(runs, store.NewPatchPoliciesStore(d), store.NewPatchPolicyAssignmentsStore(d), store.NewPatchPolicyExclusionsStore(d),
		store.NewHostsStore(d), store.NewSettingsStore(d), &config.Config{}, client, inspector, nil, slog.Default()).WithPermissions(store.NewPermissionsStore(d))

	ok1, ok2 := insertBulkTestHost(t, d, "apt"), insertBulkTestHost(t, d, "apt")
	busy := insertBulkTestHost(t, d, "apt")
	pacman := insertBulkTestHost(t, d, "pacman")
	missing := uuid.NewString()
	ctx := context.Background()
	if _, err := runs.CreateRun(ctx, uuid.NewString(), busy, uuid.NewString(), "patch_all", nil, nil, nil, false, nil, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}

	body, _ := json.Marshal(map[string]any{
		"host_ids":        []string{ok1, busy, pacman, missing, ok2},
		"patch_type":      "patch_package",
		"package_names":   []string{"openssl"},
		"max_concurrent":  2,
		"stagger_seconds": 60,
		"reboot_policy":   "if_required",
	})
	asRole := func(role string) context.Context {
		return context.WithValue(hostctx.WithDB(ctx, d), middleware.UserRoleKey, role)
	}
	rec := httptest.NewRecorder()
	h.TriggerBulk(rec, httptest.NewRequest(http.MethodPost, "/patching/trigger/bulk", bytes.NewReader(body)).WithContext(asRole("user")))
	var refusal map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &refusal)
	if rec.Code != http.StatusForbidden || refusal["code"] != "reboot_permission_required" {
		t.Fatalf("reboot_policy without can_reboot_hosts: %d %s", rec.Code, rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodPost, "/patching/trigger/bulk", bytes.NewReader(body)).WithContext(asRole("superadmin"))
	rec = httptest.NewRecorder()
	h.TriggerBulk(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		BatchID string              `json:"batch_id"`
		Created []map[string]string `json:"created"`
		Skipped []map[string]string `json:"skipped"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.BatchID == "" || len(resp.Created) != 2 || len(resp.Skipped) != 3 {
		t.Fatalf("response %s", rec.Body.String())
	}
	if resp.Created[0]["host_id"] != ok1 || resp.Created[0]["status"] != "queued" || resp.Created[1]["status"] != "scheduled" || resp.Created[1]["run_at"] == "" {
		t.Fatalf("the first host goes now and the second waits for the stagger: %v", resp.Created)
	}
	reasons := map[string]string{}
	for _, s := range resp.Skipped {
		reasons[s["host_id"]] = s["reason"]
	}
	if reasons[busy] != activePatchRunMessage || reasons[missing] != "Host not found" || reasons[pacman] != store.PacmanSelectedPatchUnsupported {
		t.Fatalf("skip reasons %v", reasons)
	}
	for _, c := range resp.Created {
		run, err := runs.GetByID(ctx, c["patch_run_id"])
		if err != nil || run.BatchID == nil || *run.BatchID != resp.BatchID || run.RebootPolicy != store.RebootPolicyIfRequired {
			t.Fatalf("run %+v %v", run, err)
		}
		if _, err := inspector.GetTaskInfo(queue.QueuePatching, "patch-run-"+run.ID); err != nil {
			t.Fatalf("run %s not queued: %v", run.ID, err)
		}
	}

	bad, _ := json.Marshal(map[string]any{"host_ids": []string{ok1}, "patch_type": "patch_all", "max_concurrent": 51})
	rec = httptest.NewRecorder()
	h.TriggerBulk(rec, httptest.NewRequest(http.MethodPost, "/patching/trigger/bulk", bytes.NewReader(bad)).WithContext(hostctx.WithDB(ctx, d)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("max_concurrent 51: status %d", rec.Code)
	}
}

func newAgentHost(t *testing.T, d *database.DB) string {
	t.Helper()
	id := insertBulkTestHost(t, d, "apt")
	if _, err := d.Exec(context.Background(), `UPDATE hosts SET agent_permissions = '{"mode":"full","allow_reboot":true}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	return id
}

type fakeRebootAgents struct {
	connected bool
	scope     string
	sent      []string
}

func (f *fakeRebootAgents) IsConnected(string) bool { return f.connected }
func (f *fakeRebootAgents) Get(string) agentregistry.ConnectionInfo {
	return agentregistry.ConnectionInfo{Connected: f.connected, Scope: f.scope}
}
func (f *fakeRebootAgents) SendMessageScoped(_, _ string, _ int, data []byte) error {
	f.sent = append(f.sent, string(data))
	return nil
}

func TestRebootEndpointConflicts(t *testing.T) {
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := hostctx.WithDB(context.Background(), d)
	runs := store.NewPatchRunsStore(d)
	reboots := store.NewHostRebootsStore(d)
	agents := &fakeRebootAgents{connected: true}
	h := NewHostRebootsHandler(reboots, store.NewHostsStore(d), client, nil, slog.Default()).WithAgents(agents)

	withParam := func(r *http.Request, k, v string) *http.Request {
		rc := chi.NewRouteContext()
		rc.URLParams.Add(k, v)
		return r.WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc))
	}
	post := func(hostID, body string) *httptest.ResponseRecorder {
		r := withParam(httptest.NewRequest(http.MethodPost, "/hosts/"+hostID+"/reboot", bytes.NewReader([]byte(body))), "hostId", hostID)
		rec := httptest.NewRecorder()
		h.Reboot(rec, r)
		return rec
	}
	code := func(rec *httptest.ResponseRecorder) string {
		var b map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &b)
		c, _ := b["code"].(string)
		return c
	}

	free := newAgentHost(t, d)
	rec := post(free, `{"delay_seconds":30}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("first reboot: %d %s", rec.Code, rec.Body.String())
	}
	if rec := post(free, `{}`); rec.Code != http.StatusConflict {
		t.Fatalf("second reboot while one is active: %d", rec.Code)
	}

	patching := newAgentHost(t, d)
	if _, err := runs.CreateRun(ctx, uuid.NewString(), patching, uuid.NewString(), "patch_all", nil, nil, nil, false, nil, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if rec := post(patching, `{}`); rec.Code != http.StatusConflict {
		t.Fatalf("reboot during a patch run: %d", rec.Code)
	}

	refusing := newAgentHost(t, d)
	if _, err := d.Exec(ctx, `UPDATE hosts SET agent_permissions = '{"mode":"full","allow_reboot":false}' WHERE id = $1`, refusing); err != nil {
		t.Fatal(err)
	}
	if rec := post(refusing, `{}`); rec.Code != http.StatusUnprocessableEntity || code(rec) != "reboot_not_permitted" {
		t.Fatalf("reboot refused by policy.yaml: %d %s", rec.Code, rec.Body.String())
	}

	old := insertBulkTestHost(t, d, "apt")
	if rec := post(old, `{}`); rec.Code != http.StatusUnprocessableEntity || code(rec) != "agent_update_required" {
		t.Fatalf("agent that never reported permissions: %d %s", rec.Code, rec.Body.String())
	}
	oldRun := uuid.NewString()
	if _, err := runs.CreateRun(ctx, oldRun, old, oldRun, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, &store.CreateRunOpts{InitialStatus: "completed"}); err != nil {
		t.Fatal(err)
	}
	h.AfterPatchRun(ctx, "", mustHost(t, d, old), oldRun, store.RebootPolicyAlways, false, nil)
	rows, err := reboots.ListForHost(ctx, old, 5)
	if err != nil || len(rows) != 1 || rows[0].Status != store.RebootStatusRefused || rows[0].ErrorMessage == nil || *rows[0].ErrorMessage != agentUpdateRequiredMsg {
		t.Fatalf("post-patch reboot on an old agent: %+v %v", rows, err)
	}

	far := time.Now().Add(31 * 24 * time.Hour).UTC().Format(time.RFC3339)
	past := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	if rec := post(newAgentHost(t, d), `{"scheduled_at":"`+past+`"}`); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"scheduled_at_in_past"`) {
		t.Fatalf("scheduled_at in the past: %d %s", rec.Code, rec.Body.String())
	}
	if rec := post(newAgentHost(t, d), `{"scheduled_at":"`+far+`"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("scheduled_at 31 days ahead: %d", rec.Code)
	}

	var created struct {
		Reboot map[string]any `json:"reboot"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	rebootID, _ := created.Reboot["id"].(string)
	if _, err := d.Exec(ctx, `UPDATE host_reboots SET status = 'rebooting', sent_at = NOW() WHERE id = $1`, rebootID); err != nil {
		t.Fatal(err)
	}
	cancel := func() *httptest.ResponseRecorder {
		r := withParam(httptest.NewRequest(http.MethodPost, "/hosts/reboots/"+rebootID+"/cancel", nil), "rebootId", rebootID)
		rec := httptest.NewRecorder()
		h.Cancel(rec, r)
		return rec
	}
	if rec := cancel(); rec.Code != http.StatusAccepted || len(agents.sent) != 1 || !strings.Contains(agents.sent[0], `"type":"reboot_cancel"`) {
		t.Fatalf("cancel during the delay: %d %s %v", rec.Code, rec.Body.String(), agents.sent)
	}
	agents.connected = false
	if rec := cancel(); rec.Code != http.StatusConflict {
		t.Fatalf("cancel with the agent offline: %d", rec.Code)
	}
}

func mustHost(t *testing.T, d *database.DB, id string) *models.Host {
	t.Helper()
	h, err := store.NewHostsStore(d).GetByID(context.Background(), id)
	if err != nil || h == nil {
		t.Fatalf("host %s: %v", id, err)
	}
	return h
}

func TestApproveCarriesRebootPolicy(t *testing.T) {
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	runs := store.NewPatchRunsStore(d)
	h := NewPatchingHandler(runs, store.NewPatchPoliciesStore(d), store.NewPatchPolicyAssignmentsStore(d), store.NewPatchPolicyExclusionsStore(d),
		store.NewHostsStore(d), store.NewSettingsStore(d), &config.Config{}, client, inspector, nil, slog.Default()).WithPermissions(store.NewPermissionsStore(d))
	ctx := hostctx.WithDB(context.Background(), d)

	approve := func(role, valID, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/patching/runs/"+valID+"/approve", bytes.NewReader([]byte(body)))
		rc := chi.NewRouteContext()
		rc.URLParams.Add("id", valID)
		r = r.WithContext(context.WithValue(context.WithValue(ctx, chi.RouteCtxKey, rc), middleware.UserRoleKey, role))
		rec := httptest.NewRecorder()
		h.ApproveRun(rec, r)
		return rec
	}
	validation := func(policy string) (string, string) {
		hostID, valID := insertBulkTestHost(t, d, "apt"), uuid.NewString()
		if _, err := runs.CreateRun(ctx, valID, hostID, valID, "patch_all", nil, nil, nil, false, nil, nil, nil, nil,
			&store.CreateRunOpts{InitialStatus: "pending_approval", RebootPolicy: policy}); err != nil {
			t.Fatal(err)
		}
		return hostID, valID
	}
	executionPolicy := func(rec *httptest.ResponseRecorder) string {
		var resp struct {
			PatchRunID string `json:"patch_run_id"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.PatchRunID == "" {
			t.Fatalf("approve response %s", rec.Body.String())
		}
		run, err := runs.GetByID(ctx, resp.PatchRunID)
		if err != nil || run == nil {
			t.Fatalf("execution run %v %v", run, err)
		}
		return run.RebootPolicy
	}

	_, valID := validation(store.RebootPolicyIfRequired)
	if rec := approve("user", valID, ``); rec.Code != http.StatusForbidden {
		t.Fatalf("stored reboot_policy approved without can_reboot_hosts: %d %s", rec.Code, rec.Body.String())
	}
	_, valID = validation(store.RebootPolicyIfRequired)
	rec := approve("user", valID, `{"reboot_policy":"never"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("explicit never: %d %s", rec.Code, rec.Body.String())
	}
	if got := executionPolicy(rec); got != store.RebootPolicyNever {
		t.Fatalf("explicit never must override the stored policy, got %q", got)
	}
	_, valID = validation(store.RebootPolicyAlways)
	rec = approve("superadmin", valID, ``)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve with no body: %d %s", rec.Code, rec.Body.String())
	}
	if got := executionPolicy(rec); got != store.RebootPolicyAlways {
		t.Fatalf("approve without reboot_policy must keep the stored one, got %q", got)
	}
}

func TestTriggerBulkAppendsToBatch(t *testing.T) {
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	runs := store.NewPatchRunsStore(d)
	h := NewPatchingHandler(runs, store.NewPatchPoliciesStore(d), store.NewPatchPolicyAssignmentsStore(d), store.NewPatchPolicyExclusionsStore(d),
		store.NewHostsStore(d), store.NewSettingsStore(d), &config.Config{}, client, inspector, nil, slog.Default()).WithPermissions(store.NewPermissionsStore(d))
	ctx := context.Background()
	users := []string{uuid.NewString(), uuid.NewString()}
	for _, u := range users {
		if _, err := d.Exec(ctx, `INSERT INTO users (id, username, email, role, updated_at) VALUES ($1, $1, $1 || '@example.test', 'superadmin', NOW())`, u); err != nil {
			t.Fatal(err)
		}
	}
	trigger := func(user string, body map[string]any) (*httptest.ResponseRecorder, map[string]any) {
		b, _ := json.Marshal(body)
		c := context.WithValue(context.WithValue(hostctx.WithDB(ctx, d), middleware.UserRoleKey, "superadmin"), middleware.UserIDKey, user)
		rec := httptest.NewRecorder()
		h.TriggerBulk(rec, httptest.NewRequest(http.MethodPost, "/patching/trigger/bulk", bytes.NewReader(b)).WithContext(c))
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec, out
	}
	rec, first := trigger(users[0], map[string]any{"host_ids": []string{insertBulkTestHost(t, d, "apt")}, "patch_type": "patch_all", "max_concurrent": 1, "stagger_seconds": 0})
	if rec.Code != http.StatusOK {
		t.Fatalf("first group: %d %s", rec.Code, rec.Body.String())
	}
	batchID, _ := first["batch_id"].(string)
	rec, second := trigger(users[0], map[string]any{"host_ids": []string{insertBulkTestHost(t, d, "apt")}, "patch_type": "patch_all", "batch_id": batchID})
	if rec.Code != http.StatusOK || second["batch_id"] != batchID {
		t.Fatalf("second group: %d %s", rec.Code, rec.Body.String())
	}
	for _, resp := range []map[string]any{first, second} {
		created, _ := resp["created"].([]any)
		if len(created) != 1 {
			t.Fatalf("created %v", resp["created"])
		}
		run, err := runs.GetByID(ctx, created[0].(map[string]any)["patch_run_id"].(string))
		if err != nil || run == nil || run.BatchID == nil || *run.BatchID != batchID {
			t.Fatalf("run %+v %v is not in batch %s", run, err, batchID)
		}
	}
	if b, _ := second["batch"].(map[string]any); b == nil || b["max_concurrent"] != float64(1) || b["stagger_seconds"] != float64(0) {
		t.Fatalf("response must echo the batch's own values: %v", second["batch"])
	}
	if rec, _ := trigger(users[1], map[string]any{"host_ids": []string{insertBulkTestHost(t, d, "apt")}, "patch_type": "patch_all", "batch_id": batchID}); rec.Code != http.StatusForbidden {
		t.Fatalf("another user's batch: %d", rec.Code)
	}
	if rec, _ := trigger(users[0], map[string]any{"host_ids": []string{insertBulkTestHost(t, d, "apt")}, "patch_type": "patch_all", "batch_id": uuid.NewString()}); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown batch: %d", rec.Code)
	}
	if _, err := d.Exec(ctx, `UPDATE patch_runs SET status = 'completed', completed_at = NOW() WHERE batch_id = $1`, batchID); err != nil {
		t.Fatal(err)
	}
	if rec, _ := trigger(users[0], map[string]any{"host_ids": []string{insertBulkTestHost(t, d, "apt")}, "patch_type": "patch_all", "batch_id": batchID}); rec.Code != http.StatusConflict {
		t.Fatalf("appending to a finished batch: %d", rec.Code)
	}
}

func TestRebootsDisabledBlocksEveryPath(t *testing.T) {
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := hostctx.WithDB(context.Background(), d)
	reboots := store.NewHostRebootsStore(d)
	settings := store.NewSettingsStore(d)
	h := NewHostRebootsHandler(reboots, store.NewHostsStore(d), client, nil, slog.Default()).
		WithAgents(&fakeRebootAgents{connected: true}).WithRebootsEnabled(RebootsEnabledFunc(settings))
	s, err := settings.GetFirst(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(context.Background(), `UPDATE settings SET reboots_enabled = NULL`) })
	set := func(v any) {
		t.Helper()
		if _, err := d.Exec(ctx, `UPDATE settings SET reboots_enabled = $1 WHERE id = $2`, v, s.ID); err != nil {
			t.Fatal(err)
		}
	}
	post := func(hostID string) *httptest.ResponseRecorder {
		rc := chi.NewRouteContext()
		rc.URLParams.Add("hostId", hostID)
		r := httptest.NewRequest(http.MethodPost, "/hosts/"+hostID+"/reboot", bytes.NewReader([]byte(`{}`))).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc))
		rec := httptest.NewRecorder()
		h.Reboot(rec, r)
		return rec
	}

	set(false)
	host := newAgentHost(t, d)
	if rec := post(host); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"reboots_disabled"`) {
		t.Fatalf("manual reboot with REBOOTS_ENABLED false: %d %s", rec.Code, rec.Body.String())
	}
	runID := uuid.NewString()
	if _, err := store.NewPatchRunsStore(d).CreateRun(ctx, runID, host, runID, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, &store.CreateRunOpts{InitialStatus: "completed"}); err != nil {
		t.Fatal(err)
	}
	h.AfterPatchRun(ctx, "", mustHost(t, d, host), runID, store.RebootPolicyAlways, true, nil)
	rows, err := reboots.ListForHost(ctx, host, 5)
	if err != nil || len(rows) != 1 || rows[0].Status != store.RebootStatusRefused || rows[0].ErrorMessage == nil || *rows[0].ErrorMessage != store.RebootsDisabledMessage {
		t.Fatalf("post-patch reboot with REBOOTS_ENABLED false: %+v %v", rows, err)
	}

	set(true)
	t.Setenv("REBOOTS_ENABLED", "false")
	if rec := post(newAgentHost(t, d)); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("the environment blocks even when the setting allows: %d", rec.Code)
	}
	t.Setenv("REBOOTS_ENABLED", "true")
	set(false)
	if RebootsEnabledFunc(settings)(ctx) {
		t.Fatal("true in the environment must not override false in the context's setting")
	}
	set(nil)
	if rec := post(newAgentHost(t, d)); rec.Code != http.StatusAccepted {
		t.Fatalf("default allows reboots: %d %s", rec.Code, rec.Body.String())
	}
}

func TestApprovingAPolicyRunKeepsItsOwnTiming(t *testing.T) {
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	runs := store.NewPatchRunsStore(d)
	h := NewPatchingHandler(runs, store.NewPatchPoliciesStore(d), store.NewPatchPolicyAssignmentsStore(d), store.NewPatchPolicyExclusionsStore(d),
		store.NewHostsStore(d), store.NewSettingsStore(d), &config.Config{}, client, inspector, nil, slog.Default()).WithPermissions(store.NewPermissionsStore(d))
	ctx := hostctx.WithDB(context.Background(), d)
	hostID, valID := insertBulkTestHost(t, d, "apt"), uuid.NewString()
	snap := []byte(`{"source":"policy","policy_id":"p1","name":"Nightly","trigger":"recurring","fire_at":"2026-06-01T02:00:00Z","patch_delay_type":"delayed","delay_minutes":30}`)
	name := "Nightly"
	if _, err := runs.CreateRun(ctx, valID, hostID, valID, "patch_all", nil, nil, nil, false, nil, nil, &name, snap,
		&store.CreateRunOpts{InitialStatus: "pending_approval"}); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/patching/runs/"+valID+"/approve", nil)
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", valID)
	rec := httptest.NewRecorder()
	h.ApproveRun(rec, r.WithContext(context.WithValue(context.WithValue(ctx, chi.RouteCtxKey, rc), middleware.UserRoleKey, "superadmin")))
	if rec.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		PatchRunID string `json:"patch_run_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	run, err := runs.GetByID(ctx, resp.PatchRunID)
	if err != nil || run == nil {
		t.Fatal(err)
	}
	if run.PolicyID != nil || run.PolicyName == nil || *run.PolicyName != "Nightly" || !strings.Contains(strings.ReplaceAll(string(run.PolicySnapshot), " ", ""), `"source":"policy"`) {
		t.Errorf("approved run lost the policy snapshot: id=%v name=%v snap=%s", run.PolicyID, run.PolicyName, run.PolicySnapshot)
	}
	if wait := time.Until(run.ScheduledAt.Time); !run.ScheduledAt.Valid || wait < 29*time.Minute || wait > 31*time.Minute {
		t.Errorf("the policy's 30 minute delay must count from approval: %v", run.ScheduledAt)
	}
}
