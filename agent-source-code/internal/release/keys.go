package release

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"patchmon-agent/internal/pkgversion"
)

const (
	bundleHeader = "patchmon-keys-v2"
	bundleDomain = bundleHeader + "\n" + Channel + "\n"
	// MaxBundleBytes bounds a key bundle.
	MaxBundleBytes = 16 << 10
	maxStatements  = 200
	// MaxStateEntries bounds the revocations plus endorsements a helper keeps.
	MaxStateEntries = 4096
	// MaxSerialStep bounds how far patchmon-sign lets a bundle move its chain's serial; agents accept any higher serial.
	MaxSerialStep = 1000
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

// Bundle is a root-signed list of key statements on one chain (release, edge or preview), which is also the only
// track it may endorse. Each chain has its own serial.
type Bundle struct {
	Chain      string
	Serial     uint64
	Issued     time.Time
	Statements []Statement
	Sig        []byte
}

// Key bundle errors.
var (
	ErrStaleBundle       = errors.New("key bundle is older than the one already accepted on its chain")
	ErrSameBundle        = errors.New("key bundle is the one already accepted")
	ErrConflictingBundle = errors.New("key bundle differs from the one already accepted at the same serial; the root key signed two bundles with one serial")
)

func (b Bundle) body() []byte {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "chain: %s\nserial: %d\nissued: %s\n", b.Chain, b.Serial, b.Issued.UTC().Format(time.RFC3339))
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

// Digest identifies a bundle's exact content.
func (b Bundle) Digest() string {
	sum := sha256.Sum256(b.Marshal())
	return hex.EncodeToString(sum[:])
}

func validChain(c string) bool {
	return c == TrackRelease || c == TrackEdge || c == TrackPreview
}

func (b Bundle) validate() error {
	if !validChain(b.Chain) {
		return fmt.Errorf("key bundle has an unknown chain %q", b.Chain)
	}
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
			if s.Track != b.Chain {
				return fmt.Errorf("a %s key bundle may not endorse %s for the %q track", b.Chain, s.Key, s.Track)
			}
			if s.Track == TrackRelease && nonReleaseKey(s.Key) {
				return fmt.Errorf("key bundle endorses the edge or preview key %s for release", s.Key)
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
	if len(lines) < 5 || lines[0] != bundleHeader {
		return Bundle{}, errors.New("not a PatchMon key bundle")
	}
	var b Bundle
	chain, ok := strings.CutPrefix(lines[1], "chain: ")
	if !ok || !validChain(chain) {
		return Bundle{}, errors.New("key bundle has no valid chain")
	}
	b.Chain = chain
	serial, ok := strings.CutPrefix(lines[2], "serial: ")
	n, err := strconv.ParseUint(serial, 10, 64)
	if !ok || err != nil || strconv.FormatUint(n, 10) != serial {
		return Bundle{}, errors.New("key bundle has no valid serial")
	}
	b.Serial = n
	issued, ok := strings.CutPrefix(lines[3], "issued: ")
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
	for _, line := range lines[4 : len(lines)-1] {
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
	_, err := b.SignedBy(roots)
	return err
}

// SignedBy returns the root key whose signature the bundle carries.
func (b Bundle) SignedBy(roots []ed25519.PublicKey) (ed25519.PublicKey, error) {
	if len(roots) == 0 {
		return nil, errors.New("this agent build has no root key, so it cannot verify key bundles")
	}
	msg := b.Message()
	for _, k := range roots {
		if ed25519.Verify(k, msg, b.Sig) {
			return k, nil
		}
	}
	return nil, errors.New("key bundle does not verify against any root key")
}

// ReleaseSafe refuses a bundle that is not on the release chain; only release-chain bundles ship with a release.
func (b Bundle) ReleaseSafe() error {
	if b.Chain != TrackRelease {
		return fmt.Errorf("key bundle is on the %s chain, not the release chain", b.Chain)
	}
	return nil
}

// FitsThisBuild refuses a bundle on a chain this build does not take: release builds take only the release chain,
// edge builds also the edge chain, and preview builds also the preview chain.
func (b Bundle) FitsThisBuild() error {
	switch {
	case b.Chain == TrackRelease,
		b.Chain == TrackEdge && EdgeKeysBuild(),
		b.Chain == TrackPreview && PreviewKeysBuild():
		return nil
	}
	return fmt.Errorf("this agent build does not accept %s-chain key bundles", b.Chain)
}

// Covers checks that b keeps every statement of an earlier bundle: each revocation stays, and each endorsement
// stays on its track with the same or a higher minimum version, or is revoked.
func (b Bundle) Covers(prev Bundle) error {
	return b.covers(prev, true)
}

// CoversAcrossRoots is Covers for a bundle signed by a different root than prev: the new root has its own serials,
// so only the chain and the statements are compared.
func (b Bundle) CoversAcrossRoots(prev Bundle) error {
	return b.covers(prev, false)
}

func (b Bundle) covers(prev Bundle, sameRoot bool) error {
	if b.Chain != prev.Chain {
		return fmt.Errorf("key bundle is on the %s chain, the previous one on the %s chain", b.Chain, prev.Chain)
	}
	switch {
	case !sameRoot:
	case b.Serial == prev.Serial:
		if !bytes.Equal(b.Marshal(), prev.Marshal()) {
			return fmt.Errorf("key bundle has serial %d like the previous bundle but different content", b.Serial)
		}
		return nil
	case b.Serial < prev.Serial:
		return fmt.Errorf("key bundle serial %d is older than the previous bundle's %d", b.Serial, prev.Serial)
	case b.Serial-prev.Serial > MaxSerialStep:
		return fmt.Errorf("key bundle serial %d is more than %d above the previous bundle's %d", b.Serial, MaxSerialStep, prev.Serial)
	}
	revoked, endorsed := map[string]bool{}, map[string]Statement{}
	for _, s := range b.Statements {
		if s.Op == OpRevoke {
			revoked[s.Key] = true
		} else {
			endorsed[s.Track+" "+s.Key] = s
		}
	}
	for _, s := range prev.Statements {
		if s.Op == OpRevoke {
			if !revoked[s.Key] {
				return fmt.Errorf("key bundle drops the revocation of %s", s.Key)
			}
			continue
		}
		if revoked[s.Key] {
			continue
		}
		kept, ok := endorsed[s.Track+" "+s.Key]
		if !ok {
			return fmt.Errorf("key bundle drops the %s endorsement of %s without revoking it", s.Track, s.Key)
		}
		if lowersMinVersion(s.MinVersion, kept.MinVersion) {
			return fmt.Errorf("key bundle lowers or removes the minimum version %s of the %s endorsement of %s", s.MinVersion, s.Track, s.Key)
		}
	}
	return nil
}

func lowersMinVersion(old, next string) bool {
	return old != "" && (next == "" || pkgversion.Compare(next, old) < 0)
}

// Extend returns prev's statements with add applied: a revocation replaces an endorsement of the same key, a revoked
// key cannot be endorsed, and an endorsed key keeps its track and never lowers its minimum version.
func Extend(prev []Statement, add []Statement) ([]Statement, error) {
	out := append([]Statement{}, prev...)
	find := func(key string) int {
		for i, s := range out {
			if s.Key == key {
				return i
			}
		}
		return -1
	}
	for _, s := range add {
		i := find(s.Key)
		switch s.Op {
		case OpRevoke:
			if i >= 0 {
				out[i] = s
			} else {
				out = append(out, s)
			}
		case OpEndorse:
			if i < 0 {
				out = append(out, s)
				continue
			}
			switch {
			case out[i].Op == OpRevoke:
				return nil, fmt.Errorf("%s is revoked and cannot be endorsed again", s.Key)
			case out[i].Track != s.Track:
				return nil, fmt.Errorf("%s is endorsed for %s and cannot move to %s; revoke it and endorse a new key", s.Key, out[i].Track, s.Track)
			case lowersMinVersion(out[i].MinVersion, s.MinVersion):
				return nil, fmt.Errorf("%s has minimum version %s, which cannot be lowered or removed", s.Key, out[i].MinVersion)
			}
			out[i] = s
		default:
			return nil, fmt.Errorf("unknown statement %q", s.Op)
		}
	}
	return out, nil
}

// Endorsement is a signing key a root bundle added to a track. Root is the root key that signed it.
type Endorsement struct {
	Track      string `json:"track"`
	Key        string `json:"key"`
	MinVersion string `json:"min_version,omitempty"`
	Root       string `json:"root"`
}

// ChainState is the last bundle a root signed on one chain. Serials are per chain and per root, so a new root starts
// its own history.
type ChainState struct {
	Chain  string `json:"chain"`
	Root   string `json:"root"`
	Serial uint64 `json:"serial"`
	Digest string `json:"digest"`
}

// KeyState is what the helper has accepted from key bundles: a serial per chain and root, and the revocations and
// endorsements of every accepted bundle. Revocations stay whichever root signed them.
type KeyState struct {
	Chains   []ChainState  `json:"chains"`
	Revoked  []string      `json:"revoked"`
	Endorsed []Endorsement `json:"endorsed"`
}

func (st KeyState) chainState(chain, root string) ChainState {
	for _, c := range st.Chains {
		if c.Chain == chain && c.Root == root {
			return c
		}
	}
	return ChainState{}
}

// Serial returns the serial accepted on a chain from a root, or 0.
func (st KeyState) Serial(chain string, root ed25519.PublicKey) uint64 {
	return st.chainState(chain, EncodePublicKey(root)).Serial
}

func rootRank(roots []ed25519.PublicKey, key string) int {
	for i, r := range roots {
		if EncodePublicKey(r) == key {
			return i
		}
	}
	return -1
}

// Apply adds a newer bundle, signed by root, to the state. roots is the compiled root list, oldest first: an
// endorsement moves to a root only when that root comes later in the list than the one holding it, and an older
// root may repeat it unchanged but not change it. Revocations from any chain are permanent: a revoked key is never
// endorsed again. A different bundle at the accepted serial of its chain and root is refused.
func (st KeyState) Apply(b Bundle, root ed25519.PublicKey, roots []ed25519.PublicKey) (KeyState, error) {
	if err := b.FitsThisBuild(); err != nil {
		return st, err
	}
	rootKey := EncodePublicKey(root)
	rank := rootRank(roots, rootKey)
	if rank < 0 {
		return st, errors.New("key bundle is signed by a root key this build does not list")
	}
	cur, digest := st.chainState(b.Chain, rootKey), b.Digest()
	switch {
	case b.Serial < cur.Serial:
		return st, ErrStaleBundle
	case b.Serial == cur.Serial && digest == cur.Digest:
		return st, ErrSameBundle
	case b.Serial == cur.Serial:
		return st, fmt.Errorf("%w (%s chain, serial %d)", ErrConflictingBundle, b.Chain, b.Serial)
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
	endorsed, byKey := map[string]Endorsement{}, map[string]Endorsement{}
	for _, e := range st.Endorsed {
		endorsed[e.Track+" "+e.Key] = e
		byKey[e.Key] = e
	}
	for _, s := range b.Statements {
		if s.Op != OpEndorse {
			continue
		}
		if revoked[s.Key] {
			return st, fmt.Errorf("key bundle endorses %s, which is revoked", s.Key)
		}
		if e, ok := byKey[s.Key]; ok {
			switch {
			case e.Track != s.Track:
				return st, fmt.Errorf("key bundle endorses %s for %s, but it is endorsed for %s", s.Key, s.Track, e.Track)
			case lowersMinVersion(e.MinVersion, s.MinVersion):
				return st, fmt.Errorf("key bundle lowers or removes the minimum version %s of %s", e.MinVersion, s.Key)
			case e.Root != rootKey && rootRank(roots, e.Root) > rank:
				if e.MinVersion != s.MinVersion {
					return st, fmt.Errorf("key bundle from an older root changes the endorsement of %s, which a newer root holds", s.Key)
				}
				continue
			}
		}
		endorsed[s.Track+" "+s.Key] = Endorsement{Track: s.Track, Key: s.Key, MinVersion: s.MinVersion, Root: rootKey}
	}
	next := KeyState{Chains: []ChainState{{Chain: b.Chain, Root: rootKey, Serial: b.Serial, Digest: digest}}, Revoked: []string{}, Endorsed: []Endorsement{}}
	for _, c := range st.Chains {
		if c.Chain != b.Chain || c.Root != rootKey {
			next.Chains = append(next.Chains, c)
		}
	}
	sort.Slice(next.Chains, func(i, j int) bool {
		return next.Chains[i].Chain+next.Chains[i].Root < next.Chains[j].Chain+next.Chains[j].Root
	})
	for k := range revoked {
		next.Revoked = append(next.Revoked, k)
	}
	for _, e := range endorsed {
		if !revoked[e.Key] {
			next.Endorsed = append(next.Endorsed, e)
		}
	}
	if len(next.Revoked)+len(next.Endorsed) > MaxStateEntries {
		return st, fmt.Errorf("key bundle would leave more than %d keys in the helper's state", MaxStateEntries)
	}
	sort.Strings(next.Revoked)
	sort.Slice(next.Endorsed, func(i, j int) bool {
		return next.Endorsed[i].Track+next.Endorsed[i].Key < next.Endorsed[j].Track+next.Endorsed[j].Key
	})
	return next, nil
}

// With returns the trust after a key state: revoked keys are refused everywhere, and endorsed keys are added to
// their track only if the root that signed them is still compiled in and, for edge and preview, this build has that track.
func (t Trust) With(st KeyState) Trust {
	return t.WithRoots(st, RootPublicKeys())
}

// WithRoots is With against the given root keys instead of the compiled-in ones.
func (t Trust) WithRoots(st KeyState, rootKeys []ed25519.PublicKey) Trust {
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
	roots := map[string]bool{}
	for _, r := range rootKeys {
		roots[EncodePublicKey(r)] = true
	}
	for _, e := range st.Endorsed {
		k, err := ParsePublicKey(e.Key)
		if err != nil || !roots[e.Root] {
			continue
		}
		switch {
		case e.Track == TrackRelease:
			out.Release = append(out.Release, k)
		case e.Track == TrackEdge && EdgeKeysBuild():
			out.Edge = append(out.Edge, k)
		case e.Track == TrackPreview && PreviewKeysBuild():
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
