package vuln

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
)

func TestFindingsComeInPages(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	for _, sql := range []string{
		`INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at) SELECT 'h' || n, 'same', 'debian', '12', 'active', 'h' || n, 'k' || n, NOW(), NOW() FROM generate_series(1, 600) n`,
		`INSERT INTO host_security_findings (host_id, kind, ref, severity, title, first_seen, last_seen) SELECT 'h' || n, k, 'r', 'low', 't', NOW(), NOW() FROM generate_series(1, 600) n, unnest(ARRAY['port', 'user']) k`,
	} {
		if _, err := d.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	a := &api{d: server.ModuleDeps{DB: d}}
	page := func(query string) (rows []string, total int, next string) {
		t.Helper()
		rec := httptest.NewRecorder()
		a.listFindings(rec, httptest.NewRequest(http.MethodGet, "/?"+query, nil))
		var out struct {
			Items []struct {
				Host string `json:"host_id"`
				Kind string `json:"kind"`
			} `json:"items"`
			Total int    `json:"total"`
			Next  string `json:"next"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		for _, i := range out.Items {
			rows = append(rows, i.Host+i.Kind)
		}
		return rows, out.Total, out.Next
	}
	if got, total, next := page(""); len(got) != 500 || total != 1200 || next == "" {
		t.Errorf("without a page: %d of %d, next %q", len(got), total, next)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := d.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, between string
		want          int
	}{
		{"some go", `DELETE FROM host_security_findings WHERE kind = 'port' AND host_id IN (SELECT host_id FROM host_security_findings WHERE kind = 'port' ORDER BY host_id LIMIT 10)`, 600},
		{"some come", `INSERT INTO host_security_findings (host_id, kind, ref, severity, title) SELECT 'h' || n, 'port', 'new', 'critical', 't' FROM generate_series(11, 20) n`, 590},
	} {
		seen := map[string]int{}
		got, _, next := page("kind=port&page_size=200")
		for changed := false; ; got, _, next = page("kind=port&page_size=200&after=" + next) {
			for _, h := range got {
				seen[h]++
			}
			if next == "" {
				break
			}
			if !changed {
				exec(c.between)
				changed = true
			}
		}
		if len(seen) != c.want {
			t.Errorf("%s between two pages: %d findings", c.name, len(seen))
		}
		for h, n := range seen {
			if n != 1 {
				t.Errorf("%s between two pages: %s %d times", c.name, h, n)
			}
		}
	}
	if got, total, next := page("host_id=h7&kind=user"); len(got) != 1 || total != 1 || next != "" {
		t.Errorf("one host: %d of %d, next %q", len(got), total, next)
	}
	for _, after := range []string{"x", "W10", "WyJhIl0", "bnVsbA"} {
		rec := httptest.NewRecorder()
		if a.listFindings(rec, httptest.NewRequest(http.MethodGet, "/?after="+after, nil)); rec.Code != http.StatusBadRequest {
			t.Errorf("after=%s: %d", after, rec.Code)
		}
	}
}
