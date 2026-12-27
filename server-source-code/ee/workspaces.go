package ee

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace"
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// StartWorkspaces returns nil on PatchMon Cloud and on a plain install, and the pools of the workspaces otherwise. An error must stop the start.
func StartWorkspaces(ctx context.Context, cfg *config.Config, db *database.DB, origins string, kr licfmt.Keyring, log *slog.Logger) (*hostctx.PoolCache, error) {
	ws, err := engine.StartWorkspaces(ctx, cfg, engine.Main{DB: db, Origins: origins, Licensed: licensed(db, kr)}, workspace.NewSource(db, cfg), log)
	if err != nil || ws == nil {
		return nil, err
	}
	if kept := ws.Kept(); kept != "" {
		// slog discards everything when ENABLE_LOGGING is false.
		_, _ = fmt.Fprintf(os.Stderr, "[warn] %s\n", kept)
	}
	ws.CountWith(workspace.Elsewhere(db, ws, log))
	return ws.Pools(), nil
}

// licensed reads whether main's stored licence turns workspaces on: MSP mode does, client logins alone do not.
func licensed(db *database.DB, kr licfmt.Keyring) func(context.Context) (bool, error) {
	return func(ctx context.Context) (bool, error) {
		return license.StoredModule(ctx, store.NewLicenseStore(db), kr, "msp")
	}
}

// WorkspaceRegistry lists the workspaces kept in main's database, for the command that upgrades them.
func WorkspaceRegistry(ctx context.Context, cfg *config.Config, db *database.DB, log *slog.Logger) (*hostctx.Registry, error) {
	ws, err := engine.NewWorkspaces(ctx, workspace.NewSource(db, cfg), cfg, engine.Main{DB: db}, log)
	if err != nil {
		return nil, err
	}
	return ws.Registry(), nil
}
