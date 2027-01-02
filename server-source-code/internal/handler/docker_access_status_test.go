package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
)

func TestDockerAccessStatusIsStoredAndExposed(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rc.Close() })

	const apiKey = "docker-status-key"
	hash, err := bcrypt.GenerateFromPassword([]byte(apiKey), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	hostID, apiID := uuid.NewString(), "patchmon_"+uuid.NewString()[:8]
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, docker_enabled)
	    VALUES ($1, 'docker-host', 'linux', '12', NOW(), $2, $3, true)`, hostID, apiID, string(hash)); err != nil {
		t.Fatal(err)
	}
	hosts := store.NewHostsStore(d)
	status := store.NewIntegrationStatusStore(&hostctx.RedisResolver{Default: rc})
	in := NewIntegrationsHandler(hosts, nil, status, d, nil, nil, store.NewJobHistoryStore(d))
	out := NewHostsHandler(hosts, nil, nil, nil, nil, status, nil, d, nil)

	post := func(body map[string]interface{}) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/hosts/integration-status", strings.NewReader(string(b)))
		req.Header.Set("X-API-ID", apiID)
		req.Header.Set("X-API-KEY", apiKey)
		rec := httptest.NewRecorder()
		in.ReceiveIntegrationStatus(rec, req)
		return rec
	}
	get := func() map[string]interface{} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/hosts/"+hostID+"/integrations/docker/status", nil)
		rc := chi.NewRouteContext()
		rc.URLParams.Add("hostId", hostID)
		rc.URLParams.Add("integrationName", "docker")
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rc))
		rec := httptest.NewRecorder()
		out.GetIntegrationStatus(rec, req)
		var resp struct {
			Status map[string]interface{} `json:"status"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		return resp.Status
	}

	if got := get(); got != nil {
		t.Fatalf("status before any report = %v", got)
	}
	msg := "host policy sets allow_docker_socket: false in /etc/patchmon/policy.yaml, so docker.grant_socket was refused" + strings.Repeat("x", 2000)
	if rec := post(map[string]interface{}{"integration": "docker", "enabled": true, "status": "blocked_by_policy", "message": msg}); rec.Code != http.StatusOK {
		t.Fatalf("report: %d %s", rec.Code, rec.Body.String())
	}
	got := get()
	if got["status"] != "blocked_by_policy" || got["blocked_by_policy"] != true {
		t.Errorf("status = %v", got)
	}
	if m, _ := got["message"].(string); !strings.HasPrefix(m, "host policy sets allow_docker_socket: false") || len(m) != maxIntegrationStatusMessage {
		t.Errorf("message length %d: %.80s", len(m), m)
	}

	if rec := post(map[string]interface{}{"integration": "docker", "enabled": true, "status": "ready"}); rec.Code != http.StatusOK {
		t.Fatalf("ready report: %d", rec.Code)
	}
	if got := get(); got["status"] != "ready" || got["blocked_by_policy"] != false {
		t.Errorf("after the fix: %v", got)
	}
	if ttl := mr.TTL("integration_status:" + apiID + ":docker"); ttl <= 0 || ttl > store.IntegrationStatusTTL {
		t.Errorf("stored status TTL = %v, want up to %v", ttl, store.IntegrationStatusTTL)
	}
	components := map[string]interface{}{}
	for i := 0; i < 33; i++ {
		components[fmt.Sprintf("c%d", i)] = "ready"
	}
	for name, body := range map[string]map[string]interface{}{
		"unknown integration": {"integration": "ssh", "status": "ready"},
		"too many components": {"integration": "compliance", "status": "ready", "components": components},
		"huge component":      {"integration": "compliance", "status": "ready", "components": map[string]interface{}{"openscap": strings.Repeat("x", 300)}},
		"huge scanner_info":   {"integration": "compliance", "status": "ready", "scanner_info": map[string]interface{}{"blob": strings.Repeat("x", 17<<10)}},
	} {
		if rec := post(body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: accepted with %d", name, rec.Code)
		}
	}

	if rec := post(map[string]interface{}{"integration": "docker", "enabled": false, "status": "none"}); rec.Code != http.StatusOK {
		t.Fatalf("clearing report: %d", rec.Code)
	}
	if got := get(); got != nil {
		t.Errorf("a cleared status must read as no status, got %v", got)
	}

	if rec := post(map[string]interface{}{"integration": "docker", "enabled": true, "status": "on_fire"}); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown status accepted: %d", rec.Code)
	}
}
