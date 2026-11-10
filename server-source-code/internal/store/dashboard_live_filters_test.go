package store

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestHostsListLiveFilters(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	s := NewDashboardStore(d)
	interval := time.Duration(UpdateIntervalMinutes(ctx, s)) * time.Minute
	cleanup := func() { _, _ = d.Exec(ctx, `DELETE FROM hosts WHERE id LIKE 'livef-%'`) }
	cleanup()
	t.Cleanup(cleanup)

	hosts := []struct {
		id      string
		age     time.Duration
		status  string
		os      string
		online  bool
		wantRep string
	}{
		{"livef-fresh-on", 0, "active", "Ubuntu", true, "reporting"},
		{"livef-fresh-off", 0, "active", "Debian", false, "reporting"},
		{"livef-inside-off", interval - 15*time.Second, "active", "Debian", false, "reporting"},
		{"livef-future-off", -time.Hour, "active", "Debian", false, "reporting"},
		{"livef-past1-on", interval + 15*time.Second, "active", "Ubuntu", true, "overdue"},
		{"livef-past1-off", interval + 15*time.Second, "active", "Debian", false, "stale"},
		{"livef-past2-on", 2*interval + 15*time.Second, "active", "Ubuntu", true, "overdue"},
		{"livef-past2-off", 2*interval + 15*time.Second, "inactive", "Ubuntu", false, "stale"},
		{"livef-pending-on", 10 * interval, "pending", "Debian", true, "awaiting"},
		{"livef-pending-off", 0, "pending", "Ubuntu", false, "awaiting"},
	}
	var connected []string
	for _, h := range hosts {
		if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, last_update, api_id, api_key, updated_at)
			VALUES ($1, $1, $2, '1', $3, (now() AT TIME ZONE 'UTC') - make_interval(secs => $4), $1 || '-api', $1, now())`,
			h.id, h.os, h.status, h.age.Seconds()); err != nil {
			t.Fatal(err)
		}
		if h.online {
			connected = append(connected, h.id+"-api")
		}
	}
	connected = append(connected, "livef-not-a-host-api")

	list := func(p HostsListParams) []string {
		t.Helper()
		p.Search, p.Limit, p.ConnectedAPIIDs = "livef-", 50, connected
		res, err := s.GetHostsWithCounts(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		if res.Total != len(res.Items) {
			t.Fatalf("total %d disagrees with %d items", res.Total, len(res.Items))
		}
		ids := make([]string, 0, len(res.Items))
		for _, it := range res.Items {
			ids = append(ids, it["id"].(string))
		}
		sort.Strings(ids)
		return ids
	}
	want := func(pred func(i int) bool) []string {
		var ids []string
		for i, h := range hosts {
			if pred(i) {
				ids = append(ids, h.id)
			}
		}
		sort.Strings(ids)
		return ids
	}
	check := func(name string, got, exp []string) {
		t.Helper()
		if fmt.Sprint(got) != fmt.Sprint(exp) {
			t.Errorf("%s: got %v want %v", name, got, exp)
		}
	}

	for _, rep := range []string{"reporting", "overdue", "stale", "awaiting"} {
		check("reporting="+rep, list(HostsListParams{Reporting: rep}), want(func(i int) bool { return hosts[i].wantRep == rep }))
		check("reporting="+rep+" sorted by updates", list(HostsListParams{Reporting: rep, Sort: "updates"}), want(func(i int) bool { return hosts[i].wantRep == rep }))
	}
	check("connected", list(HostsListParams{Connection: "connected"}), want(func(i int) bool { return hosts[i].online }))
	check("offline", list(HostsListParams{Connection: "offline"}), want(func(i int) bool { return !hosts[i].online }))
	check("offline stale debian", list(HostsListParams{Connection: "offline", Reporting: "stale", Columns: HostColumnFilters{OS: []string{"debian"}}}),
		want(func(i int) bool { return !hosts[i].online && hosts[i].wantRep == "stale" && hosts[i].os == "Debian" }))
	check("no live filter ignores the set", list(HostsListParams{}), want(func(int) bool { return true }))

	res, err := s.GetHostsWithCounts(ctx, HostsListParams{Search: "livef-", Limit: 50, Connection: "connected"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 0 {
		t.Fatalf("an empty connected set must match no connected hosts, got %d", res.Total)
	}

	facet := func(column string, p HostsListParams) map[string]int {
		t.Helper()
		p.Search, p.ConnectedAPIIDs = "livef-", connected
		fr, err := s.GetHostColumnFacet(ctx, column, "", 50, p)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int{}
		for _, v := range fr.Values {
			out[v.Value] = v.Count
		}
		return out
	}
	check("reporting facet ignores its own filter", []string{fmt.Sprint(facet("reporting", HostsListParams{Reporting: "stale"}))},
		[]string{fmt.Sprint(map[string]int{"reporting": 4, "overdue": 2, "stale": 2, "awaiting": 2})})
	check("connection facet honours reporting", []string{fmt.Sprint(facet("connection", HostsListParams{Reporting: "reporting", Connection: "connected"}))},
		[]string{fmt.Sprint(map[string]int{"connected": 1, "offline": 3})})
}
