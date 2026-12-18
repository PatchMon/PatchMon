package util

import (
	"strings"
	"testing"
)

func TestWeakKeyWarning(t *testing.T) {
	cases := []struct {
		name string
		key  string
		weak bool
	}{
		{"unset", "", false},
		{"blank", "   ", true},
		{"short", "short-passphrase", true},
		{"31 characters", strings.Repeat("k", 31), true},
		{"32 characters", strings.Repeat("k", 32), false},
		{"short with padding", "  " + strings.Repeat("k", 31) + "  ", true},
		{"64 hex characters", strings.Repeat("5e", 32), false},
	}
	for _, c := range cases {
		t.Setenv("AI_ENCRYPTION_KEY", c.key)
		if got := WeakKeyWarning(); (got != "") != c.weak {
			t.Errorf("%s: WeakKeyWarning() = %q, want weak=%v", c.name, got, c.weak)
		}
	}
}

func TestBlankKeyStillDecryptsExistingData(t *testing.T) {
	t.Setenv("AI_ENCRYPTION_KEY", "   ")
	enc, err := NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	ct, err := enc.Encrypt("stored-before-upgrade")
	if err != nil {
		t.Fatal(err)
	}
	again, err := NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := again.Decrypt(ct); err != nil || got != "stored-before-upgrade" {
		t.Fatalf("decrypt with the same blank key: %q, %v", got, err)
	}
}
