//go:build !windows

package commands

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"patchmon-agent/internal/privileged"
	"patchmon-agent/internal/release"
)

func stubManager(t *testing.T, names ...string) (dir, log string) {
	t.Helper()
	dir = t.TempDir()
	log = filepath.Join(dir, "argv.log")
	script := "#!/bin/sh\nprintf '%s' \"${0##*/}\" >> " + log + "\nfor a in \"$@\"; do printf ' [%s]' \"$a\" >> " + log + "; done\necho >> " + log + "\n"
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "dpkg-query"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return dir, log
}

func TestRunPatchStepsBuildsArgvFromTypedRequest(t *testing.T) {
	cases := []struct {
		name  string
		req   privileged.Request
		grant privileged.Grant
		want  []string
	}{
		{
			name: "apt named",
			req:  privileged.Request{Op: privileged.OpPkgPatch, Manager: "apt", Kind: privileged.KindNamed, Packages: []string{"openssl", "libssl3"}, AptDisableRetries: true},
			want: []string{
				"apt-get [update] [-qq]",
				"apt-get [-s] [-o] [quiet=0] [--only-upgrade] [install] [--] [openssl] [libssl3]",
				"apt-get [-o] [Dpkg::Options::=--force-confdef] [-o] [Dpkg::Options::=--force-confold] [-o] [Acquire::Retries=0] [--only-upgrade] [install] [-y] [--] [openssl] [libssl3]",
			},
		},
		{
			name: "apt dry run all",
			req:  privileged.Request{Op: privileged.OpPkgPatch, Manager: "apt", Kind: privileged.KindAll, DryRun: true},
			want: []string{"apt-get [update] [-qq]", "apt-get [-s] [--with-new-pkgs] [upgrade]"},
		},
		{
			name:  "dnf security only",
			req:   privileged.Request{Op: privileged.OpPkgPatch, Manager: "dnf", Kind: privileged.KindNamed, Packages: []string{"bash"}},
			grant: privileged.Grant{SecurityOnly: true},
			want:  []string{"dnf [makecache] [-q] [-y]", "dnf [upgrade] [-y] [--security] [bash]"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, log := stubManager(t, "apt-get", "dnf")
			var out bytes.Buffer
			if err := runPatchSteps(context.Background(), &c.req, c.grant, writerSink{w: &out}); err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			data, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Split(strings.TrimSpace(string(data)), "\n")
			if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
				t.Fatalf("argv:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"))
			}
			if !strings.Contains(out.String(), "$ "+strings.Fields(c.want[0])[0]) {
				t.Errorf("command echo missing from output: %q", out.String())
			}
		})
	}
}

var (
	fakeAgentOnce sync.Once
	fakeAgentDir  string
	fakeAgentErr  error
)

func fakeAgents(t *testing.T) (good, liar string) {
	t.Helper()
	fakeAgentOnce.Do(func() {
		fakeAgentDir, fakeAgentErr = os.MkdirTemp("", "pm-fake-agent")
		if fakeAgentErr != nil {
			return
		}
		src := filepath.Join(fakeAgentDir, "main.go")
		fakeAgentErr = os.WriteFile(src, []byte("package main\n\nimport \"fmt\"\n\nvar version = \"0\"\n\nfunc main() { fmt.Println(\"patchmon-agent version \" + version) }\n"), 0o600)
		for name, v := range map[string]string{"good": "2.2.0", "liar": "2.3.0"} {
			if fakeAgentErr != nil {
				return
			}
			cmd := exec.Command("go", "build", "-o", filepath.Join(fakeAgentDir, name), "-ldflags", "-X main.version="+v, src)
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=")
			if out, err := cmd.CombinedOutput(); err != nil {
				fakeAgentErr = fmt.Errorf("%v: %s", err, out)
			}
		}
	})
	if fakeAgentErr != nil {
		t.Skipf("cannot build a fake agent: %v", fakeAgentErr)
	}
	return filepath.Join(fakeAgentDir, "good"), filepath.Join(fakeAgentDir, "liar")
}

type installCase struct {
	inst    agentInstall
	target  string
	priv    ed25519.PrivateKey
	content []byte
}

func newInstallCase(t *testing.T, binary string) *installCase {
	t.Helper()
	content, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	stage := filepath.Join(dir, "update")
	if err := os.Mkdir(stage, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "patchmon-agent.new"), content, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "patchmon-agent")
	if err := os.WriteFile(target, append(content[:len(content):len(content)], 'x'), 0o755); err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &installCase{target: target, priv: priv, content: content}
	c.inst = agentInstall{
		stagedDir: stage, stagedName: "patchmon-agent.new", target: target,
		keys: release.Trust{Release: []ed25519.PublicKey{pub}}, running: "2.1.7",
		goos: runtime.GOOS, goarch: runtime.GOARCH, ownerUID: os.Geteuid(),
	}
	c.sign(t, runtime.GOOS, runtime.GOARCH, "2.2.0", content)
	return c
}

func (c *installCase) sign(t *testing.T, goos, goarch, version string, content []byte) {
	t.Helper()
	sum := sha256.Sum256(content)
	s, err := release.Sign(c.priv.Seed(), release.TrackRelease, goos, goarch, version, hex.EncodeToString(sum[:]))
	if err != nil {
		t.Fatal(err)
	}
	c.inst.signature = s.Marshal()
}

func (c *installCase) targetUnchanged(t *testing.T) {
	t.Helper()
	b, _ := os.ReadFile(c.target)
	if bytes.Equal(b, c.content) {
		t.Fatal("target binary was replaced")
	}
	entries, _ := os.ReadDir(filepath.Dir(c.target))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".patchmon-agent.new-") || strings.Contains(e.Name(), ".backup.") {
			t.Fatalf("left behind %s", e.Name())
		}
	}
}

func TestAgentInstallSucceedsWithValidSignature(t *testing.T) {
	good, _ := fakeAgents(t)
	c := newInstallCase(t, good)
	v, err := c.inst.run(context.Background())
	if err != nil || v != "2.2.0" {
		t.Fatalf("v=%q err=%v", v, err)
	}
	if b, _ := os.ReadFile(c.target); !bytes.Equal(b, c.content) {
		t.Fatal("target not replaced")
	}
}

func TestAgentInstallRefusals(t *testing.T) {
	good, liar := fakeAgents(t)
	cases := map[string]struct {
		binary string
		mutate func(t *testing.T, c *installCase)
		want   string
	}{
		"bad signature": {good, func(_ *testing.T, c *installCase) {
			c.inst.signature = bytes.Replace(c.inst.signature, []byte("signature: "), []byte("signature: AAAA"), 1)
		}, "signature"},
		"wrong key": {good, func(_ *testing.T, c *installCase) {
			pub, _, _ := ed25519.GenerateKey(rand.Reader)
			c.inst.keys = release.Trust{Release: []ed25519.PublicKey{pub}}
		}, "does not verify"},
		"no trusted key": {good, func(_ *testing.T, c *installCase) { c.inst.keys = release.Trust{} }, "no trusted signing key"},
		"sha mismatch": {good, func(t *testing.T, c *installCase) {
			c.sign(t, runtime.GOOS, runtime.GOARCH, "2.2.0", []byte("other"))
		}, "does not match the signed"},
		"downgrade": {good, func(_ *testing.T, c *installCase) { c.inst.running = "2.3.0" }, "older than"},
		"arch mismatch": {good, func(t *testing.T, c *installCase) {
			c.sign(t, runtime.GOOS, "mips", "2.2.0", c.content)
		}, "signed for"},
		"version mismatch": {liar, nil, "reports version"},
		"foreign owner":    {good, func(_ *testing.T, c *installCase) { c.inst.ownerUID = os.Geteuid() + 1 }, "own"},
		"not executable": {good, func(t *testing.T, c *installCase) {
			if err := os.WriteFile(c.target, []byte("#!/bin/sh\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, "not an executable"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := newInstallCase(t, tc.binary)
			if tc.mutate != nil {
				tc.mutate(t, c)
			}
			_, err := c.inst.run(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if name != "not executable" {
				c.targetUnchanged(t)
			}
		})
	}
}

func TestDownloadedAgentIsVerifiedBeforeAnythingRuns(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "executed")
	payload := []byte("#!/bin/sh\ntouch " + marker + "\n")
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	good, err := release.Sign(priv.Seed(), release.TrackRelease, runtime.GOOS, runtime.GOARCH, "2.2.0", hex.EncodeToString(sum[:]))
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	wrongArch, _ := release.Sign(priv.Seed(), release.TrackRelease, runtime.GOOS, "mips", "2.2.0", hex.EncodeToString(sum[:]))
	keys := release.Trust{Release: []ed25519.PublicKey{pub}}

	cases := map[string]struct {
		data    []byte
		sig     string
		keys    release.Trust
		running string
	}{
		"no signature":  {payload, "", keys, "2.1.7"},
		"wrong key":     {payload, string(good.Marshal()), release.Trust{Release: []ed25519.PublicKey{otherPub}}, "2.1.7"},
		"no keys":       {payload, string(good.Marshal()), release.Trust{}, "2.1.7"},
		"sha mismatch":  {append(payload, '#'), string(good.Marshal()), keys, "2.1.7"},
		"arch mismatch": {payload, string(wrongArch.Marshal()), keys, "2.1.7"},
		"downgrade":     {payload, string(good.Marshal()), keys, "2.3.0"},
	}
	for name, c := range cases {
		if _, err := verifyDownloadedAgent(c.data, c.sig, c.keys, runtime.GOOS, runtime.GOARCH, c.running); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := verifyDownloadedAgent(payload, string(good.Marshal()), keys, runtime.GOOS, runtime.GOARCH, "2.1.7"); err != nil {
		t.Fatalf("valid signature refused: %v", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the downloaded payload was executed")
	}
}

func TestUnsignedUpdateIsNotDownloaded(t *testing.T) {
	if signedUpdateOffered(nil) || signedUpdateOffered(&ServerVersionInfo{LatestVersion: "9.9.9"}) {
		t.Fatal("an update without a signature was offered for download")
	}
}

func TestReleaseAgentRefusesEdgeSignedBinary(t *testing.T) {
	payload := []byte("binary")
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	edge, err := release.Sign(priv.Seed(), release.TrackEdge, runtime.GOOS, runtime.GOARCH, "2.2.0", hex.EncodeToString(sum[:]))
	if err != nil {
		t.Fatal(err)
	}
	releaseOnly := release.Trust{Release: []ed25519.PublicKey{pub}}
	if _, err := verifyDownloadedAgent(payload, string(edge.Marshal()), releaseOnly, runtime.GOOS, runtime.GOARCH, "2.1.7"); err == nil {
		t.Fatal("a release agent accepted an edge-signed binary")
	}
	edgeAgent := release.Trust{Release: []ed25519.PublicKey{pub}, Edge: []ed25519.PublicKey{pub}}
	if _, err := verifyDownloadedAgent(payload, string(edge.Marshal()), edgeAgent, runtime.GOOS, runtime.GOARCH, "2.1.7"); err != nil {
		t.Fatalf("an edgekeys agent refused an edge-signed binary: %v", err)
	}
}

func TestAgentInstallRefusesARevokedKeyAtAnyVersion(t *testing.T) {
	good, _ := fakeAgents(t)
	c := newInstallCase(t, good)
	c.sign(t, runtime.GOOS, runtime.GOARCH, "99.0.0", c.content)
	pub := c.priv.Public().(ed25519.PublicKey)
	c.inst.keys = c.inst.keys.With(release.KeyState{Revoked: []string{release.EncodePublicKey(pub)}})
	if _, err := c.inst.run(context.Background()); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("err = %v", err)
	}
	c.targetUnchanged(t)
}

func TestAgentInstallAcceptsAnEndorsedKey(t *testing.T) {
	good, _ := fakeAgents(t)
	c := newInstallCase(t, good)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c.priv = priv
	c.sign(t, runtime.GOOS, runtime.GOARCH, "2.2.0", c.content)
	if _, err := c.inst.run(context.Background()); err == nil {
		t.Fatal("an unendorsed key was accepted")
	}
	rootPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c.inst.keys = c.inst.keys.WithRoots(release.KeyState{Endorsed: []release.Endorsement{{Track: release.TrackRelease, Key: release.EncodePublicKey(pub), Root: release.EncodePublicKey(rootPub)}}}, []ed25519.PublicKey{rootPub})
	if v, err := c.inst.run(context.Background()); err != nil || v != "2.2.0" {
		t.Fatalf("v=%q err=%v", v, err)
	}
}
