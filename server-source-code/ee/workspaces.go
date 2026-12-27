package ee

import (
	"context"
	"log/slog"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace"
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

// WorkspacesStayOn is said at every start of a server that has or had workspaces and is without the setting.
const WorkspacesStayOn = engine.WorkspacesStayOn

// StartWorkspaces returns nil on PatchMon Cloud and on a plain install, and the pools of the workspaces otherwise. An error must stop the start.
func StartWorkspaces(ctx context.Context, cfg *config.Config, db *database.DB, origins string, log *slog.Logger) (*hostctx.PoolCache, error) {
	ws, err := engine.StartWorkspaces(ctx, cfg, engine.Main{DB: db, Origins: origins}, workspace.NewSource(db, cfg), log)
	if err != nil || ws == nil {
		return nil, err
	}
	ws.CountWith(workspace.Elsewhere(db, ws, log))
	return ws.Pools(), nil
}

// WorkspaceRegistry lists the workspaces kept in main's database, for the command that upgrades them.
func WorkspaceRegistry(ctx context.Context, cfg *config.Config, db *database.DB, log *slog.Logger) (*hostctx.Registry, error) {
	ws, err := engine.NewWorkspaces(ctx, workspace.NewSource(db, cfg), cfg, engine.Main{DB: db}, log)
	if err != nil {
		return nil, err
	}
	return ws.Registry(), nil
}
