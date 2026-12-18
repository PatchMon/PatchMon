package handler

import "testing"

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
	want := map[string]bool{
		"totalHosts":         true,
		"quickStats":         true,
		"hostsNeedingReboot": true,
		"complianceStats":    true,
		"osDistributionBar":  true,
		"packageTrends":      true,
		"patchingRecentRuns": true,
		"recentAlerts":       true,
	}
	prefs := DefaultDashboardPreferencesForNewUser("u1")
	if len(prefs) != len(defaultCardLayout) {
		t.Fatalf("got %d preferences, want one per card (%d)", len(prefs), len(defaultCardLayout))
	}
	enabled := map[string]bool{}
	for _, p := range prefs {
		if p.UserID != "u1" {
			t.Errorf("card %s has user %q", p.CardID, p.UserID)
		}
		if _, ok := cardMetadata[p.CardID]; !ok {
			t.Errorf("card %s has no metadata", p.CardID)
		}
		if p.Enabled {
			enabled[p.CardID] = true
		}
	}
	for id := range want {
		if !enabled[id] {
			t.Errorf("card %s should be on by default", id)
		}
	}
	for id := range enabled {
		if !want[id] {
			t.Errorf("card %s should be off by default", id)
		}
	}
}
