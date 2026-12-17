package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
)

func TestServerURLCheckAcceptsTheContextsOwnHostnames(t *testing.T) {
	for _, tc := range []struct {
		name      string
		aliases   []string
		host      string
		serverURL string
		want      bool
	}{
		{"custom domain while browsing the sign-up hostname", []string{"patch.customer.test"}, "ctx1.example.test", "https://patch.customer.test", true},
		{"sign-up hostname while browsing the custom domain", []string{"patch.customer.test"}, "patch.customer.test", "https://ctx1.example.test:443/", true},
		{"own hostname", []string{"patch.customer.test"}, "patch.customer.test", "https://patch.customer.test", true},
		{"another context's hostname", []string{"patch.customer.test"}, "ctx1.example.test", "https://ctx2.example.test", false},
		{"the custom domain from another context", []string{"patch.customer.test"}, "ctx2.example.test", "https://patch.customer.test", false},
		{"other port", []string{"patch.customer.test"}, "ctx1.example.test", "https://patch.customer.test:8443", false},
		{"look-alike", []string{"patch.customer.test"}, "ctx1.example.test", "https://patch.customer.test.attacker.test", false},
		{"no custom domain", nil, "ctx1.example.test", "https://patch.customer.test", false},
	} {
		var got serverURLCORSCheckResponse
		h := throughContext(t, tc.aliases, middleware.CORS("https://static.example.test", func(r *http.Request) (string, bool) {
			return middleware.EffectiveOrigin(r, r.Header.Get("X-Forwarded-Host")), true
		})(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			got = checkServerURLCORS(r, tc.serverURL)
		})).ServeHTTP)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/server-url/cors-check", nil)
		req.Header.Set("X-Forwarded-Host", tc.host)
		req.Header.Set("X-Forwarded-Proto", "https")
		h.ServeHTTP(httptest.NewRecorder(), req)
		if got.Allowed != tc.want {
			t.Errorf("%s: allowed=%v reason=%q, want %v", tc.name, got.Allowed, got.Reason, tc.want)
		}
	}
}
