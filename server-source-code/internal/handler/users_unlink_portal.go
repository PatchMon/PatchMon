package handler

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const auditEventUserPortalUnlink = "user_portal_unlink"

// UnlinkPortal handles POST /auth/admin/users/{userId}/unlink-portal; superadmins only. It also reopens an
// expired relink window. The user's next portal sign-in within PortalRelinkAllowance binds again by email.
func (h *UsersHandler) UnlinkPortal(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := chi.URLParam(r, "userId")
	callerID, _ := ctx.Value(middleware.UserIDKey).(string)
	audit := func(targetID string, success bool, metadata map[string]any) {
		if h.audit == nil {
			return
		}
		if err := h.audit.Record(ctx, newAuditEntry(r, auditEventUserPortalUnlink, callerID, targetID, success, metadata)); err != nil && h.log != nil {
			h.log.Error("portal unlink: audit write failed", "actor_id", callerID, "error", err)
		}
	}
	if callerID != "" && userID == callerID {
		audit(userID, false, map[string]any{"reason": "self"})
		Error(w, http.StatusBadRequest, "Cannot unlink your own client portal sign-in")
		return
	}
	caller, err := h.users.GetByID(ctx, callerID)
	if err != nil || caller == nil || !caller.IsActive || caller.Role != "superadmin" {
		audit(userID, false, map[string]any{"reason": "insufficient_role"})
		Error(w, http.StatusForbidden, "Only a superadmin can unlink a client portal sign-in")
		return
	}
	existing, err := h.users.GetByID(ctx, userID)
	if err != nil || existing == nil {
		audit(userID, false, map[string]any{"reason": "target_not_found"})
		Error(w, http.StatusNotFound, "User not found")
		return
	}
	if existing.PortalSubject == nil && existing.PortalRelinkUntil == nil {
		audit(existing.ID, false, map[string]any{"reason": "not_linked"})
		Error(w, http.StatusBadRequest, "User is not linked to a client portal sign-in")
		return
	}
	revoke := store.AccessRevocation{Sessions: true, TrustedDevices: true, MCP: mcpRevocation(r, "portal_unlinked")}
	relinkUntil, err := h.users.ClearPortalLinkRevoking(ctx, userID, revoke)
	if err != nil {
		if errors.Is(err, store.ErrPortalNotLinked) {
			audit(existing.ID, false, map[string]any{"reason": "not_linked"})
			Error(w, http.StatusBadRequest, "User is not linked to a client portal sign-in")
			return
		}
		if h.log != nil {
			h.log.Error("portal unlink failed", "user_id", userID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to unlink client portal sign-in")
		return
	}
	if n := h.terminals.CloseUser(ctx, userID, TerminalCloseAccountChanged); n > 0 && h.log != nil {
		h.log.Info("closed SSH terminals after a client portal unlink", "user_id", userID, "terminals", n)
	}
	previous := strVal(existing.PortalSubject, "")
	until := relinkUntil.UTC().Format(time.RFC3339)
	if h.log != nil {
		h.log.Warn("client portal sign-in unlinked by superadmin", "actor_id", callerID, "user_id", existing.ID, "previous_sub", previous, "relink_allowed_until", until)
	}
	audit(existing.ID, true, map[string]any{"previous_sub": previous, "relink_allowed_until": until})
	JSON(w, http.StatusOK, map[string]string{"message": "Client portal sign-in unlinked", "relink_allowed_until": until})
}
