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
	trustedKeys = func() release.Trust { return release.Trust{Release: []ed25519.PublicKey{pub}} }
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

func TestContentTrustForDistributionFiles(t *testing.T) {
	prev := packageQuery
	t.Cleanup(func() { packageQuery = prev })
	path := "/usr/share/xml/scap/ssg/content/" + testSSG

	cases := map[string]struct {
		responses map[string]string
		trusted   bool
	}{
		"dpkg owned and unmodified": {map[string]string{"dpkg-query": "ssg-debderived: " + path, "dpkg": ""}, true},
		"dpkg owned but modified":   {map[string]string{"dpkg-query": "ssg-debderived: " + path, "dpkg": "??5?????? " + path}, false},
		"rpm owned and unmodified":  {map[string]string{"rpm -qf": "scap-security-guide", "rpm -V": ""}, true},
		"rpm owned but modified":    {map[string]string{"rpm -qf": "scap-security-guide", "rpm -V": "S.5....T.    " + path}, false},
		"written by an old agent":   {map[string]string{}, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			packageQuery = func(cmd string, args ...string) ([]byte, error) {
				key := cmd
				if cmd == "rpm" {
					key = "rpm " + args[0]
				}
				out, ok := c.responses[key]
				if !ok {
					return nil, errors.New("not owned")
				}
				return []byte(out + "\n"), nil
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
