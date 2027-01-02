package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

func TestEffectiveServerURL(t *testing.T) {
	entry := &hostctx.Entry{ID: "c1", Host: "acme.patchmon.example"}
	cases := []struct {
		name   string
		entry  *hostctx.Entry
		proto  string
		stored string
		want   string
	}{
		{"context with seeded default", entry, "https", "http://localhost:3000", "https://acme.patchmon.example"},
		{"context with column default", entry, "https", "http://localhost:3001/", "https://acme.patchmon.example"},
		{"context with empty url", entry, "https", "", "https://acme.patchmon.example"},
		{"context scheme follows request", entry, "", "http://localhost:3000", "http://acme.patchmon.example"},
		{"context with explicit url", entry, "https", "https://patch.acme.example", "https://patch.acme.example"},
		{"context with explicit localhost port", entry, "https", "http://localhost:8080", "http://localhost:8080"},
		{"self-hosted with default", nil, "https", "http://localhost:3000", "http://localhost:3000"},
		{"self-hosted with empty url", nil, "https", "", "http://localhost:3001"},
		{"self-hosted with explicit url", nil, "https", "https://pm.example", "https://pm.example"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/api/v1/settings/server-url", nil)
			if tc.proto != "" {
				r.Header.Set("X-Forwarded-Proto", tc.proto)
			}
			if tc.entry != nil {
				r = r.WithContext(hostctx.WithEntry(r.Context(), tc.entry))
			}
			if got := EffectiveServerURL(r, tc.stored); got != tc.want {
				t.Fatalf("EffectiveServerURL(%q) = %q, want %q", tc.stored, got, tc.want)
			}
		})
	}
}

func TestEffectiveServerURLThroughContextMiddleware(t *testing.T) {
	cases := []struct {
		name          string
		forwardedHost string
		want          string
	}{
		{"canonical host", "ctx1.example.test", "https://ctx1.example.test"},
		{"alias host", "Patch.Acme.Test", "https://patch.acme.test"},
		{"no forwarded host", "", "http://localhost:3000"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := "unset"
			h := throughContext(t, []string{"patch.acme.test"}, func(_ http.ResponseWriter, r *http.Request) {
				got = EffectiveServerURL(r, "http://localhost:3000")
			})
			req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/server-url", nil)
			req.Header.Set("X-Forwarded-Proto", "https")
			if tc.forwardedHost != "" {
				req.Header.Set("X-Forwarded-Host", tc.forwardedHost)
			}
			h.ServeHTTP(httptest.NewRecorder(), req)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestServerURLCORSCheckAllowsContextFallback(t *testing.T) {
	got := serverURLCORSCheckResponse{}
	h := throughContext(t, []string{"patch.acme.test"}, func(_ http.ResponseWriter, r *http.Request) {
		got = checkServerURLCORS(r, EffectiveServerURL(r, "http://localhost:3000"))
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/server-url/cors-check", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Host", "ctx1.example.test")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if !got.Allowed || got.ServerURL != "https://ctx1.example.test" {
		t.Fatalf("got %+v, want allowed for https://ctx1.example.test", got)
	}
}
