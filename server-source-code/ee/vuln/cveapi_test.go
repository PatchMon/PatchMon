package vuln

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVulnReportsLookupUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Lookups-Used", "7")
		w.Header().Set("X-Lookups-Included", "30")
		w.Header().Set("X-Lookups-Reset", "2026-12-01T00:00:00Z")
		_, _ = w.Write([]byte(`{"id":"CVE-2021-44228"}`))
	}))
	defer srv.Close()
	c := &cveapiClient{base: srv.URL, http: srv.Client()}
	doc, usage, err := c.vuln(context.Background(), credential{header: "PMLIC x", licence: true}, "CVE-2021-44228")
	if err != nil {
		t.Fatal(err)
	}
	if string(doc) != `{"id":"CVE-2021-44228"}` {
		t.Fatalf("doc = %s", doc)
	}
	if usage == nil || usage.Used != "7" || usage.Included != "30" || usage.Reset != "2026-12-01T00:00:00Z" {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestVulnMapsLookupsExhausted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Lookups-Used", "30")
		w.Header().Set("X-Lookups-Included", "30")
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"lookups_exhausted"}`))
	}))
	defer srv.Close()
	c := &cveapiClient{base: srv.URL, http: srv.Client()}
	_, usage, err := c.vuln(context.Background(), credential{header: "PMLIC x", licence: true}, "CVE-2021-44228")
	if !errors.Is(err, errLookupsExhausted) {
		t.Fatalf("err = %v, want errLookupsExhausted", err)
	}
	if usage == nil || usage.Used != "30" {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestVulnOtherRateLimitIsNotExhaustion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"rate_limited"}`))
	}))
	defer srv.Close()
	c := &cveapiClient{base: srv.URL, http: srv.Client()}
	_, usage, err := c.vuln(context.Background(), credential{header: "Bearer k"}, "CVE-2021-44228")
	if err == nil || errors.Is(err, errLookupsExhausted) {
		t.Fatalf("err = %v, want a plain rate-limit error", err)
	}
	if usage != nil {
		t.Fatalf("usage = %+v, want nil without X-Lookups headers", usage)
	}
}
