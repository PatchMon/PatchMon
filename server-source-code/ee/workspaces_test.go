package ee

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func TestWithoutAnEngineThereAreNoWorkspaces(t *testing.T) {
	d, ctx, log := pgtest.OpenEmpty(t), context.Background(), slog.New(slog.DiscardHandler)
	for name, cfg := range map[string]*config.Config{"plain": {}, "Cloud": {RegistryDatabaseURL: "postgresql://registry"}} {
		pools, err := StartWorkspaces(ctx, cfg, d, "https://patch.example.test", log)
		if err != nil || pools != nil || pools.Workspaces() != nil || hostctx.WithMain(ctx, pools.Workspaces()) != ctx || hostctx.ProcessMode() != hostctx.ModePlain {
			t.Errorf("%s: %v %v %v", name, pools != nil, pools.Workspaces() != nil, err)
		}
	}
	undo := hostctx.EnableWorkspaces()
	undo()
	t.Cleanup(undo)
	pools, err := StartWorkspaces(ctx, &config.Config{MSPWorkspacesEnabled: true}, d, "https://patch.example.test", log)
	if err != nil || pools.Workspaces() == nil || hostctx.KindOf(hostctx.WithMain(ctx, pools.Workspaces())) != hostctx.KindMain {
		t.Errorf("switched on: %v %v", pools != nil, err)
	}
}
