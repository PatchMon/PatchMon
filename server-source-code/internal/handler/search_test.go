package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

func TestNormaliseSearchQuery(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("é", 250)
	got := normaliseSearchQuery(long)
	if n := len([]rune(got)); n != searchMaxQueryRunes || !strings.HasPrefix(long, got) {
		t.Errorf("got %d runes", n)
	}
	if got := normaliseSearchQuery("  ab\xff "); got != "ab" {
		t.Errorf("got %q", got)
	}
	if got := normaliseSearchQuery("a\x00b"); got != "ab" {
		t.Errorf("got %q", got)
	}
}

func TestHandleGlobalSearch(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	perms := store.NewPermissionsStore(d)
	h := NewSearchHandler(store.NewSearchStore(d), perms)
	prefix := "hsrch" + uuid.New().String()[:8]

	mkRole := func(viewUsers, viewPackages bool) string {
		role := "r-" + uuid.NewString()[:8]
		if err := perms.UpsertRole(ctx, &models.RolePermission{
			ID: uuid.NewString(), Role: role, CanViewHosts: true,
			CanViewUsers: viewUsers, CanViewPackages: viewPackages,
		}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = perms.DeleteRole(ctx, role) })
		return role
	}
	full := mkRole(true, true)
	noUsers := mkRole(false, true)

	exec := func(sql string, args ...interface{}) {
		t.Helper()
		if _, err := d.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 15 {
		exec(`INSERT INTO packages (id, name, updated_at) VALUES ($1, $2, NOW())`, uuid.NewString(), fmt.Sprintf("%s-%02d", prefix, i))
	}
	exec(`INSERT INTO users (id, username, email, role, updated_at) VALUES ($1, $2, $3, 'user', NOW())`,
		uuid.NewString(), prefix+"-user", prefix+"@example.com")
	hostID := "h-" + uuid.NewString()
	exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), $1, $1)`, hostID)
	t.Cleanup(func() { _, _ = d.Exec(ctx, `DELETE FROM hosts WHERE id = $1`, hostID) })
	exec(`INSERT INTO docker_containers (id, host_id, container_id, name, image_name, image_tag, status, created_at, updated_at) VALUES ($1, $2, $3, $4, 'nginx', 'latest', 'running', NOW(), NOW())`,
		uuid.NewString(), hostID, uuid.NewString(), prefix+"-ctr")

	noDocker := "patchmon,compliance"
	get := func(t *testing.T, role string, entry *hostctx.Entry, query string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/search?"+query, nil)
		c := context.WithValue(req.Context(), middleware.UserRoleKey, role)
		if entry != nil {
			c = hostctx.WithEntry(c, entry)
		}
		rec := httptest.NewRecorder()
		h.HandleGlobalSearch(rec, req.WithContext(c))
		return rec
	}
	totals := func(t *testing.T, rec *httptest.ResponseRecorder) store.SearchResults {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Fatalf("code %d: %s", rec.Code, rec.Body.String())
		}
		var out store.SearchResults
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Totals) != 7 {
			t.Errorf("totals has %d keys: %v", len(out.Totals), out.Totals)
		}
		return out
	}
	countType := func(rs []store.SearchResult, typ string) int {
		n := 0
		for _, r := range rs {
			if r.Type == typ {
				n++
			}
		}
		return n
	}
	q := url.QueryEscape(prefix)

	arrayCases := []struct {
		name      string
		query     string
		wantCount int
	}{
		{"default limit", "q=" + q, 10 + 1 + 1},
		{"explicit limit", "q=" + q + "&limit=4", 4 + 1 + 1},
		{"limit above max is clamped", "q=" + q + "&limit=1000", 15 + 1 + 1},
		{"one character returns empty", "q=a", 0},
		{"whitespace padded single character returns empty", "q=" + url.QueryEscape("  a  "), 0},
		{"multibyte query over 200 characters", "q=" + url.QueryEscape(strings.Repeat("é", 300)), 0},
	}
	for _, tc := range arrayCases {
		t.Run("array "+tc.name, func(t *testing.T) {
			rec := get(t, full, nil, tc.query)
			if rec.Code != http.StatusOK {
				t.Fatalf("code %d: %s", rec.Code, rec.Body.String())
			}
			var arr []store.SearchResult
			if err := json.Unmarshal(rec.Body.Bytes(), &arr); err != nil {
				t.Fatalf("default response must stay a JSON array: %v", err)
			}
			if len(arr) != tc.wantCount {
				t.Errorf("got %d results, want %d", len(arr), tc.wantCount)
			}
		})
	}

	t.Run("totals for full role", func(t *testing.T) {
		out := totals(t, get(t, full, nil, "q="+q+"&limit=5&include_totals=true"))
		if out.Totals["package"] != 15 || out.Totals["user"] != 1 || out.Totals["docker_container"] != 1 || out.Limit != 5 {
			t.Errorf("totals=%v limit=%d", out.Totals, out.Limit)
		}
	})

	t.Run("no can_view_users hides users", func(t *testing.T) {
		out := totals(t, get(t, noUsers, nil, "q="+q+"&include_totals=true"))
		if out.Totals["user"] != 0 || countType(out.Results, "user") != 0 {
			t.Errorf("user leaked: totals=%v", out.Totals)
		}
		if out.Totals["package"] != 15 {
			t.Errorf("packages should still show: %v", out.Totals)
		}
	})

	t.Run("no can_view_packages hides packages", func(t *testing.T) {
		out := totals(t, get(t, mkRole(true, false), nil, "q="+q+"&include_totals=true"))
		if out.Totals["package"] != 0 || countType(out.Results, "package") != 0 {
			t.Errorf("package leaked: totals=%v", out.Totals)
		}
	})

	t.Run("docker module disabled hides docker", func(t *testing.T) {
		out := totals(t, get(t, full, &hostctx.Entry{Host: "a.example.com", Modules: &noDocker}, "q="+q+"&include_totals=true"))
		if out.Totals["docker_container"] != 0 || countType(out.Results, "docker_container") != 0 {
			t.Errorf("docker leaked: totals=%v", out.Totals)
		}
	})

	t.Run("short query with totals is empty object", func(t *testing.T) {
		out := totals(t, get(t, full, nil, "q=a&include_totals=true"))
		if len(out.Results) != 0 || out.Totals["package"] != 0 {
			t.Errorf("got %+v", out)
		}
	})

	t.Run("wildcards match literally", func(t *testing.T) {
		for _, w := range []string{"_", "%", "__", "%%"} {
			out := totals(t, get(t, full, nil, "q="+url.QueryEscape(w)+"&include_totals=true"))
			if out.Totals["package"] != 0 || out.Totals["user"] != 0 || out.Totals["host"] != 0 {
				t.Errorf("q=%q matched as a wildcard: %v", w, out.Totals)
			}
		}
	})

	t.Run("unknown role is 403", func(t *testing.T) {
		if rec := get(t, "no-such-role", nil, "q="+q); rec.Code != http.StatusForbidden {
			t.Errorf("code %d", rec.Code)
		}
	})

	t.Run("missing q is 400", func(t *testing.T) {
		if rec := get(t, full, nil, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("code %d", rec.Code)
		}
	})
}
