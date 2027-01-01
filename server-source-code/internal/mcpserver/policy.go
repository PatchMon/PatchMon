// Package mcpserver implements delegated access to PatchMon.
package mcpserver

import (
	"context"
	"errors"
	"slices"

	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const HostsRead = "hosts:read"
const PackagesRead = "packages:read"
const RepositoriesRead = "repositories:read"
const PatchingRead = "patching:read"
const PatchingWrite = "patching:write"
const OfflineAccess = "offline_access"

var scopes = []string{HostsRead, PackagesRead, RepositoriesRead, PatchingRead, PatchingWrite, OfflineAccess}
var readScopes = []string{HostsRead, PackagesRead, RepositoriesRead, PatchingRead}
var errDenied = errors.New("access denied")

type unavailableError struct{ err error }

func (e unavailableError) Error() string { return "storage unavailable: " + e.err.Error() }
func (e unavailableError) Unwrap() error { return e.err }

var scopePermissions = map[string][]string{
	OfflineAccess:    {},
	HostsRead:        {"can_view_hosts"},
	PatchingRead:     {"can_view_hosts"},
	PackagesRead:     {"can_view_hosts", "can_view_packages"},
	RepositoriesRead: {"can_view_hosts", "can_view_packages"},
	PatchingWrite:    {"can_view_hosts", "can_view_packages", "can_manage_patching"},
}

var rolePermissions = map[string]func(db.RolePermission) bool{
	"can_view_dashboard":  func(p db.RolePermission) bool { return p.CanViewDashboard },
	"can_view_hosts":      func(p db.RolePermission) bool { return p.CanViewHosts },
	"can_view_packages":   func(p db.RolePermission) bool { return p.CanViewPackages },
	"can_manage_patching": func(p db.RolePermission) bool { return p.CanManagePatching },
}

func hasPermission(p db.RolePermission, name string) bool {
	granted, known := rolePermissions[name]
	return known && granted(p)
}

func authorize(ctx context.Context, db database.DBProvider, userID string, granted []string, required ...string) (*models.User, error) {
	return authorizeQueries(ctx, store.NewMCPOAuthStore(db).Conn(ctx), userID, granted, required...)
}

func userPermissions(ctx context.Context, queries store.MCPOAuthQueries, userID string) (*models.User, db.RolePermission, error) {
	row, err := queries.User(ctx, userID)
	if authfail.Outage(err) {
		return nil, db.RolePermission{}, unavailableError{err}
	}
	if err != nil {
		return nil, db.RolePermission{}, errDenied
	}
	u := &models.User{ID: row.ID, Username: row.Username, Role: row.Role, IsActive: row.IsActive, PasswordHash: row.PasswordHash, PasswordChangeRequired: row.PasswordChangeRequired, TfaEnrolmentRequired: row.TfaEnrolmentRequired, OidcSub: row.OidcSub, OidcProvider: row.OidcProvider}
	if !u.IsActive || u.PasswordChangePending() || u.TfaEnrolmentPending() {
		return nil, db.RolePermission{}, errDenied
	}
	p, err := queries.RolePermissions(ctx, u.Role)
	if authfail.Outage(err) {
		return nil, db.RolePermission{}, unavailableError{err}
	}
	if err != nil {
		return nil, db.RolePermission{}, errDenied
	}
	return u, p, nil
}

func rolePermits(p db.RolePermission, scope string) bool {
	needed, known := scopePermissions[scope]
	for _, name := range needed {
		if !hasPermission(p, name) {
			return false
		}
	}
	return known
}

func authorizeQueries(ctx context.Context, queries store.MCPOAuthQueries, userID string, granted []string, required ...string) (*models.User, error) {
	u, p, err := userPermissions(ctx, queries, userID)
	if err != nil {
		return nil, err
	}
	for _, scope := range required {
		if !slices.Contains(granted, scope) || !rolePermits(p, scope) {
			return nil, errDenied
		}
	}
	return u, nil
}

func grantableScopes(p db.RolePermission, settings ContextSettings, requested []string) (allowed, dropped []string) {
	for _, scope := range requested {
		if rolePermits(p, scope) && (scope != PatchingWrite || settings.PatchingWrite) {
			allowed = append(allowed, scope)
		} else {
			dropped = append(dropped, scope)
		}
	}
	return allowed, dropped
}

func missingScopes(granted, required []string) []string {
	var out []string
	for _, scope := range required {
		if !slices.Contains(granted, scope) {
			out = append(out, scope)
		}
	}
	return out
}
