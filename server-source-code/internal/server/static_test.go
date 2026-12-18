package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestSPAHandlerPortalLandingSendsNoReferrer(t *testing.T) {
	h := SPAHandler(fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}})
	for path, want := range map[string]string{"/login/portal": "no-referrer", "/login/portal/": "no-referrer", "/login": "", "/": ""} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || rec.Header().Get("Referrer-Policy") != want {
			t.Fatalf("%s: %d Referrer-Policy %q, want %q", path, rec.Code, rec.Header().Get("Referrer-Policy"), want)
		}
	}
}
