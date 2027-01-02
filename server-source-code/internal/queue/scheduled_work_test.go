package queue

import (
	"context"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/hibiken/asynq"
)

const (
	wsAcme = "acme.example.test"
	wsBeta = "beta.example.test"
)

func workspaceEntry(id, address string) *hostctx.Entry {
	return &hostctx.Entry{ID: id, Host: address, DatabaseURL: "postgresql://u:p@db/" + id}
}

func TestScheduledWorkRunsOncePerDatabase(t *testing.T) {
	dbs := map[string]*database.DB{"": {}, wsAcme: {}, wsBeta: {}}
	ws := hostctxtest.Workspaces(t, dbs, nil, workspaceEntry("a", wsAcme), workspaceEntry("b", wsBeta))
	calls := map[string]int{}
	h := canonicalPayloadHost(ws.Pools())(asynq.HandlerFunc(func(ctx context.Context, _ *asynq.Task) error {
		forEachDB(ctx, dbs[""], ws.Pools(), func(ctx context.Context, d *database.DB, host string) {
			calls[host]++
			want := hostctx.KindWorkspace
			if host == "" {
				want = hostctx.KindMain
			}
			if d != dbs[host] || hostctx.TenantHostKey(ctx) != host || hostctx.KindOf(ctx) != want {
				t.Errorf("%q ran as %q, %v", host, hostctx.TenantHostKey(ctx), hostctx.KindOf(ctx))
			}
		})
		return nil
	}))
	if err := h.ProcessTask(context.Background(), asynq.NewTask(TypeSystemStatistics, nil)); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 || calls[""] != 1 || calls[wsAcme] != 1 || calls[wsBeta] != 1 {
		t.Fatalf("calls %v", calls)
	}
}
