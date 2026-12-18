package util

import (
	"strings"
	"testing"
)

func TestWeakKeyWarning(t *testing.T) {
	strong := strings.Repeat("k", 32)
	cases := []struct {
		name    string
		aiKey   string
		session string
		dbURL   string
		weak    bool
	}{
		{"no key at all", "", "", "", false},
		{"AI key only spaces", "   ", strong, "postgres://x", true},
		{"AI key short", "short-passphrase", strong, "postgres://x", true},
		{"AI key 31 characters", strings.Repeat("k", 31), "", "postgres://x", true},
		{"AI key 32 characters", strong, "", "postgres://x", false},
		{"AI key short with padding", "  " + strings.Repeat("k", 31) + "  ", "", "", true},
		{"AI key 64 hex characters", strings.Repeat("5e", 32), "", "postgres://x", false},
		{"empty AI key falls back to a strong session secret", "", strong, "postgres://x", false},
		{"session secret short", "", "short-session", "postgres://x", true},
		{"session secret only spaces", "", "    ", "postgres://x", true},
		{"derived from DATABASE_URL", "", "", "postgres://x", true},
	}
	for _, c := range cases {
		t.Setenv("AI_ENCRYPTION_KEY", c.aiKey)
		t.Setenv("SESSION_SECRET", c.session)
		t.Setenv("DATABASE_URL", c.dbURL)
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
		t.Fatalf("decrypt with the same key of spaces: %q, %v", got, err)
	}
}

func TestDecryptStoredFailsClosed(t *testing.T) {
	t.Setenv("AI_ENCRYPTION_KEY", strings.Repeat("5e", 32))
	enc, err := NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	ct, err := enc.Encrypt("s3cret")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		enc  *Encryption
		v    string
		want string
	}{
		{"ciphertext under the key", enc, ct, "s3cret"},
		{"nil encryption", nil, ct, ""},
		{"failing encryption", &Encryption{}, ct, ""},
		{"plaintext", enc, "s3cret", ""},
		{"ciphertext shape only", enc, strings.Repeat("a", 24) + ":" + strings.Repeat("b", 32) + ":00", ""},
		{"empty", enc, "", ""},
	}
	for _, c := range cases {
		if got := DecryptStored(c.enc, c.v); got != c.want {
			t.Errorf("%s: DecryptStored = %q, want %q", c.name, got, c.want)
		}
	}
}
