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
	if got.Kind != KindAgent || got.Version != "2.2.0" || got.SHA256 != sha || got.Channel != Channel {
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

func TestChannelMismatchIsRefused(t *testing.T) {
	seed, pub := testKey(t)
	oss, err := sign(seed, Signature{Kind: KindAgent, Channel: "oss", OS: "linux", Arch: "amd64", Version: "2.2.0", SHA256: strings.Repeat("0", 64)})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := Parse(oss.Marshal())
	if err != nil {
		t.Fatal(err)
	}
	if err := parsed.Verify([]ed25519.PublicKey{pub}); err == nil || !strings.Contains(err.Error(), "channel") {
		t.Fatalf("other channel accepted: %v", err)
	}
	relabelled := parsed
	relabelled.Channel = Channel
	if err := relabelled.Verify([]ed25519.PublicKey{pub}); err == nil {
		t.Fatal("a signature made for another channel verified once relabelled")
	}
}

func TestSSGAndAgentSignaturesAreNotInterchangeable(t *testing.T) {
	seed, pub := testKey(t)
	sha := strings.Repeat("1", 64)
	ssg, err := SignSSG(seed, "ssg-ubuntu2404-ds.xml", "0.1.79", sha)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := Parse(ssg.Marshal())
	if err != nil || parsed.Kind != KindSSG || parsed.File != "ssg-ubuntu2404-ds.xml" {
		t.Fatalf("%+v %v", parsed, err)
	}
	if err := parsed.Verify([]ed25519.PublicKey{pub}); err != nil {
		t.Fatal(err)
	}
	asAgent := Signature{Kind: KindAgent, Channel: Channel, OS: "linux", Arch: "amd64", Version: "0.1.79", SHA256: sha, Sig: parsed.Sig}
	if err := asAgent.Verify([]ed25519.PublicKey{pub}); err == nil {
		t.Fatal("an SSG signature verified as an agent signature")
	}
}

func TestParseRejectsMalformed(t *testing.T) {
	seed, _ := testKey(t)
	s, _ := Sign(seed, "linux", "arm64", "2.2.0", strings.Repeat("0", 64))
	good := string(s.Marshal())
	for name, in := range map[string]string{
		"no header":     strings.Replace(good, agentHeader, "nope", 1),
		"duplicate":     good + "version: 9.9.9\n",
		"unknown field": good + "extra: x\n",
		"no channel":    strings.Replace(good, "channel: pro\n", "", 1),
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

func TestProductionKeysAreTrusted(t *testing.T) {
	_, pub := testKey(t)
	prev := ProductionKeys
	t.Cleanup(func() { ProductionKeys = prev })
	ProductionKeys = []string{EncodePublicKey(pub), "not a key"}
	if len(TrustedKeys()) < 1 || len(ProductionPublicKeys()) != 1 {
		t.Fatal("production key not trusted")
	}
	if Fingerprint(pub) == "" {
		t.Fatal("empty fingerprint")
	}
}
