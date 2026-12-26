package ee

import (
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

// WorkspaceSource returns the list of workspaces kept in main's database, or nil in a build without them.
func WorkspaceSource(_ *database.DB) hostctx.WorkspaceSource { return nil }
