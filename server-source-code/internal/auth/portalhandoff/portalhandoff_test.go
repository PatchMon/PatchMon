package portalhandoff

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite testdata/golden_assertion.json")

const goldenPath = "testdata/golden_assertion.json"

type golden struct {
	Note          string `json:"note"`
	SeedHex       string `json:"seed_hex"`
	PublicKey     string `json:"public_key_base64url"`
	Kid           string `json:"kid"`
	Issuer        string `json:"issuer"`
	Audience      string `json:"audience"`
	Nonce         string `json:"nonce"`
	HeaderJSON    string `json:"header_json"`
	ClaimsJSON    string `json:"claims_json"`
	Token         string `json:"token"`
	VerifyAtUnix  int64  `json:"verify_at_unix"`
	PublicKeysEnv string `json:"portal_handoff_public_keys"`
}

func goldenSeed() []byte {
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = byte(i)
	}
	return seed
}

func goldenClaims() Claims {
	return Claims{
		Issuer:     "https://portal.example.test",
		Audience:   "golden-ctx",
		Subject:    "contact:42",
		Email:      "ada@example.test",
		GivenName:  "Ada",
		FamilyName: "Lovelace",
		Nonce:      "c3RhdGUtdmFsdWUtZnJvbS10aGUtY29udGV4dC0wMDE",
		ID:         "0f8e2c4a9b7d4e1f8a3c5b6d7e8f9a0b",
		IssuedAt:   1797379200,
		Expiry:     1797379260,
		Owner:      false,
	}
}

func TestGoldenVector(t *testing.T) {
	priv := ed25519.NewKeyFromSeed(goldenSeed())
	pub := priv.Public().(ed25519.PublicKey)
	c := goldenClaims()
	token, err := Sign(priv, "golden-1", c)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(token, ".")
	hdr, _ := base64.RawURLEncoding.DecodeString(parts[0])
	cl, _ := base64.RawURLEncoding.DecodeString(parts[1])
	pubB64 := base64.RawURLEncoding.EncodeToString(pub)
	want := golden{
		Note:          "Test-only key derived from the seed 00..1f. Never use it outside tests.",
		SeedHex:       hex.EncodeToString(goldenSeed()),
		PublicKey:     pubB64,
		Kid:           "golden-1",
		Issuer:        c.Issuer,
		Audience:      c.Audience,
		Nonce:         c.Nonce,
		HeaderJSON:    string(hdr),
		ClaimsJSON:    string(cl),
		Token:         token,
		VerifyAtUnix:  c.IssuedAt + 10,
		PublicKeysEnv: "golden-1=" + pubB64,
	}
	if *update {
		b, _ := json.MarshalIndent(want, "", "  ")
		if err := os.WriteFile(goldenPath, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(filepath.Clean(goldenPath))
	if err != nil {
		t.Fatal(err)
	}
	var got golden
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("golden vector changed; the portal side depends on these bytes.\n got %+v\nwant %+v", got, want)
	}
	if got.HeaderJSON != `{"alg":"EdDSA","kid":"golden-1","typ":"JWT"}` {
		t.Fatalf("header bytes: %s", got.HeaderJSON)
	}

	keys, err := ParsePublicKeys(got.PublicKeysEnv)
	if err != nil {
		t.Fatal(err)
	}
	v := NewVerifier(keys, got.Issuer).WithClock(func() time.Time { return time.Unix(got.VerifyAtUnix, 0) })
	claims, err := v.Verify(got.Token, Expect{Audience: got.Audience, Nonce: got.Nonce})
	if err != nil {
		t.Fatal(err)
	}
	if *claims != c {
		t.Fatalf("claims %+v", claims)
	}
}

type fixture struct {
	priv ed25519.PrivateKey
	v    *Verifier
	now  time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1797379230, 0)
	v := NewVerifier(map[string]ed25519.PublicKey{"k1": pub}, "https://portal.example.test").WithClock(func() time.Time { return now })
	return &fixture{priv: priv, v: v, now: now}
}

func (f *fixture) claims() Claims {
	c := goldenClaims()
	c.IssuedAt = f.now.Unix() - 5
	c.Expiry = c.IssuedAt + 60
	return c
}

func (f *fixture) sign(t *testing.T, kid string, c Claims) string {
	t.Helper()
	tok, err := Sign(f.priv, kid, c)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func (f *fixture) expect() Expect {
	c := goldenClaims()
	return Expect{Audience: c.Audience, Nonce: c.Nonce}
}

func segment(v any) string {
	b, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(b)
}

func TestVerifyRefuses(t *testing.T) {
	f := newFixture(t)
	good := f.claims()
	if _, err := f.v.Verify(f.sign(t, "k1", good), f.expect()); err != nil {
		t.Fatalf("control: %v", err)
	}
	_, otherPriv, _ := ed25519.GenerateKey(nil)

	resign := func(hdr map[string]any, c Claims) string {
		input := segment(hdr) + "." + segment(c)
		return input + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(f.priv, []byte(input)))
	}
	with := func(mut func(*Claims)) string {
		c := f.claims()
		mut(&c)
		return f.sign(t, "k1", c)
	}

	cases := []struct {
		name   string
		token  string
		expect Expect
		want   *Error
		signed bool
	}{
		{"wrong alg", resign(map[string]any{"alg": "HS256", "kid": "k1", "typ": "JWT"}, good), f.expect(), ErrAlgorithm, false},
		{"alg none", strings.Join([]string{segment(map[string]any{"alg": "none", "kid": "k1"}), segment(good), ""}, "."), f.expect(), ErrAlgorithm, false},
		{"wrong kid", f.sign(t, "k2", good), f.expect(), ErrUnknownKey, false},
		{"missing kid", resign(map[string]any{"alg": "EdDSA", "typ": "JWT"}, good), f.expect(), ErrUnknownKey, false},
		{"extra header parameter", resign(map[string]any{"alg": "EdDSA", "kid": "k1", "jku": "https://evil.test"}, good), f.expect(), ErrMalformed, false},
		{"wrong typ", resign(map[string]any{"alg": "EdDSA", "kid": "k1", "typ": "at+jwt"}, good), f.expect(), ErrMalformed, false},
		{"signed by another key", func() string {
			tok, _ := Sign(otherPriv, "k1", good)
			return tok
		}(), f.expect(), ErrSignature, false},
		{"claims swapped after signing", func() string {
			p := strings.Split(f.sign(t, "k1", good), ".")
			evil := good
			evil.Email = "mallory@example.test"
			return p[0] + "." + segment(evil) + "." + p[2]
		}(), f.expect(), ErrSignature, false},
		{"padded segment", f.sign(t, "k1", good) + "=", f.expect(), ErrSignature, false},
		{"two segments", strings.Join(strings.Split(f.sign(t, "k1", good), ".")[:2], "."), f.expect(), ErrMalformed, false},
		{"too long", strings.Repeat("a", MaxTokenLen+1), f.expect(), ErrMalformed, false},
		{"wrong issuer", with(func(c *Claims) { c.Issuer = "https://portal.evil.test" }), f.expect(), ErrIssuer, true},
		{"wrong aud", f.sign(t, "k1", good), Expect{Audience: "other-ctx", Nonce: good.Nonce}, ErrAudience, true},
		{"empty expected aud", f.sign(t, "k1", good), Expect{Audience: "", Nonce: good.Nonce}, ErrAudience, true},
		{"expired", with(func(c *Claims) { c.IssuedAt = f.now.Unix() - 200; c.Expiry = c.IssuedAt + 60 }), f.expect(), ErrExpired, true},
		{"issued in the future", with(func(c *Claims) { c.IssuedAt = f.now.Unix() + 120; c.Expiry = c.IssuedAt + 60 }), f.expect(), ErrIssuedInFuture, true},
		{"lifetime over 60s", with(func(c *Claims) { c.Expiry = c.IssuedAt + 61 }), f.expect(), ErrLifetime, true},
		{"exp before iat", with(func(c *Claims) { c.Expiry = c.IssuedAt }), f.expect(), ErrClaims, true},
		{"nonce mismatch", f.sign(t, "k1", good), Expect{Audience: good.Audience, Nonce: "another-state-value-000000000000000000000000"}, ErrNonce, true},
		{"empty expected nonce", with(func(c *Claims) { c.Nonce = "" }), Expect{Audience: good.Audience}, ErrNonce, true},
		{"subject not a contact", with(func(c *Claims) { c.Subject = "user:42" }), f.expect(), ErrClaims, true},
		{"short jti", with(func(c *Claims) { c.ID = "abc" }), f.expect(), ErrClaims, true},
		{"display-name email", with(func(c *Claims) { c.Email = "Ada <ada@example.test>" }), f.expect(), ErrClaims, true},
		{"no email", with(func(c *Claims) { c.Email = "" }), f.expect(), ErrClaims, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := f.v.Verify(tc.token, tc.expect)
			if got != nil || !errors.Is(err, tc.want) {
				t.Fatalf("got %+v, %v; want %v", got, err, tc.want)
			}
			var e *Error
			if !errors.As(err, &e) || e.Signed != tc.signed {
				t.Fatalf("signed=%v, want %v", e != nil && e.Signed, tc.signed)
			}
			if tc.signed && e.Subject != good.Subject && tc.name != "subject not a contact" {
				t.Fatalf("subject %q", e.Subject)
			}
		})
	}
}

func TestAudienceArrayIsRefused(t *testing.T) {
	f := newFixture(t)
	c := f.claims()
	m := map[string]any{"iss": c.Issuer, "aud": []string{c.Audience}, "sub": c.Subject, "email": c.Email, "nonce": c.Nonce,
		"jti": c.ID, "iat": c.IssuedAt, "exp": c.Expiry}
	input := segment(map[string]any{"alg": "EdDSA", "kid": "k1"}) + "." + segment(m)
	tok := input + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(f.priv, []byte(input)))
	if _, err := f.v.Verify(tok, f.expect()); !errors.Is(err, ErrMalformed) {
		t.Fatalf("err %v", err)
	}
}

func TestLeewayEdges(t *testing.T) {
	f := newFixture(t)
	c := f.claims()
	c.IssuedAt = f.now.Unix() - 60 - int64(Leeway/time.Second)
	c.Expiry = c.IssuedAt + 60
	if _, err := f.v.Verify(f.sign(t, "k1", c), f.expect()); err != nil {
		t.Fatalf("at exp+leeway: %v", err)
	}
	c.IssuedAt--
	c.Expiry--
	if _, err := f.v.Verify(f.sign(t, "k1", c), f.expect()); !errors.Is(err, ErrExpired) {
		t.Fatalf("one second past exp+leeway: %v", err)
	}
	if w := c.ReplayWindow(f.now); w != time.Second {
		t.Fatalf("replay window floor %v", w)
	}
}

func TestNilVerifierRefuses(t *testing.T) {
	if NewVerifier(nil, "iss") != nil || NewVerifier(map[string]ed25519.PublicKey{"k": make([]byte, 32)}, "") != nil {
		t.Fatal("verifier built without keys or issuer")
	}
	var v *Verifier
	if _, err := v.Verify("a.b.c", Expect{Audience: "x", Nonce: "y"}); err == nil {
		t.Fatal("nil verifier accepted")
	}
}

func TestParsePublicKeys(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(nil)
	url := base64.RawURLEncoding.EncodeToString(pub)
	std := base64.StdEncoding.EncodeToString(pub)
	keys, err := ParsePublicKeys(" a=" + url + " , b.2=" + std + ",")
	if err != nil || len(keys) != 2 || !keys["a"].Equal(pub) || !keys["b.2"].Equal(pub) {
		t.Fatalf("keys %v err %v", keys, err)
	}
	for _, bad := range []string{
		"",
		",",
		url,
		"a=" + url + ",a=" + url,
		"a b=" + url,
		"a=" + base64.StdEncoding.EncodeToString(make([]byte, 31)),
		"a=not base64!",
	} {
		if _, err := ParsePublicKeys(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestVerifyAcceptsTheEmailBoundContactSubject(t *testing.T) {
	f := newFixture(t)
	c := f.claims()
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(c.Email))))
	c.Subject = "contact:42-" + base64.RawURLEncoding.EncodeToString(sum[:])[:22]
	got, err := f.v.Verify(f.sign(t, "k1", c), f.expect())
	if err != nil || got.Subject != c.Subject {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestLifetimeDoesNotWrapAround(t *testing.T) {
	f := newFixture(t)
	c := f.claims()
	c.Expiry = c.IssuedAt + 9223372037
	if _, err := f.v.Verify(f.sign(t, "k1", c), f.expect()); !errors.Is(err, ErrLifetime) {
		t.Fatalf("exp-iat=%d: %v", c.Expiry-c.IssuedAt, err)
	}
}

func TestPeekNonce(t *testing.T) {
	f := newFixture(t)
	good := f.sign(t, "k1", f.claims())
	for name, tc := range map[string]struct{ token, want string }{
		"a signed token":   {good, f.claims().Nonce},
		"no token":         {"", ""},
		"two parts":        {"a.b", ""},
		"not base64":       {"a.*.c", ""},
		"not JSON":         {"a." + base64.RawURLEncoding.EncodeToString([]byte("{")) + ".c", ""},
		"a nonce number":   {"a." + segment(map[string]any{"nonce": 1}) + ".c", ""},
		"no nonce":         {"a." + segment(map[string]any{"sub": "x"}) + ".c", ""},
		"longer than sent": {"a." + segment(map[string]any{"nonce": strings.Repeat("n", MaxTokenLen)}) + ".c", ""},
	} {
		if got := PeekNonce(tc.token); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}
