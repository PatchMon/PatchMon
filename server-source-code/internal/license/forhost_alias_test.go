package license

import (
	"context"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestForHostKeepsOneCacheEntryPerContext(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	modules := "core"
	reg := hostctxtest.Registry(t, &hostctx.Entry{
		ID: "c1", Host: "ctx1.example.test", DatabaseURL: "postgresql://u:p@127.0.0.1:1/one",
		Modules: &modules, Aliases: []string{"patch.customer.test"},
	})
	svc := NewService(store.NewLicenseStore(d), nil, reg, Config{}, nil)
	ctx := hostctx.WithDB(context.Background(), d)

	viaAlias := svc.ForHost(ctx, "patch.customer.test")
	viaCanonical := svc.ForHost(ctx, "ctx1.example.test")
	if viaAlias.Module("core") != ModuleActive || viaCanonical.Module("core") != ModuleActive {
		t.Fatal("both hostnames must read the context's registry modules")
	}
	svc.mu.Lock()
	_, canonical := svc.cache["ctx1.example.test"]
	_, alias := svc.cache["patch.customer.test"]
	n := len(svc.cache)
	svc.mu.Unlock()
	if !canonical || alias || n != 1 {
		t.Fatalf("cache must hold one entry under the sign-up hostname, canonical=%v alias=%v n=%d", canonical, alias, n)
	}

	svc.EvictHost("ctx1.example.test")
	svc.mu.Lock()
	n = len(svc.cache)
	svc.mu.Unlock()
	if n != 0 {
		t.Fatalf("evicting the sign-up hostname must clear the context, %d left", n)
	}
}
