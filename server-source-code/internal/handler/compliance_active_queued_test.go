package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

func TestActiveScansReportAScanQueuedForAnOfflineHost(t *testing.T) {
	d := pgtest.Open(t)
	ctx := t.Context()
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })

	hostID, apiID := uuid.NewString(), "api-"+uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, compliance_enabled)
		VALUES ($1, 'offline-web', 'linux', '1', NOW(), $2, $2, true)`, hostID, apiID); err != nil {
		t.Fatal(err)
	}
	h := &ComplianceHandler{
		complianceStore: store.NewComplianceStore(d),
		hostsStore:      store.NewHostsStore(d),
		registry:        agentregistry.New(),
		queueClient:     client,
		queueInspector:  inspector,
	}

	enqueue := func(host, api string) {
		t.Helper()
		task, err := queue.NewRunScanTask(queue.RunScanPayload{HostID: host, ApiID: api, ProfileType: "all"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.Enqueue(task, asynq.ProcessIn(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	enqueue(hostID, apiID)
	enqueue(uuid.NewString(), "api-elsewhere")

	rec := httptest.NewRecorder()
	h.GetActiveScans(rec, httptest.NewRequest(http.MethodGet, "/compliance/scans/active", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var body struct {
		ActiveScans []struct {
			HostID    string `json:"hostId"`
			HostName  string `json:"hostName"`
			Status    string `json:"status"`
			Connected bool   `json:"connected"`
		} `json:"activeScans"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.ActiveScans) != 1 {
		t.Fatalf("want only this database's queued scan, got %+v", body.ActiveScans)
	}
	got := body.ActiveScans[0]
	if got.HostID != hostID || got.HostName != "offline-web" || got.Status != "queued" || got.Connected {
		t.Fatalf("queued scan = %+v", got)
	}

}
