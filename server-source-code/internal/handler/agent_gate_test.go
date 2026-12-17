package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/redis/go-redis/v9"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type countingHosts struct {
	host  *models.Host
	calls int
}

func (c *countingHosts) GetByApiID(context.Context, string) (*models.Host, error) {
	c.calls++
	return c.host, nil
}

func gatedRequest(apiKey string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/hosts/ping", nil)
	r.Header.Set("X-API-ID", "api-1")
	r.Header.Set("X-API-KEY", apiKey)
	return r
}

func testGate(t *testing.T) *AgentGate {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return NewAgentGate(store.NewAgentRefusalStore(&hostctx.RedisResolver{Default: rdb}))
}

func TestReadOnlyHostIsRefusedOnceThenAnsweredFromMemory(t *testing.T) {
	at := time.Now()
	hosts := &countingHosts{host: &models.Host{ID: "h1", ApiID: "api-1", ApiKey: "plain-key", ReadOnlyAt: &at}}
	reached := 0
	h := testGate(t).Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if host := AuthenticateAgentKey(r.Context(), w, hosts, r.Header.Get("X-API-ID"), r.Header.Get("X-API-KEY")); host != nil {
			reached++
		}
	}))

	for i := 0; i < 3; i++ {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, gatedRequest("plain-key"))
		if rec.Code != http.StatusPaymentRequired || rec.Header().Get("Retry-After") != "21600" {
			t.Fatalf("call %d: %d Retry-After=%q", i, rec.Code, rec.Header().Get("Retry-After"))
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["code"] != license.CodeHostReadOnly {
			t.Fatalf("call %d body: %s", i, rec.Body.String())
		}
	}
	if hosts.calls != 1 || reached != 0 {
		t.Fatalf("host lookups=%d handler reached=%d, want 1 and 0", hosts.calls, reached)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, gatedRequest("wrong-key"))
	if rec.Code != http.StatusUnauthorized || hosts.calls != 2 {
		t.Fatalf("wrong key: %d after %d lookups", rec.Code, hosts.calls)
	}
}

func TestReadOnlyHostPassesAnUngatedRoute(t *testing.T) {
	at := time.Now()
	hosts := &countingHosts{host: &models.Host{ID: "h1", ApiID: "api-1", ApiKey: "plain-key", ReadOnlyAt: &at}}
	rec := httptest.NewRecorder()
	if AuthenticateAgentKey(context.Background(), rec, hosts, "api-1", "plain-key") == nil {
		t.Fatalf("read-only host refused on a route outside the gate: %d", rec.Code)
	}
}

func TestWorkingHostPassesTheGate(t *testing.T) {
	hosts := &countingHosts{host: &models.Host{ID: "h1", ApiID: "api-1", ApiKey: "plain-key"}}
	reached := 0
	h := testGate(t).Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if AuthenticateAgentKey(r.Context(), w, hosts, "api-1", "plain-key") != nil {
			reached++
		}
	}))
	h.ServeHTTP(httptest.NewRecorder(), gatedRequest("plain-key"))
	h.ServeHTTP(httptest.NewRecorder(), gatedRequest("plain-key"))
	if reached != 2 {
		t.Fatalf("handler reached %d times", reached)
	}
}

func TestReadOnlyHostCannotBePatched(t *testing.T) {
	SetMacOS(MacOSHooks{})
	at := time.Now()
	host := &models.Host{OSType: "Ubuntu", ReadOnlyAt: &at}
	rec := httptest.NewRecorder()
	if !refusePatchByLicence(rec, httptest.NewRequest(http.MethodPost, "/", nil), host) {
		t.Fatal("patch run allowed on a read-only host")
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusPaymentRequired || body["code"] != license.CodeHostReadOnly {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if PatchLicenceRefusal(context.Background(), host) == "" {
		t.Fatal("queued patch run not refused for a read-only host")
	}
}

type hostByID map[string]*models.Host

func (h hostByID) GetByID(_ context.Context, id string) (*models.Host, error) {
	return h[id], nil
}

func TestCommandsForAReadOnlyHostAreRefused(t *testing.T) {
	at := time.Now()
	hosts := hostByID{"ro": {ID: "ro", ReadOnlyAt: &at}, "ok": {ID: "ok"}}
	reached := 0
	r := chi.NewRouter()
	r.With(RefuseReadOnlyHost(hosts)).Post("/hosts/{hostId}/fetch-report", func(http.ResponseWriter, *http.Request) { reached++ })

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/hosts/ro/fetch-report", nil))
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusPaymentRequired || body["code"] != license.CodeHostReadOnly {
		t.Fatalf("read-only host: %d %s", rec.Code, rec.Body.String())
	}
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/hosts/ok/fetch-report", nil))
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/hosts/unknown/fetch-report", nil))
	if reached != 2 {
		t.Fatalf("handler reached %d times, want 2", reached)
	}
}

func TestOnlyWholeHostRefusalsAreRemembered(t *testing.T) {
	hosts := &countingHosts{host: &models.Host{ID: "h1", ApiID: "api-1", ApiKey: "plain-key"}}
	limit := &license.Refusal{Body: map[string]any{"error": "Licence limit reached: macOS agents", "code": "module_limit_reached"}}
	h := testGate(t).Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if AuthenticateAgentKey(r.Context(), w, hosts, "api-1", "plain-key") != nil {
			refuseAgent(r.Context(), w, "api-1", "plain-key", limit)
		}
	}))
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, gatedRequest("plain-key"))
		if rec.Code != http.StatusPaymentRequired || rec.Header().Get("Retry-After") == "" {
			t.Fatalf("call %d: %d", i, rec.Code)
		}
	}
	if hosts.calls != 2 {
		t.Fatalf("host lookups=%d, want 2: a refusal tied to one report must not be remembered", hosts.calls)
	}
}
