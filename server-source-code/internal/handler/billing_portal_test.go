package handler

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

func TestBillingInPortal(t *testing.T) {
	cases := []struct {
		name       string
		adminMode  bool
		billingURL string
		entry      *hostctx.Entry
		want       bool
	}{
		{"self-hosted", false, "", nil, false},
		{"self-hosted with a registry entry", false, "", &hostctx.Entry{BillingSource: "sirius"}, false},
		{"cloud billed through the client portal", true, "http://billing:8082", &hostctx.Entry{BillingSource: "sirius"}, true},
		{"cloud on Stripe", true, "http://billing:8082", &hostctx.Entry{BillingSource: "stripe"}, false},
		{"cloud with no billing service", true, "", &hostctx.Entry{BillingSource: "stripe"}, true},
		{"cloud on a registry without billing_source", true, "http://billing:8082", &hostctx.Entry{}, false},
		{"admin mode but no context", true, "", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := &SettingsHandler{cfg: &config.Config{AdminMode: c.adminMode, BillingServiceURL: c.billingURL}}
			r := httptest.NewRequest("GET", "/api/v1/settings/public", nil)
			if c.entry != nil {
				r = r.WithContext(hostctx.WithEntry(r.Context(), c.entry))
			}
			if got := h.billingInPortal(r); got != c.want {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestClientPortalURLFollowsTheHandOffPortal(t *testing.T) {
	cases := map[string]string{
		"": "https://portal.patchmon.net",
		"https://portal.dev.example.test/patchmon/cloud/handoff": "https://portal.dev.example.test",
		"https://portal.patchmon.net/x":                          "https://portal.patchmon.net",
		"http://portal.example.test/start":                       "https://portal.patchmon.net",
		"https://user:pw@portal.example.test/":                   "https://portal.patchmon.net",
		"not a url":                                              "https://portal.patchmon.net",
	}
	for in, want := range cases {
		h := &SettingsHandler{cfg: &config.Config{PortalHandoffURL: in}}
		if got := h.clientPortalURL(context.Background()); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	if got := (&SettingsHandler{}).clientPortalURL(context.Background()); got != "https://portal.patchmon.net" {
		t.Errorf("no config: %q", got)
	}
}
