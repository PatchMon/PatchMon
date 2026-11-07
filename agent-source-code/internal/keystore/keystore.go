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

// Load returns the accepted state. A missing directory or file is an empty state; anything untrusted is an error.
func (s Store) Load() (release.KeyState, error) {
	mu.Lock()
	defer mu.Unlock()
	return s.load()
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
	return st, nil
}

func (s Store) save(st release.KeyState) error {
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
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, ".keys.state-*")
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
	return os.Rename(tmp.Name(), filepath.Join(s.Dir, stateFile))
}

// Apply verifies a bundle against the root keys and records it. It returns the accepted serial and whether the state changed.
// A bundle at the accepted serial changes nothing; an older one is refused.
func (s Store) Apply(data []byte) (uint64, bool, error) {
	b, err := release.ParseBundle(data)
	if err != nil {
		return 0, false, err
	}
	if err := b.VerifyRoot(s.roots()); err != nil {
		return 0, false, err
	}
	mu.Lock()
	defer mu.Unlock()
	st, err := s.load()
	if err != nil {
		return 0, false, err
	}
	if b.Serial == st.Serial {
		return st.Serial, false, nil
	}
	next, err := st.Apply(b)
	if err != nil {
		return st.Serial, false, err
	}
	if err := s.save(next); err != nil {
		return st.Serial, false, err
	}
	return next.Serial, true, nil
}

// Trusted returns the compiled-in keys with the accepted statements applied. It fails closed if the state cannot be trusted.
func (s Store) Trusted() (release.Trust, error) {
	st, err := s.Load()
	if err != nil {
		return release.Trust{}, fmt.Errorf("the helper's key state cannot be trusted: %w", err)
	}
	return release.Trusted().With(st), nil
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
	resp, err := client.Do(req)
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
