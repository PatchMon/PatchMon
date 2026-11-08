//go:build !windows

// Package keystore keeps the key statements the privileged helper has accepted from root-signed bundles.
package keystore

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"syscall"
	"time"

	"patchmon-agent/internal/release"
)

// Dir holds the helper's key state. Only root may read or write it.
const Dir = "/var/lib/patchmon-helper"

const (
	stateFile     = "keys.state"
	stateFormat   = 1
	lastFetchFile = "revocation.last"
	maxStateBytes = 1 << 20
	fetchTimeout  = 30 * time.Second
)

var mu sync.Mutex

// ErrNewerState refuses to record a bundle over a key state a newer release wrote.
var ErrNewerState = errors.New("keys.state was written by a newer agent release; this release uses it read-only and does not record new key bundles")

// Store is a key state directory that must be owned by UID and closed to everyone else.
type Store struct {
	Dir string
	UID int
	// Roots overrides the compiled-in root keys, for tests.
	Roots func() []ed25519.PublicKey
	// Embedded overrides the key bundle built into this binary, for tests.
	Embedded func() []byte
}

// Default is the helper's store.
func Default() Store {
	return Store{Dir: Dir, UID: 0}
}

func (s Store) roots() []ed25519.PublicKey {
	if s.Roots != nil {
		return s.Roots()
	}
	return release.RootPublicKeys()
}

func checkOwned(info fs.FileInfo, uid int, what string) error {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != uid {
		return fmt.Errorf("%s is not owned by uid %d", what, uid)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s is accessible to group or others", what)
	}
	return nil
}

func (s Store) embedded() []byte {
	if s.Embedded != nil {
		return s.Embedded()
	}
	return release.EmbeddedBundle()
}

// Load returns the accepted state, raised to the bundle built into this binary and saved when that raised it, so an
// older release later installed keeps the revocations. A missing directory or file starts from that bundle; anything
// untrusted is an error.
func (s Store) Load() (release.KeyState, error) {
	mu.Lock()
	defer mu.Unlock()
	st, _, err := s.current()
	return st, err
}

func (s Store) current() (release.KeyState, bool, error) {
	stored, upgraded, newer, err := s.load()
	if err != nil {
		return stored, newer, err
	}
	st, err := stored.WithFloor(s.embedded(), s.roots())
	if err != nil {
		return st, newer, err
	}
	if !newer && (upgraded || !sameState(st, stored)) {
		if err := s.save(st); err != nil {
			return st, newer, fmt.Errorf("could not record the helper's key state: %w", err)
		}
	}
	return st, newer, nil
}

// WrittenByNewerRelease reports whether keys.state carries a format this release does not know.
func (s Store) WrittenByNewerRelease() bool {
	mu.Lock()
	defer mu.Unlock()
	_, _, newer, err := s.load()
	return err == nil && newer
}

func sameState(a, b release.KeyState) bool {
	x, errA := json.Marshal(a)
	y, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(x, y)
}

// storedState also reads the older shapes listed in the design notes. Unknown fields are ignored, so a field
// whose loss would weaken trust needs a format bump.
type storedState struct {
	Format   int                   `json:"format"`
	Serial   *uint64               `json:"serial"`
	Chains   json.RawMessage       `json:"chains"`
	Revoked  []string              `json:"revoked"`
	Endorsed []release.Endorsement `json:"endorsed"`
}

func (s Store) load() (release.KeyState, bool, bool, error) {
	var st release.KeyState
	info, err := os.Lstat(s.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return st, false, false, nil
	}
	if err != nil {
		return st, false, false, err
	}
	if !info.IsDir() {
		return st, false, false, fmt.Errorf("%s is not a directory", s.Dir)
	}
	if err := checkOwned(info, s.UID, s.Dir); err != nil {
		return st, false, false, err
	}
	p := filepath.Join(s.Dir, stateFile)
	info, err = os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return st, false, false, nil
	}
	if err != nil {
		return st, false, false, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxStateBytes {
		return st, false, false, fmt.Errorf("%s is not a regular file", p)
	}
	if err := checkOwned(info, s.UID, p); err != nil {
		return st, false, false, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return st, false, false, err
	}
	var raw storedState
	if err := json.Unmarshal(data, &raw); err != nil {
		return release.KeyState{}, false, false, fmt.Errorf("%s does not parse: %w", p, err)
	}
	st.Revoked, st.Endorsed = raw.Revoked, raw.Endorsed
	chains := bytes.TrimSpace(raw.Chains)
	upgraded := false
	switch {
	case raw.Serial != nil && len(chains) > 0:
		return release.KeyState{}, false, false, fmt.Errorf("%s mixes two state formats", p)
	case raw.Serial != nil:
		upgraded = true
	case len(chains) > 0 && chains[0] == '{':
		upgraded = true
		var old map[string]struct {
			Serial uint64 `json:"serial"`
			Digest string `json:"digest"`
		}
		if err := json.Unmarshal(chains, &old); err != nil {
			return release.KeyState{}, false, false, fmt.Errorf("%s does not parse: %w", p, err)
		}
		if roots := s.roots(); len(roots) == 1 {
			names := make([]string, 0, len(old))
			for c := range old {
				names = append(names, c)
			}
			sort.Strings(names)
			for _, c := range names {
				st.Chains = append(st.Chains, release.ChainState{Chain: c, Root: release.EncodePublicKey(roots[0]), Serial: old[c].Serial, Digest: old[c].Digest})
			}
		}
	case len(chains) > 0 && !bytes.Equal(chains, []byte("null")):
		if err := json.Unmarshal(chains, &st.Chains); err != nil {
			return release.KeyState{}, false, false, fmt.Errorf("%s does not parse: %w", p, err)
		}
	}
	for _, k := range st.Revoked {
		if _, err := release.ParsePublicKey(k); err != nil {
			return release.KeyState{}, false, false, fmt.Errorf("%s has an invalid revoked key", p)
		}
	}
	for _, e := range st.Endorsed {
		if _, err := release.ParsePublicKey(e.Key); err != nil {
			return release.KeyState{}, false, false, fmt.Errorf("%s has an invalid endorsed key", p)
		}
	}
	seen := map[string]bool{}
	for _, c := range st.Chains {
		digest, err := hex.DecodeString(c.Digest)
		_, rootErr := release.ParsePublicKey(c.Root)
		valid := c.Chain == release.TrackRelease || c.Chain == release.TrackEdge || c.Chain == release.TrackPreview
		if !valid || rootErr != nil || c.Serial == 0 || err != nil || len(digest) != 32 || seen[c.Chain+" "+c.Root] {
			return release.KeyState{}, false, false, fmt.Errorf("%s has an invalid chain entry", p)
		}
		seen[c.Chain+" "+c.Root] = true
	}
	if len(st.Revoked)+len(st.Endorsed) > release.MaxStateEntries || len(st.Chains) > release.MaxStateEntries {
		return release.KeyState{}, false, false, fmt.Errorf("%s holds more than %d keys", p, release.MaxStateEntries)
	}
	return st, upgraded, raw.Format > stateFormat, nil
}

type savedState struct {
	Format int `json:"format"`
	release.KeyState
}

func (s Store) save(st release.KeyState) error {
	data, err := json.Marshal(savedState{Format: stateFormat, KeyState: st})
	if err != nil {
		return err
	}
	return s.writeFile(stateFile, data)
}

func (s Store) writeFile(name string, data []byte) error {
	if err := os.Mkdir(s.Dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	info, err := os.Lstat(s.Dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", s.Dir)
	}
	if err := checkOwned(info, s.UID, s.Dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, "."+name+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(s.Dir, name)); err != nil {
		return err
	}
	d, err := os.Open(s.Dir)
	if err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		_ = d.Close()
		return err
	}
	return d.Close()
}

// LastFetch returns when revocation_url was last fetched, or the zero time.
func (s Store) LastFetch() time.Time {
	mu.Lock()
	defer mu.Unlock()
	info, err := os.Lstat(s.Dir)
	if err != nil || !info.IsDir() || checkOwned(info, s.UID, s.Dir) != nil {
		return time.Time{}
	}
	p := filepath.Join(s.Dir, lastFetchFile)
	info, err = os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64 || checkOwned(info, s.UID, p) != nil {
		return time.Time{}
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, string(bytes.TrimSpace(data)))
	if err != nil {
		return time.Time{}
	}
	return t
}

// MarkFetched records a revocation_url fetch.
func (s Store) MarkFetched(t time.Time) error {
	mu.Lock()
	defer mu.Unlock()
	return s.writeFile(lastFetchFile, []byte(t.UTC().Format(time.RFC3339)+"\n"))
}

// Apply verifies a bundle against the root keys and records it. It returns the bundle's chain, the accepted serial on
// that chain, and whether the state changed. The bundle already accepted changes nothing; an older one is refused.
func (s Store) Apply(data []byte) (string, uint64, bool, error) {
	b, err := release.ParseBundle(data)
	if err != nil {
		return "", 0, false, err
	}
	root, err := b.SignedBy(s.roots())
	if err != nil {
		return b.Chain, 0, false, err
	}
	if err := b.FitsThisBuild(); err != nil {
		return b.Chain, 0, false, err
	}
	mu.Lock()
	defer mu.Unlock()
	st, newer, err := s.current()
	if err != nil {
		return b.Chain, 0, false, err
	}
	next, err := st.Apply(b, root, s.roots())
	if errors.Is(err, release.ErrSameBundle) {
		return b.Chain, st.Serial(b.Chain, root), false, nil
	}
	if err != nil {
		return b.Chain, st.Serial(b.Chain, root), false, err
	}
	if newer {
		return b.Chain, st.Serial(b.Chain, root), false, ErrNewerState
	}
	if err := s.save(next); err != nil {
		return b.Chain, st.Serial(b.Chain, root), false, err
	}
	return b.Chain, next.Serial(b.Chain, root), true, nil
}

// Trusted returns the compiled-in keys with the accepted statements applied. It fails closed if the state cannot be trusted.
func (s Store) Trusted() (release.Trust, error) {
	st, err := s.Load()
	if err != nil {
		return release.Trust{}, fmt.Errorf("the helper's key state cannot be trusted: %w", err)
	}
	return release.Trusted().WithRoots(st, s.roots()), nil
}

// Fetch downloads a key bundle from an HTTPS URL with a size cap and timeout.
func Fetch(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if req.URL.Scheme != "https" {
		return nil, errors.New("the revocation URL must use https")
	}
	c := *client
	c.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" {
			return errors.New("the revocation URL redirected to a non-https address")
		}
		if len(via) >= 5 {
			return errors.New("the revocation URL redirected too many times")
		}
		return nil
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("revocation URL answered HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, release.MaxBundleBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > release.MaxBundleBytes {
		return nil, errors.New("revocation URL returned more than a key bundle")
	}
	return data, nil
}
