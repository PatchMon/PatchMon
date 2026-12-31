package store

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestAgentActivityPagesWithEqualTimestamps(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	host := insertRebootTestHost(t, d)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := d.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}

	const perKind = 20
	const at = "2026-12-01 10:00:00"
	var want []string
	for i := range perKind {
		id := fmt.Sprintf("%s-%02d", host, (i*7)%perKind)
		exec(`INSERT INTO update_history (id, host_id, packages_count, security_count, status, timestamp, report_type)
			VALUES ($1, $2, 0, 0, 'success', $3::text::timestamp, 'ping')`, id, host, at)
		exec(`INSERT INTO job_history (id, job_id, queue_name, job_name, host_id, status, created_at, updated_at)
			VALUES ($1, $1, 'agent-commands', 'report_now', $2, 'completed', $3::text::timestamp, NOW())`, id, host, at)
		exec(`INSERT INTO host_reboots (id, host_id, status, source, created_at)
			VALUES ($1, $2, 'completed', 'manual', $3::text::timestamp)`, id, host, at)
		want = append(want, "report/"+id, "job/"+id, "reboot/"+id)
	}
	slices.Sort(want)
	newest := "report/" + host + "-newest"
	exec(`INSERT INTO update_history (id, host_id, packages_count, security_count, status, timestamp, report_type)
		VALUES ($1, $2, 0, 0, 'success', $3::text::timestamp + interval '1 minute', 'ping')`, host+"-newest", host, at)
	want = append([]string{newest}, want...)

	const pageSize = 7
	activity := NewAgentActivityStore(d)
	var got []string
	for offset := 0; offset < len(want); offset += pageSize {
		rows, total, err := activity.List(ctx, ListAgentActivityParams{HostID: host, Limit: pageSize, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		if total != int64(len(want)) {
			t.Fatalf("total %d, want %d", total, len(want))
		}
		for _, r := range rows {
			got = append(got, r.Kind+"/"+r.ID)
		}
	}

	seen := map[string]int{}
	for _, row := range got {
		seen[row]++
	}
	for _, row := range want {
		if seen[row] != 1 {
			t.Errorf("%s is on %d pages, want 1", row, seen[row])
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("order across pages:\n got %v\nwant %v", got, want)
	}
}
