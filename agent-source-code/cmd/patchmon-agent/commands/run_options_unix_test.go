//go:build !windows

package commands

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patchmon-agent/internal/privileged"
)

func stubScript(t *testing.T, name, body string) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "argv.log")
	script := "#!/bin/sh\nprintf '%s' \"${0##*/}\" >> " + log + "\nfor a in \"$@\"; do printf ' [%s]' \"$a\" >> " + log + "; done\necho >> " + log + "\n" + body
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return log
}

func argv(t *testing.T, log string) string {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

const helperGrant = "/etc/patchmon/policy.yaml"

func TestRunOptionsAfterASuccessfulAptRun(t *testing.T) {
	log := stubScript(t, "apt-get", `[ "$1" = "--version" ] && echo "apt 2.6.1 (amd64)"
exit 0
`)
	req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "apt", Kind: privileged.KindAll, Autoremove: true, Purge: true, CleanCache: true, AptLockWaitSeconds: 120}
	var out bytes.Buffer
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{PolicyPath: helperGrant}, writerSink{w: &out}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	want := strings.Join([]string{
		"apt-get [--version]",
		"apt-get [-o] [DPkg::Lock::Timeout=120] [update] [-qq]",
		"apt-get [-o] [DPkg::Lock::Timeout=120] [-o] [Dpkg::Options::=--force-confdef] [-o] [Dpkg::Options::=--force-confold] [--with-new-pkgs] [upgrade] [-y]",
		"apt-get [-o] [DPkg::Lock::Timeout=120] [autoremove] [-y] [--purge]",
		"apt-get [-o] [DPkg::Lock::Timeout=120] [clean]",
	}, "\n")
	if got := argv(t, log); got != want {
		t.Errorf("argv:\n%s\nwant:\n%s", got, want)
	}
}

func TestRefusedCleanupLeavesTheRunSucceeding(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T) privileged.Grant{
		"helper": func(*testing.T) privileged.Grant {
			return privileged.Grant{PolicyPath: helperGrant, CleanupRefusal: "host policy sets allow_package_cleanup: false"}
		},
		"local": func(t *testing.T) privileged.Grant {
			withHostPolicy(t, privileged.Policy{Mode: privileged.ModeSecurityOnly, FromFile: true, AllowPackageCleanup: true})
			return privileged.Grant{}
		},
	} {
		t.Run(name, func(t *testing.T) {
			log := stubScript(t, "dnf", "exit 0\n")
			req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "dnf", Kind: privileged.KindAll, Autoremove: true, CleanCache: true}
			var out bytes.Buffer
			if err := runPatchSteps(context.Background(), &req, setup(t), writerSink{w: &out}); err != nil {
				t.Fatalf("the run must succeed: %v", err)
			}
			if got := argv(t, log); strings.Contains(got, "autoremove") || strings.Contains(got, "clean") {
				t.Errorf("refused cleanup ran:\n%s", got)
			}
			if !strings.Contains(out.String(), "[run options] package cleanup skipped: ") {
				t.Errorf("no note in the output:\n%s", out.String())
			}
		})
	}
}

func TestCleanupNeverRunsAfterAFailedPatch(t *testing.T) {
	log := stubScript(t, "dnf", `case "$1" in upgrade) exit 1 ;; esac
exit 0
`)
	req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "dnf", Kind: privileged.KindAll, Autoremove: true, CleanCache: true}
	var out bytes.Buffer
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{PolicyPath: helperGrant}, writerSink{w: &out}); err == nil {
		t.Fatal("the failed upgrade must fail the run")
	}
	if got := argv(t, log); strings.Contains(got, "autoremove") || strings.Contains(got, "clean") {
		t.Errorf("cleanup ran after a failed patch:\n%s", got)
	}
}

func TestPacmanRemovesOrphansOnlyWhenThereAreAny(t *testing.T) {
	log := stubScript(t, "pacman", `[ "$1" = "-Qdtq" ] && printf 'orphan-a\norphan-b\n'
exit 0
`)
	req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "pacman", Kind: privileged.KindAll, Autoremove: true}
	var out bytes.Buffer
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{PolicyPath: helperGrant}, writerSink{w: &out}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if got := argv(t, log); !strings.HasSuffix(got, "pacman [-Qdtq]\npacman [-Rns] [--noconfirm] [orphan-a] [orphan-b]") {
		t.Errorf("argv:\n%s", got)
	}

	log = stubScript(t, "pacman", `[ "$1" = "-Qdtq" ] && exit 1
exit 0
`)
	out.Reset()
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{PolicyPath: helperGrant}, writerSink{w: &out}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if got := argv(t, log); strings.Contains(got, "-Rns") || !strings.Contains(out.String(), "no unused packages") {
		t.Errorf("no orphans:\n%s\n%s", got, out.String())
	}
}

func TestDryRunCleanupSimulatesOrAnnounces(t *testing.T) {
	log := stubScript(t, "dnf", "exit 0\n")
	req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "dnf", Kind: privileged.KindAll, DryRun: true, Autoremove: true, CleanCache: true}
	var out bytes.Buffer
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{PolicyPath: helperGrant}, writerSink{w: &out}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if got := argv(t, log); !strings.Contains(got, "dnf [autoremove] [--assumeno]") || strings.Contains(got, "[clean]") {
		t.Errorf("argv:\n%s", got)
	}
	if !strings.Contains(out.String(), "dry run: would run dnf clean all") {
		t.Errorf("output:\n%s", out.String())
	}
}
