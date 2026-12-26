package vuln

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/hibiken/asynq"
)

type captureQueue struct {
	tasks   []queue.PolicyVulnScanPayload
	taskIDs []string
}

func (c *captureQueue) EnqueueContext(_ context.Context, t *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	var p queue.PolicyVulnScanPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return nil, err
	}
	c.tasks = append(c.tasks, p)
	for _, o := range opts {
		if o.Type() == asynq.TaskIDOpt {
			c.taskIDs = append(c.taskIDs, o.Value().(string))
		}
	}
	return &asynq.TaskInfo{}, nil
}

func TestAHostOfflineWhenScanningTurnedOnScansOnceWhenItReconnects(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	bg := context.Background()
	for _, h := range []struct{ id, os string }{{"h", "linux"}, {"off", "linux"}, {"win", "Windows"}, {"old", "linux"}} {
		if _, err := d.Exec(bg, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, vuln_scan_enabled_at)
		    VALUES ($1, $1, $2, '1', NOW(), 'api-' || $1, $1, NOW())`, h.id, h.os); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Exec(bg, `INSERT INTO host_policy_overrides (host_id, settings) SELECT id, '{"version":1,"integrations":{"vuln_scanning_enabled":true}}' FROM hosts WHERE id <> 'off'`); err != nil {
		t.Fatal(err)
	}
	reg := agentregistry.New()
	for _, api := range []string{"api-h", "api-off", "api-win"} {
		reg.Register(api, false, "ctx-a.example.com", AgentCapability)
	}
	reg.Register("api-old", false, "ctx-a.example.com")
	ps := store.NewPoliciesStore(d)
	flips := handler.NewVulnScanFlips(policy.NewResolver(ps))
	q := &captureQueue{}
	flips.SetQueue(q)
	flips.UseStore(ps)
	flips.UseRegistry(reg)
	ctx := hostctx.WithEntry(hostctx.WithDB(bg, d), &hostctx.Entry{Host: "ctx-a.example.com"})
	agents := &fakeAgents{info: map[string]agentregistry.ConnectionInfo{
		"api-h": {Connected: true, Scope: "ctx-a.example.com", Capabilities: []string{AgentCapability}}}}

	flips.Reconnected(ctx, "api-h")
	flips.Reconnected(ctx, "api-h")
	flips.Reconnected(ctx, "api-off")
	flips.Reconnected(ctx, "api-win")
	flips.Reconnected(ctx, "api-old")
	if len(q.tasks) != 2 {
		t.Fatalf("only h can scan: %+v", q.tasks)
	}
	for _, id := range q.taskIDs {
		if !strings.HasPrefix(id, "policy-vuln-reconnect:ctx-a.example.com:h:") {
			t.Errorf("each reconnect scan carries the host's task ID, so the queue keeps one: %v", q.taskIDs)
		}
	}
	if len(q.taskIDs) != 2 {
		t.Errorf("task IDs %v, want one for each reconnect", q.taskIDs)
	}
	for _, p := range q.tasks {
		if p.Host != "ctx-a.example.com" || !slices.Equal(p.HostIDs, []string{"h"}) {
			t.Errorf("task %+v", p)
		}
		if err := runPolicyVulnScan(ctx, d, agents, nil, p); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(agents.sends, []string{"api-h"}) {
		t.Errorf("two reconnects within the hour must scan once: %v", agents.sends)
	}
	if _, err := d.Exec(bg, `INSERT INTO vuln_inventories (host_id, collected_at, inventory) VALUES ('h', NOW(), '{}')`); err != nil {
		t.Fatal(err)
	}
	q.tasks = nil
	flips.Reconnected(ctx, "api-h")
	if len(q.tasks) != 0 {
		t.Errorf("a host that sent an inventory since scanning turned on: %+v", q.tasks)
	}
}
