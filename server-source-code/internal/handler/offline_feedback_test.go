package handler

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestScanTriggerResponseSaysWhenTheScanIsOnlyQueued(t *testing.T) {
	online := scanTriggerResponse("job", "host", true)
	if online["agentConnected"] != true || online["message"] != "Compliance scan triggered" {
		t.Fatalf("online: %v", online)
	}
	offline := scanTriggerResponse("job", "host", false)
	if offline["agentConnected"] != false {
		t.Fatalf("offline agentConnected: %v", offline["agentConnected"])
	}
	if offline["message"] != "Scan queued. The host is offline; it will start when the agent reconnects." {
		t.Fatalf("offline message: %v", offline["message"])
	}
	if offline["jobId"] != "job" || offline["hostId"] != "host" {
		t.Fatalf("ids: %v", offline)
	}
}

func TestPreviewRunReportsTheAgentConnection(t *testing.T) {
	d := pgtest.Open(t)
	h := NewPatchingHandler(store.NewPatchRunsStore(d), store.NewPatchPoliciesStore(d), store.NewPatchPolicyAssignmentsStore(d), store.NewPatchPolicyExclusionsStore(d),
		store.NewHostsStore(d), store.NewSettingsStore(d), &config.Config{}, nil, nil, nil, slog.Default())
	reg := agentregistry.New()
	h.SetStreamDependencies(nil, reg)

	online, offline, elsewhere := insertBulkTestHost(t, d, "apt"), insertBulkTestHost(t, d, "apt"), insertBulkTestHost(t, d, "apt")
	reg.Register(online, false, "")
	reg.Register(elsewhere, false, "other.example.test")

	preview := func(hostID string) map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/patching/preview-run?host_id="+hostID, nil).WithContext(hostctx.WithDB(context.Background(), d))
		h.PreviewRun(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	if got := preview(online)["agent_connected"]; got != true {
		t.Fatalf("online host: agent_connected %v", got)
	}
	if got := preview(offline)["agent_connected"]; got != false {
		t.Fatalf("offline host: agent_connected %v", got)
	}
	if got := preview(elsewhere)["agent_connected"]; got != false {
		t.Fatalf("agent connected under another scope: agent_connected %v", got)
	}

	h.SetStreamDependencies(nil, nil)
	if got, ok := preview(offline)["agent_connected"]; !ok || got != nil {
		t.Fatalf("without a registry agent_connected must be null, got %v (present %v)", got, ok)
	}
}
