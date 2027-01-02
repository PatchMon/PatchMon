package handler

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const auditEventUserEmailConfirmed = "user_email_confirmed"

// WithJoining tells the handler where people can join for support with an emailed code. Elsewhere there is nothing to confirm.
func (h *UsersHandler) WithJoining(served func(context.Context) bool) *UsersHandler {
	h.joining = served
	return h
}

func (h *UsersHandler) emailConfirmable(r *http.Request, callerRole string) func(*models.User) bool {
	callerID, _ := r.Context().Value(middleware.UserIDKey).(string)
	outranked := map[string]bool{}
	return func(u *models.User) bool {
		if u.EmailSetBy != nil || !u.IsActive || u.ID == callerID || !accountlink.UsableJoinEmail(u.Email) {
			return false
		}
		ok, known := outranked[u.Role]
		if !known {
			ok = roleOutranks(r.Context(), h.permissions, callerRole, u.Role)
			outranked[u.Role] = ok
		}
		return ok
	}
}

// ConfirmEmail handles POST /auth/admin/users/{userId}/confirm-email. The body carries the address the administrator saw.
func (h *UsersHandler) ConfirmEmail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := chi.URLParam(r, "userId")
	callerID, _ := ctx.Value(middleware.UserIDKey).(string)
	callerRole, _ := ctx.Value(middleware.UserRoleKey).(string)
	var req struct {
		Email string `json:"email"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := decodeJSON(r, &req); err != nil || req.Email == "" {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	refuse := func(status int, reason, message string) {
		h.recordEmailAudit(r, callerID, userID, reason)
		Error(w, status, message)
	}
	if callerID == "" || userID == callerID {
		refuse(http.StatusBadRequest, "self", "Another administrator has to confirm your email")
		return
	}
	existing, err := h.users.GetByID(ctx, userID)
	if err != nil || existing == nil {
		refuse(http.StatusNotFound, "target_not_found", "User not found")
		return
	}
	switch {
	case !roleOutranks(ctx, h.permissions, callerRole, existing.Role):
		refuse(http.StatusForbidden, "insufficient_role", "Cannot confirm the email of a user with an equal or higher-privilege role")
		return
	case existing.Email != req.Email:
		refuse(http.StatusConflict, "account_changed", "User was changed by someone else; reload and try again")
		return
	case existing.EmailSetBy != nil || !existing.IsActive || !accountlink.UsableJoinEmail(existing.Email):
		refuse(http.StatusConflict, "nothing_to_confirm", "There is nothing to confirm for this user")
		return
	}
	act := adminAct(r, callerRole, existing, callerStillOutranks, func(now *models.User) bool { return now.Email == req.Email && now.EmailSetBy == nil })
	err = h.users.ConfirmEmail(ctx, existing.ID, req.Email, *act,
		newAuditEntry(r, auditEventUserEmailConfirmed, callerID, existing.ID, true, map[string]any{"email": req.Email}))
	if reason := writeAdminActRefusal(w, err); reason != "" {
		h.recordEmailAudit(r, callerID, existing.ID, reason)
		return
	}
	if err != nil {
		if h.log != nil {
			h.log.Error("email confirmation failed", "user_id", existing.ID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to confirm the email")
		return
	}
	setBy := store.EmailSetByAdmin
	existing.EmailSetBy = &setBy
	JSON(w, http.StatusOK, map[string]any{"message": "Email confirmed", "user": userToAdminResponse(existing)})
}

func (h *UsersHandler) recordEmailAudit(r *http.Request, actorID, targetID, reason string) {
	if h.audit == nil {
		return
	}
	if err := h.audit.Record(r.Context(), newAuditEntry(r, auditEventUserEmailConfirmed, actorID, targetID, false, map[string]any{"reason": reason})); err != nil && h.log != nil {
		h.log.Error("email confirmation: audit write failed", "actor_id", actorID, "error", err)
	}
}
