//go:build !windows

// Package keystore keeps the key statements the privileged helper has accepted from root-signed bundles.
package keystore

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"patchmon-agent/internal/release"
)

// Dir holds the helper's key state. Only root may read or write it.
const Dir = "/var/lib/patchmon-helper"

const (
	stateFile     = "keys.state"
	lastFetchFile = "revocation.last"
	maxStateBytes = 1 << 20
	fetchTimeout  = 30 * time.Second
)

var mu sync.Mutex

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
	return s.current()
}

func (s Store) current() (release.KeyState, error) {
	stored, err := s.load()
	if err != nil {
		return stored, err
	}
	st, err := stored.WithFloor(s.embedded(), s.roots())
	if err != nil {
		return st, err
	}
	if st.Serial(release.TrackRelease) != stored.Serial(release.TrackRelease) {
		if err := s.save(st); err != nil {
			return st, fmt.Errorf("could not record the key bundle built into this agent: %w", err)
		}
	}
	return st, nil
}

func (s Store) load() (release.KeyState, error) {
	var st release.KeyState
	info, err := os.Lstat(s.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if !info.IsDir() {
		return st, fmt.Errorf("%s is not a directory", s.Dir)
	}
	if err := checkOwned(info, s.UID, s.Dir); err != nil {
		return st, err
	}
	p := filepath.Join(s.Dir, stateFile)
	info, err = os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxStateBytes {
		return st, fmt.Errorf("%s is not a regular file", p)
	}
	if err := checkOwned(info, s.UID, p); err != nil {
		return st, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return st, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&st); err != nil {
		return release.KeyState{}, fmt.Errorf("%s does not parse: %w", p, err)
	}
	for _, k := range st.Revoked {
		if _, err := release.ParsePublicKey(k); err != nil {
			return release.KeyState{}, fmt.Errorf("%s has an invalid revoked key", p)
		}
	}
	for _, e := range st.Endorsed {
		if _, err := release.ParsePublicKey(e.Key); err != nil {
			return release.KeyState{}, fmt.Errorf("%s has an invalid endorsed key", p)
		}
	}
	for c, cs := range st.Chains {
		if (c != release.TrackRelease && c != release.TrackEdge && c != release.TrackPreview) || cs.Serial == 0 || len(cs.Digest) != 64 {
			return release.KeyState{}, fmt.Errorf("%s has an invalid chain entry", p)
		}
	}
	if len(st.Revoked)+len(st.Endorsed) > release.MaxStateEntries {
		return release.KeyState{}, fmt.Errorf("%s holds more than %d keys", p, release.MaxStateEntries)
	}
	return st, nil
}

func (s Store) save(st release.KeyState) error {
	data, err := json.Marshal(st)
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
	return os.Rename(tmp.Name(), filepath.Join(s.Dir, name))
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
	st, err := s.current()
	if err != nil {
		return b.Chain, 0, false, err
	}
	next, err := st.Apply(b, root)
	if errors.Is(err, release.ErrSameBundle) {
		return b.Chain, st.Serial(b.Chain), false, nil
	}
	if err != nil {
		return b.Chain, st.Serial(b.Chain), false, err
	}
	if err := s.save(next); err != nil {
		return b.Chain, st.Serial(b.Chain), false, err
	}
	return b.Chain, next.Serial(b.Chain), true, nil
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
