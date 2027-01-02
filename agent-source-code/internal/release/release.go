// Package release signs and verifies agent binaries and SCAP content with Ed25519.
package release

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Channel binds signatures to this product line, so a signature for another line never verifies here.
const Channel = "pro"

// Tracks separate release signatures from main-branch (edge) and pull request (preview) builds.
const (
	TrackRelease = "release"
	TrackEdge    = "edge"
	TrackPreview = "preview"
)

// Kind is what a signature covers.
type Kind string

// Signature kinds.
const (
	KindAgent Kind = "agent"
	KindSSG   Kind = "ssg"
)

const (
	agentHeader = "patchmon-agent-signature-v1"
	ssgHeader   = "patchmon-ssg-signature-v1"
	agentDomain = "patchmon-agent-release-v1\n"
	ssgDomain   = "patchmon-ssg-v1\n"
	// MaxSignatureBytes bounds a signature file.
	MaxSignatureBytes = 4 << 10
)

// productionKeyList holds the base64 Ed25519 release public keys; during a rotation it lists the old and the new key.
// sign-release.sh refuses any reference to it other than this declaration and copies made in this file.
var productionKeyList = []string{
	"v29Rs4TYmC9MJ9c+Av9G8lHcTp6ndhMmKAjdWoJGyww=",
}

// ProductionKeys returns a copy of the base64 release public keys compiled into this binary.
func ProductionKeys() []string {
	return append([]string(nil), productionKeyList...)
}

var (
	versionRe    = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)
	ssgVersionRe = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_\-]{0,63}$`)
	tokenRe      = regexp.MustCompile(`^[a-z0-9]+$`)
	shaRe        = regexp.MustCompile(`^[0-9a-f]{64}$`)
	ssgFileRe    = regexp.MustCompile(`^ssg-[a-z0-9]+-ds\.xml$`)
)

// Signature is a parsed signature file.
type Signature struct {
	Kind    Kind
	Channel string
	Track   string
	OS      string
	Arch    string
	File    string
	Version string
	SHA256  string
	Sig     []byte
}

// Message is the exact byte string that is signed.
func (s Signature) Message() []byte {
	if s.Kind == KindSSG {
		return []byte(ssgDomain + s.Channel + "\n" + s.Track + "\n" + s.File + "\n" + s.Version + "\n" + s.SHA256 + "\n")
	}
	return []byte(agentDomain + s.Channel + "\n" + s.Track + "\n" + s.OS + "/" + s.Arch + "\n" + s.Version + "\n" + s.SHA256 + "\n")
}

func (s Signature) validate() error {
	if !tokenRe.MatchString(s.Channel) {
		return errors.New("signature has an invalid channel")
	}
	if s.Track != TrackRelease && s.Track != TrackEdge && s.Track != TrackPreview {
		return errors.New("signature has an invalid track")
	}
	if !shaRe.MatchString(s.SHA256) {
		return errors.New("signature has an invalid sha256")
	}
	switch s.Kind {
	case KindAgent:
		if !tokenRe.MatchString(s.OS) || !tokenRe.MatchString(s.Arch) {
			return errors.New("signature has an invalid os or arch")
		}
		if !versionRe.MatchString(s.Version) {
			return errors.New("signature has an invalid version")
		}
	case KindSSG:
		if !ssgFileRe.MatchString(s.File) {
			return errors.New("signature has an invalid content file name")
		}
		if !ssgVersionRe.MatchString(s.Version) {
			return errors.New("signature has an invalid content version")
		}
	default:
		return errors.New("signature has an unknown kind")
	}
	return nil
}

func sign(seed []byte, s Signature) (Signature, error) {
	if len(seed) != ed25519.SeedSize {
		return Signature{}, fmt.Errorf("signing key must be a %d-byte Ed25519 seed", ed25519.SeedSize)
	}
	if err := s.validate(); err != nil {
		return Signature{}, err
	}
	s.Sig = ed25519.Sign(ed25519.NewKeyFromSeed(seed), s.Message())
	return s, nil
}

// Sign signs an agent binary's release fields for this channel and track.
func Sign(seed []byte, track, goos, goarch, version, sha256hex string) (Signature, error) {
	return sign(seed, Signature{Kind: KindAgent, Channel: Channel, Track: track, OS: goos, Arch: goarch, Version: version, SHA256: sha256hex})
}

// SignSSG signs a SCAP datastream for this channel and track.
func SignSSG(seed []byte, track, file, version, sha256hex string) (Signature, error) {
	return sign(seed, Signature{Kind: KindSSG, Channel: Channel, Track: track, File: file, Version: version, SHA256: sha256hex})
}

// Marshal renders the signature file.
func (s Signature) Marshal() []byte {
	sig := base64.StdEncoding.EncodeToString(s.Sig)
	if s.Kind == KindSSG {
		return fmt.Appendf(nil, "%s\nchannel: %s\ntrack: %s\nfile: %s\nversion: %s\nsha256: %s\nsignature: %s\n",
			ssgHeader, s.Channel, s.Track, s.File, s.Version, s.SHA256, sig)
	}
	return fmt.Appendf(nil, "%s\nchannel: %s\ntrack: %s\nos: %s\narch: %s\nversion: %s\nsha256: %s\nsignature: %s\n",
		agentHeader, s.Channel, s.Track, s.OS, s.Arch, s.Version, s.SHA256, sig)
}

// Parse reads a signature file. Every field must appear exactly once.
func Parse(data []byte) (Signature, error) {
	if len(data) > MaxSignatureBytes {
		return Signature{}, errors.New("signature file is too large")
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	if !sc.Scan() {
		return Signature{}, errors.New("not a PatchMon signature file")
	}
	var kind Kind
	var want []string
	switch strings.TrimSpace(sc.Text()) {
	case agentHeader:
		kind, want = KindAgent, []string{"channel", "track", "os", "arch", "version", "sha256", "signature"}
	case ssgHeader:
		kind, want = KindSSG, []string{"channel", "track", "file", "version", "sha256", "signature"}
	default:
		return Signature{}, errors.New("not a PatchMon signature file")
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
	for _, k := range want {
		if fields[k] == "" {
			return Signature{}, fmt.Errorf("signature field %q is missing", k)
		}
	}
	if len(fields) != len(want) {
		return Signature{}, errors.New("signature file has unknown fields")
	}
	raw, err := base64.StdEncoding.DecodeString(fields["signature"])
	if err != nil || len(raw) != ed25519.SignatureSize {
		return Signature{}, errors.New("signature is not a base64 Ed25519 signature")
	}
	s := Signature{Kind: kind, Channel: fields["channel"], Track: fields["track"], OS: fields["os"], Arch: fields["arch"], File: fields["file"],
		Version: fields["version"], SHA256: fields["sha256"], Sig: raw}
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

// EncodePublicKey renders a public key in base64, the form the key lists use.
func EncodePublicKey(k ed25519.PublicKey) string {
	return base64.StdEncoding.EncodeToString(k)
}

// Fingerprint is a short, stable identifier for a public key.
func Fingerprint(k ed25519.PublicKey) string {
	sum := sha256.Sum256(k)
	return "SHA256:" + hex.EncodeToString(sum[:])[:32]
}

func parseKeys(list []string) []ed25519.PublicKey {
	var keys []ed25519.PublicKey
	for _, k := range list {
		if pk, err := ParsePublicKey(k); err == nil {
			keys = append(keys, pk)
		}
	}
	return keys
}

// ProductionPublicKeys returns the parsed production keys.
func ProductionPublicKeys() []ed25519.PublicKey {
	return parseKeys(ProductionKeys())
}

// Trust is the set of keys a binary accepts, per track.
type Trust struct {
	Release []ed25519.PublicKey
	Edge    []ed25519.PublicKey
	Preview []ed25519.PublicKey
	Dev     []ed25519.PublicKey
	// Revoked holds base64 keys that never verify; MinVersion maps "track key" to the lowest agent version an endorsed key may sign.
	Revoked    map[string]bool
	MinVersion map[string]string
}

// Trusted returns the keys compiled into this binary: production keys for the release
// track, edge or preview keys only in edgekeys or previewkeys builds, and the development
// key only in a devkey build.
func Trusted() Trust {
	return Trust{Release: ProductionPublicKeys(), Edge: parseKeys(edgeKeys()), Preview: parseKeys(previewKeys()), Dev: parseKeys(devKeys())}
}

// Empty reports whether no key at all is trusted.
func (t Trust) Empty() bool {
	return len(t.Release) == 0 && len(t.Edge) == 0 && len(t.Preview) == 0 && len(t.Dev) == 0
}

func (t Trust) keysFor(track string) []ed25519.PublicKey {
	switch track {
	case TrackRelease:
		return append(append([]ed25519.PublicKey{}, t.Release...), t.Dev...)
	case TrackEdge:
		return append(append([]ed25519.PublicKey{}, t.Edge...), t.Dev...)
	case TrackPreview:
		return append(append([]ed25519.PublicKey{}, t.Preview...), t.Dev...)
	}
	return nil
}

// DevKeyBuild reports whether this binary was built with the devkey tag.
func DevKeyBuild() bool {
	return devKeyBuild
}

// EdgeKeysBuild reports whether this binary was built with the edgekeys tag.
func EdgeKeysBuild() bool {
	return edgeKeysBuild
}

// PreviewKeysBuild reports whether this binary was built with the previewkeys tag.
func PreviewKeysBuild() bool {
	return previewKeysBuild
}

// ErrNoTrustedKeys means the binary was built without any key for the signature's track.
var ErrNoTrustedKeys = errors.New("this agent build has no trusted signing key for this content, so it cannot verify it")

// Verify checks channel and track and the signature against the keys trusted for its track.
func (s Signature) Verify(t Trust) error {
	if s.Channel != Channel {
		return fmt.Errorf("signature is for the %q channel, this agent only accepts %q", s.Channel, Channel)
	}
	keys := t.keysFor(s.Track)
	if len(keys) == 0 {
		if s.Track != TrackRelease {
			return fmt.Errorf("signature is a %s (test build) signature, and this agent does not trust that track", s.Track)
		}
		return ErrNoTrustedKeys
	}
	msg := s.Message()
	for _, k := range keys {
		if !t.usable(s.Track, k, s) {
			continue
		}
		if ed25519.Verify(k, msg, s.Sig) {
			return nil
		}
	}
	for _, k := range keys {
		if t.Revoked[EncodePublicKey(k)] && ed25519.Verify(k, msg, s.Sig) {
			return fmt.Errorf("signature was made with revoked key %s", Fingerprint(k))
		}
	}
	return errors.New("signature does not verify against any trusted key")
}
