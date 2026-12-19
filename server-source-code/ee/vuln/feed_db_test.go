package vuln

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestFeedStoreAgainstPostgres(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := d.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
	    VALUES ('h1', 'alpha', 'linux', '1', NOW(), 'a1', 'k1'), ('h2', 'beta', 'linux', '1', NOW(), 'a2', 'k2'), ('h3', 'gamma', 'linux', '1', NOW(), 'a3', 'k3')`)
	for _, id := range []string{"CVE-2024-0001", "CVE-2024-0002", "CVE-2024-0003"} {
		if _, err := d.Queries.UpsertVulnCve(ctx, cveParams(id, json.RawMessage(`{"cvss":{"score":5,"severity":"MEDIUM"}}`))); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO host_vulnerabilities (host_id, cve_id, package_name, source, status) VALUES
	    ('h1', 'CVE-2024-0001', 'openssl', 'package', 'fixable'), ('h1', 'CVE-2024-0001', 'libssl3', 'package', 'fixable'),
	    ('h2', 'CVE-2024-0001', 'openssl', 'package', 'fixable'), ('h3', 'CVE-2024-0002', 'xz', 'package', 'no_fix')`)
	exec(`INSERT INTO vuln_match_cache (item_key, kind, status, hits, total) VALUES
	    ('pkg:deb/debian/openssl@1', 'purl', 'ok', '[{"id":"CVE-2024-0001"},{"id":"CVE-2024-0009"}]', 2),
	    ('pkg:deb/debian/xz@1', 'purl', 'ok', '[{"id":"CVE-2024-0002"}]', 1)`)
	exec(`INSERT INTO vuln_inventories (host_id, collected_at, inventory) VALUES ('h1', NOW(), '{}'), ('h2', NOW(), '{}')`)
	exec(`INSERT INTO vuln_scans (id, host_id, status) VALUES ('s2', 'h2', 'matching')`)

	s := dbFeedStore{d: d}
	held, err := s.held(ctx, []string{"CVE-2024-0001", "CVE-2024-0404"})
	if err != nil || len(held) != 1 || held["CVE-2024-0001"].Severity != "medium" {
		t.Fatalf("held %+v %v", held, err)
	}
	sample, err := s.hostSample(ctx, []string{"CVE-2024-0001", "CVE-2024-0002", "CVE-2024-0003"})
	if err != nil {
		t.Fatal(err)
	}
	if h := sample["CVE-2024-0001"]; h.Total != 2 || len(h.Hosts) != 2 || h.Hosts[0].Name != "alpha" || h.Hosts[1].Name != "beta" {
		t.Fatalf("sample %+v", h)
	}
	if _, ok := sample["CVE-2024-0003"]; ok {
		t.Fatal("a CVE no host has open was sampled")
	}
	hosts, err := s.hostsFor(ctx, []string{"CVE-2024-0001"})
	slices.Sort(hosts)
	if err != nil || !slices.Equal(hosts, []string{"h1", "h2"}) {
		t.Fatalf("hosts %v %v", hosts, err)
	}
	rescan, err := d.Queries.ListVulnRescanHosts(ctx, []string{"h1", "h2", "h3"})
	if err != nil || !slices.Equal(rescan, []string{"h1"}) {
		t.Fatalf("rescan hosts %v %v (h2 is mid-scan, h3 has no inventory)", rescan, err)
	}

	cvss := float32(9.8)
	cursor := "e.42"
	plan := &feedPlan{
		order: []string{"CVE-2024-0001", "CVE-2024-0002"},
		updates: map[string]heldCVE{
			"CVE-2024-0001": {Severity: "critical", CVSS: &cvss, KEV: true, ExploitSources: []string{"metasploit"}, FixedIn: new(3)},
			"CVE-2024-0002": {Severity: "medium", Rejected: true},
		},
		reject:     []string{"CVE-2024-0002"},
		invalidate: []string{"CVE-2024-0001"},
	}
	if err := s.commit(ctx, plan, &cursor); err != nil {
		t.Fatal(err)
	}
	c, err := d.Queries.GetVulnCve(ctx, "CVE-2024-0001")
	if err != nil || c.Severity != "critical" || !c.Kev || c.Cvss == nil || *c.Cvss != cvss {
		t.Fatalf("updated cve %+v %v", c, err)
	}
	h1, err := s.held(ctx, []string{"CVE-2024-0001", "CVE-2024-0002"})
	if err != nil {
		t.Fatal(err)
	}
	if got := h1["CVE-2024-0001"]; !slices.Equal(got.ExploitSources, []string{"metasploit"}) || got.FixedIn == nil || *got.FixedIn != 3 || got.WindowsFixes != nil || len(got.Doc) == 0 {
		t.Fatalf("held after commit %+v", got)
	}
	if got := h1["CVE-2024-0002"]; got.ExploitSources != nil || got.FixedIn != nil {
		t.Fatalf("unknown lists became known: %+v", got)
	}
	var open, cached int
	if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FROM host_vulnerabilities WHERE cve_id = 'CVE-2024-0002'`).Scan(&open); err != nil || open != 0 {
		t.Fatalf("rejected cve still open on %d hosts %v", open, err)
	}
	if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FROM vuln_match_cache`).Scan(&cached); err != nil || cached != 1 {
		t.Fatalf("match cache rows %d %v, want only the xz row left", cached, err)
	}
	rejected, err := d.Queries.ListRejectedVulnCveIDs(ctx, []string{"CVE-2024-0001", "CVE-2024-0002"})
	if err != nil || !slices.Equal(rejected, []string{"CVE-2024-0002"}) {
		t.Fatalf("rejected %v %v", rejected, err)
	}
	rows, err := dropRejected(ctx, d.Queries, []vulnRow{{CVE: "CVE-2024-0001"}, {CVE: "CVE-2024-0002"}})
	if err != nil || len(rows) != 1 || rows[0].CVE != "CVE-2024-0001" {
		t.Fatalf("dropRejected %+v %v", rows, err)
	}
	if newly, err := d.Queries.UpsertVulnCve(ctx, cveParams("CVE-2024-0002", json.RawMessage(`{"cvss":{"score":5,"severity":"MEDIUM"}}`))); err != nil || newly {
		t.Fatalf("refresh without status: newly %v err %v", newly, err)
	}
	if again, _ := d.Queries.ListRejectedVulnCveIDs(ctx, []string{"CVE-2024-0002"}); len(again) != 1 {
		t.Fatal("a refresh without a status cleared the rejected mark")
	}
	if _, err := d.Queries.UpsertVulnCve(ctx, cveParams("CVE-2024-0002", json.RawMessage(`{"flags":{"status":"published"}}`))); err != nil {
		t.Fatal(err)
	}
	if again, _ := d.Queries.ListRejectedVulnCveIDs(ctx, []string{"CVE-2024-0002"}); len(again) != 0 {
		t.Fatal("a refresh saying published left the CVE rejected")
	}
	if newly, err := d.Queries.UpsertVulnCve(ctx, cveParams("CVE-2024-0003", json.RawMessage(`{"flags":{"status":"REJECTED"}}`))); err != nil || !newly {
		t.Fatalf("transition to rejected: newly %v err %v", newly, err)
	}
	if newly, err := d.Queries.UpsertVulnCve(ctx, cveParams("CVE-2024-0003", json.RawMessage(`{"flags":{"status":"rejected"}}`))); err != nil || newly {
		t.Fatalf("already rejected: newly %v err %v", newly, err)
	}
	if again, _ := d.Queries.ListRejectedVulnCveIDs(ctx, []string{"CVE-2024-0003"}); len(again) != 1 {
		t.Fatal("a refresh saying rejected did not mark the CVE")
	}
	if newly, err := d.Queries.UpsertVulnCve(ctx, cveParams("CVE-2024-0004", json.RawMessage(`{"flags":{"status":"rejected"}}`))); err != nil || !newly {
		t.Fatalf("inserted as rejected: newly %v err %v", newly, err)
	}
	if err := s.resetLists(ctx, []string{"CVE-2024-0001"}); err != nil {
		t.Fatal(err)
	}
	if h, _ := s.held(ctx, []string{"CVE-2024-0001"}); h["CVE-2024-0001"].FixedIn != nil || h["CVE-2024-0001"].ExploitSources != nil {
		t.Fatalf("lists not reset: %+v", h["CVE-2024-0001"])
	}
	if again, _ := d.Queries.ListRejectedVulnCveIDs(ctx, []string{"CVE-2024-0004"}); len(again) != 1 {
		t.Fatal("a new CVE inserted as rejected was not marked")
	}
	s.audit(ctx, auditCVEsRejected, map[string]any{"cves": []string{"CVE-2024-0002"}})
	var audits int
	if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE event = $1`, auditCVEsRejected).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("audit rows %d %v", audits, err)
	}

	ids, err := s.heldIDsAfter(ctx, "CVE-2024-0001", 1)
	if err != nil || !slices.Equal(ids, []string{"CVE-2024-0002"}) {
		t.Fatalf("held ids after %v %v", ids, err)
	}

	st, err := loadFeedState(ctx, d)
	if err != nil || st == nil || st.Cursor != "e.42" {
		t.Fatalf("state after commit %+v %v", st, err)
	}
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	want := feedState{Cursor: "e.42", NextPollAt: now.Add(feedEvery), Status: feedStatusNotLicensed, StoppedLicence: licenceHash("doc"), Failures: 2, LastError: "x", LastPolledAt: &now, LastSuccessAt: &now}
	if err := saveFeedState(ctx, d, want); err != nil {
		t.Fatal(err)
	}
	got, err := loadFeedState(ctx, d)
	if err != nil || got.Cursor != want.Cursor || !got.NextPollAt.Equal(want.NextPollAt) || got.Status != want.Status ||
		got.StoppedLicence != want.StoppedLicence || got.Failures != 2 || got.LastError != "x" || got.LastSuccessAt == nil || !got.LastSuccessAt.Equal(now) {
		t.Fatalf("round trip %+v %v", got, err)
	}
	if err := s.setCursor(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := loadFeedState(ctx, d); got.Cursor != "" || got.Status != feedStatusNotLicensed {
		t.Fatalf("cleared cursor %+v", got)
	}
	if err := s.setResync(ctx, true, "CVE-2024-0001", "e2.5"); err != nil {
		t.Fatal(err)
	}
	if err := saveFeedState(ctx, d, want); err != nil {
		t.Fatal(err)
	}
	if got, _ := loadFeedState(ctx, d); !got.ResyncActive || got.ResyncAfter != "CVE-2024-0001" || got.ResyncCursor != "e2.5" {
		t.Fatalf("resync progress lost: %+v", got)
	}
	if err := s.setResync(ctx, false, "", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := loadFeedState(ctx, d); got.ResyncActive || got.ResyncAfter != "" || got.ResyncCursor != "" {
		t.Fatalf("resync not cleared: %+v", got)
	}

	var types []string
	r, err := d.Raw(ctx, `SELECT alert_type FROM alert_config WHERE alert_type LIKE 'vuln_%' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	for r.Next() {
		var s string
		_ = r.Scan(&s)
		types = append(types, s)
	}
	r.Close()
	if !slices.Equal(types, []string{eventEscalated, eventFixAvailable}) {
		t.Fatalf("alert types %v", types)
	}
}
