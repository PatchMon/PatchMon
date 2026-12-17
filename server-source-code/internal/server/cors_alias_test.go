package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
)

func corsRegistry(t *testing.T, aliases ...string) *hostctx.Registry {
	return hostctxtest.Registry(t,
		&hostctx.Entry{ID: "c1", Host: "ctx1.example.test", DatabaseURL: "postgresql://u:p@127.0.0.1:1/one", Aliases: aliases},
		&hostctx.Entry{ID: "c2", Host: "ctx2.example.test", DatabaseURL: "postgresql://u:p@127.0.0.1:1/two"},
	)
}

func corsRequest(method, forwardedHost, origin string) *http.Request {
	r := httptest.NewRequest(method, "/api/v1/x", nil)
	r.Header.Set("X-Forwarded-Proto", "https")
	if forwardedHost != "" {
		r.Header.Set("X-Forwarded-Host", forwardedHost)
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	return r
}

func TestCORSOriginResolverWithoutCustomDomainsIsUnchanged(t *testing.T) {
	resolve := corsOriginResolver(corsRegistry(t))
	if got, ok := resolve(corsRequest("GET", "ctx1.example.test", "")); !ok || got != "https://ctx1.example.test" {
		t.Fatalf("got %q %v", got, ok)
	}
	if got, ok := resolve(corsRequest("GET", "CTX1.Example.Test", "")); !ok || got != "https://CTX1.Example.Test" {
		t.Fatalf("got %q %v", got, ok)
	}
	for _, host := range []string{"", "unknown.example.test", "patch.customer.test"} {
		if got, ok := resolve(corsRequest("GET", host, "")); ok || got != "" {
			t.Fatalf("%q: got %q %v, want the static origins", host, got, ok)
		}
	}
	if got, ok := corsOriginResolver(nil)(corsRequest("GET", "ctx1.example.test", "")); ok || got != "" {
		t.Fatalf("single-context: got %q %v", got, ok)
	}
}

func TestCORSOriginResolverListsEveryHostnameOfTheContext(t *testing.T) {
	resolve := corsOriginResolver(corsRegistry(t, "patch.customer.test"))
	if got, _ := resolve(corsRequest("GET", "ctx1.example.test", "")); got != "https://ctx1.example.test,https://patch.customer.test" {
		t.Fatalf("on the sign-up hostname: %q", got)
	}
	if got, _ := resolve(corsRequest("GET", "patch.customer.test", "")); got != "https://patch.customer.test,https://ctx1.example.test" {
		t.Fatalf("on the custom domain: %q", got)
	}
	if got, _ := resolve(corsRequest("GET", "ctx2.example.test", "")); got != "https://ctx2.example.test" {
		t.Fatalf("another context must list only its own hostname: %q", got)
	}
}

func TestCORSAcrossTheHostnamesOfOneContext(t *testing.T) {
	serverURLHostAllowed := map[string]bool{}
	h := middleware.CORS("https://static.example.test", corsOriginResolver(corsRegistry(t, "patch.customer.test")))(
		middleware.RequireSameOrigin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, host := range []string{"ctx1.example.test", "patch.customer.test", "ctx2.example.test"} {
				serverURLHostAllowed[host] = middleware.CORSAllowsHost(r, host)
			}
			w.WriteHeader(http.StatusOK)
		})))

	for _, tc := range []struct {
		name, host, origin string
		wantACAO           string
		wantPost           int
	}{
		{"own origin on the sign-up hostname", "ctx1.example.test", "https://ctx1.example.test", "https://ctx1.example.test", 200},
		{"own origin on the custom domain", "patch.customer.test", "https://patch.customer.test", "https://patch.customer.test", 200},
		{"custom domain origin on the sign-up hostname", "ctx1.example.test", "https://patch.customer.test", "https://patch.customer.test", 200},
		{"sign-up origin on the custom domain", "patch.customer.test", "https://ctx1.example.test", "https://ctx1.example.test", 200},
		{"another context's origin on the sign-up hostname", "ctx1.example.test", "https://ctx2.example.test", "", 403},
		{"another context's origin on the custom domain", "patch.customer.test", "https://ctx2.example.test", "", 403},
		{"custom domain origin on another context", "ctx2.example.test", "https://patch.customer.test", "", 403},
		{"sign-up origin on another context", "ctx2.example.test", "https://ctx1.example.test", "", 403},
		{"foreign origin", "patch.customer.test", "https://attacker.example.test", "", 403},
		{"custom domain over plain http", "ctx1.example.test", "http://patch.customer.test", "", 403},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, corsRequest("GET", tc.host, tc.origin))
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != tc.wantACAO {
			t.Errorf("%s: Access-Control-Allow-Origin %q, want %q", tc.name, got, tc.wantACAO)
		}
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, corsRequest("POST", tc.host, tc.origin))
		if rec.Code != tc.wantPost {
			t.Errorf("%s: POST answered %d, want %d", tc.name, rec.Code, tc.wantPost)
		}
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, corsRequest("GET", "ctx1.example.test", ""))
	if !serverURLHostAllowed["ctx1.example.test"] || !serverURLHostAllowed["patch.customer.test"] || serverURLHostAllowed["ctx2.example.test"] {
		t.Fatalf("server URL check on the sign-up hostname: %v", serverURLHostAllowed)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, corsRequest("GET", "ctx2.example.test", ""))
	if serverURLHostAllowed["ctx1.example.test"] || serverURLHostAllowed["patch.customer.test"] || !serverURLHostAllowed["ctx2.example.test"] {
		t.Fatalf("server URL check on another context: %v", serverURLHostAllowed)
	}
}

func TestCORSOriginResolverReadsEveryForwardedHostLine(t *testing.T) {
	resolve := corsOriginResolver(corsRegistry(t))
	r := corsRequest("GET", "", "")
	r.Header.Add("X-Forwarded-Host", "ctx1.example.test")
	r.Header.Add("X-Forwarded-Host", "ctx2.example.test")
	if got, ok := resolve(r); !ok || got != "https://ctx2.example.test" {
		t.Fatalf("got %q %v, want the last header line", got, ok)
	}
}
