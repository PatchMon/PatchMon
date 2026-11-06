package release

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
)

func testKey(t *testing.T) ([]byte, ed25519.PublicKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return priv.Seed(), pub
}

func TestSignParseVerify(t *testing.T) {
	seed, pub := testKey(t)
	sha := strings.Repeat("ab", 32)
	s, err := Sign(seed, "linux", "amd64", "2.2.0", sha)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(s.Marshal())
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != "2.2.0" || got.SHA256 != sha || got.OS != "linux" || got.Arch != "amd64" {
		t.Fatalf("%+v", got)
	}
	if err := got.Verify([]ed25519.PublicKey{pub}); err != nil {
		t.Fatal(err)
	}
	_, other := testKey(t)
	if err := got.Verify([]ed25519.PublicKey{other}); err == nil {
		t.Fatal("verified with the wrong key")
	}
	if err := got.Verify(nil); err != ErrNoTrustedKeys {
		t.Fatalf("no keys: %v", err)
	}
	tampered := got
	tampered.Version = "2.2.1"
	if err := tampered.Verify([]ed25519.PublicKey{pub}); err == nil {
		t.Fatal("verified a changed version")
	}
}

func TestParseRejectsMalformed(t *testing.T) {
	seed, _ := testKey(t)
	s, _ := Sign(seed, "linux", "arm64", "2.2.0", strings.Repeat("0", 64))
	good := string(s.Marshal())
	for name, in := range map[string]string{
		"no header":     strings.Replace(good, header, "nope", 1),
		"duplicate":     good + "version: 9.9.9\n",
		"unknown field": good + "extra: x\n",
		"bad version":   strings.Replace(good, "version: 2.2.0", "version: 2.2", 1),
		"bad sha":       strings.Replace(good, strings.Repeat("0", 64), "zz", 1),
		"bad sig":       strings.Replace(good, "signature: ", "signature: !!", 1),
		"too large":     good + strings.Repeat("#", MaxSignatureBytes),
	} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := Sign([]byte("short"), "linux", "amd64", "2.2.0", strings.Repeat("0", 64)); err == nil {
		t.Fatal("short seed accepted")
	}
}

func TestTrustedKeysUsesLinkTimeKey(t *testing.T) {
	_, pub := testKey(t)
	prev := extraTrustedKey
	t.Cleanup(func() { extraTrustedKey = prev })
	extraTrustedKey = ""
	if ProductionKey == "" && len(TrustedKeys()) != 0 {
		t.Fatal("keys without any configured")
	}
	extraTrustedKey = EncodePublicKey(pub)
	if len(TrustedKeys()) == 0 {
		t.Fatal("link-time key ignored")
	}
}
