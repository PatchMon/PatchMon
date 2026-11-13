package vuln

import (
	"context"
	"encoding/json"
	"slices"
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

type captureQueue struct{ tasks []queue.PolicyVulnScanPayload }

func (c *captureQueue) EnqueueContext(_ context.Context, t *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	var p queue.PolicyVulnScanPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return nil, err
	}
	c.tasks = append(c.tasks, p)
	return &asynq.TaskInfo{}, nil
}

func TestAHostOfflineWhenScanningTurnedOnScansOnceWhenItReconnects(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	bg := context.Background()
	for _, id := range []string{"h", "off"} {
		if _, err := d.Exec(bg, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, vuln_scan_enabled_at)
		    VALUES ($1, $1, 'linux', '1', NOW(), 'api-' || $1, $1, NOW())`, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Exec(bg, `INSERT INTO host_policy_overrides (host_id, settings) VALUES ('h', '{"version":1,"integrations":{"vuln_scanning_enabled":true}}')`); err != nil {
		t.Fatal(err)
	}
	ps := store.NewPoliciesStore(d)
	flips := handler.NewVulnScanFlips(policy.NewResolver(ps))
	q := &captureQueue{}
	flips.SetQueue(q)
	flips.UseStore(ps)
	ctx := hostctx.WithEntry(hostctx.WithDB(bg, d), &hostctx.Entry{Host: "ctx-a.example.com"})
	agents := &fakeAgents{info: map[string]agentregistry.ConnectionInfo{
		"api-h": {Connected: true, Scope: "ctx-a.example.com", Capabilities: []string{AgentCapability}}}}

	flips.Reconnected(ctx, "api-h")
	flips.Reconnected(ctx, "api-h")
	flips.Reconnected(ctx, "api-off")
	if len(q.tasks) != 2 {
		t.Fatalf("tasks %+v", q.tasks)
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
