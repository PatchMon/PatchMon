package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPatchStreamUpgradeChecksOrigin(t *testing.T) {
	t.Parallel()
	for origin, want := range map[string]bool{
		"https://a.example.com": true,
		"https://b.example.com": false,
		"null":                  false,
		"":                      true,
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/patching/runs/x/stream", nil)
		req.Host = "a.example.com"
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if got := patchStreamUpgrader.CheckOrigin(req); got != want {
			t.Errorf("Origin %q: got %v, want %v", origin, got, want)
		}
	}
}
