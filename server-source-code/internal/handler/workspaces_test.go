package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestMainShowsTheNameItWasReachedBy(t *testing.T) {
	ws := hostctxtest.Workspaces(t, hostctxtest.NewSource(), nil)
	plain := httptest.NewRequest(http.MethodPost, "/", nil)
	plain.Host = "patchmon:3000"
	behindProxy := plain.Clone(plain.Context())
	behindProxy.Header.Set("X-Forwarded-Host", " patch.example.test ")
	asMain := func(r *http.Request) *http.Request { return r.WithContext(hostctx.WithMain(r.Context(), ws)) }
	for _, tc := range []struct {
		name string
		r    *http.Request
		want string
	}{
		{"plain", plain, "patchmon:3000"}, {"plain behind a proxy", behindProxy, "patch.example.test"},
		{"main", asMain(plain), "patchmon:3000"}, {"main behind a proxy", asMain(behindProxy), "patch.example.test"},
	} {
		if got := effectiveRequestHost(tc.r); got != tc.want {
			t.Errorf("%s: %q", tc.name, got)
		}
	}
	if got := hostFromRequest(asMain(behindProxy)); got != "" {
		t.Errorf("main's jobs must carry no host, got %q", got)
	}
}

func TestMainSeesTheScansQueuedBeforeTheSwitch(t *testing.T) {
	row := func(id, address string, state hostctx.WorkspaceState) hostctx.Workspace {
		return hostctx.Workspace{ID: id, Address: address, State: state, DatabaseURL: "postgresql://u:p@db/" + id}
	}
	ws := hostctxtest.Workspaces(t, hostctxtest.NewSource(row("a", "acme.example.test", hostctx.WorkspaceActive), row("d", "gone.example.test", hostctx.WorkspaceDeleted)), nil)
	main := hostctx.WithMain(context.Background(), ws)
	entry, err := ws.JobEntry("acme.example.test")
	if err != nil {
		t.Fatal(err)
	}
	acme := hostctx.WithEntry(context.Background(), entry)
	for payload, want := range map[string][2]bool{
		"":                   {true, false},
		"patch.example.test": {true, false},
		"192.168.1.10:3000":  {true, false},
		"acme.example.test":  {false, true},
		"gone.example.test":  {false, false},
	} {
		if got := [2]bool{payloadHostIsHere(main, payload), payloadHostIsHere(acme, payload)}; got != want {
			t.Errorf("%q: main and workspace see it %v, want %v", payload, got, want)
		}
	}
}

func TestAWorkspaceIsNotToldToUpdateTheServer(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ws := hostctxtest.Workspaces(t, hostctxtest.NewSource(), nil)
	h := NewSettingsHandler(store.NewSettingsStore(d), nil, nil, nil, "")
	h.lookupTXT = func(string) (string, error) { return "99.0.0", nil }
	for _, tc := range []struct {
		name string
		ctx  context.Context
		want bool
	}{
		{"workspace", hostctx.WithEntry(context.Background(), &hostctx.Entry{ID: "a", Host: "acme.example.test"}), false},
		{"main", hostctx.WithMain(context.Background(), ws), true},
	} {
		for page, serve := range map[string]http.HandlerFunc{"check": h.VersionCheckUpdates("2.2.0"), "current": h.VersionCurrent("2.2.0")} {
			if page == "current" {
				h.VersionCheckUpdates("2.2.0")(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil).WithContext(tc.ctx))
			}
			rec := httptest.NewRecorder()
			serve(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(tc.ctx))
			if got := strings.Contains(rec.Body.String(), "99.0.0"); rec.Code != http.StatusOK || got != tc.want {
				t.Errorf("%s, %s: %d %s", tc.name, page, rec.Code, rec.Body)
			}
		}
	}
}

func TestAnyOriginCannotBeSavedWithWorkspaces(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	r := chi.NewRouter()
	r.Patch("/{key}", NewSettingsHandlerWithConfig(store.NewSettingsStore(d), nil, nil, nil, "", &config.Config{}, &config.ResolvedConfig{}).UpdateEnvironmentConfig)
	ctx := context.Background()
	save := func(value string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodPatch, "/CORS_ORIGIN", strings.NewReader(`{"value":"`+value+`"}`)).WithContext(ctx))
		return rec
	}
	stored := func() (v string) {
		t.Helper()
		if err := d.RawQueryRow(context.Background(), `SELECT COALESCE(cors_origin, '') FROM settings`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if rec := save("*"); rec.Code != http.StatusOK || stored() != "*" {
		t.Errorf("a plain install: %d %s", rec.Code, rec.Body)
	}
	ctx = hostctx.WithMain(ctx, hostctxtest.Workspaces(t, hostctxtest.NewSource(), nil))
	const mains = "https://patch.example.test"
	if rec := save(mains); rec.Code != http.StatusOK || stored() != mains {
		t.Errorf("main's address: %d %s", rec.Code, rec.Body)
	}
	for _, v := range []string{"*", mains + ", *"} {
		if rec := save(v); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "workspaces") || stored() != mains {
			t.Errorf("%q: %d %s, stored %q", v, rec.Code, rec.Body, stored())
		}
	}
}

func TestAWorkspacesAddressCannotBeSavedAsMains(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	row := func(id, address string, state hostctx.WorkspaceState) hostctx.Workspace {
		return hostctx.Workspace{ID: id, Address: address, State: state, DatabaseURL: "postgresql://u:p@db/" + id}
	}
	ws := hostctxtest.Workspaces(t, hostctxtest.NewSource(row("a", "acme.example.test", hostctx.WorkspaceActive), row("d", "gone.example.test", hostctx.WorkspaceDeleted),
		row("r", "free.example.test", hostctx.WorkspaceReleased)), nil)
	r := chi.NewRouter()
	r.Patch("/{key}", NewSettingsHandlerWithConfig(store.NewSettingsStore(d), nil, nil, nil, "", &config.Config{}, &config.ResolvedConfig{}).UpdateEnvironmentConfig)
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
