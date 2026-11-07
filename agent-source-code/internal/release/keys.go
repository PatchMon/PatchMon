package release

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"patchmon-agent/internal/pkgversion"
)

// RootKeys lists the base64 Ed25519 root public keys. Root keys sign key bundles only,
// never binaries or SCAP content. During a root rotation a release lists the old and the new key.
var RootKeys = []string{}

const (
	bundleHeader = "patchmon-keys-v1"
	bundleDomain = bundleHeader + "\n" + Channel + "\n"
	// MaxBundleBytes bounds a key bundle.
	MaxBundleBytes = 16 << 10
	maxStatements  = 64
)

// Statement operations.
const (
	OpEndorse = "endorse"
	OpRevoke  = "revoke"
)

// Statement endorses a signing key for a track, or revokes a key for good.
type Statement struct {
	Op         string
	Track      string
	Key        string
	MinVersion string
}

// Bundle is a root-signed list of key statements.
type Bundle struct {
	Serial     uint64
	Issued     time.Time
	Statements []Statement
	Sig        []byte
}

// ErrStaleBundle means the bundle's serial is not newer than the one already accepted.
var ErrStaleBundle = errors.New("key bundle is not newer than the one already accepted")

// RootPublicKeys returns the root keys compiled into this binary, plus the development root key in a devkey build.
func RootPublicKeys() []ed25519.PublicKey {
	return parseKeys(append(append([]string{}, RootKeys...), devRootKeys()...))
}

func (b Bundle) body() []byte {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "serial: %d\nissued: %s\n", b.Serial, b.Issued.UTC().Format(time.RFC3339))
	for _, s := range b.Statements {
		switch s.Op {
		case OpEndorse:
			fmt.Fprintf(&buf, "endorse %s %s", s.Track, s.Key)
			if s.MinVersion != "" {
				fmt.Fprintf(&buf, " %s", s.MinVersion)
			}
			buf.WriteByte('\n')
		case OpRevoke:
			fmt.Fprintf(&buf, "revoke %s\n", s.Key)
		}
	}
	return buf.Bytes()
}

// Message is the byte string the root key signs.
func (b Bundle) Message() []byte {
	return append([]byte(bundleDomain), b.body()...)
}

// Marshal renders the bundle in its canonical file form.
func (b Bundle) Marshal() []byte {
	out := []byte(bundleHeader + "\n")
	out = append(out, b.body()...)
	return append(out, []byte("signature: "+base64.StdEncoding.EncodeToString(b.Sig)+"\n")...)
}

func (b Bundle) validate() error {
	if b.Serial == 0 {
		return errors.New("key bundle serial must be at least 1")
	}
	if len(b.Statements) > maxStatements {
		return fmt.Errorf("key bundle has more than %d statements", maxStatements)
	}
	roots := map[string]bool{}
	for _, k := range RootPublicKeys() {
		roots[EncodePublicKey(k)] = true
	}
	seen := map[string]bool{}
	for _, s := range b.Statements {
		if _, err := ParsePublicKey(s.Key); err != nil || EncodePublicKey(mustKey(s.Key)) != s.Key {
			return fmt.Errorf("key bundle statement has an invalid key %q", s.Key)
		}
		if seen[s.Key] {
			return fmt.Errorf("key bundle mentions %s more than once", s.Key)
		}
		seen[s.Key] = true
		if roots[s.Key] {
			return errors.New("key bundle may not endorse or revoke a root key")
		}
		switch s.Op {
		case OpEndorse:
			if s.Track != TrackRelease && s.Track != TrackEdge && s.Track != TrackPreview {
				return fmt.Errorf("key bundle endorses an unknown track %q", s.Track)
			}
			if s.MinVersion != "" && !versionRe.MatchString(s.MinVersion) {
				return fmt.Errorf("key bundle has an invalid minimum version %q", s.MinVersion)
			}
		case OpRevoke:
			if s.Track != "" || s.MinVersion != "" {
				return errors.New("a revoke statement takes only a key")
			}
		default:
			return fmt.Errorf("key bundle has an unknown statement %q", s.Op)
		}
	}
	return nil
}

func mustKey(s string) ed25519.PublicKey {
	k, _ := ParsePublicKey(s)
	return k
}

// ParseBundle reads a key bundle. It must be in canonical form; any other line is refused.
func ParseBundle(data []byte) (Bundle, error) {
	if len(data) > MaxBundleBytes {
		return Bundle{}, errors.New("key bundle is too large")
	}
	if !bytes.HasSuffix(data, []byte("\n")) {
		return Bundle{}, errors.New("key bundle must end with a newline")
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(lines) < 4 || lines[0] != bundleHeader {
		return Bundle{}, errors.New("not a PatchMon key bundle")
	}
	var b Bundle
	serial, ok := strings.CutPrefix(lines[1], "serial: ")
	n, err := strconv.ParseUint(serial, 10, 64)
	if !ok || err != nil || strconv.FormatUint(n, 10) != serial {
		return Bundle{}, errors.New("key bundle has no valid serial")
	}
	b.Serial = n
	issued, ok := strings.CutPrefix(lines[2], "issued: ")
	t, err := time.Parse(time.RFC3339, issued)
	if !ok || err != nil {
		return Bundle{}, errors.New("key bundle has no valid issue time")
	}
	b.Issued = t
	last := lines[len(lines)-1]
	sigText, ok := strings.CutPrefix(last, "signature: ")
	raw, err := base64.StdEncoding.DecodeString(sigText)
	if !ok || err != nil || len(raw) != ed25519.SignatureSize {
		return Bundle{}, errors.New("key bundle has no valid signature line")
	}
	b.Sig = raw
	for _, line := range lines[3 : len(lines)-1] {
		f := strings.Split(line, " ")
		switch {
		case f[0] == OpEndorse && (len(f) == 3 || len(f) == 4):
			s := Statement{Op: OpEndorse, Track: f[1], Key: f[2]}
			if len(f) == 4 {
				s.MinVersion = f[3]
			}
			b.Statements = append(b.Statements, s)
		case f[0] == OpRevoke && len(f) == 2:
			b.Statements = append(b.Statements, Statement{Op: OpRevoke, Key: f[1]})
		default:
			return Bundle{}, fmt.Errorf("key bundle has an unknown statement %q", line)
		}
	}
	if err := b.validate(); err != nil {
		return Bundle{}, err
	}
	if !bytes.Equal(b.Marshal(), data) {
		return Bundle{}, errors.New("key bundle is not in canonical form")
	}
	return b, nil
}

// SignBundle signs a bundle with a root seed.
func SignBundle(rootSeed []byte, b Bundle) (Bundle, error) {
	if len(rootSeed) != ed25519.SeedSize {
		return Bundle{}, fmt.Errorf("root signing key must be a %d-byte seed", ed25519.SeedSize)
	}
	b.Issued = b.Issued.UTC().Truncate(time.Second)
	if err := b.validate(); err != nil {
		return Bundle{}, err
	}
	b.Sig = ed25519.Sign(ed25519.NewKeyFromSeed(rootSeed), b.Message())
	return b, nil
}

// VerifyRoot checks the bundle's signature against the given root keys.
func (b Bundle) VerifyRoot(roots []ed25519.PublicKey) error {
	if len(roots) == 0 {
		return errors.New("this agent build has no root key, so it cannot verify key bundles")
	}
	msg := b.Message()
	for _, k := range roots {
		if ed25519.Verify(k, msg, b.Sig) {
			return nil
		}
	}
	return errors.New("key bundle does not verify against any root key")
}

// Endorsement is a signing key a root bundle added to a track.
type Endorsement struct {
	Track      string `json:"track"`
	Key        string `json:"key"`
	MinVersion string `json:"min_version,omitempty"`
}

// KeyState is what the helper has accepted from key bundles.
type KeyState struct {
	Serial   uint64        `json:"serial"`
	Revoked  []string      `json:"revoked"`
	Endorsed []Endorsement `json:"endorsed"`
}

// Apply adds a newer bundle's statements. Revocations are permanent: a revoked key is never endorsed again.
func (st KeyState) Apply(b Bundle) (KeyState, error) {
	if b.Serial <= st.Serial {
		return st, ErrStaleBundle
	}
	revoked := map[string]bool{}
	for _, k := range st.Revoked {
		revoked[k] = true
	}
	for _, s := range b.Statements {
		if s.Op == OpRevoke {
			revoked[s.Key] = true
		}
	}
	endorsed := map[string]Endorsement{}
	for _, e := range st.Endorsed {
		endorsed[e.Track+" "+e.Key] = e
	}
	for _, s := range b.Statements {
		if s.Op != OpEndorse {
			continue
		}
		if revoked[s.Key] {
			return st, fmt.Errorf("key bundle endorses %s, which is revoked", s.Key)
		}
		endorsed[s.Track+" "+s.Key] = Endorsement{Track: s.Track, Key: s.Key, MinVersion: s.MinVersion}
	}
	next := KeyState{Serial: b.Serial, Revoked: []string{}, Endorsed: []Endorsement{}}
	for k := range revoked {
		next.Revoked = append(next.Revoked, k)
	}
	for _, e := range endorsed {
		if !revoked[e.Key] {
			next.Endorsed = append(next.Endorsed, e)
		}
	}
	sort.Strings(next.Revoked)
	sort.Slice(next.Endorsed, func(i, j int) bool {
		return next.Endorsed[i].Track+next.Endorsed[i].Key < next.Endorsed[j].Track+next.Endorsed[j].Key
	})
	return next, nil
}

// With returns the trust after a key state: endorsed keys are added to their track and revoked keys are refused everywhere.
func (t Trust) With(st KeyState) Trust {
	out := Trust{
		Release: append([]ed25519.PublicKey{}, t.Release...),
		Edge:    append([]ed25519.PublicKey{}, t.Edge...),
		Preview: append([]ed25519.PublicKey{}, t.Preview...),
		Dev:     append([]ed25519.PublicKey{}, t.Dev...),
	}
	out.Revoked = map[string]bool{}
	for k := range t.Revoked {
		out.Revoked[k] = true
	}
	for _, k := range st.Revoked {
		out.Revoked[k] = true
	}
	out.MinVersion = map[string]string{}
	for k, v := range t.MinVersion {
		out.MinVersion[k] = v
	}
	for _, e := range st.Endorsed {
		k, err := ParsePublicKey(e.Key)
		if err != nil {
			continue
		}
		switch e.Track {
		case TrackRelease:
			out.Release = append(out.Release, k)
		case TrackEdge:
			out.Edge = append(out.Edge, k)
		case TrackPreview:
			out.Preview = append(out.Preview, k)
		default:
			continue
		}
		if e.MinVersion != "" {
			out.MinVersion[e.Track+" "+e.Key] = e.MinVersion
		}
	}
	return out
}

func (t Trust) usable(track string, k ed25519.PublicKey, s Signature) bool {
	enc := EncodePublicKey(k)
	if t.Revoked[enc] {
		return false
	}
	if floor, ok := t.MinVersion[track+" "+enc]; ok && s.Kind == KindAgent && pkgversion.Compare(s.Version, floor) < 0 {
		return false
	}
	return true
}
