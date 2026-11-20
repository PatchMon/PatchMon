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

func TestValidateCalendarPreferences(t *testing.T) {
	t.Parallel()
	longVal := strings.Repeat("x", 201)
	many := "[" + strings.TrimSuffix(strings.Repeat(`{"type":"uid","value":"u","label":""},`, 201), ",") + "]"
	cases := []struct {
		name, filters, hidden string
		ok                    bool
	}{
		{"filters full shape", `{"kinds":["patch_run","alert"],"host_group_id":"g1","policy_id":null,"status":"done,failed"}`, "", true},
		{"filters empty object", `{}`, "", true},
		{"filters null resets", `null`, "", true},
		{"unknown kind", `{"kinds":["patch_run","bogus"]}`, "", false},
		{"duplicate kind", `{"kinds":["patch_run","patch_run"]}`, "", false},
		{"unknown field", `{"kinds":[],"blob":"x"}`, "", false},
		{"bad status", `{"status":"done,exploded"}`, "", false},
		{"id too long", `{"policy_id":"` + longVal + `"}`, "", false},
		{"filters not an object", `[1]`, "", false},
		{"trailing data", `{} {}`, "", false},
		{"hidden ok", "", `[{"type":"policy","value":"p1","label":"Prod"},{"type":"kind","value":"alert","label":"Alerts"},{"type":"uid","value":"patch_run-x@h","label":""}]`, true},
		{"hidden bad type", "", `[{"type":"host","value":"h1","label":""}]`, false},
		{"hidden bad kind value", "", `[{"type":"kind","value":"nope","label":""}]`, false},
		{"hidden empty value", "", `[{"type":"uid","value":"","label":""}]`, false},
		{"hidden label too long", "", `[{"type":"uid","value":"u","label":"` + longVal + `"}]`, false},
		{"hidden label 200 multibyte runes", "", `[{"type":"uid","value":"u","label":"` + strings.Repeat("日", 200) + `"}]`, true},
		{"hidden label 201 multibyte runes", "", `[{"type":"uid","value":"u","label":"` + strings.Repeat("日", 201) + `"}]`, false},
		{"hidden too many", "", many, false},
		{"hidden extra field", "", `[{"type":"uid","value":"u","label":"","x":1}]`, false},
		{"hidden not an array", "", `{"type":"uid"}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := preferencesUpdate{}
			if tc.filters != "" {
				req.CalendarFilters = json.RawMessage(tc.filters)
			}
			if tc.hidden != "" {
				req.CalendarHidden = json.RawMessage(tc.hidden)
			}
			if got := validatePreferencesUpdate(&req); (got == "") != tc.ok {
				t.Errorf("validate = %q, want ok=%v", got, tc.ok)
			}
		})
	}
}

func TestCalendarPreferencesRoundTrip(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	users := store.NewUsersStore(d)
	h := NewUserPreferencesHandler(users)
	u := &models.User{ID: uuid.New().String(), Username: "c" + uuid.New().String()[:12], Email: uuid.New().String()[:12] + "@example.com", Role: "user", IsActive: true}
	if err := users.Create(ctx, u); err != nil {
		t.Fatal(err)
	}
	if err := users.UpdatePreferences(ctx, u.ID, nil, nil, []byte(`{"ui_style":"classic","hosts_column_config":[{"id":"name"}]}`)); err != nil {
		t.Fatal(err)
	}
	do := func(fn http.HandlerFunc, method, body string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/user/preferences", strings.NewReader(body))
		req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, u.ID))
		rec := httptest.NewRecorder()
		fn(rec, req)
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %q: %v", rec.Body.String(), err)
		}
		return rec.Code, out
	}
	if code, out := do(h.Update, http.MethodPatch, `{"calendar_filters":{"kinds":["reboot"],"host_group_id":"g1"}}`); code != http.StatusOK {
		t.Fatalf("filters only = %d %v", code, out)
	}
	if code, out := do(h.Update, http.MethodPatch, `{"calendar_hidden":[{"type":"policy","value":"p1","label":"Prod"}]}`); code != http.StatusOK {
		t.Fatalf("hidden only = %d %v", code, out)
	}
	if code, _ := do(h.Update, http.MethodPatch, `{"calendar_hidden":[{"type":"host","value":"h"}]}`); code != http.StatusBadRequest {
		t.Errorf("bad hidden = %d", code)
	}
	_, out := do(h.Get, http.MethodGet, "")
	ui, _ := out["ui_preferences"].(map[string]any)
	filters, _ := ui["calendar_filters"].(map[string]any)
	hidden, _ := ui["calendar_hidden"].([]any)
	if filters["host_group_id"] != "g1" || filters["policy_id"] != nil || len(filters["kinds"].([]any)) != 1 || len(hidden) != 1 {
		t.Errorf("stored calendar prefs = %v", ui)
	}
	if out["ui_style"] != "classic" || ui["hosts_column_config"] == nil {
		t.Errorf("calendar patch clobbered other keys: %v", out)
	}

	kindsAfter := func(body string) (any, bool) {
		t.Helper()
		if code, out := do(h.Update, http.MethodPatch, body); code != http.StatusOK {
			t.Fatalf("patch %s = %d %v", body, code, out)
		}
		_, out := do(h.Get, http.MethodGet, "")
		ui, _ := out["ui_preferences"].(map[string]any)
		filters, _ := ui["calendar_filters"].(map[string]any)
		k, present := filters["kinds"]
		return k, present
	}
	if k, _ := kindsAfter(`{"calendar_filters":{"kinds":[]}}`); k == nil || len(k.([]any)) != 0 {
		t.Errorf("[] kinds must round-trip as [], got %#v", k)
	}
	if k, _ := kindsAfter(`{"calendar_filters":{"kinds":null}}`); k != nil {
		t.Errorf("null kinds must round-trip as null, got %#v", k)
	}
	if k, _ := kindsAfter(`{"calendar_filters":{"host_group_id":"g1"}}`); k != nil {
		t.Errorf("missing kinds must mean defaults (null), got %#v", k)
	}
	if k, _ := kindsAfter(`{"calendar_filters":{"kinds":["alert","reboot"]}}`); len(k.([]any)) != 2 {
		t.Errorf("explicit kinds = %#v", k)
	}
}
