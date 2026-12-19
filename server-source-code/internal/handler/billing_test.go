package handler

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func portalRequest(entry *hostctx.Entry, forwardedHost, body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/me/billing/portal", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if forwardedHost != "" {
		r.Header.Set("X-Forwarded-Host", forwardedHost)
	}
	if entry != nil {
		r = r.WithContext(hostctx.WithEntry(r.Context(), entry))
	}
	return r
}

func TestStripeBilledEntry(t *testing.T) {
	cases := []struct {
		name  string
		entry *hostctx.Entry
		want  bool
	}{
		{"no entry", nil, false},
		{"no id", &hostctx.Entry{BillingSource: "stripe"}, false},
		{"billed through the client portal", &hostctx.Entry{ID: "c1", BillingSource: "sirius"}, false},
		{"stripe", &hostctx.Entry{ID: "c1", BillingSource: "stripe"}, true},
		{"registry without billing_source", &hostctx.Entry{ID: "c1"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := stripeBilledEntry(portalRequest(c.entry, "", "")) != nil; got != c.want {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestPortalReturnURLIsBuiltFromTheContextHost(t *testing.T) {
	entry := &hostctx.Entry{ID: "c1", Host: "ctx1.example.test", Aliases: []string{"patch.customer.test"}}
	cases := map[string]string{
		"":                                "https://ctx1.example.test/settings/licence",
		"ctx1.example.test":               "https://ctx1.example.test/settings/licence",
		"Patch.Customer.Test":             "https://patch.customer.test/settings/licence",
		"evil.example":                    "https://ctx1.example.test/settings/licence",
		"evil.example, ctx1.example.test": "https://ctx1.example.test/settings/licence",
		"patch.customer.test:8443":        "https://ctx1.example.test/settings/licence",
	}
	for fwd, want := range cases {
		if got := portalReturnURL(portalRequest(entry, fwd, ""), entry); got != want {
			t.Errorf("X-Forwarded-Host %q: got %q, want %q", fwd, got, want)
		}
	}
	if got := portalReturnURL(portalRequest(nil, "", ""), &hostctx.Entry{ID: "c1"}); got != "" {
		t.Errorf("no host: got %q", got)
	}
}

func TestGetMyBillingPortal(t *testing.T) {
	d := pgtest.Open(t)
	var calls int
	var got map[string]string
	billing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"url":"https://billing.stripe.test/session"}`))
	}))
	t.Cleanup(billing.Close)

	h := NewBillingHandler(&config.Config{AdminMode: true, BillingServiceURL: billing.URL}, slog.Default())
	serve := func(entry *hostctx.Entry, fwd, body string) *httptest.ResponseRecorder {
		r := portalRequest(entry, fwd, body)
		r = r.WithContext(context.WithValue(hostctx.WithDB(r.Context(), d), middleware.UserRoleKey, "admin"))
		rec := httptest.NewRecorder()
		h.GetMyBillingPortal(store.NewPermissionsStore(d))(rec, r)
		return rec
	}

	rec := serve(&hostctx.Entry{ID: "c1", Host: "ctx1.example.test", BillingSource: "sirius"}, "ctx1.example.test", `{}`)
	if rec.Code != http.StatusNotFound || calls != 0 {
		t.Fatalf("context billed through the client portal: status %d, billing calls %d", rec.Code, calls)
	}

	rec = serve(&hostctx.Entry{ID: "c1", Host: "ctx1.example.test", BillingSource: "stripe"}, "ctx1.example.test",
		`{"return_url":"https://evil.example/phish"}`)
	if rec.Code != http.StatusOK || calls != 1 {
		t.Fatalf("Stripe-billed context: status %d, billing calls %d, body %s", rec.Code, calls, rec.Body.String())
	}
	if got["tenant_id"] != "c1" || got["return_url"] != "https://ctx1.example.test/settings/licence" {
		t.Fatalf("forwarded %v", got)
	}
}
