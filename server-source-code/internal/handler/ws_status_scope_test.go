package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestWSStatusReportsOnlyConnectionsInTheRequestScope(t *testing.T) {
	d := pgtest.Open(t)
	reg := agentregistry.New()
	h := NewWSStatusHandler(reg, store.NewHostsStore(d))
	const namedScope = "here.example.test"
	unscoped, named := insertBulkTestHost(t, d, "apt"), insertBulkTestHost(t, d, "apt")
	reg.Register(unscoped, true, "")
	reg.Register(named, true, namedScope)

	base := hostctx.WithDB(context.Background(), d)
	for _, tc := range []struct {
		name    string
		ctx     context.Context
		visible string
		masked  string
	}{
		{"no scope", base, unscoped, named},
		{"named scope", hostctx.WithEntry(base, &hostctx.Entry{Host: namedScope}), named, unscoped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			single := func(apiID string) map[string]any {
				t.Helper()
				rec := httptest.NewRecorder()
				h.ServeStatusSingle(rec, requestWithParam(tc.ctx, http.MethodGet, "", "apiId", apiID))
				var body struct {
					Data map[string]any `json:"data"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
					t.Fatalf("single %s: %d %s %v", apiID, rec.Code, rec.Body.String(), err)
				}
				return body.Data
			}
			if got := single(tc.visible); got["connected"] != true || got["secure"] != true {
				t.Fatalf("agent in this scope: %v", got)
			}
			if got := single(tc.masked); got["connected"] != false || got["secure"] != false || got["last_connected_at"] != nil {
				t.Fatalf("agent in another scope: %v", got)
			}

			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/?apiIds="+tc.visible+","+tc.masked, nil).WithContext(tc.ctx)
			h.ServeStatusBulk(rec, req)
			var bulk struct {
				Data map[string]map[string]any `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &bulk); err != nil || rec.Code != http.StatusOK {
				t.Fatalf("bulk: %d %s %v", rec.Code, rec.Body.String(), err)
			}
			if got := bulk.Data[tc.visible]; got["connected"] != true {
				t.Fatalf("bulk, agent in this scope: %v", got)
			}
			if got := bulk.Data[tc.masked]; got["connected"] != false || got["secure"] != false || got["last_connected_at"] != nil {
				t.Fatalf("bulk, agent in another scope: %v", got)
			}
		})
	}
}
