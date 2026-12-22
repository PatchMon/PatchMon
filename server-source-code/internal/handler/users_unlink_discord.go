package handler

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const auditEventUserDiscordUnlink = "user_discord_unlink"

// UnlinkDiscord handles POST /auth/admin/users/{userId}/unlink-discord.
func (h *UsersHandler) UnlinkDiscord(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := chi.URLParam(r, "userId")
	callerID, _ := ctx.Value(middleware.UserIDKey).(string)
	refuse := func(targetID, reason string, status int, message string) {
		h.recordDiscordUnlinkRefused(r, callerID, targetID, reason)
		Error(w, status, message)
	}
	if callerID != "" && userID == callerID {
		refuse(userID, "self", http.StatusBadRequest, "Cannot unlink your own Discord account here. Use My Profile")
		return
	}
	existing, err := h.users.GetByID(ctx, userID)
	if err != nil || existing == nil {
		refuse(userID, "target_not_found", http.StatusNotFound, "User not found")
		return
	}
	callerRole, _ := ctx.Value(middleware.UserRoleKey).(string)
	if !roleOutranks(ctx, h.permissions, callerRole, existing.Role) {
		refuse(existing.ID, "insufficient_role", http.StatusForbidden, "Cannot unlink the Discord account of a user with an equal or higher-privilege role")
		return
	}
	const notLinked = "User is not linked to a Discord account"
	if existing.DiscordID == nil {
		refuse(existing.ID, "not_linked", http.StatusBadRequest, notLinked)
		return
	}
	// Without Discord, an account with nothing else to sign in with goes to the next SSO sign-in that claims its email.
	if existing.Role == "superadmin" && !hasOwnCredential(existing) && existing.OidcSub == nil && existing.PortalSubject == nil && h.oidcTrustUnverifiedEmail(ctx) {
		refuse(existing.ID, "trust_unverified_email", http.StatusBadRequest, "Cannot unlink Discord from a superadmin with no password while SSO trusts unverified email addresses. Reset their password first, or turn off Trust unverified email (OIDC_TRUST_UNVERIFIED_EMAIL)")
		return
	}

	revoke := store.AccessRevocation{Sessions: true, TrustedDevices: true, MCP: mcpRevocation(r, "discord_unlinked")}
	previousID, err := h.users.ClearDiscordLinkRevoking(ctx, userID, revoke, newAuditEntry(r, auditEventUserDiscordUnlink, callerID, existing.ID, true, nil))
	if errors.Is(err, store.ErrDiscordNotLinked) {
		refuse(existing.ID, "not_linked", http.StatusBadRequest, notLinked)
		return
	}
	if err != nil {
		if h.log != nil {
			h.log.Error("discord unlink failed", "user_id", userID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to unlink Discord account")
		return
	}
	if n := h.terminals.CloseUser(ctx, userID, TerminalCloseAccountChanged); n > 0 && h.log != nil {
		h.log.Info("closed SSH terminals after a Discord unlink", "user_id", userID, "terminals", n)
	}
	if h.log != nil {
		h.log.Warn("discord account unlinked by admin", "actor_id", callerID, "user_id", existing.ID, "email", existing.Email, "previous_discord_id", previousID)
	}
	JSON(w, http.StatusOK, map[string]string{"message": "Discord account unlinked"})
}

func (h *UsersHandler) recordDiscordUnlinkRefused(r *http.Request, actorID, targetID, reason string) {
	if h.audit == nil {
		return
	}
	entry := newAuditEntry(r, auditEventUserDiscordUnlink, actorID, targetID, false, map[string]any{"reason": reason})
	if err := h.audit.Record(r.Context(), entry); err != nil && h.log != nil {
		h.log.Error("discord unlink: audit write failed", "actor_id", actorID, "error", err)
	}
}
