// Package portalhandoff verifies the signed assertion the client portal hands to a
// context when a portal user signs in to it. The wire format is described in
// the design notes.
package portalhandoff

import (
	"bytes"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"time"
)

const (
	Algorithm   = "EdDSA"
	TokenType   = "JWT"
	MaxLifetime = 60 * time.Second
	Leeway      = 30 * time.Second
	MaxTokenLen = 8192
)

// Claims is the assertion payload. Field order is the wire order.
type Claims struct {
	Issuer     string `json:"iss"`
	Audience   string `json:"aud"`
	Subject    string `json:"sub"`
	Email      string `json:"email"`
	GivenName  string `json:"given_name"`
	FamilyName string `json:"family_name"`
	Nonce      string `json:"nonce"`
	ID         string `json:"jti"`
	IssuedAt   int64  `json:"iat"`
	Expiry     int64  `json:"exp"`
	Owner      bool   `json:"owner"`
}

type header struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
	Typ string `json:"typ"`
}

// Error is a refused assertion. Signed is true when the signature verified and a claim check failed.
type Error struct {
	Code    string
	Signed  bool
	Subject string
}

func (e *Error) Error() string { return "portal hand-off assertion refused: " + e.Code }

// Is matches on Code, so errors.Is(err, ErrAudience) holds for any audience refusal.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Code == e.Code
}

var (
	ErrMalformed      = &Error{Code: "malformed"}
	ErrAlgorithm      = &Error{Code: "unsupported_algorithm"}
	ErrUnknownKey     = &Error{Code: "unknown_key"}
	ErrSignature      = &Error{Code: "bad_signature"}
	ErrIssuer         = &Error{Code: "wrong_issuer"}
	ErrAudience       = &Error{Code: "wrong_audience"}
	ErrNonce          = &Error{Code: "nonce_mismatch"}
	ErrExpired        = &Error{Code: "expired"}
	ErrIssuedInFuture = &Error{Code: "issued_in_future"}
	ErrLifetime       = &Error{Code: "lifetime_too_long"}
	ErrClaims         = &Error{Code: "invalid_claims"}
)

var (
	kidPattern     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	subjectPattern = regexp.MustCompile(`^contact:[A-Za-z0-9_-]{1,128}$`)
	jtiPattern     = regexp.MustCompile(`^[\x21-\x7e]{16,128}$`)
)

// ParsePublicKeys reads "kid=key,kid=key", each key the base64 of a raw 32-byte Ed25519 public key.
func ParsePublicKeys(s string) (map[string]ed25519.PublicKey, error) {
	keys := map[string]ed25519.PublicKey{}
	for _, entry := range strings.Split(s, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		kid, raw, ok := strings.Cut(entry, "=")
		kid, raw = strings.TrimSpace(kid), strings.TrimSpace(raw)
		if !ok || !kidPattern.MatchString(kid) {
			return nil, fmt.Errorf("key id %q must be 1 to 64 letters, digits, '.', '_' or '-', followed by '=' and the key", kid)
		}
		if _, dup := keys[kid]; dup {
			return nil, fmt.Errorf("key id %q is listed twice", kid)
		}
		key, err := decodeKey(raw)
		if err != nil {
			return nil, fmt.Errorf("key %q: %w", kid, err)
		}
		keys[kid] = key
	}
	if len(keys) == 0 {
		return nil, errors.New("no keys listed")
	}
	return keys, nil
}

func decodeKey(s string) (ed25519.PublicKey, error) {
	for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			if len(b) != ed25519.PublicKeySize {
				return nil, fmt.Errorf("decodes to %d bytes, want %d", len(b), ed25519.PublicKeySize)
			}
			return ed25519.PublicKey(b), nil
		}
	}
	return nil, errors.New("is not base64")
}

// Expect is what this context requires of an assertion.
type Expect struct {
	Audience string
	Nonce    string
}

// Verifier checks assertions against a pinned set of public keys and one issuer.
type Verifier struct {
	keys   map[string]ed25519.PublicKey
	issuer string
	now    func() time.Time
}

// NewVerifier returns nil when keys or issuer are missing, so a nil Verifier means the hand-off is off.
func NewVerifier(keys map[string]ed25519.PublicKey, issuer string) *Verifier {
	if len(keys) == 0 || issuer == "" {
		return nil
	}
	pinned := make(map[string]ed25519.PublicKey, len(keys))
	for kid, k := range keys {
		if len(k) == ed25519.PublicKeySize {
			pinned[kid] = append(ed25519.PublicKey(nil), k...)
		}
	}
	if len(pinned) == 0 {
		return nil
	}
	return &Verifier{keys: pinned, issuer: issuer, now: time.Now}
}

// WithClock replaces the clock, for tests.
func (v *Verifier) WithClock(now func() time.Time) *Verifier {
	v.now = now
	return v
}

// Issuer returns the issuer this verifier accepts.
func (v *Verifier) Issuer() string { return v.issuer }

// Verify checks the signature before reading any claim.
func (v *Verifier) Verify(token string, want Expect) (*Claims, error) {
	if v == nil {
		return nil, ErrUnknownKey
	}
	if len(token) == 0 || len(token) > MaxTokenLen {
		return nil, ErrMalformed
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, ErrMalformed
	}
	rawHeader, err := decodeSegment(parts[0])
	if err != nil {
		return nil, ErrMalformed
	}
	var h header
	if err := decodeStrict(rawHeader, &h); err != nil {
		return nil, ErrMalformed
	}
	if h.Alg != Algorithm {
		return nil, ErrAlgorithm
	}
	if h.Typ != "" && h.Typ != TokenType {
		return nil, ErrMalformed
	}
	key, ok := v.keys[h.Kid]
	if !ok {
		return nil, ErrUnknownKey
	}
	sig, err := decodeSegment(parts[2])
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil, ErrSignature
	}
	if !ed25519.Verify(key, []byte(parts[0]+"."+parts[1]), sig) {
		return nil, ErrSignature
	}

	rawClaims, err := decodeSegment(parts[1])
	if err != nil {
		return nil, signed(ErrMalformed, "")
	}
	var c Claims
	if err := json.Unmarshal(rawClaims, &c); err != nil {
		return nil, signed(ErrMalformed, "")
	}
	if err := v.check(&c, want); err != nil {
		return nil, err
	}
	return &c, nil
}

func (v *Verifier) check(c *Claims, want Expect) error {
	if c.Issuer != v.issuer {
		return signed(ErrIssuer, c.Subject)
	}
	if want.Audience == "" || c.Audience != want.Audience {
		return signed(ErrAudience, c.Subject)
	}
	if !subjectPattern.MatchString(c.Subject) || !jtiPattern.MatchString(c.ID) || !validEmail(c.Email) {
		return signed(ErrClaims, c.Subject)
	}
	if c.IssuedAt <= 0 || c.Expiry <= c.IssuedAt {
		return signed(ErrClaims, c.Subject)
	}
	if time.Duration(c.Expiry-c.IssuedAt)*time.Second > MaxLifetime {
		return signed(ErrLifetime, c.Subject)
	}
	now := v.now()
	if time.Unix(c.IssuedAt, 0).After(now.Add(Leeway)) {
		return signed(ErrIssuedInFuture, c.Subject)
	}
	if now.After(time.Unix(c.Expiry, 0).Add(Leeway)) {
		return signed(ErrExpired, c.Subject)
	}
	if want.Nonce == "" || subtle.ConstantTimeCompare([]byte(c.Nonce), []byte(want.Nonce)) != 1 {
		return signed(ErrNonce, c.Subject)
	}
	return nil
}

// ReplayWindow is how long a jti must stay consumed: until the assertion can no longer verify.
func (c *Claims) ReplayWindow(now time.Time) time.Duration {
	d := time.Unix(c.Expiry, 0).Add(Leeway).Sub(now)
	if d < time.Second {
		return time.Second
	}
	return d
}

func signed(base *Error, subject string) *Error {
	return &Error{Code: base.Code, Signed: true, Subject: subject}
}

func validEmail(s string) bool {
	if s == "" || len(s) > 254 || strings.TrimSpace(s) != s {
		return false
	}
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s && a.Name == ""
}

func decodeSegment(s string) ([]byte, error) {
	return base64.RawURLEncoding.Strict().DecodeString(s)
}

func decodeStrict(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() {
		return ErrMalformed
	}
	return nil
}

// Sign produces an assertion in the wire format. The issuer side is the client portal;
// this exists for tests and as the reference encoding.
func Sign(priv ed25519.PrivateKey, kid string, c Claims) (string, error) {
	h, err := compactJSON(header{Alg: Algorithm, Kid: kid, Typ: TokenType})
	if err != nil {
		return "", err
	}
	p, err := compactJSON(c)
	if err != nil {
		return "", err
	}
	input := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p)
	sig := ed25519.Sign(priv, []byte(input))
	return input + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func compactJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
