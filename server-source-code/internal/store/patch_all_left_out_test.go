package store

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"testing"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestPatchAllPlanFollowsTheAgent(t *testing.T) {
	raw, err := os.ReadFile("../../../agent-source-code/internal/packages/testdata/patch_all_left_out.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name         string   `json:"name"`
		BrowseOnly   bool     `json:"browse_only"`
		Categories   []string `json:"categories"`
		ReportedType string   `json:"reported_type"`
		LeftOut      string   `json:"left_out"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("%d cases, %v", len(cases), err)
	}
	d, ctx := pgtest.Open(t), context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := d.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	host := uuid.NewString()
	exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, agent_version, created_at, updated_at)
		VALUES ($1, $1, 'Windows 11', '10', 'active', $1, $1, '2.2.0', NOW(), NOW())`, host)
	add := func(name, columns, values string, args ...any) string {
		t.Helper()
		id := uuid.NewString()
		exec(`INSERT INTO packages (id, name, created_at, updated_at) VALUES ($1, $2, NOW(), NOW())`, id, name+" "+id)
		exec(`INSERT INTO host_packages (id, host_id, package_id, current_version, needs_update, last_checked, `+columns+`)
			VALUES ($1, $2, $1, 'pending', true, NOW(), `+values+`)`, append([]any{id, host}, args...)...)
		return id
	}
	want := map[string]string{}
	left, updates := map[string]int{}, 0
	for _, c := range cases {
		cats, _ := json.Marshal(append([]string{}, c.Categories...))
		want[add(c.Name, "wua_guid, wua_browse_only, wua_update_type, wua_categories", "$3, $4, $5, $6", uuid.NewString(), c.BrowseOnly, c.ReportedType, cats)] = c.LeftOut
		if c.LeftOut == "" {
			updates++
		} else {
			left[c.LeftOut]++
		}
	}
	want[add("app", "winget_id", "'A.App'")] = ""
	want[add("pinned app", "winget_id, winget_pinned", "'A.Pinned', true")] = LeftOutNotPatchable
	want[add("app without an ID", "category", "'Application'")] = LeftOutNotPatchable
	want[add("Store app", "winget_id, winget_store_app", "'9NBLGGH4NNS1', true")] = LeftOutStoreApp
	left[LeftOutNotPatchable], left[LeftOutStoreApp] = 2, 1

	hosts := NewHostsStore(d)
	plan, err := hosts.PatchAllPlan(ctx, host, "Windows 11")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Updates != updates || plan.Apps != 1 || !maps.Equal(plan.LeftOut, left) {
		t.Errorf("plan = %+v, want %d updates, 1 app and %v left out", plan, updates, left)
	}
	stats, err := hosts.PackageStats(ctx, host)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Outdated != len(want) {
		t.Errorf("the total is %d, want all %d pending", stats.Outdated, len(want))
	}

	exec(`UPDATE hosts SET agent_version = '2.1.0' WHERE id = $1`, host)
	if plan, _ = hosts.PatchAllPlan(ctx, host, "Windows 11"); plan.LeftOut[LeftOutStoreApp] != 0 || plan.LeftOut[LeftOutNotPatchable] != 3 {
		t.Errorf("an agent that cannot patch Store apps: %+v", plan)
	}
	exec(`UPDATE hosts SET agent_version = '2.2.0' WHERE id = $1`, host)
	if plan, err = hosts.PatchAllPlan(ctx, host, "Ubuntu"); plan != nil || err != nil {
		t.Errorf("a Linux host has a plan: %+v, %v", plan, err)
	}

	ids := []string{}
	for id := range want {
		ids = append(ids, id)
	}
	refs, err := d.Queries.GetHostRefsForPackageIDs(ctx, db.GetHostRefsForPackageIDsParams{Column1: ids, HostID: &host})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range refs {
		p := Patchability{Patchable: r.Patchable, NotPatchableReason: r.NotPatchableReason, PatchSource: r.PatchSource,
			WUABrowseOnly: r.WuaBrowseOnly, WUAUpdateType: r.WuaUpdateType, IsFeatureUpgrade: r.IsFeatureUpgrade}
		p.applyStoreAppGate(r.AgentVersion)
		if got := p.PatchAllLeftOut; got != want[r.PackageID] {
			t.Errorf("%s in the package list: left out as %q, want %q", r.PackageID, got, want[r.PackageID])
		}
	}
	if len(refs) != len(want) {
		t.Errorf("%d rows in the package list, want %d", len(refs), len(want))
	}
}
