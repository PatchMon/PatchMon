package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestCalendarFeedRateKeySeparatesSecrets(t *testing.T) {
	key := func(id, secret string) string {
		rc := chi.NewRouteContext()
		rc.URLParams.Add("feedId", id)
		rc.URLParams.Add("secret", secret)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		return calendarFeedRateKey(req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rc)))
	}
	const id = "6f1c2a7e-3b4d-4c5e-8f90-1a2b3c4d5e6f"
	owner := key(id, "owner-secret")
	if owner == "" || owner != key(id, "owner-secret") {
		t.Fatalf("same feed and secret must share a bucket: %q", owner)
	}
	if key(id, "guess-1") == owner || key(id, "guess-2") == owner {
		t.Errorf("a wrong secret landed in the owner's bucket")
	}
	if key("not-a-uuid", "owner-secret") != "" {
		t.Errorf("invalid feed id must not get a per-feed bucket")
	}
}
