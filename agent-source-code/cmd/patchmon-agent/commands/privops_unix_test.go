//go:build !windows

package commands

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patchmon-agent/internal/privileged"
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
				"apt-get [-o] [Dpkg::Options::=--force-confdef] [-o] [Dpkg::Options::=--force-confold] [-o] [Acquire::Retries=0] [--only-upgrade] [install] [-y] [openssl] [libssl3]",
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

func stageBinary(t *testing.T, content []byte) (staged, target string) {
	t.Helper()
	dir := t.TempDir()
	staged = filepath.Join(dir, "patchmon-agent.new")
	target = filepath.Join(dir, "patchmon-agent")
	if err := os.WriteFile(staged, content, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	return staged, target
}

func assertUntouched(t *testing.T, target string) {
	t.Helper()
	if b, _ := os.ReadFile(target); string(b) != "old binary" {
		t.Fatal("target binary was replaced")
	}
	entries, _ := os.ReadDir(filepath.Dir(target))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".patchmon-agent.new-") || strings.Contains(e.Name(), ".backup.") {
			t.Fatalf("left behind %s", e.Name())
		}
	}
}

func TestInstallAgentBinaryRefusesHashMismatch(t *testing.T) {
	staged, target := stageBinary(t, append([]byte("\x7fELF"), make([]byte, 64)...))
	wrong := strings.Repeat("0", 64)
	_, err := installAgentBinary(context.Background(), staged, target, wrong, nil, os.Geteuid())
	if err == nil || !strings.Contains(err.Error(), "hash mismatch") {
		t.Fatalf("err = %v", err)
	}
	assertUntouched(t, target)
}

func TestInstallAgentBinaryRefusesNonELF(t *testing.T) {
	content := []byte("#!/bin/sh\necho pwned\n")
	staged, target := stageBinary(t, content)
	sum := sha256.Sum256(content)
	_, err := installAgentBinary(context.Background(), staged, target, hex.EncodeToString(sum[:]), nil, os.Geteuid())
	if err == nil || !strings.Contains(err.Error(), "not an ELF") {
		t.Fatalf("err = %v", err)
	}
	assertUntouched(t, target)
}

func TestInstallAgentBinaryRefusesForeignOwnerAndSymlink(t *testing.T) {
	content := append([]byte("\x7fELF"), make([]byte, 64)...)
	staged, target := stageBinary(t, content)
	sum := sha256.Sum256(content)
	sha := hex.EncodeToString(sum[:])
	if _, err := installAgentBinary(context.Background(), staged, target, sha, nil, os.Geteuid()+1); err == nil {
		t.Fatal("accepted a staged file owned by another user")
	}
	link := staged + ".link"
	if err := os.Symlink(staged, link); err != nil {
		t.Fatal(err)
	}
	if _, err := installAgentBinary(context.Background(), link, target, sha, nil, os.Geteuid()); err == nil {
		t.Fatal("followed a symlinked staged file")
	}
	assertUntouched(t, target)
}
