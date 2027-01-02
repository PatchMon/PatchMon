package vuln

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine/enginetest"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestScannedHostsOfAllContextsShareTheLimit(t *testing.T) {
	const address = "acme.example.test"
	registerCombinedLimits()
	mainDB, own := pgtest.OpenEmpty(t), pgtest.OpenEmpty(t)
	ws := enginetest.Workspaces(t, enginetest.NewSource(engine.Workspace{ID: "acme", Address: address, State: engine.WorkspaceActive, DatabaseURL: "postgresql://u:p@127.0.0.1:1/acme"}),
		map[string]*database.DB{address: own})
	main := hostctx.WithDB(hostctx.WithMain(t.Context(), ws), mainDB)
	acme := hostctx.WithEntry(hostctx.WithDB(t.Context(), own), &hostctx.Entry{ID: "acme", Host: address})
	svc := uploadLicence(t, main, store.NewLicenseStore(hostctx.NormalDB(mainDB)), map[string]int{"pmvas": 5, "pmvas_scans_day": 1}, []string{"core", Module})
	elsewhere, failed := 3, error(nil)
	ws.CountWith(func(context.Context, string, bool) (license.Usage, error) {
		return license.Usage{Limits: map[string]int{"pmvas": elsewhere}}, failed
	})
	svc.ServeWorkspaces(ws)
	svc.EvictHost("")

	resolver := &hostctx.DBResolver{}
	a := &api{d: server.ModuleDeps{DB: resolver, License: svc, Hosts: store.NewHostsStore(resolver)}}
	host := func(ctx context.Context) string {
		t.Helper()
		id := uuid.NewString()
		hash, err := bcrypt.GenerateFromPassword([]byte("key"), bcrypt.MinCost)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := hostctx.DBFromContext(ctx).Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, last_update, api_id, api_key, status) VALUES ($1, $1, 'linux', '1', NOW(), NOW(), $1, $2, 'active')`, id, string(hash)); err != nil {
			t.Fatal(err)
		}
		return id
	}
	send := func(ctx context.Context, id string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"schema":1}`)).WithContext(ctx)
		req.Header.Set("X-API-ID", id)
		req.Header.Set("X-API-KEY", "key")
		rec := httptest.NewRecorder()
		a.ingest(rec, req)
		out := map[string]any{}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		return rec.Code, out
	}
	listed := func(ctx context.Context) string {
		rec := httptest.NewRecorder()
		a.listHosts(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
		return rec.Body.String()
	}
	for name, tc := range map[string]struct {
		ctx   context.Context
		limit any
	}{"main": {main, 5.0}, "workspace": {acme, nil}} {
		first := host(tc.ctx)
		for i, id := range []string{first, host(tc.ctx)} {
			if code, out := send(tc.ctx, id); code != http.StatusAccepted || out["scan_id"] == nil {
				t.Errorf("%s: scan %d of 5: %d %v", name, 4+i, code, out)
			}
		}
		if code, out := send(tc.ctx, host(tc.ctx)); code != http.StatusAccepted || out["reason"] != skipHostLimit || out["limit"] != tc.limit {
			t.Errorf("%s: a sixth host: %d %v", name, code, out)
		}
		if code, out := send(tc.ctx, first); code != http.StatusAccepted || out["reason"] != skipRunning || out["limit"] != tc.limit && tc.limit == nil {
			t.Errorf("%s: a second scan while the first runs: %d %v", name, code, out)
		}
		page := listed(tc.ctx)
		if !strings.Contains(page, `"limit_reason":"host_limit"`) || strings.Contains(page, `"limit_value":5`) != (tc.limit != nil) {
			t.Errorf("%s: list: %s", name, page)
		}
	}
	elsewhere = 0
	if code, out := send(acme, host(acme)); code != http.StatusAccepted || out["scan_id"] == nil {
		t.Errorf("with room again: %d %v", code, out)
	}
	failed = errors.New("no list")
	if code, out := send(acme, host(acme)); code != http.StatusServiceUnavailable {
		t.Errorf("while the others cannot be counted: %d %v", code, out)
	}
}

func TestAWorkspaceUsesTheServersAPIKey(t *testing.T) {
	c := &cveapiClient{base: "https://cve.example.test", apiKey: "key"}
	t.Cleanup(hostctx.EnableWorkspaces())
	if cred, err := c.credential("", "acme.example.test"); err != nil || cred.header != "Bearer key" {
		t.Errorf("%+v %v", cred, err)
	}
}
