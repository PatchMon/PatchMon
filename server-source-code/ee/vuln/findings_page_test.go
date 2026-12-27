package vuln

import (
	"encoding/json"
	"fmt"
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
	page := func(query string) (hosts []string, total int) {
		t.Helper()
		rec := httptest.NewRecorder()
		a.listFindings(rec, httptest.NewRequest(http.MethodGet, "/?"+query, nil))
		var out struct {
			Items []struct {
				Host string `json:"host_id"`
				Kind string `json:"kind"`
			} `json:"items"`
			Total int `json:"total"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		for _, i := range out.Items {
			hosts = append(hosts, i.Host+i.Kind)
		}
		return hosts, out.Total
	}
	if got, total := page(""); len(got) != 500 || total != 1200 {
		t.Errorf("without a page: %d of %d", len(got), total)
	}
	seen := map[string]bool{}
	for n := 1; n <= 3; n++ {
		got, total := page(fmt.Sprintf("kind=port&page=%d&page_size=500", n))
		if total != 600 {
			t.Errorf("page %d: total %d", n, total)
		}
		for _, h := range got {
			seen[h] = true
		}
	}
	if len(seen) != 600 {
		t.Errorf("%d different findings on all pages, want 600", len(seen))
	}
	if got, total := page("host_id=h7"); len(got) != 2 || total != 2 {
		t.Errorf("one host: %d of %d", len(got), total)
	}
	if got, _ := page("page=9223372036854775807&page_size=500"); len(got) != 0 {
		t.Errorf("a page far away: %d", len(got))
	}
}
