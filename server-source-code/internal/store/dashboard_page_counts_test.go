package store

import (
	"context"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestHostsListPageCountsMatchPerHostAggregate(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	exec := func(sql string, args ...interface{}) {
		t.Helper()
		if _, err := d.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`DELETE FROM host_packages`)
	exec(`DELETE FROM hosts WHERE friendly_name LIKE 'pagecounts-%'`)
	exec(`INSERT INTO packages (id, name, updated_at)
		SELECT 'pc-pkg-' || g, 'pc-pkg-' || g, NOW() FROM generate_series(1, 40) g
		ON CONFLICT DO NOTHING`)
	exec(`INSERT INTO hosts (id, friendly_name, hostname, os_type, os_version, api_id, api_key, updated_at)
		SELECT 'pc-host-' || g, 'pagecounts-' || lpad(g::text, 4, '0'), 'pc' || lpad(g::text, 4, '0'),
			'linux', '1', 'pc-api-' || g, 'pc-key-' || g, NOW()
		FROM generate_series(1, 130) g`)
	exec(`INSERT INTO host_packages (id, host_id, package_id, current_version, needs_update, is_security_update)
		SELECT 'pc-hp-' || h || '-' || p, 'pc-host-' || h, 'pc-pkg-' || p, '1',
			(p % 3 = 0 AND h % 7 <> 0), (p % 6 = 0 AND h % 5 <> 0)
		FROM generate_series(1, 130) h, generate_series(1, 40) p
		WHERE p <= (h % 40) + 1`)

	s := NewDashboardStore(d)
	for _, limit := range []int{50, 120} {
		res, err := s.GetHostsWithCounts(ctx, HostsListParams{Search: "pagecounts-", Sort: "hostname", Order: "asc", Limit: limit})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Items) != limit || res.Total != 130 {
			t.Fatalf("limit %d: got %d items, total %d", limit, len(res.Items), res.Total)
		}
		for _, it := range res.Items {
			id, _ := it["id"].(string)
			var upd, sec, total int
			if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FILTER (WHERE needs_update), COUNT(*) FILTER (WHERE needs_update AND is_security_update), COUNT(*)
				FROM host_packages WHERE host_id = $1`, id).Scan(&upd, &sec, &total); err != nil {
				t.Fatal(err)
			}
			if it["updatesCount"] != int32(upd) || it["securityUpdatesCount"] != int32(sec) || it["totalPackagesCount"] != int32(total) {
				t.Fatalf("host %s: got %v/%v/%v want %d/%d/%d", id, it["updatesCount"], it["securityUpdatesCount"], it["totalPackagesCount"], upd, sec, total)
			}
		}
	}

	exec(`DELETE FROM host_packages WHERE host_id = 'pc-host-1'`)
	res, err := s.GetHostsWithCounts(ctx, HostsListParams{Search: "pagecounts-0001", Sort: "hostname", Order: "asc", Limit: 10})
	if err != nil || len(res.Items) != 1 {
		t.Fatalf("host without packages: err=%v items=%d", err, len(res.Items))
	}
	if res.Items[0]["totalPackagesCount"] != int32(0) || res.Items[0]["updatesCount"] != int32(0) {
		t.Fatalf("host without packages must report zero counts, got %v", res.Items[0])
	}
}
