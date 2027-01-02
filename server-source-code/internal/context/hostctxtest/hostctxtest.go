// Package hostctxtest builds a context registry and pool cache without a registry database.
package hostctxtest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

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

// Engine stands in for the engine of workspaces, which is in ee. It serves the entries it was made with, refuses the
// jobs of closed addresses and gives everything else to main. It has none of the engine's rules.
type Engine struct {
	t      testing.TB
	reg    *hostctx.Registry
	pools  *hostctx.PoolCache
	closed []string
}

var errClosed = errors.New("the workspace is closed")

// Workspaces makes the process a server with workspaces until the test ends. dbs are served by address.
func Workspaces(t testing.TB, dbs map[string]*database.DB, closed []string, entries ...*hostctx.Entry) *Engine {
	t.Helper()
	w := &Engine{t: t, closed: closed}
	var err error
	w.reg, w.pools, err = hostctx.NewWorkspacePools(context.Background(), w, source(entries), &config.Config{}, nil,
		func(_ context.Context, e *hostctx.Entry, _ func(context.Context, *hostctx.Entry) (*database.DB, error)) (*database.DB, error) {
			return dbs[e.Host], nil
		})
	if err != nil {
		t.Fatal(err)
	}
	w.pools.WithOpener(func(_ context.Context, e *hostctx.Entry) (*database.DB, error) { return dbs[e.Host], nil })
	t.Cleanup(hostctx.EnableWorkspaces())
	return w
}

func (w *Engine) Pools() *hostctx.PoolCache { return w.pools }

func (w *Engine) Middleware(*database.DB, *redis.Client) func(http.Handler) http.Handler {
	w.t.Fatal("this stand-in serves no requests, use enginetest in ee")
	return nil
}

func (w *Engine) JobEntry(host string) (*hostctx.Entry, error) {
	if slices.Contains(w.closed, host) {
		return nil, errClosed
	}
	return w.reg.GetByHost(host), nil
}

func (w *Engine) JobMiddleware(next asynq.Handler) asynq.Handler {
	return asynq.HandlerFunc(func(ctx context.Context, t *asynq.Task) error {
		var p struct {
			Host string `json:"host"`
		}
		_ = json.Unmarshal(t.Payload(), &p)
		if p.Host == "" {
			ctx = hostctx.WithMain(ctx, w)
		}
		return next.ProcessTask(ctx, t)
	})
}

func (w *Engine) JobDB(ctx context.Context, host string, mainDB *database.DB) (context.Context, *database.DB, error) {
	entry, err := w.JobEntry(host)
	if err != nil {
		return ctx, nil, err
	}
	if entry == nil {
		return hostctx.WithMain(ctx, w), mainDB, nil
	}
	db, err := w.pools.ForEntry(ctx, entry)
	return hostctx.WithEntry(ctx, entry), db, err
}

func (w *Engine) InOrigins(string) string { return "" }

func (w *Engine) Suspended(context.Context) ([]*hostctx.Entry, error) { return nil, nil }
func (w *Engine) OnStop(func(*hostctx.Entry))                         {}
