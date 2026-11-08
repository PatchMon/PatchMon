package commands

import (
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"patchmon-agent/internal/keystore"
	"patchmon-agent/internal/release"

	"github.com/sirupsen/logrus"
)

type keyFixture struct {
	rootSeed []byte
	rootPub  ed25519.PublicKey
	store    keystore.Store
}

func newKeyFixture(t *testing.T) *keyFixture {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &keyFixture{rootSeed: priv.Seed(), rootPub: pub}
	f.store = keystore.Store{Dir: filepath.Join(t.TempDir(), "helper"), UID: os.Getuid(), Roots: func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} }}
	prevStore, prevRoots, prevLogger := helperKeyStore, bundleRoots, logger
	helperKeyStore = func() keystore.Store { return f.store }
	bundleRoots = func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} }
	logger = logrus.New()
	logger.SetOutput(io.Discard)
	t.Cleanup(func() { helperKeyStore, bundleRoots, logger = prevStore, prevRoots, prevLogger })
	return f
}

func (f *keyFixture) bundle(t *testing.T, serial uint64, st ...release.Statement) string {
	t.Helper()
	b, err := release.SignBundle(f.rootSeed, release.Bundle{Chain: release.TrackRelease, Serial: serial, Issued: time.Now(), Statements: st})
	if err != nil {
		t.Fatal(err)
	}
	return string(b.Marshal())
}

func newSigningKey(t *testing.T) (ed25519.PrivateKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return priv, release.EncodePublicKey(pub)
}
