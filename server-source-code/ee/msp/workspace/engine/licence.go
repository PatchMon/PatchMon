package engine

import (
	"context"
	"errors"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
)

// installModules are for whoever runs the server. A workspace never has them.
var installModules = []string{"msp", "msp_clients"}

// ElsewhereFunc adds up what every context uses except the one with the ID own. Main's ID is "". Without wait it returns the last known use at once.
type ElsewhereFunc func(ctx context.Context, own string, wait bool) (license.Usage, error)

// CountWith must run before the first request or job. Until then nothing that needs the count is allowed.
func (w *Workspaces) CountWith(f ElsewhereFunc) { w.count = f }

var errNotCounted = errors.New("the other contexts of this server cannot be counted")

func (w *Workspaces) Elsewhere(ctx context.Context, wait bool) (license.Usage, error) {
	own := ""
	if hostctx.KindOf(ctx) != hostctx.KindMain {
		own = hostctx.ContextID(ctx)
		if own == "" {
			return license.Usage{}, errNotCounted
		}
	}
	if w.count == nil {
		return license.Usage{}, errNotCounted
	}
	return w.count(ctx, own, wait)
}

func (w *Workspaces) Holder(ctx context.Context) context.Context { return hostctx.WithMain(ctx, w) }

func (w *Workspaces) Withhold(ctx context.Context, e license.Entitlements) {
	if hostctx.KindOf(ctx) != hostctx.KindWorkspace {
		return
	}
	for _, k := range installModules {
		delete(e.Modules, k)
		delete(e.From, k)
	}
}
