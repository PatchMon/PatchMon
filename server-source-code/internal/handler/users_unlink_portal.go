package handler

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	auditEventUserPortalUnlink   = "user_portal_unlink"
	auditEventUserPortalReopened = "user_portal_relink_reopened"
)

// UnlinkPortal handles POST /auth/admin/users/{userId}/unlink-portal; superadmins only. For a user who is
// already unlinked it only restarts the relink window, without revoking anything.
func (h *UsersHandler) UnlinkPortal(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := chi.URLParam(r, "userId")
	callerID, _ := ctx.Value(middleware.UserIDKey).(string)
	if callerID != "" && userID == callerID {
		h.recordPortalAudit(r, auditEventUserPortalUnlink, callerID, userID, false, map[string]any{"reason": "self"})
		Error(w, http.StatusBadRequest, "Cannot unlink your own client portal sign-in")
		return
	}
	caller, err := h.users.GetByID(ctx, callerID)
	if err != nil || caller == nil || !caller.IsActive || caller.Role != "superadmin" {
		h.recordPortalAudit(r, auditEventUserPortalUnlink, callerID, userID, false, map[string]any{"reason": "insufficient_role"})
		Error(w, http.StatusForbidden, "Only a superadmin can unlink a client portal sign-in")
		return
	}
	existing, err := h.users.GetByID(ctx, userID)
	if err != nil || existing == nil {
		h.recordPortalAudit(r, auditEventUserPortalUnlink, callerID, userID, false, map[string]any{"reason": "target_not_found"})
		Error(w, http.StatusNotFound, "User not found")
		return
	}
	if existing.PortalSubject == nil && existing.PortalRelinkUntil == nil {
		h.recordPortalAudit(r, auditEventUserPortalUnlink, callerID, existing.ID, false, map[string]any{"reason": "not_linked"})
		Error(w, http.StatusBadRequest, "User is not linked to a client portal sign-in")
		return
	}
	if existing.PortalSubject == nil {
		h.reopenPortalRelink(w, r, callerID, existing)
		return
	}
	revoke := store.AccessRevocation{Sessions: true, TrustedDevices: true, MCP: mcpRevocation(r, "portal_unlinked"),
		By: adminAct(r, "superadmin", existing, nil, func(now *models.User) bool { return strVal(now.PortalSubject, "") == *existing.PortalSubject })}
	relinkUntil, err := h.users.ClearPortalLinkRevoking(ctx, userID, revoke)
	if reason := writeAdminActRefusal(w, err); reason != "" {
		h.recordPortalAudit(r, auditEventUserPortalUnlink, callerID, existing.ID, false, map[string]any{"reason": reason})
		return
	}
	if errors.Is(err, store.ErrPortalNotLinked) {
		h.recordPortalAudit(r, auditEventUserPortalUnlink, callerID, existing.ID, false, map[string]any{"reason": "account_changed"})
		Error(w, http.StatusConflict, "This user changed while you were unlinking. Reload and try again.")
		return
	}
	if errors.Is(err, store.ErrLastWayIn) {
		h.recordPortalAudit(r, auditEventUserPortalUnlink, callerID, existing.ID, false, map[string]any{"reason": "last_way_in"})
		Error(w, http.StatusConflict, msgKeepWayIn)
		return
	}
	if err != nil {
		if h.log != nil {
			h.log.Error("portal unlink failed", "user_id", userID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to unlink client portal sign-in")
		return
	}
	if n := h.terminals.CloseUser(ctx, userID, TerminalCloseAccountChanged); n > 0 && h.log != nil {
		h.log.Info("closed SSH terminals after a client portal unlink", "user_id", userID, "terminals", n)
	}
	until := relinkUntil.UTC().Format(time.RFC3339)
	if h.log != nil {
		h.log.Warn("client portal sign-in unlinked by superadmin", "actor_id", callerID, "user_id", existing.ID, "previous_sub", *existing.PortalSubject, "relink_allowed_until", until)
	}
	h.recordPortalAudit(r, auditEventUserPortalUnlink, callerID, existing.ID, true, map[string]any{"previous_sub": *existing.PortalSubject, "relink_allowed_until": until})
	JSON(w, http.StatusOK, map[string]string{"message": "Client portal sign-in unlinked", "relink_allowed_until": until})
}

func (h *UsersHandler) reopenPortalRelink(w http.ResponseWriter, r *http.Request, callerID string, u *models.User) {
	relinkUntil, err := h.users.ReopenPortalRelink(r.Context(), u.ID, *adminAct(r, "superadmin", u, nil, nil))
	if reason := writeAdminActRefusal(w, err); reason != "" {
		h.recordPortalAudit(r, auditEventUserPortalReopened, callerID, u.ID, false, map[string]any{"reason": reason})
		return
	}
	if errors.Is(err, store.ErrPortalNotLinked) {
		h.recordPortalAudit(r, auditEventUserPortalReopened, callerID, u.ID, false, map[string]any{"reason": "account_changed"})
		Error(w, http.StatusConflict, "This user changed while you were reopening. Reload and try again.")
		return
	}
	if err != nil {
		if h.log != nil {
			h.log.Error("portal relink reopen failed", "user_id", u.ID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to reopen client portal sign-in")
		return
	}
	until := relinkUntil.UTC().Format(time.RFC3339)
	if h.log != nil {
		h.log.Info("client portal relink window reopened by superadmin", "actor_id", callerID, "user_id", u.ID, "relink_allowed_until", until)
	}
	h.recordPortalAudit(r, auditEventUserPortalReopened, callerID, u.ID, true, map[string]any{"relink_allowed_until": until})
	JSON(w, http.StatusOK, map[string]string{"message": "Client portal sign-in reopened", "relink_allowed_until": until})
}

func (h *UsersHandler) recordPortalAudit(r *http.Request, event, actorID, targetID string, success bool, metadata map[string]any) {
	if h.audit == nil {
		return
	}
	if err := h.audit.Record(r.Context(), newAuditEntry(r, event, actorID, targetID, success, metadata)); err != nil && h.log != nil {
		h.log.Error("portal unlink: audit write failed", "event", event, "actor_id", actorID, "error", err)
	}
}
