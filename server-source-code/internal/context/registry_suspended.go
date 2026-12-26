package context

import (
	stdctx "context"

	"github.com/jackc/pgx/v5"
)

const statusSuspended = "suspended"

// Active returns the registry's active contexts, each once.
func (r *Registry) Active() []*Entry {
	var out []*Entry
	for _, host := range r.ListHosts() {
		if e := r.GetByHost(host); e != nil {
			out = append(out, e)
		}
	}
	return out
}

// Suspended reads the suspended contexts from the registry database. The server itself never serves them.
func (r *Registry) Suspended(ctx stdctx.Context) ([]*Entry, error) {
	if r != nil && r.workspaces != nil {
		return r.workspaces.suspended(ctx)
	}
	if r == nil || r.pool == nil {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx, `SELECT id, slug, host, COALESCE(database_url, '') FROM public.tenants WHERE status = $1 ORDER BY host`, statusSuspended)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*Entry, error) {
		e := &Entry{Status: statusSuspended}
		return e, row.Scan(&e.ID, &e.Slug, &e.Host, &e.DatabaseURL)
	})
}
