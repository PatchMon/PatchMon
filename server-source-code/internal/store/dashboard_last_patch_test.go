package store

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestHostsListLastPatch(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	exec := func(sql string, args ...interface{}) {
		t.Helper()
		if _, err := d.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, h := range []string{"never", "dry", "failed", "late", "old", "stopping"} {
		exec(`INSERT INTO hosts (id, friendly_name, hostname, os_type, os_version, api_id, api_key, last_update, updated_at)
			VALUES ('lastp-' || $1::text, 'lastp-' || $1, $1, 'linux', '1', 'lastp-api-' || $1, 'lastp-key-' || $1, '2026-12-01', NOW())`, h)
	}
	run := func(host, id, status string, dry bool, created string, completed, scheduled *string) {
		t.Helper()
		exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, dry_run, created_at, completed_at, scheduled_at, agent_end_pending, updated_at)
			VALUES ($1::text, 'lastp-' || $2::text, $1, 'patch_all', $3, $4, $5::text::timestamp, $6::text::timestamp, $7::text::timestamp, $2 = 'stopping', NOW())`,
			"lastp-"+id, host, status, dry, created, completed, scheduled)
	}
	at := func(s string) *string { return &s }
	run("dry", "dry-1", "completed", true, "2026-12-01", at("2026-12-01"), nil)
	run("failed", "failed-1", "completed", false, "2026-10-01", at("2026-10-01 10:30"), nil)
	run("failed", "failed-2", "failed", false, "2026-11-01", at("2026-11-01 01:00"), nil)
	run("failed", "failed-3", "completed", true, "2026-11-02", at("2026-11-02"), nil)
	run("late", "late-1", "completed", false, "2026-09-01", at("2026-12-20 03:00"), nil)
	run("late", "late-2", "completed", false, "2026-10-05", at("2026-10-05 03:00"), nil)
	run("late", "late-3", "scheduled", false, "2026-12-21", nil, at("2027-01-05 02:00"))
	run("old", "old-1", "completed", false, "2026-01-01", at("2026-01-01 00:10"), nil)
	run("stopping", "stopping-1", "cancelled", false, "2026-12-01", nil, nil)

	want := map[string]string{
		"lastp-never":    `[null,null]`,
		"lastp-dry":      `[null,null]`,
		"lastp-failed":   `["2026-10-01T10:30:00Z",{"id":"lastp-failed-2","status":"failed","scheduled_at":null,"stopping":false}]`,
		"lastp-late":     `["2026-12-20T03:00:00Z",{"id":"lastp-late-3","status":"scheduled","scheduled_at":"2027-01-05T02:00:00Z","stopping":false}]`,
		"lastp-old":      `["2026-01-01T00:10:00Z",{"id":"lastp-old-1","status":"completed","scheduled_at":null,"stopping":false}]`,
		"lastp-stopping": `[null,{"id":"lastp-stopping-1","status":"cancelled","scheduled_at":null,"stopping":true}]`,
	}
	s := NewDashboardStore(d)
	list := func(sort, order string, limit, offset int) []string {
		t.Helper()
		res, err := s.GetHostsWithCounts(ctx, HostsListParams{Search: "lastp-", Sort: sort, Order: order, Limit: limit, Offset: offset,
			LastPatch: !strings.HasPrefix(sort, "last_patch")})
		if err != nil {
			t.Fatal(err)
		}
		if res.Total != len(want) {
			t.Fatalf("sort %s %s: total %d, want %d", sort, order, res.Total, len(want))
		}
		var ids []string
		for _, it := range res.Items {
			id, _ := it["id"].(string)
			ids = append(ids, id)
			got, err := json.Marshal([]interface{}{it["last_patched_at"], it["last_patch_run"]})
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != want[id] {
				t.Errorf("sort %s: host %s\n got %s\nwant %s", sort, id, got, want[id])
			}
		}
		return ids
	}

	for _, sort := range []string{"hostname", "updates"} {
		res, err := s.GetHostsWithCounts(ctx, HostsListParams{Search: "lastp-", Sort: sort, Limit: 50})
		if err != nil || len(res.Items) != len(want) {
			t.Fatalf("without the last patch: %v", err)
		}
		for _, key := range []string{"last_patched_at", "last_patch_run"} {
			if _, ok := res.Items[0][key]; ok {
				t.Errorf("sort %s: %s is returned without being asked for", sort, key)
			}
		}
	}
	for _, sort := range []string{"hostname", "updates", "security_updates"} {
		if ids := list(sort, "asc", 50, 0); len(ids) != len(want) {
			t.Errorf("sort %s: got %d hosts", sort, len(ids))
		}
	}
	for _, c := range []struct {
		sort, order string
		want        []string
	}{
		{"last_patched", "asc", []string{"old", "failed", "late", "dry", "never", "stopping"}},
		{"last_patched", "desc", []string{"late", "failed", "old", "dry", "never", "stopping"}},
		{"last_patch_status", "asc", []string{"stopping", "old", "failed", "late", "dry", "never"}},
		{"last_patch_status", "desc", []string{"late", "failed", "old", "stopping", "dry", "never"}},
	} {
		var paged []string
		for offset := 0; offset < len(want); offset += 2 {
			paged = append(paged, list(c.sort, c.order, 2, offset)...)
		}
		for i := range c.want {
			c.want[i] = "lastp-" + c.want[i]
		}
		if !slices.Equal(paged, c.want) {
			t.Errorf("%s %s: got %v, want %v", c.sort, c.order, paged, c.want)
		}
	}
}
