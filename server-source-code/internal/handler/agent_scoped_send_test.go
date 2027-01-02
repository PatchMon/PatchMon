package handler

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
)

// The registry names this scope for apiID while the only socket it holds belongs to another scope.
func connectHeldByAnotherScope(t *testing.T, reg *agentregistry.Registry, apiID string) <-chan map[string]any {
	t.Helper()
	got := connectRecordingAgent(t, reg, apiID, otherScope)
	reg.Register(apiID, false, "")
	if !agentConnectedHere(context.Background(), reg, apiID) {
		t.Fatal("the scope check is expected to pass in this state")
	}
	return got
}

func TestHandlerSendsReachOnlyAConnectionInTheRequestScope(t *testing.T) {
	d := pgtest.Open(t)
	ctx := hostctx.WithDB(context.Background(), d)
	nothingSent := func(t *testing.T, agent <-chan map[string]any) {
		t.Helper()
		if msg, ok := agentReceived(agent, 200*time.Millisecond); ok {
			t.Fatalf("the connection of another scope was sent %v", msg)
		}
	}

	t.Run("remediate rule", func(t *testing.T) {
		reg := agentregistry.New()
		h := NewComplianceHandler(store.NewComplianceStore(d), store.NewHostsStore(d), reg, nil, nil, nil, "", nil, nil)
		host := insertBulkTestHost(t, d, "apt")
		agent := connectHeldByAnotherScope(t, reg, host)
		rec := httptest.NewRecorder()
		h.RemediateRule(rec, requestWithParam(ctx, http.MethodPost, `{"rule_id":"rule_x"}`, "hostId", host))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status %d %s", rec.Code, rec.Body.String())
		}
		nothingSent(t, agent)
	})

	t.Run("stop run", func(t *testing.T) {
		reg := agentregistry.New()
		h := NewPatchingHandler(store.NewPatchRunsStore(d), store.NewPatchPoliciesStore(d), store.NewPatchPolicyAssignmentsStore(d), store.NewPatchPolicyExclusionsStore(d),
			store.NewHostsStore(d), store.NewSettingsStore(d), &config.Config{}, nil, nil, nil, slog.Default())
		h.SetStreamDependencies(nil, reg)
		host := insertBulkTestHost(t, d, "apt")
		agent := connectHeldByAnotherScope(t, reg, host)
		run := insertRunningPatchRun(t, d, host)
		rec := httptest.NewRecorder()
		h.StopRun(rec, requestWithParam(ctx, http.MethodPost, "", "id", run))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"db_only"`) {
			t.Fatalf("status %d %s", rec.Code, rec.Body.String())
		}
		nothingSent(t, agent)
		if status := patchRunStatus(t, d, run); status != "cancelled" {
			t.Fatalf("run status %q", status)
		}
	})

	t.Run("reboot cancel", func(t *testing.T) {
		reg := agentregistry.New()
		mr := miniredis.RunT(t)
		client := asynq.NewClient(asynq.RedisClientOpt{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		reboots := store.NewHostRebootsStore(d)
		host := newAgentHost(t, d)
		row, err := reboots.Create(ctx, store.NewHostReboot{HostID: host, Source: store.RebootSourceManual})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := reboots.MarkSent(ctx, row.ID, nil); err != nil {
			t.Fatal(err)
		}
		agent := connectHeldByAnotherScope(t, reg, host)
		h := NewHostRebootsHandler(reboots, store.NewHostsStore(d), client, nil, slog.Default()).WithAgents(reg)
		rec := httptest.NewRecorder()
		h.Cancel(rec, requestWithParam(ctx, http.MethodPost, "", "rebootId", row.ID))
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status %d %s", rec.Code, rec.Body.String())
		}
		nothingSent(t, agent)
	})

	t.Run("docker image check", func(t *testing.T) {
		reg := agentregistry.New()
		h := &HostsHandler{hosts: store.NewHostsStore(d), registry: reg}
		host := insertBulkTestHost(t, d, "apt")
		if _, err := d.Exec(ctx, `UPDATE hosts SET docker_enabled = true WHERE id = $1`, host); err != nil {
			t.Fatal(err)
		}
		agent := connectHeldByAnotherScope(t, reg, host)
		rec := httptest.NewRecorder()
		h.DockerImageCheck(rec, requestWithParam(ctx, http.MethodPost, "", "hostId", host))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status %d %s", rec.Code, rec.Body.String())
		}
		nothingSent(t, agent)
	})
}
