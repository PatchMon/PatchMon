package handler

import (
	"encoding/json"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	uiStyleClassic = "classic"
	uiStyleGlass   = "glass"
)

// UserPreferencesHandler handles /user/preferences routes.
type UserPreferencesHandler struct {
	users *store.UsersStore
}

// NewUserPreferencesHandler creates a new user preferences handler.
func NewUserPreferencesHandler(users *store.UsersStore) *UserPreferencesHandler {
	return &UserPreferencesHandler{users: users}
}

type preferencesUpdate struct {
	ThemePreference   *string     `json:"theme_preference"`
	ColorTheme        *string     `json:"color_theme"`
	HostsColumnConfig interface{} `json:"hosts_column_config"`
	UIStyle           *string     `json:"ui_style"`
	ReduceMotion      *bool       `json:"reduce_motion"`
}

var validColorThemes = map[string]bool{
	"default": true, "cyber_blue": true, "neon_purple": true,
	"matrix_green": true, "ocean_blue": true, "sunset_gradient": true,
}

// Get handles GET /user/preferences.
func (h *UserPreferencesHandler) Get(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	if userID == "" {
		Error(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	user, err := h.users.GetByID(r.Context(), userID)
	if err != nil || user == nil {
		Error(w, http.StatusNotFound, "User not found")
		return
	}
	JSON(w, http.StatusOK, preferencesResponse(user))
}

// Update handles PATCH /user/preferences.
func (h *UserPreferencesHandler) Update(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	if userID == "" {
		Error(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	user, err := h.users.GetByID(r.Context(), userID)
	if err != nil || user == nil {
		Error(w, http.StatusNotFound, "User not found")
		return
	}
	var req preferencesUpdate
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if msg := validatePreferencesUpdate(&req); msg != "" {
		Error(w, http.StatusBadRequest, msg)
		return
	}
	uiPrefs, err := uiPreferencesPatch(&req)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update preferences")
		return
	}
	if err := h.users.UpdatePreferences(r.Context(), userID, req.ThemePreference, req.ColorTheme, uiPrefs); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update preferences")
		return
	}
	updated, err := h.users.GetByID(r.Context(), userID)
	if err != nil || updated == nil {
		Error(w, http.StatusInternalServerError, "Failed to update preferences")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"message":     "Preferences updated successfully",
		"preferences": preferencesResponse(updated),
	})
}

func validatePreferencesUpdate(req *preferencesUpdate) string {
	if req.ThemePreference == nil && req.ColorTheme == nil && req.HostsColumnConfig == nil &&
		req.UIStyle == nil && req.ReduceMotion == nil {
		return "No preferences provided to update"
	}
	if req.ThemePreference != nil && *req.ThemePreference != "light" && *req.ThemePreference != "dark" {
		return "Invalid theme preference. Must be 'light' or 'dark'"
	}
	if req.ColorTheme != nil && !validColorThemes[*req.ColorTheme] {
		return "Invalid color theme"
	}
	if req.UIStyle != nil && *req.UIStyle != uiStyleClassic && *req.UIStyle != uiStyleGlass {
		return "Invalid UI style. Must be 'classic' or 'glass'"
	}
	return ""
}

// uiPreferencesPatch returns nil when no ui_preferences key changes; the store merges a non-nil patch into the column.
func uiPreferencesPatch(req *preferencesUpdate) ([]byte, error) {
	if req.HostsColumnConfig == nil && req.UIStyle == nil && req.ReduceMotion == nil {
		return nil, nil
	}
	patch := map[string]interface{}{}
	if req.HostsColumnConfig != nil {
		patch["hosts_column_config"] = req.HostsColumnConfig
	}
	if req.UIStyle != nil {
		patch["ui_style"] = *req.UIStyle
	}
	if req.ReduceMotion != nil {
		patch["reduce_motion"] = *req.ReduceMotion
	}
	return json.Marshal(patch)
}

func parseUIPreferences(raw []byte) map[string]interface{} {
	prefs := map[string]interface{}{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &prefs)
	}
	if prefs == nil {
		prefs = map[string]interface{}{}
	}
	return prefs
}

func uiStyleFrom(prefs map[string]interface{}) string {
	if s, ok := prefs["ui_style"].(string); ok && (s == uiStyleClassic || s == uiStyleGlass) {
		return s
	}
	return uiStyleClassic
}

func reduceMotionFrom(prefs map[string]interface{}) bool {
	b, _ := prefs["reduce_motion"].(bool)
	return b
}

func preferencesResponse(u *models.User) map[string]interface{} {
	uiPrefs := parseUIPreferences(u.UIPreferences)
	return map[string]interface{}{
		"theme_preference":    strVal(u.ThemePreference, "dark"),
		"color_theme":         strVal(u.ColorTheme, "cyber_blue"),
		"ui_style":            uiStyleFrom(uiPrefs),
		"reduce_motion":       reduceMotionFrom(uiPrefs),
		"ui_preferences":      uiPrefs,
		"hosts_column_config": uiPrefs["hosts_column_config"],
	}
}
