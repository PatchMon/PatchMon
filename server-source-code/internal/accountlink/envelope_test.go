package accountlink

import (
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

func testEnc(t *testing.T, key string) *util.Encryption {
	t.Helper()
	t.Setenv("AI_ENCRYPTION_KEY", key)
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	return enc
}

func TestEnvelopeOpensOnlyWhereItWasSealed(t *testing.T) {
	enc := testEnc(t, strings.Repeat("a", 40))
	sealed, err := seal(enc, "install-a", userRow("u1"), kindRefresh, "secret-value")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sealed, "secret-value") {
		t.Fatal("sealed value holds the secret")
	}
	if got, err := unseal(enc, "install-a", userRow("u1"), kindRefresh, sealed); err != nil || got != "secret-value" {
		t.Fatalf("unseal = %q, %v", got, err)
	}
	for name, c := range map[string][3]string{
		"another context": {"install-b", userRow("u1"), kindRefresh},
		"another user":    {"install-a", userRow("u2"), kindRefresh},
		"another kind":    {"install-a", userRow("u1"), kindAccess},
		"no install id":   {"", userRow("u1"), kindRefresh},
	} {
		if got, err := unseal(enc, c[0], c[1], c[2], sealed); err == nil || got != "" {
			t.Errorf("%s opened the envelope: %q", name, got)
		}
	}
	if _, err := unseal(testEnc(t, strings.Repeat("b", 40)), "install-a", userRow("u1"), kindRefresh, sealed); err == nil {
		t.Error("another key opened the envelope")
	}
	plain, _ := enc.Encrypt("secret-value")
	if _, err := unseal(enc, "install-a", userRow("u1"), kindRefresh, plain); err == nil {
		t.Error("a value without an envelope was accepted")
	}
}
