package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestLayoutColumns(t *testing.T) {
	t.Parallel()
	n := func(v int) *int { return &v }
	cases := []struct {
		name      string
		requested *int
		maxCols   int
		want      int
	}{
		{"nil uses fallback", nil, maxChartsColumns, 4},
		{"below minimum", n(1), maxChartsColumns, 4},
		{"minimum", n(2), maxChartsColumns, 2},
		{"charts five", n(5), maxChartsColumns, 5},
		{"charts six rejected", n(6), maxChartsColumns, 4},
		{"stats six", n(6), maxStatsColumns, 6},
		{"stats seven rejected", n(7), maxStatsColumns, 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := layoutColumns(tc.requested, tc.maxCols, 4); got != tc.want {
				t.Errorf("layoutColumns = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestDefaultDashboardPreferencesForNewUser(t *testing.T) {
	t.Parallel()
	wantOn := []string{
		"totalHosts", "hostsNotReporting", "hostsNeedingUpdates", "securityUpdates", "hostsNeedingReboot", "complianceStats",
		"favouriteHosts", "packageTrends", "osDistributionBar", "serverStatus", "recentAlerts", "patchingRecentRuns", "recentUsers",
	}
	prefs := DefaultDashboardPreferencesForNewUser("u1")
	if len(prefs) != len(defaultCardLayout) || len(prefs) != len(cardMetadata) {
		t.Fatalf("got %d preferences, %d cards, %d metadata entries", len(prefs), len(defaultCardLayout), len(cardMetadata))
	}
	ids, orders := map[string]bool{}, map[int]bool{}
	spans := map[string]int{}
	on := make([]string, len(wantOn))
	for _, p := range prefs {
		if p.UserID != "u1" {
			t.Errorf("card %s has user %q", p.CardID, p.UserID)
		}
		if ids[p.CardID] || orders[p.Order] {
			t.Errorf("card %s or order %d is used twice", p.CardID, p.Order)
		}
		ids[p.CardID], orders[p.Order] = true, true
		spans[p.CardID] = p.ColSpan
		if meta := cardMetadata[p.CardID]; meta.Title == "" || meta.Icon == "" {
			t.Errorf("card %s has no metadata", p.CardID)
		}
		if !p.Enabled {
			if p.Order < len(wantOn) {
				t.Errorf("card %s is off but has order %d", p.CardID, p.Order)
			}
			continue
		}
		if p.Order >= len(wantOn) {
			t.Errorf("card %s should be off by default", p.CardID)
			continue
		}
		on[p.Order] = p.CardID
	}
	if !slices.Equal(on, wantOn) {
		t.Errorf("cards on by default = %v, want %v", on, wantOn)
	}
	if spans["packageTrends"] != 2 || spans["recentAlerts"] != 2 || spans["osDistributionBar"] != 1 || spans["serverStatus"] != 1 {
		t.Errorf("spans = %v", spans)
	}
}

func TestOverviewCardDefinitions(t *testing.T) {
	t.Parallel()
	want := map[string][3]string{
		"favouriteHosts":    {"can_view_hosts", "Favourite Hosts", "Star"},
		"hostsNotReporting": {"can_view_hosts", "Not Reporting", "WifiOff"},
		"inventory":         {"can_view_hosts", "Inventory", "Server"},
		"serverStatus":      {"can_view_dashboard", "PatchMon", "Activity"},
	}
	found := 0
	for _, c := range defaultCardLayout {
		w, ok := want[c.CardID]
		if !ok {
			continue
		}
		found++
		meta := cardMetadata[c.CardID]
		if got := [3]string{c.RequiredPermission, meta.Title, meta.Icon}; got != w {
			t.Errorf("%s = %v, want %v", c.CardID, got, w)
		}
	}
	if found != len(want) {
		t.Errorf("found %d of %d cards", found, len(want))
	}
}

func TestSavedComplianceTrendLinePreference(t *testing.T) {
	d := fourEyesDB(t, false, "u1")
	h := NewDashboardPreferencesHandler(store.NewDashboardPreferencesStore(&hostctx.DBResolver{Default: d}))
	call := func(fn http.HandlerFunc, method, body string, out any) {
		t.Helper()
		r := httptest.NewRequest(method, "/dashboard-preferences", strings.NewReader(body))
		r = r.WithContext(context.WithValue(r.Context(), middleware.UserIDKey, "u1"))
		w := httptest.NewRecorder()
		fn(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d: %s", method, w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Exec(context.Background(), `INSERT INTO dashboard_preferences (id, user_id, card_id, enabled, "order", updated_at)
		VALUES ('p1', 'u1', 'complianceTrendLine', true, 0, NOW()), ('p2', 'u1', 'totalHosts', false, 1, NOW())`); err != nil {
		t.Fatal(err)
	}

	type savedCard struct {
		CardID  string `json:"card_id"`
		Enabled bool   `json:"enabled"`
	}
	var saved []savedCard
	call(h.Get, http.MethodGet, "", &saved)
	if len(saved) != 2 || saved[1] != (savedCard{"totalHosts", false}) {
		t.Fatalf("saved preferences = %+v", saved)
	}

	var defaults []struct {
		CardID string `json:"cardId"`
	}
	call(h.GetDefaults, http.MethodGet, "", &defaults)
	if len(defaults) != len(defaultCardLayout) {
		t.Fatalf("got %d default cards, want %d", len(defaults), len(defaultCardLayout))
	}
	for _, c := range defaults {
		if c.CardID == "complianceTrendLine" {
			t.Error("complianceTrendLine is still offered")
		}
	}

	var updated map[string]any
	call(h.Update, http.MethodPut, `{"preferences":[{"cardId":"totalHosts","enabled":true,"order":0}]}`, &updated)
	saved = nil
	call(h.Get, http.MethodGet, "", &saved)
	if len(saved) != 1 || saved[0] != (savedCard{"totalHosts", true}) {
		t.Fatalf("preferences after a save = %+v", saved)
	}
}
