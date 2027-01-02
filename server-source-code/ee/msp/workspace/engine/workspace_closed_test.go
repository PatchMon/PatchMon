package engine

import (
	stdctx "context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
)

func TestAClosedWorkspaceInABrowser(t *testing.T) {
	const stopped, gone = "acme.example.test", "beta.example.test"
	ws, err := NewWorkspaces(stdctx.Background(), rowsOf{{ID: "a", Address: stopped, State: WorkspaceSuspended}, {ID: "b", Address: gone, State: WorkspaceDeleted}}, &config.Config{}, Main{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := ws.Middleware(nil, nil)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { t.Error("served") }))
	send := func(host, method, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/hosts", nil)
		req.Host = host
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s: %d", method, host, rec.Code)
		}
		return rec
	}
	pages := map[string]string{}
	for _, host := range []string{stopped, gone} {
		rec := send(host, http.MethodGet, "text/html,application/xhtml+xml,*/*;q=0.8")
		pages[host] = rec.Body.String()
		if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") || !strings.Contains(pages[host], "This workspace is not available. Ask your provider.") || strings.Contains(pages[host], host) {
			t.Errorf("%s: %v %s", host, rec.Header(), rec.Body)
		}
		for method, accept := range map[string]string{http.MethodGet: "application/json, text/plain, */*", http.MethodPost: "text/html"} {
			if rec := send(host, method, accept); rec.Header().Get("Content-Type") != "application/json" || strings.TrimSpace(rec.Body.String()) != `{"code":"host_not_found","error":"host not found or suspended"}` {
				t.Errorf("%s %s: %v %s", method, host, rec.Header(), rec.Body)
			}
		}
	}
	if pages[stopped] != pages[gone] {
		t.Error("the page tells a suspended workspace from a deleted one")
	}
}
