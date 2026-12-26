package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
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
