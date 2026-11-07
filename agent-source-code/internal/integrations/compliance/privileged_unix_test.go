//go:build !windows

package compliance

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patchmon-agent/internal/privileged"
	"patchmon-agent/internal/release"

	"github.com/sirupsen/logrus"
)

const testSSG = "ssg-ubuntu2404-ds.xml"

func signedStage(t *testing.T, content []byte) (stage, sig string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	prevKeys, prevDir := trustedKeys, helperContentDir
	trustedKeys = func() (release.Trust, error) { return release.Trust{Release: []ed25519.PublicKey{pub}}, nil }
	helperContentDir = filepath.Join(t.TempDir(), "ssg")
	t.Cleanup(func() { trustedKeys, helperContentDir = prevKeys, prevDir })
	stage = t.TempDir()
	if err := os.WriteFile(filepath.Join(stage, testSSG), content, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	s, err := release.SignSSG(priv.Seed(), release.TrackRelease, testSSG, "0.1.79", hex.EncodeToString(sum[:]))
	if err != nil {
		t.Fatal(err)
	}
	return stage, string(s.Marshal())
}

func TestInstallStagedSSGVerifiesSignature(t *testing.T) {
	content := []byte("<?xml version=\"1.0\"?><x/>")
	stage, sig := signedStage(t, content)
	log := logrus.New()
	if err := InstallStagedSSG(log, stage, testSSG, "0.1.80", sig, os.Geteuid()); err == nil {
		t.Fatal("installed with a version the signature does not cover")
	}
	if err := InstallStagedSSG(log, stage, testSSG, "0.1.79", strings.Replace(sig, "signature: ", "signature: AA", 1), os.Geteuid()); err == nil {
		t.Fatal("installed with a corrupt signature")
	}
	if err := os.WriteFile(filepath.Join(stage, testSSG), []byte("<other/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := InstallStagedSSG(log, stage, testSSG, "0.1.79", sig, os.Geteuid()); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("installed content whose sha256 differs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(stage, testSSG), content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := InstallStagedSSG(log, stage, testSSG, "0.1.79", sig, os.Geteuid()); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(helperContentDir, testSSG)
	if err := contentTrusted(installed); err != nil {
		t.Fatalf("signed content not trusted: %v", err)
	}
	if helperSSGVersion() != "0.1.79" {
		t.Fatal("version marker not written")
	}
	if err := os.WriteFile(installed, []byte("<tampered/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := contentTrusted(installed); !errors.Is(err, privileged.ErrUntrustedContent) {
		t.Fatalf("tampered content trusted: %v", err)
	}
}

type pkgReply struct {
	out  string
	code int
	err  error
}

func TestContentTrustForDistributionFiles(t *testing.T) {
	prev := packageQuery
	t.Cleanup(func() { packageQuery = prev })
	path := "/usr/share/xml/scap/ssg/content/" + testSSG
	owned := pkgReply{out: "ssg-debderived: " + path}
	rpmOwned := pkgReply{out: "scap-security-guide"}

	cases := map[string]struct {
		replies map[string]pkgReply
		trusted bool
	}{
		"dpkg owned and unmodified":    {map[string]pkgReply{"dpkg-query": owned, "dpkg": {}}, true},
		"dpkg owned but modified":      {map[string]pkgReply{"dpkg-query": owned, "dpkg": {out: "??5?????? " + path}}, false},
		"dpkg verify failed":           {map[string]pkgReply{"dpkg-query": owned, "dpkg": {code: 2}}, false},
		"rpm owned and unmodified":     {map[string]pkgReply{"rpm -qf": rpmOwned, "rpm -V": {}}, true},
		"rpm other files changed":      {map[string]pkgReply{"rpm -qf": rpmOwned, "rpm -V": {out: "S.5....T.  c /etc/other.conf", code: 1}}, true},
		"rpm owned but modified":       {map[string]pkgReply{"rpm -qf": rpmOwned, "rpm -V": {out: "S.5....T.    " + path, code: 1}}, false},
		"rpm verify timed out":         {map[string]pkgReply{"rpm -qf": rpmOwned, "rpm -V": {err: errors.New("deadline")}}, false},
		"rpm verify unreadable output": {map[string]pkgReply{"rpm -qf": rpmOwned, "rpm -V": {out: "error: db locked", code: 1}}, false},
		"rpm verify odd exit":          {map[string]pkgReply{"rpm -qf": rpmOwned, "rpm -V": {code: 2}}, false},
		"written by an old agent":      {map[string]pkgReply{}, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			packageQuery = func(cmd string, args ...string) ([]byte, int, error) {
				key := cmd
				if cmd == "rpm" {
					key = "rpm " + args[0]
				}
				r, ok := c.replies[key]
				if !ok {
					return nil, 1, nil
				}
				if r.err != nil {
					return nil, -1, r.err
				}
				return []byte(r.out + "\n"), r.code, nil
			}
			err := contentTrusted(path)
			if c.trusted != (err == nil) {
				t.Fatalf("err = %v, want trusted=%v", err, c.trusted)
			}
			if err != nil && !errors.Is(err, privileged.ErrUntrustedContent) {
				t.Fatalf("refusal is not marked untrusted: %v", err)
			}
		})
	}
}

func TestInstallStagedSSGRefusesOlderContent(t *testing.T) {
	content := []byte("<x/>")
	stage, sig := signedStage(t, content)
	if err := os.MkdirAll(helperContentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(helperContentDir, ".ssg-version"), []byte("0.1.80\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := InstallStagedSSG(logrus.New(), stage, testSSG, "0.1.79", sig, os.Geteuid()); err == nil || !strings.Contains(err.Error(), "older") {
		t.Fatalf("installed content older than the installed version: %v", err)
	}
}

func TestInstallStagedSSGRefusesARevokedKey(t *testing.T) {
	content := []byte("<?xml version=\"1.0\"?><x/>")
	stage, sig := signedStage(t, content)
	base, err := trustedKeys()
	if err != nil {
		t.Fatal(err)
	}
	revoked := base.With(release.KeyState{Serial: 1, Revoked: []string{release.EncodePublicKey(base.Release[0])}})
	trustedKeys = func() (release.Trust, error) { return revoked, nil }
	if err := InstallStagedSSG(logrus.New(), stage, testSSG, "0.1.79", sig, os.Geteuid()); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("content signed with a revoked key: %v", err)
	}
	trustedKeys = func() (release.Trust, error) { return release.Trust{}, errors.New("state untrusted") }
	if err := InstallStagedSSG(logrus.New(), stage, testSSG, "0.1.79", sig, os.Geteuid()); err == nil {
		t.Fatal("installed while the key state could not be trusted")
	}
}
