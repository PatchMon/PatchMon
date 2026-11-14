package handler

import (
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func mcpRevocation(r *http.Request, reason string) store.MCPAuditEntry {
	actor, _ := r.Context().Value(middleware.UserIDKey).(string)
	return store.MCPAuditEntry{ActorID: actor, Detail: reason, IP: requestClientIP(r)}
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
