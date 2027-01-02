package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

func TestMembershipLinkFollowsTheBillingSource(t *testing.T) {
	h := NewCommunityHandler(&config.Config{AdminMode: true, BillingPortalURL: "https://billing.example.test"})
	for name, tc := range map[string]struct {
		entry *hostctx.Entry
		want  bool
	}{
		"billed by Stripe":                 {&hostctx.Entry{ID: "a", BillingSource: "stripe"}, true},
		"older registry":                   {&hostctx.Entry{ID: "a"}, true},
		"billed through the client portal": {&hostctx.Entry{ID: "a", BillingSource: "sirius"}, false},
		"no registry entry":                {nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/api/v1/community/links", nil)
			if tc.entry != nil {
				r = r.WithContext(hostctx.WithEntry(r.Context(), tc.entry))
			}
			rec := httptest.NewRecorder()
			h.GetLinks(rec, r)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			if got := strings.Contains(rec.Body.String(), "Manage membership"); got != tc.want {
				t.Errorf("membership link shown: %v, want %v", got, tc.want)
			}
		})
	}
}
