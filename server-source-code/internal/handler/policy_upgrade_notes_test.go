package handler

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestUpgradeNotesShowEveryHost(t *testing.T) {
	f := newPoliciesFixture(t)
	f.exec(`INSERT INTO hosts (id, friendly_name, hostname, os_type, os_version, updated_at, api_id, api_key)
		SELECT 'g' || n, CASE n WHEN 7 THEN '=cmd|x' ELSE 'host-' || lpad(n::TEXT, 4, '0') END, 'name-' || n, 'linux', '1', NOW(), 'g' || n, 'g' || n FROM generate_series(1, 260) n`)
	f.exec(`INSERT INTO policy_upgrade_notes (host_id, policy_name, kind, old_start, new_start)
		SELECT 'g' || n, CASE WHEN n <= 250 THEN 'Web' ELSE 'Db ' || n END, 'start_changed', '{"start":"delayed","minutes":30}', '{"start":"immediate"}' FROM generate_series(1, 260) n`)
	f.exec(`INSERT INTO policy_upgrade_notes (host_id, policy_name, kind, acknowledged_at) VALUES ('g1', 'Seen', 'delay_missing', NOW())`)
	get := func(h http.HandlerFunc, query string, want int) map[string]any {
		t.Helper()
		rec := f.do(h, http.MethodGet, "/?"+query, "")
		out := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if rec.Code != want {
			t.Fatalf("%s: %d %s", query, rec.Code, rec.Body.String())
		}
		return out
	}

	page := get(f.h.ListUpgradeNoteGroups, "kind=start_changed&limit=5", http.StatusOK)
	groups := page["groups"].([]any)
	first := groups[0].(map[string]any)
	if page["total"] != 11.0 || len(groups) != 5 || first["hosts"] != 250.0 || first["policy_name"] != "Web" || first["old_start"].(map[string]any)["minutes"] != 30.0 {
		t.Fatalf("groups: %v", page)
	}
	if rest := get(f.h.ListUpgradeNoteGroups, "kind=start_changed&limit=5&offset=10", http.StatusOK)["groups"].([]any); len(rest) != 1 {
		t.Errorf("last page of groups: %v", rest)
	}

	seen := map[string]bool{}
	for offset := 0; offset < 250; offset += 100 {
		out := get(f.h.ListUpgradeNoteHosts, fmt.Sprintf("kind=start_changed&group=%s&offset=%d", first["key"], offset), http.StatusOK)
		if out["total"] != 250.0 {
			t.Fatalf("total: %v", out["total"])
		}
		for _, h := range out["hosts"].([]any) {
			seen[h.(map[string]any)["host_id"].(string)] = true
		}
	}
	if len(seen) != 250 {
		t.Errorf("paging reached %d of 250 hosts", len(seen))
	}
	for search, want := range map[string]float64{"host-0042": 1, "NAME-42": 1, "%25": 0, "_": 0, "nothing": 0} {
		out := get(f.h.ListUpgradeNoteHosts, "kind=start_changed&group="+first["key"].(string)+"&search="+search, http.StatusOK)
		if out["total"] != want {
			t.Errorf("search %q: %v, want %v", search, out["total"], want)
		}
	}
	for _, q := range []string{"limit=-3", "limit=0", "limit=9999", "offset=-1"} {
		get(f.h.ListUpgradeNoteGroups, "kind=start_changed&"+q, http.StatusOK)
	}
	for _, h := range []http.HandlerFunc{f.h.ListUpgradeNoteGroups, f.h.ListUpgradeNoteHosts, f.h.ExportUpgradeNotes} {
		get(h, "kind=other", http.StatusBadRequest)
	}

	rec := f.do(f.h.ExportUpgradeNotes, http.MethodGet, "/?kind=start_changed", "")
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(rec.Body.String(), "\ufeff"))).ReadAll()
	if err != nil || len(rows) != 261 || !strings.Contains(rec.Header().Get("Content-Disposition"), "patchmon-start-changed-") {
		t.Fatalf("csv: %d rows, %v, %v", len(rows), err, rec.Header())
	}
	for _, row := range rows[1:] {
		if strings.HasPrefix(row[0], "=") || row[3] != "30 minutes after someone starts them" || row[4] != "immediate" {
			t.Errorf("csv row: %v", row)
		}
	}
	if rec := f.do(f.h.AcknowledgeUpgradeNotes, http.MethodPost, "/", `{"kind":"start_changed"}`); !strings.Contains(rec.Body.String(), `"acknowledged":260`) {
		t.Errorf("acknowledge: %s", rec.Body.String())
	}
	if out := get(f.h.ListUpgradeNoteGroups, "kind=start_changed", http.StatusOK); out["total"] != 0.0 {
		t.Errorf("after acknowledging: %v", out)
	}
}
