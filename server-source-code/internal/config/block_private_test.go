package config

import "testing"

func TestBlockPrivateOutbound(t *testing.T) {
	cases := []struct {
		value string
		multi bool
		want  bool
	}{
		{"", false, false}, {"", true, true},
		{"true", false, true}, {"ON", false, true},
		{"false", true, false}, {" no ", true, false},
		{"flase", false, true},
	}
	for _, tc := range cases {
		if got := blockPrivateOutbound(tc.value, tc.multi); got != tc.want {
			t.Errorf("blockPrivateOutbound(%q, multi %v) = %v, want %v", tc.value, tc.multi, got, tc.want)
		}
	}
}
