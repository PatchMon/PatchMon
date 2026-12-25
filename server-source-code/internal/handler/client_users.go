package handler

import (
	"context"
	"net/http"
	"strings"

	"golang.org/x/crypto/bcrypt"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// The exported functions here let ee/msp manage client users with the checks the Users page makes.

type NewUserFields struct {
	Username  string
	Email     string
	Password  string
	FirstName *string
	LastName  *string
}

// newUserProblem trims email and password, and returns why the fields cannot make a user, or "".
func (h *UsersHandler) newUserProblem(ctx context.Context, username string, email, password *string) string {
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

// NewUser returns an active user without a role, or the problem with the fields.
func (h *UsersHandler) NewUser(ctx context.Context, f NewUserFields) (u *models.User, problem string, err error) {
	if problem := h.newUserProblem(ctx, f.Username, &f.Email, &f.Password); problem != "" {
		return nil, problem, nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(f.Password), 12)
	if err != nil {
		return nil, "", err
	}
	hashStr := string(hash)
	return &models.User{Username: f.Username, Email: f.Email, PasswordHash: &hashStr, IsActive: true, FirstName: f.FirstName, LastName: f.LastName}, "", nil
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

func (h *UsersHandler) CloseTerminals(r *http.Request, userID string) {
	if n := h.terminals.CloseUser(r.Context(), userID, TerminalCloseAccountChanged); n > 0 && h.log != nil {
		h.log.Info("closed SSH terminals after a user's role or status changed", "user_id", userID, "terminals", n)
	}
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

func CallerStillCovers(c store.RoleCheck) bool { return callerStillCovers(c) }

func CallerStillGrants(c store.RoleCheck) bool { return callerStillGrants(c) }

// NewAuditEntry is a successful audit record of the caller's request. Target and metadata are for the store to fill in.
func NewAuditEntry(r *http.Request, event string) store.AuditEntry {
	actorID, _ := r.Context().Value(middleware.UserIDKey).(string)
	return newAuditEntry(r, event, actorID, "", true, nil)
}
