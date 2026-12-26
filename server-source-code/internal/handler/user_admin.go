package handler

import (
	"context"
	"net/http"
	"strings"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// The exported functions here let modules manage users with the checks the Users page makes.

// NewUserProblem trims email and password, and returns why the fields cannot make a user, or "".
func (h *UsersHandler) NewUserProblem(ctx context.Context, username string, email, password *string) string {
	*password = strings.TrimSpace(*password)
	if len(username) < 3 {
		return "Username must be at least 3 characters"
	}
	if usernameHasAt(username) {
		return usernameAtMessage
	}
	if *email == "" {
		return "Valid email is required"
	}
	*email = strings.TrimSpace(*email)
	if !validEmail(*email) {
		return emailInvalidMessage
	}
	if *password == "" {
		return "Password is required"
	}
	if err := ValidatePasswordPolicy(h.resolvedFor(ctx), *password); err != nil {
		return err.Error()
	}
	return ""
}

func (h *UsersHandler) Store() *store.UsersStore { return h.users }

func (h *UsersHandler) MayGrantRole(r *http.Request, role string) bool {
	callerRole, _ := r.Context().Value(middleware.UserRoleKey).(string)
	return h.canAssignRole(r, callerRole, role)
}

func (h *UsersHandler) MayChangeRoleOf(r *http.Request, target *models.User) bool {
	callerRole, _ := r.Context().Value(middleware.UserRoleKey).(string)
	return roleOutranks(r.Context(), h.permissions, callerRole, target.Role)
}

// CloseLiveConnections closes the SSH terminals and patch output streams a user has open.
func (h *UsersHandler) CloseLiveConnections(r *http.Request, userID string) {
	terminals := h.terminals.CloseUser(r.Context(), userID, TerminalCloseAccountChanged)
	streams := h.outputStreams.CloseUser(r.Context(), userID, TerminalCloseAccountChanged)
	if terminals+streams > 0 && h.log != nil {
		h.log.Info("closed live connections after a user's role or status changed", "user_id", userID, "terminals", terminals, "output_streams", streams)
	}
}

func (h *UsersHandler) WithOutputStreams(streams *TerminalConns) *UsersHandler {
	h.outputStreams = streams
	return h
}

func (h *UsersHandler) Notify(r *http.Request, ev notifications.Event) {
	if h.notify == nil {
		return
	}
	if d := h.db.DB(r.Context()); d != nil {
		h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), ev)
	}
}

func CallerExpect(r *http.Request, still func(store.RoleCheck) bool) store.CallerExpect {
	callerRole, _ := r.Context().Value(middleware.UserRoleKey).(string)
	return callerExpect(r, callerRole, still)
}

// NewAuditEntry is a successful audit record of the caller's request. Target and metadata are for the store to fill in.
func NewAuditEntry(r *http.Request, event string) store.AuditEntry {
	actorID, _ := r.Context().Value(middleware.UserIDKey).(string)
	return newAuditEntry(r, event, actorID, "", true, nil)
}
