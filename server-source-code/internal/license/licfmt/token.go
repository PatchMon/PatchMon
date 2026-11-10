package licfmt

import (
	"crypto/ed25519"
	"encoding/base64"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Prefix is the format tag and first token part.
const Prefix = "pmlic1"

// MaxTokenLen is the maximum token length in bytes, excluding a trailing newline.
const MaxTokenLen = 8192

var (
	reKid = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{2,31}$`)
	b64   = base64.RawURLEncoding.Strict()
)

// ValidKid reports whether s is a syntactically valid key ID.
func ValidKid(s string) bool { return reKid.MatchString(s) }

// B64Encode encodes b as base64url without padding.
func B64Encode(b []byte) string { return b64.EncodeToString(b) }

// B64Decode strictly decodes base64url without padding.
func B64Decode(s string) ([]byte, error) {
	if strings.ContainsAny(s, "=\r\n\t ") {
		return nil, fail(CodeMalformed, "invalid base64url")
	}
	out, err := b64.DecodeString(s)
	if err != nil {
		return nil, fail(CodeMalformed, "invalid base64url")
	}
	return out, nil
}

// SigningInput returns "pmlic1.<kid>.<b64url(payload)>".
func SigningInput(kid string, payload []byte) (string, error) {
	if !ValidKid(kid) {
		return "", fail(CodeMalformed, "invalid kid")
	}
	return Prefix + "." + kid + "." + B64Encode(payload), nil
}

// AssembleToken appends the encoded signature to a signing input.
func AssembleToken(signingInput string, sig []byte) string {
	return signingInput + "." + B64Encode(sig)
}

// ParseSigningInput splits a signing input and strictly decodes its payload without parsing the JSON.
func ParseSigningInput(s string) (kid string, payload []byte, err error) {
	parts := strings.Split(s, ".")
	if len(parts) != 3 || parts[0] != Prefix || len(s) > MaxTokenLen {
		return "", nil, fail(CodeMalformed, "invalid signing input")
	}
	if !ValidKid(parts[1]) {
		return "", nil, fail(CodeMalformed, "invalid kid")
	}
	payload, err = B64Decode(parts[2])
	if err != nil {
		return "", nil, err
	}
	return parts[1], payload, nil
}

// Parts are the dot-separated parts of a token.
type Parts struct {
	Kid          string
	PayloadB64   string
	SigB64       string
	SigningInput string
}

// TrimFile removes the single optional trailing "\n" a licence file may carry.
func TrimFile(s string) string {
	return strings.TrimSuffix(s, "\n")
}

// SplitToken applies step 1 and the syntactic part of step 2 of 6.5.
func SplitToken(token string) (Parts, error) {
	token = TrimFile(token)
	if len(token) > MaxTokenLen {
		return Parts{}, fail(CodeMalformed, "token exceeds 8192 bytes")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 4 || parts[0] != Prefix {
		return Parts{}, fail(CodeMalformed, "token must have 4 parts starting with pmlic1")
	}
	if !ValidKid(parts[1]) {
		return Parts{}, fail(CodeMalformed, "invalid kid")
	}
	return Parts{
		Kid:          parts[1],
		PayloadB64:   parts[2],
		SigB64:       parts[3],
		SigningInput: parts[0] + "." + parts[1] + "." + parts[2],
	}, nil
}

// Class is a key class compiled into PatchMon with each trusted key.
type Class string

// Key classes from design doc section 6.4.
const (
	ClassOnline  Class = "online"
	ClassOffline Class = "offline"
	ClassDev     Class = "dev"
)

// Class validity caps.
const (
	OnlineMaxValidity  = 31 * 24 * time.Hour
	OfflineMaxValidity = 370 * 24 * time.Hour
	OnlineMaxLead      = 24 * time.Hour
)

// MaxValidity returns the maximum expires minus not_before for the class.
func (c Class) MaxValidity() (time.Duration, bool) {
	switch c {
	case ClassOnline:
		return OnlineMaxValidity, true
	case ClassOffline, ClassDev:
		return OfflineMaxValidity, true
	}
	return 0, false
}

// Key is one trusted public key.
type Key struct {
	Kid       string
	Class     Class
	PublicKey ed25519.PublicKey
}

// Keyring is a set of trusted keys indexed by kid.
type Keyring map[string]Key

// NewKeyring validates keys and indexes them by kid.
func NewKeyring(keys ...Key) (Keyring, error) {
	kr := make(Keyring, len(keys))
	for _, k := range keys {
		if !ValidKid(k.Kid) {
			return nil, fail(CodeMalformed, "invalid kid "+k.Kid)
		}
		if _, ok := k.Class.MaxValidity(); !ok {
			return nil, fail(CodeMalformed, "invalid class for "+k.Kid)
		}
		if len(k.PublicKey) != ed25519.PublicKeySize {
			return nil, fail(CodeMalformed, "invalid public key for "+k.Kid)
		}
		if _, dup := kr[k.Kid]; dup {
			return nil, fail(CodeMalformed, "duplicate kid "+k.Kid)
		}
		kr[k.Kid] = k
	}
	return kr, nil
}

// Options are the install-specific inputs to [Verify].
type Options struct {
	InstallID    string
	Now          time.Time
	HighWater    time.Time
	KnownModules []string
	KnownLimits  []string
}

// Result describes an accepted document.
type Result struct {
	Payload   *Payload
	Kid       string
	Class     Class
	InGrace   bool
	GraceEnds time.Time
	Modules   []string
	Limits    map[string]int
}

// Verify applies design doc 6.5 steps 1 to 10; Now is raised to HighWater, and nil KnownModules or KnownLimits keeps every entry.
func Verify(token string, keys Keyring, opts Options) (*Result, error) {
	parts, err := SplitToken(token)
	if err != nil {
		return nil, err
	}
	key, ok := keys[parts.Kid]
	if !ok {
		return nil, fail(CodeUnknownKid, "kid "+parts.Kid+" is not trusted by this build")
	}
	sig, err := B64Decode(parts.SigB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil, fail(CodeMalformed, "invalid signature encoding")
	}
	if !ed25519.Verify(key.PublicKey, []byte(parts.SigningInput), sig) {
		return nil, fail(CodeBadSignature, "signature does not verify")
	}
	raw, err := B64Decode(parts.PayloadB64)
	if err != nil {
		return nil, err
	}
	p, err := ParsePayload(raw)
	if err != nil {
		return nil, err
	}
	if err := CheckClass(p, key.Class); err != nil {
		return nil, err
	}
	if p.InstallID != opts.InstallID {
		return nil, fail(CodeWrongInstall, "install_id does not match this install")
	}
	now := opts.Now
	if now.Before(opts.HighWater) {
		now = opts.HighWater
	}
	if now.Before(p.NotBefore) {
		return nil, fail(CodeNotYetValid, "document is not valid yet")
	}
	graceEnds := p.Expires.Add(time.Duration(p.GraceDays) * 24 * time.Hour)
	if now.After(graceEnds) {
		return nil, fail(CodeExpired, "document and grace period have ended")
	}
	res := &Result{
		Payload:   p,
		Kid:       key.Kid,
		Class:     key.Class,
		InGrace:   now.After(p.Expires),
		GraceEnds: graceEnds,
		Modules:   p.Modules,
		Limits:    p.Limits,
	}
	if opts.KnownModules != nil {
		known := make(map[string]bool, len(opts.KnownModules))
		for _, m := range opts.KnownModules {
			known[m] = true
		}
		res.Modules = []string{}
		for _, m := range p.Modules {
			if known[m] {
				res.Modules = append(res.Modules, m)
			}
		}
	}
	if opts.KnownLimits != nil {
		res.Limits = map[string]int{}
		for k, v := range p.Limits {
			if slices.Contains(opts.KnownLimits, k) {
				res.Limits[k] = v
			}
		}
	}
	return res, nil
}

// Sign builds a token by signing the canonical encoding of p with priv.
func Sign(kid string, p *Payload, priv ed25519.PrivateKey) (string, error) {
	enc, err := Encode(p)
	if err != nil {
		return "", err
	}
	in, err := SigningInput(kid, enc)
	if err != nil {
		return "", err
	}
	return AssembleToken(in, ed25519.Sign(priv, []byte(in))), nil
}
