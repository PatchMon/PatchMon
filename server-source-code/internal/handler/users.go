package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

// UsersHandler handles user admin routes.
type UsersHandler struct {
	users          *store.UsersStore
	sessions       *store.SessionsStore
	trustedDevices *store.TrustedDevicesStore
	permissions    *store.PermissionsStore
	settings       *store.SettingsStore
	resolved       *config.ResolvedConfig
	db             database.DBProvider
	notify         *notifications.Emitter
	log            *slog.Logger
	// adminMode mirrors cfg.AdminMode at construction time. Used to drive
	// auto-newsletter-subscription for SaaS-hosted users on creation.
	adminMode bool
	// Resolves the calling context's own settings; `resolved` is startup-only.
	cfgResolver          *hostctx.ConfigResolver
	cfg                  *config.Config
	trustUnverifiedEmail func(context.Context) bool
	passwords            *AuthHandler
	tfaLockout           *store.TfaLockoutStore
	audit                *store.AuditLogsStore
	tfaReplay            *store.TfaReplayStore
	terminals            *TerminalConns
	joining              func(context.Context) bool
}

// WithTerminalConns lets disabling or deleting a user close the SSH terminals they opened.
func (h *UsersHandler) WithTerminalConns(t *TerminalConns) *UsersHandler {
	h.terminals = t
	return h
}

// WithConfigResolver wires the per-context config resolver.
func (h *UsersHandler) WithConfigResolver(r *hostctx.ConfigResolver) *UsersHandler {
	h.cfgResolver = r
	return h
}

func (h *UsersHandler) resolvedFor(ctx context.Context) *config.ResolvedConfig {
	if rc := h.cfgResolver.Resolve(ctx); rc != nil {
		return rc
	}
	return h.resolved
}

// NewUsersHandler creates a new users handler.
func NewUsersHandler(users *store.UsersStore, sessions *store.SessionsStore, trustedDevices *store.TrustedDevicesStore, permissions *store.PermissionsStore, settings *store.SettingsStore, resolved *config.ResolvedConfig, cfg *config.Config, db database.DBProvider, notify *notifications.Emitter, log *slog.Logger) *UsersHandler {
	adminMode := cfg != nil && cfg.AdminMode
	return &UsersHandler{users: users, sessions: sessions, trustedDevices: trustedDevices, permissions: permissions, settings: settings, resolved: resolved, db: db, notify: notify, log: log, adminMode: adminMode, cfg: cfg}
}

// canAssignRole checks whether the calling user is allowed to assign the target role.
func (h *UsersHandler) canAssignRole(r *http.Request, callerRole, targetRole string) bool {
	return canGrantRole(r.Context(), h.permissions, callerRole, targetRole)
}

// List returns paginated users.
func (h *UsersHandler) List(w http.ResponseWriter, r *http.Request) {
	returnAll := r.URL.Query().Get("all") == "true"
	page := parseIntQuery(r, "page", 1)
	pageSize := parseIntQuery(r, "pageSize", 50)
	if pageSize > 200 {
		pageSize = 200
	}
	if returnAll {
		pageSize = 10000
	}
	offset := (page - 1) * pageSize

	users, err := h.users.List(r.Context(), pageSize, offset)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to list users")
		return
	}
	total, _ := h.users.Count(r.Context())
	totalPages := 1
	if !returnAll && pageSize > 0 {
		totalPages = (total + pageSize - 1) / pageSize
		if totalPages < 1 {
			totalPages = 1
		}
	}
	if returnAll {
		pageSize = total
	}

	callerRole, _ := r.Context().Value(middleware.UserRoleKey).(string)
	perm, _ := h.permissions.GetByRole(r.Context(), callerRole)
	canManage := perm != nil && perm.CanManageUsers

	var confirmable func(*models.User) bool
	if canManage && h.joining != nil && h.joining(r.Context()) {
		confirmable = h.emailConfirmable(r, callerRole)
	}

	// Build response without password_hash
	data := make([]map[string]interface{}, len(users))
	for i, u := range users {
		data[i] = userToAdminResponse(&u)
		if !canManage {
			delete(data[i], "tfa_enabled")
		}
		if confirmable != nil && confirmable(&u) {
			data[i]["email_confirmable"] = true
		}
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"data": data,
		"pagination": map[string]interface{}{
			"total": total, "page": page, "pageSize": pageSize, "totalPages": totalPages,
		},
	})
}

// ListForAssignment returns active users for assignment dropdowns.
func (h *UsersHandler) ListForAssignment(w http.ResponseWriter, r *http.Request) {
	users, err := h.users.ListForAssignment(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to fetch users")
		return
	}
	data := make([]map[string]interface{}, len(users))
	for i, u := range users {
		data[i] = map[string]interface{}{
			"id": u.ID, "username": u.Username, "email": u.Email,
			"first_name": u.FirstName, "last_name": u.LastName, "is_active": u.IsActive,
		}
	}
	JSON(w, http.StatusOK, map[string]interface{}{"data": data})
}

// Create creates a new user.
func (h *UsersHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username  string  `json:"username" max:"255"`
		Email     string  `json:"email" max:"255"`
		Password  string  `json:"password"`
		FirstName *string `json:"first_name" max:"255"`
		LastName  *string `json:"last_name" max:"255"`
		Role      string  `json:"role" max:"255"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	req.Password = strings.TrimSpace(req.Password)
	if len(req.Username) < 3 {
		Error(w, http.StatusBadRequest, "Username must be at least 3 characters")
		return
	}
	if usernameHasAt(req.Username) {
		Error(w, http.StatusBadRequest, usernameAtMessage)
		return
	}
	if req.Email == "" {
		Error(w, http.StatusBadRequest, "Valid email is required")
		return
	}
	req.Email = strings.TrimSpace(req.Email)
	if !validEmail(req.Email) {
		Error(w, http.StatusBadRequest, emailInvalidMessage)
		return
	}
	if req.Password == "" {
		Error(w, http.StatusBadRequest, "Password is required")
		return
	}
	if err := ValidatePasswordPolicy(h.resolvedFor(r.Context()), req.Password); err != nil {
		Error(w, http.StatusBadRequest, err.Error())
		return
	}

	role := strings.TrimSpace(req.Role)
	if role == "" {
		s, _ := h.settings.GetFirst(r.Context())
		if s != nil && s.DefaultUserRole != "" {
			role = s.DefaultUserRole
		}
		if role == "" && h.resolved != nil {
			role = h.resolvedFor(r.Context()).DefaultUserRole
		}
		if role == "" && os.Getenv("DEFAULT_USER_ROLE") != "" {
			role = strings.TrimSpace(os.Getenv("DEFAULT_USER_ROLE"))
		}
		if role == "" {
			role = "user"
		}
	}

	// Enforce role escalation protection.
	callerRole, _ := r.Context().Value(middleware.UserRoleKey).(string)
	if !h.canAssignRole(r, callerRole, role) {
		Error(w, http.StatusForbidden, "You do not have permission to assign the role: "+role)
		return
	}

	exists, err := h.users.ExistsByUsernameOrEmail(r.Context(), req.Username, req.Email, "")
	if err != nil || exists {
		Error(w, http.StatusConflict, "Username or email already exists")
		return
	}

	// Enforce host user limit if a package is applied.
	if entry := hostctx.EntryFromContext(r.Context()); entry != nil && entry.MaxUsers != nil {
		count, countErr := h.users.Count(r.Context())
		if countErr == nil && count >= *entry.MaxUsers {
			Error(w, http.StatusForbidden, "User limit reached for this host's package")
			return
		}
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), 12)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to hash password")
		return
	}

	hashStr := string(hash)
	u := &models.User{
		Username:     req.Username,
		Email:        req.Email,
		PasswordHash: &hashStr,
		Role:         role,
		IsActive:     true,
		FirstName:    req.FirstName,
		LastName:     req.LastName,
	}
	callerID, _ := r.Context().Value(middleware.UserIDKey).(string)
	if err := h.users.CreateByAdmin(r.Context(), u, callerExpect(r, callerRole, callerStillGrants)); err != nil {
		if writeAdminActRefusal(w, err) != "" {
			return
		}
		if errors.Is(err, store.ErrRoleGone) {
			Error(w, http.StatusConflict, "The role "+role+" no longer exists; choose another role and try again")
			return
		}
		if store.IsUserIdentityConflict(err) {
			Error(w, http.StatusConflict, "Username or email already exists")
			return
		}
		Error(w, http.StatusInternalServerError, "Failed to create user")
		return
	}
	AutoSubscribeIfHosted(r.Context(), h.adminMode, h.users, h.log, u)

	// Emit user_created event
	if h.notify != nil {
		if d := h.db.DB(r.Context()); d != nil {
			h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), notifications.Event{
				Type:          "user_created",
				Severity:      "informational",
				Title:         "User Created",
				Message:       "User " + u.Username + " was created with role " + u.Role + ".",
				ReferenceType: "user",
				ReferenceID:   u.ID,
				Metadata: map[string]interface{}{
					"user_id":    u.ID,
					"username":   u.Username,
					"role":       u.Role,
					"created_by": callerID,
				},
			})
		}
	}

	JSON(w, http.StatusCreated, map[string]interface{}{
		"message": "User created successfully",
		"user":    userToAdminResponse(u),
	})
}

// Update updates a user.
func (h *UsersHandler) Update(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "userId")
	if userID == "" {
		Error(w, http.StatusBadRequest, "User ID required")
		return
	}

	existing, err := h.users.GetByID(r.Context(), userID)
	if err != nil || existing == nil {
		Error(w, http.StatusNotFound, "User not found")
		return
	}

	var req struct {
		Username  *string `json:"username" max:"255"`
		Email     *string `json:"email" max:"255"`
		FirstName *string `json:"first_name" max:"255"`
		LastName  *string `json:"last_name" max:"255"`
		Role      *string `json:"role" max:"255"`
		IsActive  *bool   `json:"is_active"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	// Prevent modifying users with a higher-privilege role than the caller.
	callerRole, _ := r.Context().Value(middleware.UserRoleKey).(string)
	if !roleCovers(r.Context(), h.permissions, callerRole, existing.Role) {
		Error(w, http.StatusForbidden, "Cannot modify a user with a higher-privilege role")
		return
	}
	if existing.Role == "superadmin" && callerRole != "superadmin" {
		perm, permErr := h.permissions.GetByRole(r.Context(), callerRole)
		if permErr != nil || perm == nil || !perm.CanManageSuperusers {
			Error(w, http.StatusForbidden, "You do not have permission to modify superadmin users")
			return
		}
	}

	if req.Username != nil && !sameUsername(*req.Username, existing.Username) && usernameHasAt(*req.Username) {
		Error(w, http.StatusBadRequest, usernameAtMessage)
		return
	}
	if req.Email != nil && emailChangeInvalid(*req.Email, existing.Email) {
		Error(w, http.StatusBadRequest, emailInvalidMessage)
		return
	}
	ch := store.AdminUserChanges{Username: req.Username, Email: req.Email, FirstName: req.FirstName, LastName: req.LastName}
	if req.Role != nil {
		trimmed := strings.TrimSpace(*req.Role)
		req.Role = &trimmed
		currentUserID, _ := r.Context().Value(middleware.UserIDKey).(string)
		// The token's role can be stale right after a demotion.
		assignerRole := ""
		if caller, err := h.users.GetByID(r.Context(), currentUserID); err == nil && caller != nil && caller.IsActive {
			assignerRole = caller.Role
		}
		// Enforce role escalation protection. Resending the stored role is not an assignment.
		if *req.Role != existing.Role && !h.canAssignRole(r, assignerRole, *req.Role) {
			Error(w, http.StatusForbidden, "You do not have permission to assign the role: "+*req.Role)
			return
		}
		// Prevent demoting yourself.
		if currentUserID != "" && userID == currentUserID && *req.Role != existing.Role {
			Error(w, http.StatusBadRequest, "Cannot change your own role")
			return
		}
		if *req.Role != existing.Role && !roleOutranks(r.Context(), h.permissions, assignerRole, existing.Role) {
			Error(w, http.StatusForbidden, "Cannot change the role of a user whose role is equal to or above yours")
			return
		}
		ch.Role = req.Role
	}
	if req.IsActive != nil {
		currentUserID, _ := r.Context().Value(middleware.UserIDKey).(string)
		if !*req.IsActive && existing.IsActive && currentUserID != "" && userID == currentUserID {
			Error(w, http.StatusBadRequest, "Cannot deactivate your own account")
			return
		}
		ch.IsActive = req.IsActive
	}

	// Check duplicates
	username := existing.Username
	email := existing.Email
	if req.Username != nil {
		username = *req.Username
	}
	if req.Email != nil {
		email = *req.Email
	}
	exists, _ := h.users.ExistsByUsernameOrEmail(r.Context(), username, email, userID)
	if exists {
		Error(w, http.StatusConflict, "Username or email already exists")
		return
	}

	before, after, err := h.users.ApplyAdminEdit(r.Context(), userID,
		store.AdminEditExpect{Role: existing.Role, IsActive: existing.IsActive},
		callerExpect(r, callerRole, callerStillCovers), ch)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrUserChanged):
			Error(w, http.StatusConflict, "User was changed by someone else; reload and try again")
		case errors.Is(err, store.ErrCallerChanged):
			Error(w, http.StatusConflict, "Your role or account status has changed since you signed in; sign in again and retry")
		case errors.Is(err, store.ErrUsernameOrEmailTaken):
			Error(w, http.StatusConflict, "Username or email already exists")
		case errors.Is(err, store.ErrLastSuperadmin):
			Error(w, http.StatusBadRequest, "Cannot deactivate or demote the last active superadmin")
		case errors.Is(err, store.ErrLastAdmin):
			Error(w, http.StatusBadRequest, "Cannot deactivate or demote the last active admin")
		case errors.Is(err, store.ErrLastWayIn):
			Error(w, http.StatusConflict, msgKeepWayIn)
		case errors.Is(err, pgx.ErrNoRows):
			Error(w, http.StatusNotFound, "User not found")
		default:
			Error(w, http.StatusInternalServerError, "Failed to update user")
		}
		return
	}

	// Emit user_role_changed event when role actually changed.
	roleChanged := before.Role != after.Role
	if roleChanged {
		if h.notify != nil {
			if d := h.db.DB(r.Context()); d != nil {
				changedBy, _ := r.Context().Value(middleware.UserIDKey).(string)
				h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), notifications.Event{
					Type:          "user_role_changed",
					Severity:      "warning",
					Title:         "User Role Changed",
					Message:       "User " + after.Username + " role changed from " + before.Role + " to " + after.Role + ".",
					ReferenceType: "user",
					ReferenceID:   after.ID,
					Metadata: map[string]interface{}{
						"user_id":    after.ID,
						"username":   after.Username,
						"old_role":   before.Role,
						"new_role":   after.Role,
						"changed_by": changedBy,
					},
				})
			}
		}
	}

	if before.IsActive && !after.IsActive {
		if err := h.users.ClearOidcRelinkAllowance(r.Context(), userID); err != nil && h.log != nil {
			h.log.Error("failed to clear the SSO relink allowance after deactivation", "user_id", userID, "error", err)
		}
	}
	if roleChanged || (before.IsActive && !after.IsActive) {
		if n := h.terminals.CloseUser(r.Context(), userID, TerminalCloseAccountChanged); n > 0 && h.log != nil {
			h.log.Info("closed SSH terminals after a user's role or status changed", "user_id", userID, "terminals", n)
		}
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"message": "User updated successfully",
		"user":    userToAdminResponse(after),
	})
}

// Delete deletes a user.
func (h *UsersHandler) Delete(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "userId")
	currentUserID, _ := r.Context().Value(middleware.UserIDKey).(string)
	if currentUserID != "" && userID == currentUserID {
		Error(w, http.StatusBadRequest, "Cannot delete your own account")
		return
	}

	existing, err := h.users.GetByID(r.Context(), userID)
	if err != nil || existing == nil {
		Error(w, http.StatusNotFound, "User not found")
		return
	}

	// Prevent deleting users with a higher-privilege role.
	callerRole, _ := r.Context().Value(middleware.UserRoleKey).(string)
	if !roleCovers(r.Context(), h.permissions, callerRole, existing.Role) {
		Error(w, http.StatusForbidden, "Cannot delete a user with a higher-privilege role")
		return
	}
	// Deleting a superadmin requires being superadmin or having can_manage_superusers.
	if existing.Role == "superadmin" && callerRole != "superadmin" {
		perm, permErr := h.permissions.GetByRole(r.Context(), callerRole)
		if permErr != nil || perm == nil || !perm.CanManageSuperusers {
			Error(w, http.StatusForbidden, "You do not have permission to delete superadmin users")
			return
		}
	}

	if err := h.users.DeleteKeepingAdmin(r.Context(), userID,
		store.AdminEditExpect{Role: existing.Role, IsActive: existing.IsActive},
		callerExpect(r, callerRole, callerStillCovers)); err != nil {
		switch {
		case errors.Is(err, store.ErrUserChanged):
			Error(w, http.StatusConflict, "User was changed by someone else; reload and try again")
		case errors.Is(err, store.ErrCallerChanged):
			Error(w, http.StatusConflict, "Your role or account status has changed since you signed in; sign in again and retry")
		case errors.Is(err, store.ErrLastSuperadmin):
			Error(w, http.StatusBadRequest, "Cannot delete the last superadmin user")
		case errors.Is(err, store.ErrLastAdmin):
			Error(w, http.StatusBadRequest, "Cannot delete the last admin user")
		case errors.Is(err, store.ErrLastWayIn):
			Error(w, http.StatusConflict, msgKeepWayIn)
		case errors.Is(err, pgx.ErrNoRows):
			Error(w, http.StatusNotFound, "User not found")
		default:
			Error(w, http.StatusInternalServerError, "Failed to delete user")
		}
		return
	}

	if n := h.terminals.CloseUser(r.Context(), userID, TerminalCloseAccountChanged); n > 0 && h.log != nil {
		h.log.Info("closed SSH terminals of a deleted user", "user_id", userID, "terminals", n)
	}

	JSON(w, http.StatusOK, map[string]string{"message": "User deleted successfully"})
}

const auditEventUserOidcUnlink = "user_oidc_unlink"

// UnlinkOidc handles POST /auth/admin/users/{userId}/unlink-oidc. The user's
// next SSO login links again through the verified-email path.
func (h *UsersHandler) UnlinkOidc(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "userId")
	callerID, _ := r.Context().Value(middleware.UserIDKey).(string)
	if callerID != "" && userID == callerID {
		h.recordUnlinkAudit(r, callerID, userID, false, map[string]any{"reason": "self"})
		Error(w, http.StatusBadRequest, "Cannot unlink your own SSO identity")
		return
	}
	existing, err := h.users.GetByID(r.Context(), userID)
	if err != nil || existing == nil {
		h.recordUnlinkAudit(r, callerID, userID, false, map[string]any{"reason": "target_not_found"})
		Error(w, http.StatusNotFound, "User not found")
		return
	}

	// Strictly outrank: with SSO as the only login, unlink plus an email
	// change hands the account to whoever owns the new address.
	callerRole, _ := r.Context().Value(middleware.UserRoleKey).(string)
	if !roleOutranks(r.Context(), h.permissions, callerRole, existing.Role) {
		h.recordUnlinkAudit(r, callerID, existing.ID, false, map[string]any{"reason": "insufficient_role"})
		Error(w, http.StatusForbidden, "Cannot unlink the SSO identity of a user with an equal or higher-privilege role")
		return
	}

	if existing.OidcSub == nil && existing.OidcProvider == nil {
		h.recordUnlinkAudit(r, callerID, existing.ID, false, map[string]any{"reason": "not_linked"})
		Error(w, http.StatusBadRequest, "User is not linked to an SSO identity")
		return
	}
	if existing.Role == "superadmin" && h.oidcTrustUnverifiedEmail(r.Context()) {
		h.recordUnlinkAudit(r, callerID, existing.ID, false, map[string]any{"reason": "trust_unverified_email"})
		Error(w, http.StatusBadRequest, "Cannot unlink a superadmin while SSO trusts unverified email addresses. Turn off Trust unverified email (OIDC_TRUST_UNVERIFIED_EMAIL) first")
		return
	}
	revoke := store.AccessRevocation{Sessions: true, TrustedDevices: true, MCP: mcpRevocation(r, "oidc_unlinked"),
		By: adminAct(r, callerRole, existing, callerStillOutranks, func(now *models.User) bool { return strVal(now.OidcSub, "") == strVal(existing.OidcSub, "") })}
	relinkUntil, err := h.users.ClearOidcLinkRevoking(r.Context(), userID, revoke)
	if reason := writeAdminActRefusal(w, err); reason != "" {
		h.recordUnlinkAudit(r, callerID, existing.ID, false, map[string]any{"reason": reason})
		return
	}
	if errors.Is(err, store.ErrLastWayIn) {
		h.recordUnlinkAudit(r, callerID, existing.ID, false, map[string]any{"reason": "last_way_in"})
		Error(w, http.StatusConflict, msgKeepWayIn)
		return
	}
	if err != nil {
		if h.log != nil {
			h.log.Error("oidc unlink failed", "user_id", userID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to unlink SSO identity")
		return
	}
	if n := h.terminals.CloseUser(r.Context(), userID, TerminalCloseAccountChanged); n > 0 && h.log != nil {
		h.log.Info("closed SSH terminals after an SSO unlink", "user_id", userID, "terminals", n)
	}

	if h.log != nil {
		h.log.Warn("oidc identity unlinked by admin",
			"actor_id", callerID, "user_id", existing.ID, "email", existing.Email,
			"previous_sub", strVal(existing.OidcSub, ""), "previous_provider", strVal(existing.OidcProvider, ""))
	}
	h.recordUnlinkAudit(r, callerID, existing.ID, true, map[string]any{
		"previous_sub":         strVal(existing.OidcSub, ""),
		"previous_provider":    strVal(existing.OidcProvider, ""),
		"relink_allowed_until": relinkUntil.UTC().Format(time.RFC3339),
	})
	JSON(w, http.StatusOK, map[string]interface{}{"message": "SSO identity unlinked", "relink_allowed_until": relinkUntil.UTC().Format(time.RFC3339)})
}

func (h *UsersHandler) recordUnlinkAudit(r *http.Request, actorID, targetID string, success bool, metadata map[string]any) {
	if h.audit == nil {
		return
	}
	if err := h.audit.Record(r.Context(), newAuditEntry(r, auditEventUserOidcUnlink, actorID, targetID, success, metadata)); err != nil && h.log != nil {
		h.log.Error("oidc unlink: audit write failed", "actor_id", actorID, "error", err)
	}
}

func (h *UsersHandler) oidcTrustUnverifiedEmail(ctx context.Context) bool {
	if h.trustUnverifiedEmail != nil {
		return h.trustUnverifiedEmail(ctx)
	}
	if h.cfg == nil || h.settings == nil {
		return false
	}
	resolved, _ := config.ResolveOidcConfig(ctx, h.cfg, h.settings.GetFirst)
	return resolved.TrustUnverifiedEmail
}

// ResetPassword resets a user's password.
func (h *UsersHandler) ResetPassword(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "userId")
	if actorID, _ := r.Context().Value(middleware.UserIDKey).(string); actorID == userID {
		Error(w, http.StatusBadRequest, "Use My Profile to set or change your own password")
		return
	}
	var req struct {
		NewPassword string `json:"newPassword"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	req.NewPassword = strings.TrimSpace(req.NewPassword)
	if req.NewPassword == "" {
		Error(w, http.StatusBadRequest, "New password is required")
		return
	}

	existing, err := h.users.GetByID(r.Context(), userID)
	if authfail.Outage(err) {
		authfail.WriteUnavailable(w, "password reset: target", err, "user_id", userID)
		return
	}
	if err != nil || existing == nil {
		Error(w, http.StatusNotFound, "User not found")
		return
	}
	if !existing.IsActive {
		Error(w, http.StatusBadRequest, "Cannot reset password for inactive user")
		return
	}

	// Prevent resetting the password of users with a higher-privilege role.
	callerRole, _ := r.Context().Value(middleware.UserRoleKey).(string)
	covers, err := roleCoverage(r.Context(), h.permissions, callerRole, existing.Role)
	if err != nil {
		authfail.WriteUnavailable(w, "password reset: role permissions", err, "role", callerRole)
		return
	}
	if !covers {
		Error(w, http.StatusForbidden, "Cannot reset password for a user with a higher-privilege role")
		return
	}
	if existing.Role == "superadmin" && callerRole != "superadmin" {
		perm, permErr := h.permissions.GetByRole(r.Context(), callerRole)
		if authfail.Outage(permErr) {
			authfail.WriteUnavailable(w, "password reset: role permissions", permErr, "role", callerRole)
			return
		}
		if permErr != nil || perm == nil || !perm.CanManageSuperusers {
			Error(w, http.StatusForbidden, "You do not have permission to reset superadmin passwords")
			return
		}
	}
	stillAllowed := callerStillCovers
	if existing.TfaEnrolmentRequired || existing.PasswordChangeRequired {
		stillAllowed = callerStillOutranks
		callerID, _ := r.Context().Value(middleware.UserIDKey).(string)
		caller, err := h.users.GetByID(r.Context(), callerID)
		if authfail.Outage(err) {
			authfail.WriteUnavailable(w, "password reset: caller", err, "user_id", callerID)
			return
		}
		if err != nil || caller == nil || !h.canResetTfaOf(r.Context(), caller, existing) {
			Error(w, http.StatusForbidden, "This user is part-way through a two-factor reset. Only a superadmin or a user with a higher role can reset their password now.")
			return
		}
	}

	if err := ValidatePasswordPolicy(h.resolvedFor(r.Context()), req.NewPassword); err != nil {
		Error(w, http.StatusBadRequest, err.Error())
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), 12)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to hash password")
		return
	}

	revoke := store.AccessRevocation{Sessions: true, TrustedDevices: true, AccountLink: true, MCP: mcpRevocation(r, "password_reset"),
		By: adminAct(r, callerRole, existing, stillAllowed, func(now *models.User) bool {
			return now.TfaEnrolmentRequired == existing.TfaEnrolmentRequired && now.PasswordChangeRequired == existing.PasswordChangeRequired
		})}
	if err := h.users.UpdatePasswordRevoking(r.Context(), userID, string(hash), revoke); err != nil {
		if writeAdminActRefusal(w, err) != "" {
			return
		}
		if h.log != nil {
			h.log.Error("password reset failed", "user_id", userID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to reset password")
		return
	}
	h.passwords.clearOwnPasswordCount(r.Context(), userID)
	if n := h.terminals.CloseUser(r.Context(), userID, TerminalCloseAccountChanged); n > 0 && h.log != nil {
		h.log.Info("closed SSH terminals after a password reset", "user_id", userID, "terminals", n)
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"message": "Password reset successfully",
		"user":    map[string]string{"id": existing.ID, "username": existing.Username, "email": existing.Email},
	})
}

func userToAdminResponse(u *models.User) map[string]interface{} {
	res := map[string]interface{}{
		"id": u.ID, "username": u.Username, "email": u.Email, "role": u.Role,
		"is_active": u.IsActive, "created_at": u.CreatedAt, "updated_at": u.UpdatedAt,
		"tfa_enabled": u.TfaEnabled,
	}
	if u.FirstName != nil {
		res["first_name"] = *u.FirstName
	}
	if u.LastName != nil {
		res["last_name"] = *u.LastName
	}
	if u.LastLogin != nil {
		res["last_login"] = u.LastLogin.Format(time.RFC3339)
	}
	res["avatar_url"] = u.AvatarURL
	res["oidc_linked"] = u.OidcSub != nil || u.OidcProvider != nil
	res["discord_linked"] = u.DiscordID != nil
	res["portal_linked"] = u.PortalSubject != nil
	if u.PortalRelinkUntil != nil {
		res["portal_relink_allowed_until"] = u.PortalRelinkUntil.UTC().Format(time.RFC3339)
	}
	if u.OidcRelinkUntil != nil {
		res["oidc_relink_allowed_until"] = u.OidcRelinkUntil.UTC().Format(time.RFC3339)
	}
	if u.OidcProvider != nil {
		res["oidc_provider"] = *u.OidcProvider
	}
	return res
}

// CreatedTokens lists the active API and enrolment tokens a user created, so disabling them can warn first.
func (h *UsersHandler) CreatedTokens(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "userId")
	target, err := h.users.GetByID(r.Context(), userID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && target == nil) {
		Error(w, http.StatusNotFound, "User not found")
		return
	}
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load user")
		return
	}
	callerRole, _ := r.Context().Value(middleware.UserRoleKey).(string)
	if !roleCovers(r.Context(), h.permissions, callerRole, target.Role) {
		Error(w, http.StatusForbidden, "Cannot view the tokens of a user with a higher-privilege role")
		return
	}
	tokens, err := h.users.ActiveTokensCreatedBy(r.Context(), userID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to list the user's tokens")
		return
	}
	JSON(w, http.StatusOK, map[string]any{"tokens": tokens})
}
