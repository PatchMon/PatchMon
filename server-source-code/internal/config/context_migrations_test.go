package config

import "testing"

func TestContextMigrationLimitStaysInRange(t *testing.T) {
	for in, want := range map[int]int{-1: 2, 0: 2, 1: 1, 2: 2, 8: 8, 9: 8, 500: 8} {
		if got := clampContextMigrations(in); got != want {
			t.Errorf("clampContextMigrations(%d) = %d, want %d", in, got, want)
		}
	}
}
