package msp

import (
	"context"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

const HiddenRows = hidden

func ClientRoutes() map[[2]string]clientscope.Access {
	out := map[[2]string]clientscope.Access{}
	for r, a := range clientRoutes {
		out[[2]string{r.method, r.pattern}] = a
	}
	for r := range clientActions {
		out[[2]string{r.method, r.pattern}] = clientscope.ClientAction
	}
	return out
}

// OnQueryError reports every failed query on client connections opened from now on.
func OnQueryError(h clientscope.Hook, f func(sql string, err error)) {
	h.(*scopeHook).pools.hooks.failed = f
}

// OnQuery reports every query on client connections opened from now on.
func OnQuery(h clientscope.Hook, f func(sql string)) { h.(*scopeHook).pools.hooks.ran = f }

// ResetPools closes the client pools so the next request builds its views again.
func ResetPools(h clientscope.Hook) {
	ps := &h.(*scopeHook).pools
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for normal, p := range ps.byDB {
		p.db.Close()
		delete(ps.byDB, normal)
	}
}

// PoolCount is the number of databases h has a client pool for.
func PoolCount(h clientscope.Hook) int {
	ps := &h.(*scopeHook).pools
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return len(ps.byDB)
}

// OneConnection makes every client share a single connection.
func OneConnection(h clientscope.Hook) { h.(*scopeHook).pools.hooks.maxConns = 1 }

// BreakReset makes clearing a returned connection fail.
func BreakReset(h clientscope.Hook) { h.(*scopeHook).pools.hooks.reset = "SELECT 1/0" }

type View struct{ Name, Where, Query string }

func Views() []View {
	var out []View
	for _, v := range clientViews {
		out = append(out, View{v.name, v.where, v.query})
	}
	return out
}

func changeView(t testing.TB, name string, change func(*clientView)) {
	saved := clientViews
	t.Cleanup(func() { clientViews = saved })
	clientViews = append([]clientView{}, saved...)
	for i := range clientViews {
		if clientViews[i].name == name {
			change(&clientViews[i])
			return
		}
	}
	t.Fatalf("no view %s", name)
}

// ShowEveryRow breaks the row filter of one view until the test ends.
func ShowEveryRow(t testing.TB, name string) {
	changeView(t, name, func(v *clientView) {
		v.where = "TRUE"
		if v.with != "" {
			v.with, v.computed, v.show = "", nil, "id name description category latest_version created_at updated_at"
		}
		if v.query != "" {
			v.query = "SELECT * FROM public." + v.name
		}
	})
}

// ShowEveryColumn stops one view from blanking columns until the test ends.
func ShowEveryColumn(t testing.TB, name string) {
	changeView(t, name, func(v *clientView) { v.query = "SELECT t.* FROM public." + v.name + " t WHERE " + v.where })
}

// UseRole makes the package use another database role name until the test ends.
func UseRole(t testing.TB, name string) {
	saved := clientDBRole
	clientDBRole = name
	t.Cleanup(func() { clientDBRole = saved })
}

func EnsureRole(ctx context.Context, d *database.DB) (LoginState, error) { return ensureRole(ctx, d) }

func GetLoginState(ctx context.Context, d *database.DB) (LoginState, error) {
	return loginState(ctx, d)
}

func ClientDBRole() string { return clientDBRole }
