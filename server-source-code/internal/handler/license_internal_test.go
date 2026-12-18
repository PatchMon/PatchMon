package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

func TestInternalLicenceRoutesNeedTheSecretAndAKnownContext(t *testing.T) {
	h := &LicenseHandler{}
	cases := []struct {
		name   string
		secret string
		fwd    string
		entry  bool
		status int
		code   string
	}{
		{"no secret", "", "sona.example.invalid", true, http.StatusUnauthorized, ""},
		{"wrong secret", "nope", "sona.example.invalid", true, http.StatusUnauthorized, ""},
		{"no forwarded host", "s3cret", "", false, http.StatusNotFound, "unknown_context"},
		{"forwarded host with no registry entry", "s3cret", "ghost.example.invalid", false, http.StatusNotFound, "unknown_context"},
		{"entry without forwarded host", "s3cret", "", true, http.StatusNotFound, "unknown_context"},
	}
	for _, route := range []struct {
		name string
		fn   http.HandlerFunc
	}{{"key", h.InternalKey}, {"refresh", h.InternalRefresh}} {
		for _, c := range cases {
			t.Run(route.name+"/"+c.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"key":"PMK1-ABCD"}`))
				if c.secret != "" {
					req.Header.Set("X-Licence-Delivery-Secret", c.secret)
				}
				if c.fwd != "" {
					req.Header.Set("X-Forwarded-Host", c.fwd)
				}
				if c.entry {
					req = req.WithContext(hostctx.WithEntry(req.Context(), &hostctx.Entry{Host: "sona.example.invalid"}))
				}
				rec := httptest.NewRecorder()
				hostctx.RequireSecretHeader("X-Licence-Delivery-Secret", "s3cret")(route.fn).ServeHTTP(rec, req)
				if rec.Code != c.status {
					t.Fatalf("status %d, want %d: %s", rec.Code, c.status, rec.Body.String())
				}
				if c.code != "" {
					var body map[string]string
					_ = json.Unmarshal(rec.Body.Bytes(), &body)
					if body["code"] != c.code {
						t.Fatalf("code %q, want %q", body["code"], c.code)
					}
				}
			})
		}
	}
}
