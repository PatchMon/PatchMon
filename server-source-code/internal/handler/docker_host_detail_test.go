package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func TestGetHostDockerDetailHostIsSnakeCase(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	id := "dkh-" + uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, hostname, ip, os_type, os_version, updated_at, api_id, api_key)
		VALUES ($1, 'docker-web', 'docker-web.local', '10.0.0.7', 'Ubuntu', '24.04', now(), $1, 'secret-key-hash')`, id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(ctx, `DELETE FROM hosts WHERE id = $1`, id) })

	h := NewDockerHandler(store.NewDockerStore(d), nil)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/docker/hosts/"+id, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", id)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	rec := httptest.NewRecorder()
	h.GetHostDockerDetail(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("code %d: %s", rec.Code, rec.Body.String())
	}

	var out struct {
		Host map[string]interface{} `json:"host"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"id": id, "friendly_name": "docker-web", "hostname": "docker-web.local",
		"ip": "10.0.0.7", "os_type": "Ubuntu", "os_version": "24.04",
	}
	for k, v := range want {
		if out.Host[k] != v {
			t.Errorf("host[%q] = %v, want %q", k, out.Host[k], v)
		}
	}
	for _, banned := range []string{"FriendlyName", "OSType", "IP", "api_key", "api_id", "ApiKey", "identity_fingerprint"} {
		if _, ok := out.Host[banned]; ok {
			t.Errorf("host contains %q", banned)
		}
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &top); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"containers", "images", "volumes", "networks", "stats"} {
		if _, ok := top[k]; !ok {
			t.Errorf("response missing %q", k)
		}
	}
}
