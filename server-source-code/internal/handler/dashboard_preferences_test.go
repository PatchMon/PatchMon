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
