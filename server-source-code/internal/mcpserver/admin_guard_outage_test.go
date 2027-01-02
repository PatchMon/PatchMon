package mcpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestConnectionsGuardOutageIsUnavailable(t *testing.T) {
	reached := false
	h := guardTarget(func(*http.Request, string) int { return http.StatusServiceUnavailable })(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/users/x/connections", nil))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("status = %d, Retry-After %q, want 503 with Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}
	if reached {
		t.Fatal("the request went ahead although the target could not be checked")
	}
}
