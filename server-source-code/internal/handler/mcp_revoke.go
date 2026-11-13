package handler

import (
	"log/slog"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func revokeMCPGrants(r *http.Request, dbp database.DBProvider, log *slog.Logger, userID, reason string) {
	if dbp == nil || userID == "" || dbp.DB(r.Context()) == nil {
		return
	}
	actor, _ := r.Context().Value(middleware.UserIDKey).(string)
	entry := store.MCPAuditEntry{UserID: userID, ActorID: actor, Detail: reason, IP: requestClientIP(r)}
	if _, err := store.NewMCPAdminStore(dbp).RevokeUserGrants(r.Context(), entry); err != nil && log != nil {
		log.Error("failed to revoke MCP connections", "user_id", userID, "reason", reason, "error", err)
	}
}

func MCPTargetGuard(users *store.UsersStore, perms *store.PermissionsStore) func(r *http.Request, targetUserID string) int {
	return func(r *http.Request, targetUserID string) int {
		target, err := users.GetByID(r.Context(), targetUserID)
		if err != nil || target == nil {
			return http.StatusNotFound
		}
		callerRole, _ := r.Context().Value(middleware.UserRoleKey).(string)
		if !roleCovers(r.Context(), perms, callerRole, target.Role) {
			return http.StatusForbidden
		}
		if target.Role == "superadmin" && callerRole != "superadmin" {
			p, err := perms.GetByRole(r.Context(), callerRole)
			if err != nil || p == nil || !p.CanManageSuperusers {
				return http.StatusForbidden
			}
		}
		return 0
	}
}
