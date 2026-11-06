// Package release signs and verifies agent release binaries with Ed25519.
package release

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	header        = "patchmon-agent-signature-v1"
	messagePrefix = "patchmon-agent-release-v1\n"
	// MaxSignatureBytes bounds a signature file.
	MaxSignatureBytes = 4 << 10
)

// ProductionKey is the base64 Ed25519 public key that signs PatchMon releases. Empty until generated.
const ProductionKey = ""

// extraTrustedKey is set at link time for development and e2e builds:
// -ldflags "-X patchmon-agent/internal/release.extraTrustedKey=<base64>".
var extraTrustedKey string

var (
	versionRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)
	tokenRe   = regexp.MustCompile(`^[a-z0-9]+$`)
	shaRe     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Signature is a parsed signature file.
type Signature struct {
	OS      string
	Arch    string
	Version string
	SHA256  string
	Sig     []byte
}

// Message is the exact byte string that is signed.
func Message(goos, goarch, version, sha256hex string) []byte {
	return []byte(messagePrefix + goos + "/" + goarch + "\n" + version + "\n" + sha256hex + "\n")
}

func (s Signature) validate() error {
	switch {
	case !tokenRe.MatchString(s.OS) || !tokenRe.MatchString(s.Arch):
		return errors.New("signature has an invalid os or arch")
	case !versionRe.MatchString(s.Version):
		return errors.New("signature has an invalid version")
	case !shaRe.MatchString(s.SHA256):
		return errors.New("signature has an invalid sha256")
	}
	return nil
}

// Sign signs the release fields with the seed-derived private key.
func Sign(seed []byte, goos, goarch, version, sha256hex string) (Signature, error) {
	if len(seed) != ed25519.SeedSize {
		return Signature{}, fmt.Errorf("signing key must be a %d-byte Ed25519 seed", ed25519.SeedSize)
	}
	s := Signature{OS: goos, Arch: goarch, Version: version, SHA256: sha256hex}
	if err := s.validate(); err != nil {
		return Signature{}, err
	}
	s.Sig = ed25519.Sign(ed25519.NewKeyFromSeed(seed), Message(goos, goarch, version, sha256hex))
	return s, nil
}

// Marshal renders the signature file.
func (s Signature) Marshal() []byte {
	return fmt.Appendf(nil, "%s\nos: %s\narch: %s\nversion: %s\nsha256: %s\nsignature: %s\n",
		header, s.OS, s.Arch, s.Version, s.SHA256, base64.StdEncoding.EncodeToString(s.Sig))
}

// Parse reads a signature file. Every field must appear exactly once.
func Parse(data []byte) (Signature, error) {
	if len(data) > MaxSignatureBytes {
		return Signature{}, errors.New("signature file is too large")
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	if !sc.Scan() || strings.TrimSpace(sc.Text()) != header {
		return Signature{}, errors.New("not a PatchMon agent signature file")
	}
	fields := map[string]string{}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok {
			return Signature{}, fmt.Errorf("malformed signature line %q", line)
		}
		if _, dup := fields[k]; dup {
			return Signature{}, fmt.Errorf("duplicate signature field %q", k)
		}
		fields[k] = v
	}
	for _, k := range []string{"os", "arch", "version", "sha256", "signature"} {
		if fields[k] == "" {
			return Signature{}, fmt.Errorf("signature field %q is missing", k)
		}
	}
	if len(fields) != 5 {
		return Signature{}, errors.New("signature file has unknown fields")
	}
	raw, err := base64.StdEncoding.DecodeString(fields["signature"])
	if err != nil || len(raw) != ed25519.SignatureSize {
		return Signature{}, errors.New("signature is not a base64 Ed25519 signature")
	}
	s := Signature{OS: fields["os"], Arch: fields["arch"], Version: fields["version"], SHA256: fields["sha256"], Sig: raw}
	return s, s.validate()
}

// ParsePublicKey decodes a base64 Ed25519 public key.
func ParsePublicKey(b64 string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("not a base64 Ed25519 public key")
	}
	return ed25519.PublicKey(raw), nil
}

// TrustedKeys returns the public keys compiled into this binary.
func TrustedKeys() []ed25519.PublicKey {
	var keys []ed25519.PublicKey
	for _, k := range []string{ProductionKey, extraTrustedKey} {
		if strings.TrimSpace(k) == "" {
			continue
		}
		if pk, err := ParsePublicKey(k); err == nil {
			keys = append(keys, pk)
		}
	}
	return keys
}

// ErrNoTrustedKeys means the binary was built without any release key.
var ErrNoTrustedKeys = errors.New("this agent build has no trusted release signing key, so it cannot verify updates")

// Verify checks the signature against keys.
func (s Signature) Verify(keys []ed25519.PublicKey) error {
	if len(keys) == 0 {
		return ErrNoTrustedKeys
	}
	msg := Message(s.OS, s.Arch, s.Version, s.SHA256)
	for _, k := range keys {
		if ed25519.Verify(k, msg, s.Sig) {
			return nil
		}
	}
	return errors.New("release signature does not verify against any trusted key")
}

// EncodePublicKey renders a public key in the form TrustedKeys accepts.
func EncodePublicKey(k ed25519.PublicKey) string {
	return base64.StdEncoding.EncodeToString(k)
}
