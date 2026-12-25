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
	return out
}

// OnQueryError reports every failed query on the client connections of h.
func OnQueryError(h clientscope.Hook, f func(sql string, err error)) { h.(*scopeHook).pool.failed = f }

// ResetPool closes the client pool so the next request builds its views again.
func ResetPool(h clientscope.Hook) {
	p := &h.(*scopeHook).pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.db != nil {
		p.db.Close()
	}
	p.db, p.src = nil, nil
	p.usable.Store(false)
}

// OneConnection makes every client share a single connection.
func OneConnection(h clientscope.Hook) { h.(*scopeHook).pool.maxConns = 1 }

// BreakReset makes clearing a returned connection fail.
func BreakReset(h clientscope.Hook) { h.(*scopeHook).pool.reset = "SELECT 1/0" }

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
