package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

type recordingAgents struct{ scopes []string }

func (r *recordingAgents) GetConnectedApiIDs(scope string) []string {
	r.scopes = append(r.scopes, scope)
	return []string{"a"}
}

func TestHostsListParamsLiveFilters(t *testing.T) {
	ok := map[string][2]string{
		"":                                     {"", ""},
		"connection=all&reporting=all":         {"", ""},
		"connection=connected":                 {"connected", ""},
		"connection=offline&reporting=overdue": {"offline", "overdue"},
		"reporting=reporting":                  {"", "reporting"},
		"reporting=stale":                      {"", "stale"},
		"reporting=awaiting":                   {"", "awaiting"},
	}
	for raw, want := range ok {
		q, _ := url.ParseQuery(raw)
		p, valid := hostsListParamsFromQuery(httptest.NewRecorder(), q)
		if !valid || p.Connection != want[0] || p.Reporting != want[1] {
			t.Errorf("%q: got connection=%q reporting=%q valid=%v", raw, p.Connection, p.Reporting, valid)
		}
	}
	for _, raw := range []string{"connection=online", "connection=Connected", "reporting=inactive", "reporting=pending"} {
		q, _ := url.ParseQuery(raw)
		rec := httptest.NewRecorder()
		if _, valid := hostsListParamsFromQuery(rec, q); valid || rec.Code != http.StatusBadRequest {
			t.Errorf("%q: valid=%v status %d, want 400", raw, valid, rec.Code)
		}
	}
}

func TestAttachConnectedAgentsOnlyWhenNeeded(t *testing.T) {
	agents := &recordingAgents{}
	h := (&DashboardHandler{}).WithConnectedAgents(agents)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req = req.WithContext(hostctx.WithEntry(req.Context(), &hostctx.Entry{Host: "one.example"}))

	p := store.HostsListParams{}
	h.attachConnectedAgents(req, &p, "os")
	if p.ConnectedAPIIDs != nil || len(agents.scopes) != 0 {
		t.Fatalf("registry read without a live filter: %v", agents.scopes)
	}
	for _, tc := range []struct {
		p      store.HostsListParams
		column string
	}{
		{store.HostsListParams{Connection: "offline"}, ""},
		{store.HostsListParams{Reporting: "stale"}, "os"},
		{store.HostsListParams{}, "connection"},
		{store.HostsListParams{}, "reporting"},
	} {
		p := tc.p
		h.attachConnectedAgents(req, &p, tc.column)
		if len(p.ConnectedAPIIDs) != 1 {
			t.Fatalf("%+v %q: connected set not attached", tc.p, tc.column)
		}
	}
	for _, s := range agents.scopes {
		if s != "one.example" {
			t.Fatalf("registry read with scope %q, want the request's context", s)
		}
	}

	p = store.HostsListParams{Connection: "connected"}
	(&DashboardHandler{}).attachConnectedAgents(req, &p, "")
	if p.ConnectedAPIIDs == nil || len(p.ConnectedAPIIDs) != 0 {
		t.Fatalf("without a registry the connected set must be empty, got %v", p.ConnectedAPIIDs)
	}
}

func TestHostsConnectionFilterIsScopedToContext(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	hostID := "livescope-" + uuid.NewString()
	apiID := hostID + "-api"
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, api_id, api_key, updated_at)
		VALUES ($1, $1, 'Debian', '13', $2, $2, now())`, hostID, apiID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(ctx, `DELETE FROM hosts WHERE id = $1`, hostID) })

	reg := agentregistry.New()
	reg.Register(apiID, false, "other.example")
	h := (&DashboardHandler{dashboard: store.NewDashboardStore(d)}).WithConnectedAgents(reg)

	total := func(scope, connection string) int {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/dashboard/hosts?limit=50&search="+hostID+"&connection="+connection, nil)
		if scope != "" {
			req = req.WithContext(hostctx.WithEntry(req.Context(), &hostctx.Entry{Host: scope}))
		}
		rec := httptest.NewRecorder()
		h.Hosts(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		var res store.HostsListResult
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		return res.Total
	}
	if n := total("this.example", "connected"); n != 0 {
		t.Fatalf("another context's connection leaked into this one: %d", n)
	}
	if n := total("this.example", "offline"); n != 1 {
		t.Fatalf("host connected only in another context must read offline here, got %d", n)
	}
	if n := total("", "connected"); n != 0 {
		t.Fatalf("a scoped connection leaked into the single-context scope: %d", n)
	}
	if n := total("other.example", "connected"); n != 1 {
		t.Fatalf("own context's connection not found, got %d", n)
	}
}
