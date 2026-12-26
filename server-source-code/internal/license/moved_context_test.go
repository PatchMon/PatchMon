package license

import (
	"context"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestLicenceCacheFollowsTheContext(t *testing.T) {
	registerEE(t)
	d := pgtest.OpenEmpty(t)
	s := NewService(store.NewLicenseStore(d), nil, nil, Config{}, nil)
	a := &hostctx.Entry{ID: "a", Host: "acme.example", DatabaseURL: "db-a"}
	b := &hostctx.Entry{ID: "b", Host: "acme.example", DatabaseURL: "db-b"}
	s.cache[a.Host] = &cacheEntry{
		v:         Verified{State: StateActive, Modules: []string{"macos"}, Recompute: time.Now().Add(time.Hour)},
		checkedAt: time.Now(), okAt: time.Now(), identity: a.Identity(),
	}
	if got := s.Has(hostctx.WithEntry(context.Background(), a), "macos"); got != ModuleActive {
		t.Fatalf("own context: %s", got)
	}
	if got := s.Has(hostctx.WithEntry(context.Background(), b), "macos"); got != ModuleAbsent {
		t.Fatalf("the hostname's new context got the previous licence: %s", got)
	}
}
