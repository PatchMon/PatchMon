package ee

import (
	"log/slog"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
)

// WorkspaceSource is the list of workspaces kept in main's database.
func WorkspaceSource(db *database.DB, cfg *config.Config) hostctx.WorkspaceSource {
	return workspace.NewSource(db, cfg)
}

// WorkspaceUsage counts the hosts of all contexts for main's licence. It is nil without workspaces.
func WorkspaceUsage(db *database.DB, ws *hostctx.Workspaces, log *slog.Logger) license.ElsewhereFunc {
	return workspace.Elsewhere(db, ws, log)
}
