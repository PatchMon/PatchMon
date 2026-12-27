package engine_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine/enginetest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestAWorkspacesAddressCannotBeSavedAsMains(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	row := func(id, address string, state engine.WorkspaceState) engine.Workspace {
		return engine.Workspace{ID: id, Address: address, State: state, DatabaseURL: "postgresql://u:p@db/" + id}
	}
	ws := enginetest.Workspaces(t, enginetest.NewSource(row("a", "acme.example.test", engine.WorkspaceActive), row("d", "gone.example.test", engine.WorkspaceDeleted),
		row("r", "free.example.test", engine.WorkspaceReleased)), nil)
	r := chi.NewRouter()
	r.Patch("/{key}", handler.NewSettingsHandlerWithConfig(store.NewSettingsStore(d), nil, nil, nil, "", &config.Config{}, &config.ResolvedConfig{}).UpdateEnvironmentConfig)
	for value, code := range map[string]int{
		"https://patch.example.test":                                 http.StatusOK,
		"https://patch.example.test, https://free.example.test":      http.StatusOK,
		"https://patch.example.test, https://ACME.example.test:8443": http.StatusBadRequest,
		"https://gone.example.test":                                  http.StatusBadRequest,
	} {
		req := httptest.NewRequest(http.MethodPatch, "/CORS_ORIGIN", strings.NewReader(`{"value":"`+value+`"}`))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req.WithContext(hostctx.WithMain(req.Context(), ws)))
		if rec.Code != code || code == http.StatusBadRequest && !strings.Contains(rec.Body.String(), "is the address of a workspace") {
			t.Errorf("%s: %d %s", value, rec.Code, rec.Body)
		}
	}
}
