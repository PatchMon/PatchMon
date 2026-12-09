package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
)

type queuedScanFixture struct {
	t         *testing.T
	d         *database.DB
	mr        *miniredis.Miniredis
	client    *asynq.Client
	inspector *asynq.Inspector
	h         *ComplianceHandler
}

type activeScanRow struct {
	ID        string `json:"id"`
	HostID    string `json:"hostId"`
	HostName  string `json:"hostName"`
	StartedAt string `json:"startedAt"`
	Status    string `json:"status"`
	Connected bool   `json:"connected"`
}

func newQueuedScanFixture(t *testing.T) *queuedScanFixture {
	t.Helper()
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	return &queuedScanFixture{t: t, d: d, mr: mr, client: client, inspector: inspector, h: &ComplianceHandler{
		complianceStore: store.NewComplianceStore(d),
		hostsStore:      store.NewHostsStore(d),
		registry:        agentregistry.New(),
		queueClient:     client,
		queueInspector:  inspector,
	}}
}

func (f *queuedScanFixture) host(name string) (hostID, apiID string) {
	f.t.Helper()
	hostID, apiID = uuid.NewString(), "api-"+uuid.NewString()
	if _, err := f.d.Exec(f.t.Context(), `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, compliance_enabled)
		VALUES ($1, $2, 'linux', '1', NOW(), $3, $3, true)`, hostID, name, apiID); err != nil {
		f.t.Fatal(err)
	}
	return hostID, apiID
}

func (f *queuedScanFixture) call(fn http.HandlerFunc, method, path, here string, params map[string]string) *httptest.ResponseRecorder {
	f.t.Helper()
	ctx := hostctx.WithDB(context.Background(), f.d)
	if here != "" {
		ctx = hostctx.WithEntry(ctx, &hostctx.Entry{Host: here})
	}
	rc := chi.NewRouteContext()
	for k, v := range params {
		rc.URLParams.Add(k, v)
	}
	req := httptest.NewRequest(method, path, nil).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc))
	if here != "" {
		req.Header.Set("X-Forwarded-Host", here)
	}
	rec := httptest.NewRecorder()
	fn(rec, req)
	return rec
}

func (f *queuedScanFixture) trigger(hostID, here string) int {
	f.t.Helper()
	return f.call(f.h.TriggerScan, http.MethodPost, "/compliance/trigger/"+hostID, here, map[string]string{"hostId": hostID}).Code
}

func (f *queuedScanFixture) active(here string) []activeScanRow {
	f.t.Helper()
	rec := f.call(f.h.GetActiveScans, http.MethodGet, "/compliance/scans/active", here, nil)
	if rec.Code != http.StatusOK {
		f.t.Fatalf("active scans status %d: %s", rec.Code, rec.Body)
	}
	var body struct {
		ActiveScans []activeScanRow `json:"activeScans"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		f.t.Fatal(err)
	}
	return body.ActiveScans
}

func (f *queuedScanFixture) enqueue(p queue.RunScanPayload, opts ...asynq.Option) {
	f.t.Helper()
	task, err := queue.NewRunScanTask(p)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.client.Enqueue(task, opts...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *queuedScanFixture) recorded(hostID string) bool {
	f.t.Helper()
	rows, err := f.d.Queries.ListComplianceQueuedScans(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	for _, r := range rows {
		if r.HostID == hostID {
			return true
		}
	}
	return false
}

func (f *queuedScanFixture) record(hostID string) {
	f.t.Helper()
	if _, err := f.d.Exec(f.t.Context(), `INSERT INTO compliance_queued_scans (host_id, profile_type, queued_at) VALUES ($1, 'all', NOW())`, hostID); err != nil {
		f.t.Fatal(err)
	}
}

func (f *queuedScanFixture) taskExists(hostID string) bool {
	_, err := f.inspector.GetTaskInfo(queue.QueueCompliance, queue.RunScanTaskID(hostID))
	return err == nil
}

func TestActiveScansKeepAScanQueuedForAnOfflineHost(t *testing.T) {
	f := newQueuedScanFixture(t)
	hostID, _ := f.host("offline-web")

	if code := f.trigger(hostID, ""); code != http.StatusOK {
		t.Fatalf("trigger = %d", code)
	}
	got := f.active("")
	if len(got) != 1 || got[0].HostID != hostID || got[0].HostName != "offline-web" || got[0].Status != "queued" || got[0].Connected {
		t.Fatalf("active scans = %+v", got)
	}
	if got[0].ID != queue.RunScanTaskID(hostID) {
		t.Errorf("id = %q, want the task id", got[0].ID)
	}

	if code := f.trigger(hostID, ""); code != http.StatusConflict {
		t.Fatalf("second trigger = %d, want 409", code)
	}

	queuedAt := time.Now().Add(-10 * time.Minute).UTC().Truncate(time.Second)
	if _, err := f.d.Exec(t.Context(), `UPDATE compliance_queued_scans SET queued_at = $2 WHERE host_id = $1`, hostID, queuedAt); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got = f.active("")
		if len(got) != 1 {
			t.Fatalf("active scans = %+v", got)
		}
		started, err := time.Parse(time.RFC3339Nano, got[0].StartedAt)
		if err != nil || !started.Equal(queuedAt) {
			t.Fatalf("startedAt = %q, want the time it was queued %v", got[0].StartedAt, queuedAt)
		}
	}
}

func TestActiveScansReadOnlyThisDeploymentsQueuedScans(t *testing.T) {
	f := newQueuedScanFixture(t)
	hostID, _ := f.host("own-web")

	for range 6000 {
		f.enqueue(queue.RunScanPayload{HostID: uuid.NewString(), ApiID: "api-foreign", Host: "other.example", ProfileType: "all"})
	}
	if code := f.trigger(hostID, "here.example"); code != http.StatusOK {
		t.Fatalf("trigger = %d", code)
	}

	before := f.mr.CommandCount()
	got := f.active("here.example")
	used := f.mr.CommandCount() - before
	if len(got) != 1 || got[0].HostID != hostID || got[0].Status != "queued" {
		t.Fatalf("own queued scan hidden by another deployment's backlog: %+v", got)
	}
	if used > 40 {
		t.Fatalf("listing active scans sent %d Redis commands; it must not read other deployments' tasks", used)
	}
}

func TestActiveScansIgnoreATaskQueuedFromAnotherDeployment(t *testing.T) {
	f := newQueuedScanFixture(t)
	hostID, apiID := f.host("shared-id")
	f.enqueue(queue.RunScanPayload{HostID: hostID, ApiID: apiID, Host: "other.example", ProfileType: "all"})
	f.record(hostID)

	if got := f.active("here.example"); len(got) != 0 {
		t.Fatalf("a task queued from another deployment was listed: %+v", got)
	}
	if f.recorded(hostID) {
		t.Error("the record of a scan whose task is not ours must be forgotten")
	}
	if !f.taskExists(hostID) {
		t.Error("listing must not touch another deployment's task")
	}
}

func TestActiveScansForgetAQueuedScanWhoseTaskEnded(t *testing.T) {
	t.Run("task gone", func(t *testing.T) {
		f := newQueuedScanFixture(t)
		hostID, _ := f.host("gone")
		f.record(hostID)
		if got := f.active(""); len(got) != 0 {
			t.Fatalf("active scans = %+v", got)
		}
		if f.recorded(hostID) {
			t.Error("record kept after its task was gone")
		}
	})
	t.Run("task archived", func(t *testing.T) {
		f := newQueuedScanFixture(t)
		hostID, apiID := f.host("archived")
		f.enqueue(queue.RunScanPayload{HostID: hostID, ApiID: apiID, ProfileType: "all"})
		f.record(hostID)
		if err := f.inspector.ArchiveTask(queue.QueueCompliance, queue.RunScanTaskID(hostID)); err != nil {
			t.Fatal(err)
		}
		if got := f.active(""); len(got) != 0 {
			t.Fatalf("active scans = %+v", got)
		}
		if f.recorded(hostID) {
			t.Error("record kept after its task was archived")
		}
		if code := f.trigger(hostID, ""); code != http.StatusOK {
			t.Fatalf("trigger after archive = %d", code)
		}
		if got := f.active(""); len(got) != 1 {
			t.Fatalf("re-queued scan not listed: %+v", got)
		}
	})
	t.Run("queued again while checking", func(t *testing.T) {
		f := newQueuedScanFixture(t)
		hostID, _ := f.host("requeued")
		f.record(hostID)
		rows, err := f.h.complianceStore.ListQueuedScans(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var read pgtype.Timestamp
		for _, r := range rows {
			if r.HostID == hostID {
				read = r.QueuedAt
			}
		}
		time.Sleep(5 * time.Millisecond)
		ctx := hostctx.WithDB(context.Background(), f.d)
		if err := f.h.complianceStore.RecordQueuedScan(ctx, hostID, "all"); err != nil {
			t.Fatal(err)
		}
		if live, err := f.h.queuedScanLive(ctx, hostID, read); live || err != nil {
			t.Fatalf("a record without a task read as live=%v err=%v", live, err)
		}
		if !f.recorded(hostID) {
			t.Error("a scan queued after the check read its record was forgotten")
		}
	})
	t.Run("legacy task adopted on conflict", func(t *testing.T) {
		f := newQueuedScanFixture(t)
		hostID, apiID := f.host("legacy")
		failedAt := time.Now().Add(-time.Hour)
		f.enqueue(queue.RunScanPayload{HostID: hostID, ApiID: apiID, ProfileType: "openscap", QueuedAt: failedAt}, asynq.ProcessIn(time.Hour))
		if code := f.trigger(hostID, ""); code != http.StatusConflict {
			t.Fatalf("trigger = %d, want 409", code)
		}
		got := f.active("")
		if len(got) != 1 {
			t.Fatalf("an already queued scan must show after a refused trigger: %+v", got)
		}
		started, _ := time.Parse(time.RFC3339Nano, got[0].StartedAt)
		if started.Sub(failedAt).Abs() > time.Second {
			t.Errorf("startedAt = %s, want the task's own queue time %v", got[0].StartedAt, failedAt)
		}
	})
}

func TestCancelScanOnlyRemovesThisDeploymentsTask(t *testing.T) {
	f := newQueuedScanFixture(t)
	foreignHost, foreignAPI := f.host("foreign-task")
	f.enqueue(queue.RunScanPayload{HostID: foreignHost, ApiID: foreignAPI, Host: "other.example", ProfileType: "all"})

	rec := f.call(f.h.CancelScan, http.MethodPost, "/compliance/cancel/"+foreignHost, "here.example", map[string]string{"hostId": foreignHost})
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel = %d: %s", rec.Code, rec.Body)
	}
	if !f.taskExists(foreignHost) {
		t.Fatal("cancel deleted a task queued from another deployment")
	}

	ownHost, _ := f.host("own-task")
	if code := f.trigger(ownHost, "here.example"); code != http.StatusOK {
		t.Fatalf("trigger = %d", code)
	}
	rec = f.call(f.h.CancelScan, http.MethodPost, "/compliance/cancel/"+ownHost, "here.example", map[string]string{"hostId": ownHost})
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel = %d: %s", rec.Code, rec.Body)
	}
	if f.taskExists(ownHost) || f.recorded(ownHost) {
		t.Fatal("cancel must remove this deployment's queued task and its record")
	}
	if got := f.active("here.example"); len(got) != 0 {
		t.Fatalf("cancelled scan still listed: %+v", got)
	}
}
