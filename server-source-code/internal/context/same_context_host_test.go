package context

import "testing"

func TestSameContextHost(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"", "", true},
		{"ctx1.example.test", "ctx1.example.test", true},
		{"ctx1.example.test", " CTX1.Example.Test ", true},
		{"ctx1.example.test", "ctx2.example.test", false},
		{"ctx1.example.test", "", false},
		{"", "ctx1.example.test", false},
		{"ctx1.example.test", "ctx1.example.test:443", false},
	} {
		if got := SameContextHost(tc.a, tc.b); got != tc.want {
			t.Errorf("SameContextHost(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}
