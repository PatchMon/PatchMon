package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"
)

func withHostIDParam(r *http.Request, hostID string) *http.Request {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("hostId", hostID)
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
}

func TestTriggerDockerImageScanRejectsBadRequests(t *testing.T) {
	h := &ComplianceHandler{registry: agentregistry.New()}
	cases := []struct {
		name string
		body string
	}{
		{"no target", `{}`},
		{"two targets", `{"image_name":"nginx:latest","scan_all_images":true}`},
		{"shell metacharacters in image", `{"image_name":"nginx;rm -rf /"}`},
		{"leading dash in container", `{"container_name":"-oops"}`},
		{"not json", `nope`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := withHostIDParam(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body)), uuid.NewString())
			rec := httptest.NewRecorder()
			h.TriggerDockerImageScan(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestRemediateRuleRejectsIDsTheAgentDrops(t *testing.T) {
	h := &ComplianceHandler{registry: agentregistry.New()}
	for _, body := range []string{`{}`, `{"rule_id":"x; id"}`, `{"rule_id":"a\n"}`, `{"rule_id":"` + strings.Repeat("a", 257) + `"}`} {
		req := withHostIDParam(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), uuid.NewString())
		rec := httptest.NewRecorder()
		h.RemediateRule(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %.40s: status = %d, want 400", body, rec.Code)
		}
	}
}

// connectCapturingAgent registers a fake agent and returns the messages it receives.
func connectCapturingAgent(t *testing.T, reg *agentregistry.Registry, apiID string) <-chan []byte {
	t.Helper()
	got := make(chan []byte, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		go func() {
			defer func() { _ = conn.Close() }()
			for {
				_, msg, err := conn.ReadMessage()
				if err != nil {
					return
				}
				got <- msg
			}
		}()
	}))
	t.Cleanup(srv.Close)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	reg.Register(apiID, false, "")
	reg.SetConnection(apiID, conn)
	return got
}

func TestDockerImageScanAndProgressRoundTrip(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	hosts := store.NewHostsStore(d)
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rc.Close() })
	reg := agentregistry.New()
	h := &ComplianceHandler{
		hostsStore:        hosts,
		registry:          reg,
		integrationStatus: store.NewIntegrationStatusStore(&hostctx.RedisResolver{Default: rc}),
	}

	host := newPendingHost("key-"+uuid.NewString()[:8], "pending-"+uuid.NewString(), "patchmon_"+uuid.NewString()[:16], "hash")
	host.ID = uuid.NewString()
	if err := hosts.Create(ctx, host); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(ctx, `DELETE FROM hosts WHERE id = $1`, host.ID) })

	// Docker integration off: 409 before anything reaches the agent.
	req := withHostIDParam(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"scan_all_images":true}`)), host.ID)
	rec := httptest.NewRecorder()
	h.TriggerDockerImageScan(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("docker-disabled status = %d, want 409", rec.Code)
	}
	if _, err := d.Exec(ctx, `UPDATE hosts SET docker_enabled = true, compliance_enabled = true WHERE id = $1`, host.ID); err != nil {
		t.Fatal(err)
	}

	// Agent not connected yet: 503, nothing sent.
	req = withHostIDParam(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"scan_all_images":true}`)), host.ID)
	rec = httptest.NewRecorder()
	h.TriggerDockerImageScan(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("disconnected status = %d, want 503", rec.Code)
	}

	got := connectCapturingAgent(t, reg, host.ApiID)
	req = withHostIDParam(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"image_name":"ghcr.io/org/app:1.2"}`)), host.ID)
	rec = httptest.NewRecorder()
	h.TriggerDockerImageScan(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	select {
	case raw := <-got:
		var msg map[string]interface{}
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatal(err)
		}
		if msg["type"] != "docker_image_scan" || msg["image_name"] != "ghcr.io/org/app:1.2" || msg["scan_all_images"] != false {
			t.Fatalf("agent got %v", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("agent received no message")
	}

	// No progress reported yet.
	rec = httptest.NewRecorder()
	h.GetScanProgress(rec, withHostIDParam(httptest.NewRequest(http.MethodGet, "/", nil), host.ID))
	if !strings.Contains(rec.Body.String(), `"progress":null`) {
		t.Fatalf("expected null progress, got %s", rec.Body.String())
	}

	h.HandleAgentProgress(ctx, host.ApiID, []byte(`{"type":"compliance_scan_progress","phase":"evaluating","profile_name":"level1_server","message":"Evaluating rules","progress":140}`))
	rec = httptest.NewRecorder()
	h.GetScanProgress(rec, withHostIDParam(httptest.NewRequest(http.MethodGet, "/", nil), host.ID))
	var out struct {
		Progress map[string]interface{} `json:"progress"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Progress["phase"] != "evaluating" || out.Progress["progress"] != float64(100) {
		t.Fatalf("progress = %v, want phase evaluating clamped to 100", out.Progress)
	}
	if ttl := mr.TTL("compliance_scan_progress:" + host.ApiID); ttl <= 0 {
		t.Fatalf("progress key TTL = %v, want an expiry", ttl)
	}

	// A new scan must not start out showing the previous scan's result.
	rec = httptest.NewRecorder()
	h.TriggerDockerImageScan(rec, withHostIDParam(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"scan_all_images":true}`)), host.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.GetScanProgress(rec, withHostIDParam(httptest.NewRequest(http.MethodGet, "/", nil), host.ID))
	if !strings.Contains(rec.Body.String(), `"progress":null`) {
		t.Fatalf("stale progress after a new scan: %s", rec.Body.String())
	}
}
