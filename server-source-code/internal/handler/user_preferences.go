package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/calendar"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

const (
	uiStyleClassic = "classic"
	uiStyleGlass   = "glass"

	maxCalendarHiddenPrefs = 200
	maxCalendarPrefText    = 200
	maxFavouriteHosts      = 50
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
	ThemePreference   *string         `json:"theme_preference"`
	ColorTheme        *string         `json:"color_theme"`
	HostsColumnConfig interface{}     `json:"hosts_column_config" max:"65536"`
	UIStyle           *string         `json:"ui_style"`
	ReduceMotion      *bool           `json:"reduce_motion"`
	CalendarFilters   json.RawMessage `json:"calendar_filters"`
	CalendarHidden    json.RawMessage `json:"calendar_hidden"`
	FavouriteHosts    json.RawMessage `json:"favourite_hosts"`
	ForUser           *string         `json:"for_user"`

	BackupPasswordReminderDismissed *bool `json:"backup_password_reminder_dismissed"`
}

type calendarFiltersPref struct {
	Kinds       []string `json:"kinds"`
	HostGroupID *string  `json:"host_group_id"`
	PolicyID    *string  `json:"policy_id"`
	Status      *string  `json:"status"`
}

type calendarHiddenPref struct {
	Type  string `json:"type"`
	Value string `json:"value"`
	Label string `json:"label"`
}

var (
	errInvalidCalendarPrefs  = errors.New("invalid calendar preferences")
	errInvalidFavouriteHosts = errors.New("invalid favourite hosts")
)

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func decodeStrict(raw json.RawMessage, v any) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil {
		return false
	}
	_, err := dec.Token()
	return err != nil
}

func validPrefText(s string, allowEmpty bool) bool {
	return (allowEmpty || s != "") && utf8.ValidString(s) && utf8.RuneCountInString(s) <= maxCalendarPrefText
}

func validateCalendarFilters(raw json.RawMessage) string {
	if raw == nil || isJSONNull(raw) {
		return ""
	}
	var f calendarFiltersPref
	if !decodeStrict(raw, &f) {
		return "Invalid calendar_filters"
	}
	if len(f.Kinds) > len(calendar.AllKinds) {
		return "Invalid calendar_filters.kinds"
	}
	seen := map[string]bool{}
	for _, k := range f.Kinds {
		if !calendar.ValidKind(calendar.Kind(k)) || seen[k] {
			return "Invalid calendar_filters.kinds"
		}
		seen[k] = true
	}
	for _, v := range []*string{f.HostGroupID, f.PolicyID} {
		if v != nil && !validPrefText(*v, true) {
			return "Invalid calendar_filters id"
		}
	}
	if f.Status != nil {
		if !validPrefText(*f.Status, true) {
			return "Invalid calendar_filters.status"
		}
		for _, st := range splitList(*f.Status) {
			if !calendar.ValidStatus(calendar.Status(st)) {
				return "Invalid calendar_filters.status"
			}
		}
	}
	return ""
}

func validateCalendarHidden(raw json.RawMessage) string {
	if raw == nil || isJSONNull(raw) {
		return ""
	}
	var items []calendarHiddenPref
	if !decodeStrict(raw, &items) || len(items) > maxCalendarHiddenPrefs {
		return "Invalid calendar_hidden"
	}
	for _, it := range items {
		switch it.Type {
		case calendar.HideByPolicy, calendar.HideByUID:
		case calendar.HideByKind:
			if !calendar.ValidKind(calendar.Kind(it.Value)) {
				return "Invalid calendar_hidden"
			}
		default:
			return "Invalid calendar_hidden"
		}
		if !validPrefText(it.Value, false) || !validPrefText(it.Label, true) {
			return "Invalid calendar_hidden"
		}
	}
	return ""
}

func validateFavouriteHosts(raw json.RawMessage) string {
	if raw == nil || isJSONNull(raw) {
		return ""
	}
	var ids []string
	if !decodeStrict(raw, &ids) {
		return "Invalid favourite_hosts"
	}
	if len(ids) > maxFavouriteHosts {
		return "Too many favourite_hosts. The maximum is 50"
	}
	seen := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		parsed, err := uuid.Parse(id)
		if err != nil || len(id) != 36 || seen[parsed] {
			return "Invalid favourite_hosts"
		}
		seen[parsed] = true
	}
	return ""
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
	if req.ForUser != nil && *req.ForUser != userID {
		Error(w, http.StatusConflict, "Another user is signed in")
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
		req.UIStyle == nil && req.ReduceMotion == nil && req.CalendarFilters == nil && req.CalendarHidden == nil &&
		req.FavouriteHosts == nil && req.BackupPasswordReminderDismissed == nil {
		return "No preferences provided to update"
	}
	if msg := validateCalendarFilters(req.CalendarFilters); msg != "" {
		return msg
	}
	if msg := validateCalendarHidden(req.CalendarHidden); msg != "" {
		return msg
	}
	if msg := validateFavouriteHosts(req.FavouriteHosts); msg != "" {
		return msg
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
	if req.HostsColumnConfig == nil && req.UIStyle == nil && req.ReduceMotion == nil && req.CalendarFilters == nil && req.CalendarHidden == nil &&
		req.FavouriteHosts == nil && req.BackupPasswordReminderDismissed == nil {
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
	if req.BackupPasswordReminderDismissed != nil {
		patch[backupPasswordReminderDismissedPref] = *req.BackupPasswordReminderDismissed
	}
	if req.CalendarFilters != nil {
		var f *calendarFiltersPref
		if !isJSONNull(req.CalendarFilters) && json.Unmarshal(req.CalendarFilters, &f) != nil {
			return nil, errInvalidCalendarPrefs
		}
		patch["calendar_filters"] = f
	}
	if req.CalendarHidden != nil {
		var items []calendarHiddenPref
		if !isJSONNull(req.CalendarHidden) && json.Unmarshal(req.CalendarHidden, &items) != nil {
			return nil, errInvalidCalendarPrefs
		}
		if items == nil {
			items = []calendarHiddenPref{}
		}
		patch["calendar_hidden"] = items
	}
	if req.FavouriteHosts != nil {
		var ids []string
		if !isJSONNull(req.FavouriteHosts) && json.Unmarshal(req.FavouriteHosts, &ids) != nil {
			return nil, errInvalidFavouriteHosts
		}
		if ids == nil {
			ids = []string{}
		}
		patch["favourite_hosts"] = ids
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
	return uiStyleGlass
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
