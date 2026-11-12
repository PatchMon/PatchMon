// Package mcpserver implements delegated access to PatchMon.
package mcpserver

import (
	"context"
	"errors"
	"slices"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

const HostsRead = "hosts:read"
const PackagesRead = "packages:read"
const RepositoriesRead = "repositories:read"
const PatchingRead = "patching:read"
const PatchingWrite = "patching:write"
const OfflineAccess = "offline_access"

var scopes = []string{HostsRead, PackagesRead, RepositoriesRead, PatchingRead, PatchingWrite, OfflineAccess}
var errDenied = errors.New("access denied")

// authorize checks current database state, never a role copied into a token.
func authorize(ctx context.Context, db database.DBProvider, userID string, granted []string, required ...string) (*models.User, error) {
	return authorizeQueries(ctx, db.DB(ctx).Queries, userID, granted, required...)
}

func authorizeQueries(ctx context.Context, queries *db.Queries, userID string, granted []string, required ...string) (*models.User, error) {
	row, err := queries.GetUserByID(ctx, userID)
	u := &models.User{ID: row.ID, Username: row.Username, Role: row.Role, IsActive: row.IsActive, PasswordHash: row.PasswordHash, PasswordChangeRequired: row.PasswordChangeRequired, TfaEnrolmentRequired: row.TfaEnrolmentRequired, OidcSub: row.OidcSub, OidcProvider: row.OidcProvider}
	if err != nil || u == nil || !u.IsActive || u.PasswordChangePending() || u.TfaEnrolmentPending() {
		return nil, errDenied
	}
	p, err := queries.GetRolePermissions(ctx, u.Role)
	if err != nil {
		return nil, errDenied
	}
	for _, scope := range required {
		if !slices.Contains(granted, scope) {
			return nil, errDenied
		}
		switch scope {
		case OfflineAccess:
			// Renewal never grants inventory permissions by itself.
		case HostsRead, PatchingRead:
			if !p.CanViewHosts {
				return nil, errDenied
			}
		case PackagesRead, RepositoriesRead:
			if !p.CanViewHosts || !p.CanViewPackages {
				return nil, errDenied
			}
		case PatchingWrite:
			if !p.CanViewHosts || !p.CanViewPackages || !p.CanManagePatching {
				return nil, errDenied
			}
		default:
			return nil, errDenied
		}
	}
	return u, nil
}
