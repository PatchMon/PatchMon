package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

func TestValidatePreferencesUpdate(t *testing.T) {
	t.Parallel()
	glass, classic, bogus := "glass", "classic", "frosted"
	off := false
	cases := []struct {
		name    string
		req     preferencesUpdate
		wantErr string
	}{
		{"valid glass", preferencesUpdate{UIStyle: &glass}, ""},
		{"valid classic", preferencesUpdate{UIStyle: &classic}, ""},
		{"invalid style", preferencesUpdate{UIStyle: &bogus}, "Invalid UI style. Must be 'classic' or 'glass'"},
		{"reduce motion only", preferencesUpdate{ReduceMotion: &off}, ""},
		{"empty", preferencesUpdate{}, "No preferences provided to update"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := validatePreferencesUpdate(&tc.req); got != tc.wantErr {
				t.Errorf("got %q, want %q", got, tc.wantErr)
			}
		})
	}
}

func TestUIPreferencesPatchOnlyChangedKeys(t *testing.T) {
	t.Parallel()
	glass := "glass"
	on := true
	out, err := uiPreferencesPatch(&preferencesUpdate{UIStyle: &glass, ReduceMotion: &on})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]interface{}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["ui_style"] != "glass" || got["reduce_motion"] != true {
		t.Errorf("unexpected patch: %v", got)
	}

	theme := "light"
	if out, err := uiPreferencesPatch(&preferencesUpdate{ThemePreference: &theme}); err != nil || out != nil {
		t.Errorf("theme-only update should leave ui_preferences untouched, got %s, %v", out, err)
	}
}

func TestPreferencesResponseDefaults(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		raw          string
		wantStyle    string
		wantReduceMo bool
	}{
		{"unset", ``, "classic", false},
		{"empty object", `{}`, "classic", false},
		{"json null", `null`, "classic", false},
		{"unknown style", `{"ui_style":"frosted","reduce_motion":"yes"}`, "classic", false},
		{"set", `{"ui_style":"glass","reduce_motion":true}`, "glass", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			u := &models.User{UIPreferences: models.JSON(tc.raw)}
			for label, res := range map[string]map[string]interface{}{
				"preferences": preferencesResponse(u),
				"user":        userToResponse(u, nil),
			} {
				if res["ui_style"] != tc.wantStyle || res["reduce_motion"] != tc.wantReduceMo {
					t.Errorf("%s: got ui_style=%v reduce_motion=%v", label, res["ui_style"], res["reduce_motion"])
				}
			}
		})
	}
}

func TestUserPreferencesHandler(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	users := store.NewUsersStore(d)
	h := NewUserPreferencesHandler(users)

	mkUser := func(t *testing.T, uiPrefs string) string {
		t.Helper()
		u := &models.User{
			ID:       uuid.New().String(),
			Username: "u" + uuid.New().String()[:12],
			Email:    uuid.New().String()[:12] + "@example.com",
			Role:     "user",
			IsActive: true,
		}
		if err := users.Create(ctx, u); err != nil {
			t.Fatal(err)
		}
		if uiPrefs != "" {
			if err := users.UpdatePreferences(ctx, u.ID, nil, nil, []byte(uiPrefs)); err != nil {
				t.Fatal(err)
			}
		}
		return u.ID
	}
	do := func(t *testing.T, fn http.HandlerFunc, method, userID, body string) (int, map[string]interface{}) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/user/preferences", strings.NewReader(body))
		req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
		rec := httptest.NewRecorder()
		fn(rec, req)
		var out map[string]interface{}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %q: %v", rec.Body.String(), err)
		}
		return rec.Code, out
	}

	t.Run("defaults in GET when unset", func(t *testing.T) {
		code, out := do(t, h.Get, http.MethodGet, mkUser(t, ""), "")
		if code != http.StatusOK || out["ui_style"] != "classic" || out["reduce_motion"] != false {
			t.Errorf("got %d %v", code, out)
		}
	})

	patches := []struct {
		name      string
		body      string
		wantCode  int
		wantStyle string
		wantRM    bool
	}{
		{"valid glass", `{"ui_style":"glass"}`, http.StatusOK, "glass", false},
		{"valid classic", `{"ui_style":"classic"}`, http.StatusOK, "classic", false},
		{"invalid style", `{"ui_style":"frosted"}`, http.StatusBadRequest, "", false},
		{"reduce motion only", `{"reduce_motion":true}`, http.StatusOK, "classic", true},
		{"reduce motion not a bool", `{"reduce_motion":"true"}`, http.StatusBadRequest, "", false},
	}
	for _, tc := range patches {
		t.Run("PATCH "+tc.name, func(t *testing.T) {
			code, out := do(t, h.Update, http.MethodPatch, mkUser(t, ""), tc.body)
			if code != tc.wantCode {
				t.Fatalf("code %d, want %d: %v", code, tc.wantCode, out)
			}
			if tc.wantCode != http.StatusOK {
				return
			}
			prefs, _ := out["preferences"].(map[string]interface{})
			if prefs["ui_style"] != tc.wantStyle || prefs["reduce_motion"] != tc.wantRM {
				t.Errorf("got %v", prefs)
			}
		})
	}

	t.Run("merge preserves hosts_column_config", func(t *testing.T) {
		id := mkUser(t, `{"hosts_column_config":[{"id":"name","visible":true}]}`)
		if code, out := do(t, h.Update, http.MethodPatch, id, `{"ui_style":"glass","reduce_motion":true}`); code != http.StatusOK {
			t.Fatalf("code %d: %v", code, out)
		}
		_, out := do(t, h.Get, http.MethodGet, id, "")
		cfg, _ := out["hosts_column_config"].([]interface{})
		if len(cfg) != 1 || out["ui_style"] != "glass" || out["reduce_motion"] != true {
			t.Errorf("got %v", out)
		}
	})

	t.Run("sequential patches keep each other's keys", func(t *testing.T) {
		id := mkUser(t, "")
		for _, body := range []string{`{"ui_style":"glass"}`, `{"reduce_motion":true}`, `{"hosts_column_config":[{"id":"os","visible":false}]}`} {
			if code, out := do(t, h.Update, http.MethodPatch, id, body); code != http.StatusOK {
				t.Fatalf("code %d: %v", code, out)
			}
		}
		_, out := do(t, h.Get, http.MethodGet, id, "")
		cfg, _ := out["hosts_column_config"].([]interface{})
		if len(cfg) != 1 || out["ui_style"] != "glass" || out["reduce_motion"] != true {
			t.Errorf("got %v", out)
		}
	})

	t.Run("non-object stored value is replaced", func(t *testing.T) {
		id := mkUser(t, `[1,2]`)
		if code, out := do(t, h.Update, http.MethodPatch, id, `{"ui_style":"glass"}`); code != http.StatusOK {
			t.Fatalf("code %d: %v", code, out)
		}
		_, out := do(t, h.Get, http.MethodGet, id, "")
		if out["ui_style"] != "glass" {
			t.Errorf("got %v", out)
		}
	})
}
