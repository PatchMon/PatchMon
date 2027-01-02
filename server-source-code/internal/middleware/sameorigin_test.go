package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequireSameOrigin(t *testing.T) {
	t.Parallel()
	h := RequireSameOrigin(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	cases := []struct {
		name, host, fwd, origin, referer string
		want                             int
	}{
		{"same origin", "a.example.com", "", "https://a.example.com", "", http.StatusNoContent},
		{"same origin through a proxy", "10.0.0.5:3001", "a.example.com", "https://a.example.com", "", http.StatusNoContent},
		{"proxy appends its own host last", "10.0.0.5:3001", "b.example.com, a.example.com", "https://a.example.com", "", http.StatusNoContent},
		{"client-supplied forwarded host does not count", "10.0.0.5:3001", "b.example.com, a.example.com", "https://b.example.com", "", http.StatusForbidden},
		{"dev proxy on a port", "localhost:3001", "localhost:3000", "http://localhost:3000", "", http.StatusNoContent},
		{"host case differs", "A.Example.com", "", "https://a.example.com", "", http.StatusNoContent},
		{"sibling subdomain", "a.example.com", "", "https://b.example.com", "", http.StatusForbidden},
		{"sibling subdomain through a proxy", "10.0.0.5:3001", "a.example.com", "https://b.example.com", "", http.StatusForbidden},
		{"parent domain", "a.example.com", "", "https://example.com", "", http.StatusForbidden},
		{"opaque origin", "a.example.com", "", "null", "", http.StatusForbidden},
		{"non-http origin", "a.example.com", "", "file://a.example.com", "", http.StatusForbidden},
		{"referer only, same host", "a.example.com", "", "", "https://a.example.com/settings", http.StatusNoContent},
		{"referer only, sibling", "a.example.com", "", "", "https://b.example.com/x", http.StatusForbidden},
		{"origin wins over referer", "a.example.com", "", "https://b.example.com", "https://a.example.com/", http.StatusForbidden},
		{"neither header", "a.example.com", "", "", "", http.StatusNoContent},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
		req.Host = c.host
		if c.fwd != "" {
			req.Header.Set("X-Forwarded-Host", c.fwd)
		}
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		if c.referer != "" {
			req.Header.Set("Referer", c.referer)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s: got %d, want %d", c.name, rec.Code, c.want)
		}
	}
}

func TestRequireSameOriginAcceptsAListedOriginBehindAHostRewritingProxy(t *testing.T) {
	t.Parallel()
	h := CORS("https://a.example.com", nil)(RequireSameOrigin(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })))
	for origin, want := range map[string]int{
		"https://a.example.com":     http.StatusNoContent,
		"https://A.example.com:443": http.StatusNoContent,
		"https://b.example.com":     http.StatusForbidden,
		"http://a.example.com:8080": http.StatusForbidden,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
		req.Host = "127.0.0.1:3000"
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("origin %s: got %d, want %d", origin, rec.Code, want)
		}
	}
	wild := CORS("*", nil)(RequireSameOrigin(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.Host = "127.0.0.1:3000"
	req.Header.Set("Origin", "https://b.example.com")
	rec := httptest.NewRecorder()
	wild.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("wildcard CORS_ORIGIN let another origin through: %d", rec.Code)
	}
}

func TestRequireSameOriginRefusesASiblingContext(t *testing.T) {
	t.Parallel()
	perContext := func(r *http.Request) (string, bool) {
		return EffectiveOrigin(r, forwardedHost(r)), forwardedHost(r) != ""
	}
	h := CORS("https://default.example.com", perContext)(RequireSameOrigin(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })))
	for origin, want := range map[string]int{
		"https://a.example.com": http.StatusNoContent,
		"https://b.example.com": http.StatusForbidden,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
		req.Host = "127.0.0.1:3000"
		req.Header.Set("X-Forwarded-Host", "a.example.com")
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("context a.example.com, origin %s: got %d, want %d", origin, rec.Code, want)
		}
	}
}

func TestRequireSameOriginOpaqueOriginNeedsFetchMetadata(t *testing.T) {
	t.Parallel()
	h := RequireSameOrigin(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for site, want := range map[string]int{
		"same-origin": http.StatusNoContent,
		"same-site":   http.StatusForbidden,
		"cross-site":  http.StatusForbidden,
		"":            http.StatusForbidden,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/host-groups", nil)
		req.Host = "a.example.com"
		req.Header.Set("Origin", "null")
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("Origin null, Sec-Fetch-Site %q: got %d, want %d", site, rec.Code, want)
		}
	}
}
