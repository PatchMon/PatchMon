// Package hostctxtest builds a context registry and pool cache without a registry database.
package hostctxtest

import (
	"context"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

type source []*hostctx.Entry

func (s source) Entries(context.Context) ([]*hostctx.Entry, error) {
	out := make([]*hostctx.Entry, len(s))
	for i, e := range s {
		c := *e
		c.Aliases = nil
		out[i] = &c
	}
	return out, nil
}

func (s source) CustomDomains(context.Context) ([]hostctx.CustomDomain, []string, error) {
	var domains []hostctx.CustomDomain
	var reserved []string
	for _, e := range s {
		reserved = append(reserved, e.Host)
		for _, a := range e.Aliases {
			domains = append(domains, hostctx.CustomDomain{Domain: a, ContextID: e.ID})
		}
	}
	return domains, reserved, nil
}

// Registry holds entries; each entry's Aliases are loaded as its active custom domains.
func Registry(t testing.TB, entries ...*hostctx.Entry) *hostctx.Registry {
	t.Helper()
	r, err := hostctx.NewRegistryFromSource(context.Background(), source(entries), nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// PoolCache serves dbs by sign-up hostname and opens nothing else.
func PoolCache(reg *hostctx.Registry, dbs map[string]*database.DB) *hostctx.PoolCache {
	return hostctx.NewPoolCache(reg, &config.Config{}, 0, nil).WithOpener(func(_ context.Context, e *hostctx.Entry) (*database.DB, error) {
		return dbs[e.Host], nil
	})
}
