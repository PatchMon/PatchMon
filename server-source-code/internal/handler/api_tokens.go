package handler

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	auditApiTokenCreated = "api_token_created"
	auditApiTokenRevoked = "api_token_revoked"
)

// UserApiTokenHandler handles CRUD for user-owned long-lived API tokens.
// Tokens cannot reach these routes themselves; see middleware.apiTokenRoutes.
type UserApiTokenHandler struct {
	tokens      *store.UserApiTokenStore
	permissions *store.PermissionsStore
	audit       *store.AuditLogsStore
	log         *slog.Logger
}

// NewUserApiTokenHandler creates a user API token handler.
func NewUserApiTokenHandler(tokens *store.UserApiTokenStore, permissions *store.PermissionsStore, audit *store.AuditLogsStore, log *slog.Logger) *UserApiTokenHandler {
	return &UserApiTokenHandler{tokens: tokens, permissions: permissions, audit: audit, log: log}
}

func generateUserApiToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return middleware.UserApiTokenPrefix + hex.EncodeToString(b), nil
}

func (h *UserApiTokenHandler) logError(msg string, err error, userID string) {
	if h.log != nil {
		h.log.Error(msg, "error", err, "user_id", userID)
	}
}

func (h *UserApiTokenHandler) record(r *http.Request, event, userID string, metadata map[string]any) {
	if h.audit == nil {
		return
	}
	if err := h.audit.Record(r.Context(), newAuditEntry(r, event, userID, userID, true, metadata)); err != nil {
		h.logError("api token audit write failed", err, userID)
	}
}

// List handles GET /api-tokens and returns the caller's tokens.
func (h *UserApiTokenHandler) List(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	items, err := h.tokens.List(r.Context(), userID)
	if err != nil {
		h.logError("api tokens list failed", err, userID)
		Error(w, http.StatusInternalServerError, "Failed to list API tokens")
		return
	}
	JSON(w, http.StatusOK, items)
}

// Create handles POST /api-tokens and returns the raw token, once.
func (h *UserApiTokenHandler) Create(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	role, _ := r.Context().Value(middleware.UserRoleKey).(string)

	var req struct {
		Name      string   `json:"name"`
		Scopes    []string `json:"scopes"`
		ExpiresAt *string  `json:"expires_at"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" || utf8.RuneCountInString(name) > 100 || strings.ContainsRune(name, 0) {
		Error(w, http.StatusBadRequest, "Name is required (max 100 characters)")
		return
	}

	slices.Sort(req.Scopes)
	scopes := slices.Compact(req.Scopes)
	if len(scopes) == 0 {
		Error(w, http.StatusBadRequest, "Select at least one scope")
		return
	}
	for _, scope := range scopes {
		if !slices.Contains(middleware.ApiTokenScopes, scope) {
			Error(w, http.StatusBadRequest, "A scope in this request cannot be granted to an API token")
			return
		}
	}

	var expiresAt *time.Time
	if req.ExpiresAt != nil && *req.ExpiresAt != "" {
		t, err := time.Parse(time.RFC3339, *req.ExpiresAt)
		if err != nil {
			Error(w, http.StatusBadRequest, "expires_at must be a valid RFC 3339 date")
			return
		}
		if !t.After(time.Now()) {
			Error(w, http.StatusBadRequest, "expires_at must be in the future")
			return
		}
		expiresAt = &t
	}

	// Use could never exceed the role anyway, but a scope held back here would
	// silently switch on if the user were promoted later.
	perms, err := h.permissions.GetByRole(r.Context(), role)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		h.logError("api token permission lookup failed", err, userID)
		Error(w, http.StatusInternalServerError, "Failed to check permissions")
		return
	}
	if err != nil || perms == nil {
		Error(w, http.StatusForbidden, "Access denied")
		return
	}
	for _, scope := range scopes {
		if !middleware.HasPermission(perms, scope) {
			Error(w, http.StatusForbidden, "Your role does not have "+scope)
			return
		}
	}

	rawToken, err := generateUserApiToken()
	if err != nil {
		h.logError("api token generation failed", err, userID)
		Error(w, http.StatusInternalServerError, "Failed to generate API token")
		return
	}
	item, err := h.tokens.Create(r.Context(), db.CreateUserApiTokenParams{
		ID:        uuid.New().String(),
		UserID:    userID,
		Name:      name,
		TokenHash: middleware.HashUserApiToken(rawToken),
		Scopes:    scopes,
		ExpiresAt: pgtime.FromPtrTz(expiresAt),
	})
	if errors.Is(err, store.ErrTooManyApiTokens) {
		Error(w, http.StatusConflict, "You have reached the limit of 25 API tokens. Revoke one first.")
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		// The account was deactivated or deleted after this request authenticated.
		Error(w, http.StatusForbidden, "Access denied")
		return
	}
	if err != nil {
		h.logError("api token create failed", err, userID)
		Error(w, http.StatusInternalServerError, "Failed to create API token")
		return
	}
	h.record(r, auditApiTokenCreated, userID, map[string]any{"token_id": item.ID, "name": item.Name, "scopes": item.Scopes})

	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusCreated, struct {
		store.UserApiTokenListItem
		Token string `json:"token"`
	}{item, rawToken})
}

// Delete handles DELETE /api-tokens/{id} and revokes one of the caller's tokens.
func (h *UserApiTokenHandler) Delete(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	tokenID := chi.URLParam(r, "id")
	if !isValidUUID(tokenID) {
		Error(w, http.StatusNotFound, "API token not found")
		return
	}
	found, err := h.tokens.Delete(r.Context(), tokenID, userID)
	if err != nil {
		h.logError("api token revoke failed", err, userID)
		Error(w, http.StatusInternalServerError, "Failed to revoke API token")
		return
	}
	if !found {
		Error(w, http.StatusNotFound, "API token not found")
		return
	}
	h.record(r, auditApiTokenRevoked, userID, map[string]any{"token_id": tokenID})
	JSON(w, http.StatusOK, map[string]string{"message": "API token revoked"})
}
