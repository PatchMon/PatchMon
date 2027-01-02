package engine

import (
	"context"
	"errors"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
)

func TestWhoIsCountedAndWhoHoldsTheLicence(t *testing.T) {
	t.Cleanup(hostctx.EnableWorkspaces())
	ws := &Workspaces{}
	bg := context.Background()
	main := hostctx.WithMain(bg, ws)
	acme := hostctx.WithEntry(bg, &hostctx.Entry{ID: "a", Host: "acme.example.test"})
	if _, err := ws.Elsewhere(main, true); !errors.Is(err, errNotCounted) {
		t.Errorf("before anybody counts: %v", err)
	}
	var asked []string
	ws.CountWith(func(_ context.Context, own string, wait bool) (license.Usage, error) {
		if wait {
			own += " waits"
		}
		asked = append(asked, own)
		return license.Usage{TotalHosts: 7}, nil
	})
	for _, ctx := range []context.Context{main, acme} {
		if u, err := ws.Elsewhere(ctx, true); err != nil || u.TotalHosts != 7 {
			t.Errorf("%+v %v", u, err)
		}
	}
	if _, err := ws.Elsewhere(acme, false); err != nil || len(asked) != 3 || asked[0] != " waits" || asked[1] != "a waits" || asked[2] != "a" {
		t.Errorf("asked %q, %v", asked, err)
	}
	if _, err := ws.Elsewhere(bg, true); !errors.Is(err, errNotCounted) || len(asked) != 3 {
		t.Errorf("nobody's context: %v, asked %q", err, asked)
	}
	for name, ctx := range map[string]context.Context{"main": main, "workspace": acme, "nobody": bg} {
		if holder := ws.Holder(ctx); hostctx.KindOf(holder) != hostctx.KindMain {
			t.Errorf("%s: the licence is held by %v", name, hostctx.KindOf(holder))
		}
		e := license.Entitlements{Modules: map[string]license.ModuleState{}, From: map[string][]string{}}
		for _, m := range []string{"core", "msp", "msp_clients"} {
			e.Modules[m], e.From[m] = license.ModuleActive, []string{"licence"}
		}
		ws.Withhold(ctx, e)
		want := 1
		if name == "main" {
			want = 3
		}
		if len(e.Modules) != want || len(e.From) != want || e.Module("core") != license.ModuleActive {
			t.Errorf("%s: %v %v", name, e.Modules, e.From)
		}
	}
}
