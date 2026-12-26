package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/go-chi/chi/v5"
)

// An upload that is still arriving can only be made to give way on a route that went through BodyLimitFor.
func TestEveryRouteWithoutASessionLimitsTheBody(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{})
	routes, ok := r.h.(chi.Routes)
	if !ok {
		t.Fatalf("the router is a %T", r.h)
	}
	agent := map[string]bool{
		"/api/v1/hosts/ping": false, "/api/v1/hosts/update": false, "/api/v1/hosts/reenrolment-notice": false, "/api/v1/hosts/bootstrap/exchange": false,
		"/api/v1/hosts/integration-status": false, "/api/v1/hosts/reboots/{rebootId}/status": false, "/api/v1/integrations/docker": false,
		"/api/v1/integrations/docker/image-checks": false, "/api/v1/compliance/scans": false, "/api/v1/patching/runs/{id}/output": false,
		"/api/v1/patching/runs/{id}/items": false, "/api/v1/auto-enrollment/enroll": false,
	}
	err := chi.Walk(routes, func(method, route string, _ http.Handler, mws ...func(http.Handler) http.Handler) error {
		if method != http.MethodPost && method != http.MethodPut && method != http.MethodPatch {
			return nil
		}
		var limited, session bool
		for _, m := range mws {
			rec := httptest.NewRecorder()
			m(http.HandlerFunc(func(_ http.ResponseWriter, q *http.Request) {
				limited = limited || middleware.BodyLimitOf(q.Context()) > 0
			})).ServeHTTP(rec, httptest.NewRequest(method, "/", strings.NewReader("{}")))
			session = session || rec.Code == http.StatusUnauthorized
		}
		if _, ok := agent[route]; ok {
			agent[route] = limited && !session
		}
		if !limited && !session && strings.HasPrefix(route, "/api/v1/") {
			t.Errorf("%s %s needs no session and has no body limit", method, route)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for route, ok := range agent {
		if !ok {
			t.Errorf("%s: no such route, or it has no body limit", route)
		}
	}
}
