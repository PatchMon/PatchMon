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

func favouritesJSON(t *testing.T, n int) string {
	t.Helper()
	ids := make([]string, n)
	for i := range ids {
		ids[i] = uuid.NewString()
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestValidateFavouriteHosts(t *testing.T) {
	t.Parallel()
	const id = "3f2b8c1e-5a4d-4e6f-9a7b-1c2d3e4f5a6b"
	cases := []struct {
		name, raw string
		ok        bool
	}{
		{"one", `["` + id + `"]`, true},
		{"maximum", favouritesJSON(t, 50), true},
		{"empty", `[]`, true},
		{"null", `null`, true},
		{"too many", favouritesJSON(t, 51), false},
		{"duplicate", `["` + id + `","` + id + `"]`, false},
		{"duplicate in capitals", `["` + id + `","` + strings.ToUpper(id) + `"]`, false},
		{"malformed", `["not-a-host"]`, false},
		{"empty ID", `[""]`, false},
		{"padded", `[" ` + id + `"]`, false},
		{"braces", `["{` + id + `}"]`, false},
		{"no dashes", `["` + strings.ReplaceAll(id, "-", "") + `"]`, false},
		{"null item", `[null]`, false},
		{"string", `"` + id + `"`, false},
		{"object", `{"id":"` + id + `"}`, false},
		{"numbers", `[1]`, false},
		{"trailing data", `[] []`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := validatePreferencesUpdate(&preferencesUpdate{FavouriteHosts: json.RawMessage(tc.raw)})
			if (got == "") != tc.ok {
				t.Errorf("validate = %q, want ok=%v", got, tc.ok)
			}
		})
	}
}

func TestFavouriteHostsRoundTrip(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	users := store.NewUsersStore(d)
	h := NewUserPreferencesHandler(users)
	u := &models.User{ID: uuid.NewString(), Username: "f" + uuid.NewString()[:12], Email: uuid.NewString()[:12] + "@example.com", Role: "user", IsActive: true}
	if err := users.Create(ctx, u); err != nil {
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
	patch := func(body string, want int) {
		t.Helper()
		if code, out := do(h.Update, http.MethodPatch, body); code != want {
			t.Fatalf("patch %s = %d %v, want %d", body, code, out, want)
		}
	}
	check := func(want ...string) {
		t.Helper()
		_, out := do(h.Get, http.MethodGet, "")
		ui, _ := out["ui_preferences"].(map[string]any)
		got, ok := ui["favourite_hosts"].([]any)
		if !ok || len(got) != len(want) {
			t.Fatalf("favourite_hosts = %#v, want %v", ui["favourite_hosts"], want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("favourite_hosts = %v, want %v", got, want)
			}
		}
		hidden, _ := ui["calendar_hidden"].([]any)
		if ui["ui_style"] != "classic" || ui["hosts_column_config"] == nil || len(hidden) != 1 {
			t.Errorf("other keys were lost: %v", ui)
		}
	}

	patch(`{"ui_style":"classic","hosts_column_config":[{"id":"name"}],"calendar_hidden":[{"type":"policy","value":"p1","label":"Prod"}]}`, http.StatusOK)
	a, b := uuid.NewString(), uuid.NewString()
	patch(`{"favourite_hosts":["`+b+`","`+a+`"]}`, http.StatusOK)
	check(b, a)
	patch(`{"for_user":"`+uuid.NewString()+`","favourite_hosts":["`+a+`"]}`, http.StatusConflict)
	patch(`{"for_user":"","favourite_hosts":["`+a+`"]}`, http.StatusConflict)
	check(b, a)
	patch(`{"for_user":"`+u.ID+`"}`, http.StatusBadRequest)
	patch(`{"for_user":"`+u.ID+`","favourite_hosts":["`+b+`","`+a+`"]}`, http.StatusOK)
	check(b, a)
	patch(`{"favourite_hosts":["nope"]}`, http.StatusBadRequest)
	patch(`{"favourite_hosts":`+favouritesJSON(t, 51)+`}`, http.StatusBadRequest)
	patch(`{"reduce_motion":true}`, http.StatusOK)
	check(b, a)
	patch(`{"favourite_hosts":null}`, http.StatusOK)
	check()
	patch(`{"favourite_hosts":["`+a+`"]}`, http.StatusOK)
	check(a)
	patch(`{"favourite_hosts":[]}`, http.StatusOK)
	check()
}
