package context

import (
	stdctx "context"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

// NewStaticRegistry is for tests: fixed entries, no database, no poller.
func NewStaticRegistry(entries ...*Entry) *Registry {
	r := &Registry{byHost: map[string]*Entry{}}
	r.loadEntries = func(stdctx.Context) ([]*Entry, error) {
		out := make([]*Entry, len(entries))
		for i, e := range entries {
			c := *e
			c.Aliases = nil
			out[i] = &c
		}
		return out, nil
	}
	r.loadAliases = func(stdctx.Context) ([]aliasRow, error) {
		var rows []aliasRow
		for _, e := range entries {
			for _, a := range e.Aliases {
				rows = append(rows, aliasRow{domain: a, contextID: e.ID})
			}
		}
		return rows, nil
	}
	_ = r.refresh(stdctx.Background())
	return r
}

// SeedForTest is for tests that have no database to migrate.
func (c *PoolCache) SeedForTest(host string, db *database.DB) {
	entry := c.registry.GetByHost(host)
	if entry == nil {
		return
	}
	c.mu.Lock()
	c.entries[poolKey(entry)] = &poolEntry{db: db, expiresAt: time.Now().Add(time.Hour)}
	c.mu.Unlock()
}
