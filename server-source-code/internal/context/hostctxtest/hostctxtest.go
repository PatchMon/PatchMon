// Package hostctxtest builds a context registry and pool cache without a registry database.
package hostctxtest

import (
	"context"
	"sync"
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

// Source is a list of workspaces in memory.
type Source struct {
	mu   sync.Mutex
	rows []hostctx.Workspace
	err  error
}

func NewSource(rows ...hostctx.Workspace) *Source { return &Source{rows: rows} }

func (s *Source) Workspaces(context.Context) ([]hostctx.Workspace, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]hostctx.Workspace(nil), s.rows...), s.err
}

// Set replaces the list; Reload makes it count.
func (s *Source) Set(rows ...hostctx.Workspace) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows = rows
}

// Fail makes every read return err, until Fail(nil).
func (s *Source) Fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// Workspaces loads src, serves dbs by address and opens nothing else. A real database needs an administrator, a zero one does not. The process is a server with workspaces until the test ends.
func Workspaces(t testing.TB, src *Source, dbs map[string]*database.DB) *hostctx.Workspaces {
	t.Helper()
	ws, err := hostctx.NewWorkspaces(context.Background(), src, &config.Config{}, hostctx.Main{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ws.Pools().WithOpener(func(ctx context.Context, e *hostctx.Entry) (*database.DB, error) {
		d := dbs[e.Host]
		if d.MaxConns() == 0 {
			return d, nil
		}
		return d, hostctx.RequireAdministrator(ctx, d)
	})
	t.Cleanup(hostctx.EnableWorkspaces())
	return ws
}
