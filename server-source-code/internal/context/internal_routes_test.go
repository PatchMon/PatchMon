package context

import (
	stdctx "context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequireSecretHeader(t *testing.T) {
	cases := []struct {
		name       string
		configured string
		sent       string
		want       int
	}{
		{"no secret configured admits nothing", "", "", http.StatusUnauthorized},
		{"no secret configured ignores a sent value", "", "anything", http.StatusUnauthorized},
		{"missing header", "s3cret", "", http.StatusUnauthorized},
		{"wrong secret", "s3cret", "s3cre", http.StatusUnauthorized},
		{"right secret", "s3cret", "s3cret", http.StatusNoContent},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			if c.sent != "" {
				req.Header.Set("X-Licence-Delivery-Secret", c.sent)
			}
			rec := httptest.NewRecorder()
			RequireSecretHeader("X-Licence-Delivery-Secret", c.configured)(next).ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Fatalf("status %d, want %d", rec.Code, c.want)
			}
		})
	}
}

func TestRequireRegisteredHost(t *testing.T) {
	reg, err := NewRegistryFromSource(stdctx.Background(), &fakeSource{entries: []*Entry{{ID: "c1", Slug: "acme", Host: "acme.example.test"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		fwd  []string
		want int
	}{
		{"no forwarded host", nil, http.StatusNotFound},
		{"unknown host", []string{"ghost.example.test"}, http.StatusNotFound},
		{"registered host", []string{"acme.example.test"}, http.StatusNoContent},
		{"registered host, other case", []string{"ACME.example.test"}, http.StatusNoContent},
		{"client value before the proxy's", []string{"acme.example.test", "ghost.example.test"}, http.StatusNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			for _, v := range c.fwd {
				req.Header.Add("X-Forwarded-Host", v)
			}
			rec := httptest.NewRecorder()
			RequireRegisteredHost(reg)(next).ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Fatalf("status %d, want %d", rec.Code, c.want)
			}
			if c.want == http.StatusNotFound {
				var body map[string]string
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["code"] != "unknown_context" {
					t.Fatalf("body %q", rec.Body.String())
				}
			}
		})
	}
}
