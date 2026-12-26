package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Anybody can send an X-API-ID. It must not decide how much Redis holds.
func TestAnUnknownAgentIDTakesLittleRedis(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{})
	send := func(path, id string) int {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
		req.Header.Set("X-API-ID", id)
		req.Header.Set("X-API-KEY", "k")
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, req)
		return rec.Code
	}
	r.mr.FlushAll()
	for _, path := range []string{"/api/v1/integrations/docker", "/api/v1/hosts/update", "/api/v1/hosts/ping", "/api/v1/compliance/scans", "/api/v1/auth/login"} {
		if code := send(path, strings.Repeat("x", 129)); code != http.StatusUnauthorized {
			t.Errorf("%s with an ID that is too long: %d", path, code)
		}
	}
	if keys := r.mr.Keys(); len(keys) != 0 {
		t.Errorf("refused requests left %v", keys)
	}
	for i := range 40 {
		if code := send("/api/v1/integrations/docker", strings.Repeat(string(rune('a'+i%26)), 128)); code != http.StatusUnauthorized {
			t.Fatalf("an unknown agent: %d", code)
		}
	}
	for _, k := range r.mr.Keys() {
		if len(k) > 100 || strings.Contains(k, "aaaa") {
			t.Errorf("Redis key %q", k)
		}
	}
	limited := 0
	for range 40 {
		if send("/api/v1/integrations/docker", "patchmon_0123456789abcdef") == http.StatusTooManyRequests {
			limited++
		}
	}
	if limited != 10 {
		t.Errorf("%d of 40 uploads of one host in a minute were refused, want 10", limited)
	}
}
