package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

func TestParseBoolQuery(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]bool{"true": true, "1": true, "TRUE": true, "false": false, "0": false, "": false, "maybe": false} {
		if got := parseBoolQuery(in); got != want {
			t.Errorf("parseBoolQuery(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestRepositoriesStaleFilter(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	h := NewRepositoriesHandler(store.NewRepositoriesStore(d))
	prefix := "stale" + uuid.NewString()[:8]

	exec := func(sql string, args ...interface{}) {
		t.Helper()
		if _, err := d.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	hostID := "h-" + uuid.NewString()
	exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), $1, $1)`, hostID)
	t.Cleanup(func() { _, _ = d.Exec(ctx, `DELETE FROM hosts WHERE id = $1`, hostID) })

	mkRepo := func(suffix string, active, linked bool) string {
		id := "r-" + uuid.NewString()
		exec(`INSERT INTO repositories (id, name, url, distribution, components, repo_type, is_active, updated_at) VALUES ($1, $2, $3, 'stable', 'main', 'deb', $4, NOW())`,
			id, prefix+"-"+suffix, "http://"+prefix+"-"+suffix+".example/", active)
		t.Cleanup(func() { _, _ = d.Exec(ctx, `DELETE FROM repositories WHERE id = $1`, id) })
		if linked {
			exec(`INSERT INTO host_repositories (id, host_id, repository_id) VALUES ($1, $2, $3)`, uuid.NewString(), hostID, id)
		}
		return id
	}
	staleActive := mkRepo("a", true, false)
	staleInactive := mkRepo("b", false, false)
	linked := mkRepo("c", true, true)

	type page struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
		Total int `json:"total"`
	}
	list := func(extra url.Values) page {
		t.Helper()
		q := url.Values{"search": {prefix}, "limit": {"50"}}
		for k, v := range extra {
			q[k] = v
		}
		rec := httptest.NewRecorder()
		h.List(rec, httptest.NewRequest(http.MethodGet, "/repositories?"+q.Encode(), nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		var p page
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ids := func(p page) map[string]bool {
		m := map[string]bool{}
		for _, it := range p.Items {
			m[it.ID] = true
		}
		return m
	}

	for _, tc := range []struct {
		name  string
		q     url.Values
		want  []string
		other []string
	}{
		{"absent", nil, []string{staleActive, staleInactive, linked}, nil},
		{"false", url.Values{"stale": {"false"}}, []string{staleActive, staleInactive, linked}, nil},
		{"invalid ignored", url.Values{"stale": {"maybe"}}, []string{staleActive, staleInactive, linked}, nil},
		{"true", url.Values{"stale": {"true"}}, []string{staleActive, staleInactive}, []string{linked}},
		{"true and active", url.Values{"stale": {"true"}, "status": {"active"}}, []string{staleActive}, []string{staleInactive, linked}},
		{"true and narrower search", url.Values{"stale": {"true"}, "search": {prefix + "-b"}}, []string{staleInactive}, []string{staleActive, linked}},
		{"true and host", url.Values{"stale": {"true"}, "host": {hostID}}, nil, []string{staleActive, staleInactive, linked}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := list(tc.q)
			got := ids(p)
			if p.Total != len(tc.want) || len(got) != len(tc.want) {
				t.Fatalf("total=%d items=%d, want %d", p.Total, len(got), len(tc.want))
			}
			for _, id := range tc.want {
				if !got[id] {
					t.Errorf("missing %s", id)
				}
			}
			for _, id := range tc.other {
				if got[id] {
					t.Errorf("unexpected %s", id)
				}
			}
		})
	}
}

func TestRepositoriesStatsStaleCount(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	h := NewRepositoriesHandler(store.NewRepositoriesStore(d))

	stale := func() (int, int) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.GetStats(rec, httptest.NewRequest(http.MethodGet, "/repositories/stats/summary", nil))
		var s struct {
			Total int `json:"totalRepositories"`
			Stale int `json:"staleRepositories"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		lrec := httptest.NewRecorder()
		h.List(lrec, httptest.NewRequest(http.MethodGet, "/repositories?stale=true&limit=1", nil))
		var p struct {
			Total int `json:"total"`
		}
		if err := json.Unmarshal(lrec.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		if p.Total != s.Stale {
			t.Fatalf("list total %d != stats staleRepositories %d", p.Total, s.Stale)
		}
		return s.Stale, s.Total
	}
	before, beforeTotal := stale()

	prefix := uuid.NewString()[:8]
	for _, s := range []string{"x", "y"} {
		id := "r-" + uuid.NewString()
		if _, err := d.Exec(ctx, `INSERT INTO repositories (id, name, url, distribution, components, repo_type, updated_at) VALUES ($1, $2, $3, 'stable', 'main', 'deb', NOW())`,
			id, prefix+s, "http://"+prefix+s+".example/"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.Exec(ctx, `DELETE FROM repositories WHERE id = $1`, id) })
	}
	after, afterTotal := stale()
	if after != before+2 || afterTotal != beforeTotal+2 {
		t.Fatalf("stale %d->%d total %d->%d, want +2 each", before, after, beforeTotal, afterTotal)
	}
}
