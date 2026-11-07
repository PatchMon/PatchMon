//go:build !windows

package commands

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"patchmon-agent/internal/keystore"
	"patchmon-agent/internal/privileged"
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

func TestApplyKeyBundleTreatsStaleAsHandled(t *testing.T) {
	f := newKeyFixture(t)
	_, k := newSigningKey(t)
	res, err := applyKeyBundle(f.bundle(t, 2, release.Statement{Op: release.OpRevoke, Key: k}))
	if err != nil || res.(map[string]any)["changed"] != true {
		t.Fatalf("res=%v err=%v", res, err)
	}
	res, err = applyKeyBundle(f.bundle(t, 1))
	if err != nil || res.(map[string]any)["stale"] != true {
		t.Fatalf("older bundle: res=%v err=%v", res, err)
	}
	other, _ := newSigningKey(t)
	b, _ := release.SignBundle(other.Seed(), release.Bundle{Chain: release.TrackRelease, Serial: 3, Issued: time.Now()})
	if _, err := applyKeyBundle(string(b.Marshal())); err == nil {
		t.Fatal("bundle from another root accepted")
	}
}

func TestInstallStagedAgentRefusesWhenKeyStateIsUntrusted(t *testing.T) {
	f := newKeyFixture(t)
	if _, err := applyKeyBundle(f.bundle(t, 1)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(f.store.Dir, "keys.state"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := installStagedAgent(context.Background(), "patchmon-agent-signature-v1\n", "")
	if err == nil || !strings.Contains(err.Error(), "key state cannot be trusted") {
		t.Fatalf("err = %v", err)
	}
}

func TestBundleTrustAddsOnlyRootSignedStatements(t *testing.T) {
	f := newKeyFixture(t)
	priv, pub := newSigningKey(t)
	data := []byte("agent")
	sum := sha256.Sum256(data)
	s, err := release.Sign(priv.Seed(), release.TrackRelease, runtime.GOOS, runtime.GOARCH, "9.0.0", hex.EncodeToString(sum[:]))
	if err != nil {
		t.Fatal(err)
	}
	sig := string(s.Marshal())
	if _, err := verifyDownloadedAgent(data, sig, bundleTrust(""), runtime.GOOS, runtime.GOARCH, "1.0.0"); !errors.Is(err, errKeyNotTrusted) {
		t.Fatalf("unknown key: %v", err)
	}
	endorse := f.bundle(t, 1, release.Statement{Op: release.OpEndorse, Track: release.TrackRelease, Key: pub})
	if _, err := verifyDownloadedAgent(data, sig, bundleTrust(endorse), runtime.GOOS, runtime.GOARCH, "1.0.0"); err != nil {
		t.Fatalf("endorsed key: %v", err)
	}
	other, _ := newSigningKey(t)
	forged, _ := release.SignBundle(other.Seed(), release.Bundle{Chain: release.TrackRelease, Serial: 1, Issued: time.Now(), Statements: []release.Statement{{Op: release.OpEndorse, Track: release.TrackRelease, Key: pub}}})
	if _, err := verifyDownloadedAgent(data, sig, bundleTrust(string(forged.Marshal())), runtime.GOOS, runtime.GOARCH, "1.0.0"); !errors.Is(err, errKeyNotTrusted) {
		t.Fatalf("forged bundle: %v", err)
	}
	if _, err := verifyDownloadedAgent([]byte("other"), sig, bundleTrust(endorse), runtime.GOOS, runtime.GOARCH, "1.0.0"); err == nil || errors.Is(err, errKeyNotTrusted) {
		t.Fatalf("sha mismatch must fail in the agent: %v", err)
	}
}

type countingRunner struct {
	calls atomic.Int32
	err   error
}

func (r *countingRunner) Run(_ context.Context, req *privileged.Request, _, _ io.Writer) (json.RawMessage, error) {
	if req.Op != privileged.OpTrustUpdate || req.KeyBundle == "" {
		return nil, errors.New("unexpected request")
	}
	r.calls.Add(1)
	return nil, r.err
}

func TestOfferKeyBundleSendsEachSerialOnce(t *testing.T) {
	f := newKeyFixture(t)
	offeredBundles.Lock()
	prev := offeredBundles.serial
	offeredBundles.serial = map[string]uint64{}
	offeredBundles.Unlock()
	t.Cleanup(func() { offeredBundles.Lock(); offeredBundles.serial = prev; offeredBundles.Unlock() })
	r := &countingRunner{}
	b1 := f.bundle(t, 1)
	offerKeyBundleTo(r, b1)
	offerKeyBundleTo(r, b1)
	offerKeyBundleTo(r, "not a bundle")
	if r.calls.Load() != 1 {
		t.Fatalf("calls = %d", r.calls.Load())
	}
	failing := &countingRunner{err: errors.New("key state cannot be trusted")}
	b2 := f.bundle(t, 2)
	offerKeyBundleTo(failing, b2)
	offerKeyBundleTo(failing, b2)
	if failing.calls.Load() != 2 || offeredSerial(release.TrackRelease) != 1 {
		t.Fatalf("a refused bundle must be offered again: calls=%d serial=%d", failing.calls.Load(), offeredSerial(release.TrackRelease))
	}
}

func TestPollRevocationURLHonoursTheLastFetch(t *testing.T) {
	f := newKeyFixture(t)
	_, k := newSigningKey(t)
	body := f.bundle(t, 1, release.Statement{Op: release.OpRevoke, Key: k})
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	if err := f.store.MarkFetched(time.Now()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	pollRevocationURL(ctx, srv.Client(), srv.URL, time.Hour)
	cancel()
	if hits.Load() != 0 {
		t.Fatal("fetched although the last fetch was recent")
	}

	if err := f.store.MarkFetched(time.Now().Add(-2 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { pollRevocationURL(ctx, srv.Client(), srv.URL, time.Hour); close(done) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && time.Since(f.store.LastFetch()) > time.Minute {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if hits.Load() != 1 {
		t.Fatalf("hits = %d", hits.Load())
	}
	st, err := f.store.Load()
	if err != nil || len(st.Revoked) != 1 {
		t.Fatalf("state %+v %v", st, err)
	}
}

func TestPollRevocationURLIgnoresAFutureLastFetch(t *testing.T) {
	f := newKeyFixture(t)
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(f.bundle(t, 1)))
	}))
	defer srv.Close()
	if err := f.store.MarkFetched(time.Now().Add(30 * 24 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { pollRevocationURL(ctx, srv.Client(), srv.URL, time.Hour); close(done) }()
	for ctx.Err() == nil && f.store.LastFetch().After(time.Now()) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if hits.Load() != 1 {
		t.Fatalf("hits = %d; a future revocation.last stopped polling", hits.Load())
	}
	if f.store.LastFetch().After(time.Now()) {
		t.Fatal("the future fetch time was kept")
	}
}

func TestPollRevocationURLKeepsPollingWhenTheFetchTimeCannotBeSaved(t *testing.T) {
	f := newKeyFixture(t)
	if err := os.WriteFile(f.store.Dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { pollRevocationURL(ctx, srv.Client(), srv.URL, 100*time.Millisecond); close(done) }()
	for ctx.Err() == nil && hits.Load() < 2 {
		time.Sleep(10 * time.Millisecond)
	}
	start := hits.Load()
	time.Sleep(150 * time.Millisecond)
	cancel()
	<-done
	if start < 2 {
		t.Fatalf("hits = %d; polling stopped after a failed MarkFetched", start)
	}
	if extra := hits.Load() - start; extra > 3 {
		t.Fatalf("%d fetches in 150ms; a failed MarkFetched must still wait the interval", extra)
	}
}
