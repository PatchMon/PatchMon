package ee

import (
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

// WorkspaceSource is the list of workspaces kept in main's database.
func WorkspaceSource(db *database.DB, cfg *config.Config) hostctx.WorkspaceSource {
	return workspace.NewSource(db, cfg)
}
