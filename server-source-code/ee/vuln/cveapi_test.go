package vuln

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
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

type fakeCVEStore struct {
	mu     sync.Mutex
	docs   map[string]db.UpsertVulnCveParams
	stubs  []string
	writes int
}

func (f *fakeCVEStore) UpsertVulnCve(_ context.Context, p db.UpsertVulnCveParams) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.docs == nil {
		f.docs = map[string]db.UpsertVulnCveParams{}
	}
	was := f.docs[p.ID].Rejected != nil && *f.docs[p.ID].Rejected
	f.docs[p.ID] = p
	f.writes++
	return p.Rejected != nil && *p.Rejected && !was, nil
}

func (f *fakeCVEStore) TouchVulnCveStubs(_ context.Context, ids []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stubs = append(f.stubs, ids...)
	return nil
}

type fakeCVEAPI struct {
	srv      *httptest.Server
	batches  atomic.Int32
	singles  atomic.Int32
	maxBatch atomic.Int32
}

func newFakeCVEAPI(t *testing.T, supportsIDs bool, known func(string) bool) *fakeCVEAPI {
	t.Helper()
	f := &fakeCVEAPI{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		if r.URL.Path != "/v1/search" || r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		doc := func(id string) map[string]any {
			return map[string]any{"id": id, "cvss": map[string]any{"score": 7.5, "severity": "HIGH"}, "enrichment": map[string]any{"epss": map[string]any{"score": 0.2, "percentile": 0.9}}}
		}
		results := []map[string]any{}
		if raw, ok := body["ids"]; ok {
			if !supportsIDs {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_request","field":"body","message":"json: unknown field \"ids\""}`))
				return
			}
			var ids []string
			_ = json.Unmarshal(raw, &ids)
			f.batches.Add(1)
			if n := int32(len(ids)); n > f.maxBatch.Load() {
				f.maxBatch.Store(n)
			}
			for _, id := range ids {
				if known(id) {
					results = append(results, doc(id))
				}
			}
		} else {
			var prefix string
			_ = json.Unmarshal(body["id_prefix"], &prefix)
			f.singles.Add(1)
			if known(prefix) {
				results = append(results, doc(prefix))
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func testIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("CVE-2025-%05d", 10000+i)
	}
	return ids
}

func evenKnown(id string) bool { return (id[len(id)-1]-'0')%2 == 0 }

func TestEnrichBatchesIDs(t *testing.T) {
	api := newFakeCVEAPI(t, true, evenKnown)
	m := &matcher{api: &cveapiClient{base: api.srv.URL, http: api.srv.Client()}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	st := &fakeCVEStore{}
	ids := testIDs(1600)
	if n, _ := m.enrich(context.Background(), st, credential{header: "PMLIC x", licence: true}, ids); n != 1600 {
		t.Fatalf("enrich returned %d", n)
	}
	if b, s := api.batches.Load(), api.singles.Load(); b != 4 || s != 0 || api.maxBatch.Load() != maxSearchIDs {
		t.Fatalf("requests: %d batches (max %d ids), %d single, want 4 batches of at most %d", b, api.maxBatch.Load(), s, maxSearchIDs)
	}
	if len(st.docs) != 800 || len(st.stubs) != 800 {
		t.Fatalf("stored %d docs and %d stubs, want 800 and 800", len(st.docs), len(st.stubs))
	}
	if p := st.docs["CVE-2025-10000"]; p.Severity != "high" || p.Epss == nil {
		t.Fatalf("doc = %+v", p)
	}
	for _, id := range st.stubs {
		if evenKnown(id) {
			t.Fatalf("known id %s stubbed", id)
		}
	}
}

func TestEnrichFallsBackPerIDWithoutIDsFilter(t *testing.T) {
	api := newFakeCVEAPI(t, false, evenKnown)
	m := &matcher{api: &cveapiClient{base: api.srv.URL, http: api.srv.Client()}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	st := &fakeCVEStore{}
	_, _ = m.enrich(context.Background(), st, credential{header: "Bearer k"}, testIDs(6))
	if b, s := api.batches.Load(), api.singles.Load(); b != 0 || s != 6 {
		t.Fatalf("requests: %d batches, %d single, want 0 and 6", b, s)
	}
	if len(st.docs) != 3 || len(st.stubs) != 3 {
		t.Fatalf("stored %d docs and %d stubs, want 3 and 3", len(st.docs), len(st.stubs))
	}
}

func TestEnrichKeepsBatchOnOtherErrors(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_request","field":"fields","message":"unknown field"}`))
	}))
	defer srv.Close()
	m := &matcher{api: &cveapiClient{base: srv.URL, http: srv.Client()}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	st := &fakeCVEStore{}
	_, _ = m.enrich(context.Background(), st, credential{header: "Bearer k"}, append(testIDs(2), "not-a-cve"))
	if calls.Load() != 1 || st.writes != 0 || len(st.stubs) != 0 {
		t.Fatalf("calls = %d writes = %d stubs = %v: a non-ids error must neither fall back nor stub", calls.Load(), st.writes, st.stubs)
	}
}

func TestEnrichStoresFirstHalfWhenSecondFails(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			IDs []string `json:"ids"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch calls.Add(1) {
		case 1:
			_, _ = w.Write([]byte(`{"results":[` + strings.Repeat(" ", 2048) + `]}`))
		case 2:
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"id": body.IDs[0]}}})
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	m := &matcher{api: &cveapiClient{base: srv.URL, http: srv.Client(), respLimit: 1024}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	st := &fakeCVEStore{}
	_, _ = m.enrich(context.Background(), st, credential{header: "Bearer k"}, testIDs(4))
	if calls.Load() != 3 || len(st.docs) != 1 || len(st.stubs) != 1 {
		t.Fatalf("calls = %d docs = %d stubs = %v", calls.Load(), len(st.docs), st.stubs)
	}
}

func TestIDsRejected(t *testing.T) {
	for body, want := range map[string]bool{
		`{"error":"invalid_request","field":"body","message":"json: unknown field \"ids\""}`: true,
		`{"error":"invalid_request","field":"ids","message":"not a CVE id: \"X\""}`:          false,
		`{"error":"invalid_request","field":"body","message":"json: unknown field \"idz\""}`: false,
		`{"error":"field_requires_lookup","field":"fields"}`:                                 false,
		`not json`: false,
	} {
		if got := idsRejected(&apiError{Status: http.StatusBadRequest, Body: body}); got != want {
			t.Errorf("%s: %v, want %v", body, got, want)
		}
	}
	if idsRejected(&apiError{Status: http.StatusInternalServerError, Body: `{"error":"invalid_request","field":"ids"}`}) {
		t.Error("a 500 is not a rejected filter")
	}
}

type panicTransport struct{}

func (panicTransport) RoundTrip(*http.Request) (*http.Response, error) { panic("boom") }

func TestAPanicWhileOneCVEIsLookedUpFailsThatCVE(t *testing.T) {
	m := &matcher{api: &cveapiClient{base: "http://cveapi.test", http: &http.Client{Transport: panicTransport{}}}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if _, err := m.enrichOne(t.Context(), credential{}, "CVE-2026-0001"); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
}
