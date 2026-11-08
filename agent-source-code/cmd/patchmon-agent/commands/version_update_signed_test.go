package commands

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"patchmon-agent/internal/pkgversion"
	"patchmon-agent/internal/privileged"
	"patchmon-agent/internal/release"

	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
)

func requireKeyStoreWrites(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" && os.Getenv("PATCHMON_WINDOWS_INTEGRATION") != "1" {
		t.Skip("set PATCHMON_WINDOWS_INTEGRATION=1 to run tests that create a key store directory owned by Administrators")
	}
}

type inProcessCase struct {
	f    *keyFixture
	priv ed25519.PrivateKey
	key  string
	data []byte
}

func newInProcessCase(t *testing.T, running string) *inProcessCase {
	t.Helper()
	requireKeyStoreWrites(t)
	f := newKeyFixture(t)
	priv, key := newSigningKey(t)
	prev := pkgversion.Version
	pkgversion.Version = running
	t.Cleanup(func() { pkgversion.Version = prev })
	return &inProcessCase{f: f, priv: priv, key: key, data: []byte("agent binary")}
}

func (c *inProcessCase) sign(t *testing.T, goos, goarch, version string, data []byte) string {
	t.Helper()
	sum := sha256.Sum256(data)
	s, err := release.Sign(c.priv.Seed(), release.TrackRelease, goos, goarch, version, hex.EncodeToString(sum[:]))
	if err != nil {
		t.Fatal(err)
	}
	return string(s.Marshal())
}

func (c *inProcessCase) endorse(t *testing.T, serial uint64, minVersion string) string {
	t.Helper()
	return c.f.bundle(t, serial, release.Statement{Op: release.OpEndorse, Track: release.TrackRelease, Key: c.key, MinVersion: minVersion})
}

func TestInProcessUpdateAcceptsASignedBinaryAndKeepsTheEndorsement(t *testing.T) {
	c := newInProcessCase(t, "2.1.7")
	sig := c.sign(t, runtime.GOOS, runtime.GOARCH, "2.2.0", c.data)
	if _, err := verifyUpdateInProcess(c.data, sig, ""); !errors.Is(err, errKeyNotTrusted) {
		t.Fatalf("a key no bundle endorsed: %v", err)
	}
	got, err := verifyUpdateInProcess(c.data, sig, c.endorse(t, 1, ""))
	if err != nil || got.Version != "2.2.0" {
		t.Fatalf("signed update: version=%q err=%v", got.Version, err)
	}
	if _, err := verifyUpdateInProcess(c.data, sig, ""); err != nil {
		t.Fatalf("the stored endorsement was not used: %v", err)
	}
}

func TestInProcessUpdateRefusals(t *testing.T) {
	cases := map[string]struct {
		running string
		min     string
		sig     func(t *testing.T, c *inProcessCase) string
		want    string
	}{
		"bad signature": {"2.1.7", "", func(t *testing.T, c *inProcessCase) string {
			return strings.Replace(c.sign(t, runtime.GOOS, runtime.GOARCH, "2.2.0", c.data), "signature: ", "signature: AAAA", 1)
		}, "signature"},
		"wrong platform": {"2.1.7", "", func(t *testing.T, c *inProcessCase) string {
			return c.sign(t, otherOS(), runtime.GOARCH, "2.2.0", c.data)
		}, "signed for"},
		"wrong arch": {"2.1.7", "", func(t *testing.T, c *inProcessCase) string {
			return c.sign(t, runtime.GOOS, "mips", "2.2.0", c.data)
		}, "signed for"},
		"sha mismatch": {"2.1.7", "", func(t *testing.T, c *inProcessCase) string {
			return c.sign(t, runtime.GOOS, runtime.GOARCH, "2.2.0", []byte("other"))
		}, "does not match the signed"},
		"downgrade": {"2.3.0", "", func(t *testing.T, c *inProcessCase) string {
			return c.sign(t, runtime.GOOS, runtime.GOARCH, "2.2.0", c.data)
		}, "older than"},
		"below the key's floor": {"2.1.7", "2.5.0", func(t *testing.T, c *inProcessCase) string {
			return c.sign(t, runtime.GOOS, runtime.GOARCH, "2.2.0", c.data)
		}, "does not verify"},
		"not signed": {"2.1.7", "", func(*testing.T, *inProcessCase) string { return "" }, "update refused"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := newInProcessCase(t, tc.running)
			_, err := verifyUpdateInProcess(c.data, tc.sig(t, c), c.endorse(t, 1, tc.min))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func otherOS() string {
	if runtime.GOOS == "windows" {
		return "linux"
	}
	return "windows"
}

func TestInProcessUpdateHonoursAPersistedRevocation(t *testing.T) {
	c := newInProcessCase(t, "2.1.7")
	offeredBundles.Clear()
	t.Cleanup(offeredBundles.Clear)
	sig := c.sign(t, runtime.GOOS, runtime.GOARCH, "99.0.0", c.data)
	first := c.endorse(t, 1, "")
	if _, err := verifyUpdateInProcess(c.data, sig, first); err != nil {
		t.Fatal(err)
	}
	offerKeyBundleTo(privileged.Local{Handler: privilegedHandler}, c.f.bundle(t, 2, release.Statement{Op: release.OpRevoke, Key: c.key}))
	st, err := c.f.store.Load()
	if err != nil || !slices.Contains(st.Revoked, c.key) {
		t.Fatalf("revocation not stored: state=%+v err=%v", st, err)
	}
	for _, bundle := range []string{"", first} {
		if _, err := verifyUpdateInProcess(c.data, sig, bundle); err == nil {
			t.Fatalf("bundle %q: a revoked key was accepted", bundle)
		}
	}
}

func TestInProcessUpdateRefusesAnUntrustedKeyState(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes do not carry ownership on Windows; keystore_windows_test.go covers its ACL check")
	}
	c := newInProcessCase(t, "2.1.7")
	sig := c.sign(t, runtime.GOOS, runtime.GOARCH, "2.2.0", c.data)
	if _, err := verifyUpdateInProcess(c.data, sig, c.endorse(t, 1, "")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(c.f.store.Dir, "keys.state"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyUpdateInProcess(c.data, sig, ""); err == nil || !strings.Contains(err.Error(), "key state cannot be trusted") {
		t.Fatalf("err = %v", err)
	}
}

func TestUnsignedServerIsRefusedOncePerVersion(t *testing.T) {
	prev := logger
	hookLogger, hook := test.NewNullLogger()
	hookLogger.SetOutput(io.Discard)
	logger = hookLogger
	t.Cleanup(func() { logger = prev })
	unsignedUpdateLogged.Clear()
	t.Cleanup(unsignedUpdateLogged.Clear)
	old := &ServerVersionInfo{LatestVersion: "2.1.8", Hash: "abc", HasUpdate: true}
	for range 3 {
		if signedUpdateOffered(old) || signedUpdateOffered(nil) {
			t.Fatal("an update without a signature was offered for download")
		}
	}
	warnings := 0
	for _, e := range hook.AllEntries() {
		if e.Level == logrus.WarnLevel {
			warnings++
		}
	}
	if warnings != 2 {
		t.Fatalf("warnings = %d, want one per offered version and reason", warnings)
	}
	if !signedUpdateOffered(&ServerVersionInfo{LatestVersion: "2.2.0", Signature: "patchmon-agent-signature-v1\n"}) {
		t.Fatal("a signed offer was refused before download")
	}
}

func TestReleaseSignatureRequiredPerPlatform(t *testing.T) {
	for _, darwinRequired := range []bool{false, true} {
		for _, goos := range []string{"linux", "freebsd", "windows"} {
			if !signatureRequiredFor(goos, darwinRequired) {
				t.Errorf("%s updates without a release signature (darwin gate %v)", goos, darwinRequired)
			}
		}
		if signatureRequiredFor("darwin", darwinRequired) != darwinRequired {
			t.Errorf("darwin does not follow the gate set to %v", darwinRequired)
		}
	}
	if releaseSignatureRequired("darwin") != darwinRequiresReleaseSignature {
		t.Error("releaseSignatureRequired ignores darwinRequiresReleaseSignature")
	}
	if !releaseSignatureRequired("darwin") {
		t.Error("darwin agents update without a release signature")
	}
}

func TestDarwinReleaseSignatureVerifiesOnlyOnItsPlatform(t *testing.T) {
	requireKeyStoreWrites(t)
	f := newKeyFixture(t)
	priv, key := newSigningKey(t)
	trust := bundleTrust(f.bundle(t, 1, release.Statement{Op: release.OpEndorse, Track: release.TrackRelease, Key: key}))
	data := []byte("codesigned darwin agent")
	sum := sha256.Sum256(data)
	for _, arch := range []string{"arm64", "amd64"} {
		s, err := release.Sign(priv.Seed(), release.TrackRelease, "darwin", arch, "2.2.0", hex.EncodeToString(sum[:]))
		if err != nil {
			t.Fatal(err)
		}
		sig := string(s.Marshal())
		got, err := verifyDownloadedAgent(data, sig, trust, "darwin", arch, "2.1.7")
		if err != nil || got.Version != "2.2.0" {
			t.Fatalf("darwin/%s: version=%q err=%v", arch, got.Version, err)
		}
		if _, err := verifyDownloadedAgent(data, sig, trust, "linux", arch, "2.1.7"); err == nil || !strings.Contains(err.Error(), "signed for darwin/"+arch) {
			t.Fatalf("darwin/%s signature accepted on linux: %v", arch, err)
		}
		if _, err := verifyDownloadedAgent(append([]byte("x"), data...), sig, trust, "darwin", arch, "2.1.7"); err == nil {
			t.Fatalf("darwin/%s: changed bytes accepted", arch)
		}
	}
}
