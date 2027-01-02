package commands

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

type fakeDNFSkip struct {
	locked bool
	outs   []string
	errs   []error
	calls  []string
	shown  []string
	notes  []string
}

func (f *fakeDNFSkip) io(bin string, security, dnf5 bool) dnfSkipIO {
	return dnfSkipIO{
		bin:      bin,
		security: security,
		dnf5:     dnf5,
		locks:    func(string) bool { return f.locked },
		show:     func(args ...string) { f.shown = append(f.shown, strings.Join(args, " ")) },
		plan: func(args ...string) (string, error) {
			i := len(f.calls)
			f.calls = append(f.calls, strings.Join(args, " "))
			var out string
			var err error
			if i < len(f.outs) {
				out = f.outs[i]
			}
			if i < len(f.errs) {
				err = f.errs[i]
			}
			return out, err
		},
		note: func(msg string) { f.notes = append(f.notes, msg) },
	}
}

func TestDNFPatchAllSkipNoLocks(t *testing.T) {
	for _, bin := range []string{"dnf", "yum"} {
		f := &fakeDNFSkip{}
		if got := dnfPatchAllSkip(f.io(bin, false, false)); got != "" || len(f.calls) != 0 || len(f.notes) != 0 {
			t.Errorf("%s: flag %q, calls %q, notes %q", bin, got, f.calls, f.notes)
		}
	}
}

func TestDNFPatchAllSkipDNF5Unchanged(t *testing.T) {
	f := &fakeDNFSkip{locked: true}
	if got := dnfPatchAllSkip(f.io("dnf", false, true)); got != "" || len(f.calls) != 0 {
		t.Errorf("flag %q, calls %q", got, f.calls)
	}
}

func TestDNFPatchAllSkipWithLocks(t *testing.T) {
	cases := []struct {
		bin      string
		security bool
		plan     string
		want     string
	}{
		{"dnf", false, "upgrade --assumeno --disableplugin=versionlock --disableexcludes=main", "--nobest"},
		{"dnf", true, "upgrade --assumeno --security --disableplugin=versionlock --disableexcludes=main", "--nobest"},
		{"yum", false, "upgrade --assumeno --disableplugin=versionlock --disableexcludes=main", "--skip-broken"},
	}
	for _, c := range cases {
		f := &fakeDNFSkip{locked: true, outs: []string{"Nothing to do.\n"}}
		if got := dnfPatchAllSkip(f.io(c.bin, c.security, false)); got != c.want {
			t.Errorf("%s: flag %q, want %q", c.bin, got, c.want)
		}
		if !reflect.DeepEqual(f.calls, []string{c.plan}) || !reflect.DeepEqual(f.shown, f.calls) {
			t.Errorf("%s: calls %q shown %q", c.bin, f.calls, f.shown)
		}
		if len(f.notes) != 2 || !strings.Contains(f.notes[1], "It can, so Patch all skips") {
			t.Errorf("%s: notes %q", c.bin, f.notes)
		}
	}
}

func TestDNFPatchAllSkipFallsBackToAllExcludes(t *testing.T) {
	f := &fakeDNFSkip{locked: true, outs: []string{"Error: \n Problem: conflicting requests\n", "Nothing to do.\n"}, errs: []error{errors.New("exit status 1"), nil}}
	if got := dnfPatchAllSkip(f.io("dnf", false, false)); got != "--nobest" {
		t.Errorf("flag %q", got)
	}
	if len(f.calls) != 2 || !strings.HasSuffix(f.calls[1], "--disableexcludes=all") {
		t.Errorf("calls %q", f.calls)
	}
}

func TestDNFPatchAllSkipAcceptsDeclinedPlan(t *testing.T) {
	f := &fakeDNFSkip{locked: true, outs: []string{"Transaction Summary\nUpgrade 3 Packages\nOperation aborted.\n"}, errs: []error{zypperExit(t, 1)}}
	if got := dnfPatchAllSkip(f.io("dnf", false, false)); got != "--nobest" {
		t.Errorf("flag %q", got)
	}
}

func TestDNFPatchAllSkipRefusedWhenBrokenWithoutLocks(t *testing.T) {
	for _, err := range []error{errors.New("exit status 1"), zypperExit(t, 1)} {
		broken := "Error: \n Problem: nothing provides libfoo needed by bar\n"
		f := &fakeDNFSkip{locked: true, outs: []string{broken, broken}, errs: []error{err, err}}
		if got := dnfPatchAllSkip(f.io("dnf", false, false)); got != "" {
			t.Errorf("flag %q", got)
		}
		if len(f.calls) != 2 {
			t.Errorf("calls %q", f.calls)
		}
		last := f.notes[len(f.notes)-1]
		if !strings.Contains(last, "goes ahead as normal") || !strings.Contains(last, "dnf said: Problem: nothing provides libfoo needed by bar") {
			t.Errorf("notes %q", f.notes)
		}
	}
}

func TestDNFPatchAllSkipCancelled(t *testing.T) {
	f := &fakeDNFSkip{locked: true, errs: []error{context.Canceled}}
	if got := dnfPatchAllSkip(f.io("dnf", false, false)); got != "" || len(f.calls) != 1 || len(f.notes) != 1 {
		t.Errorf("flag %q calls %q notes %q", got, f.calls, f.notes)
	}
}

const dnf4NobestOutput = `Upgrading:
 wget                   aarch64 1.21.1-11.el9_8                 appstream 768 k
Installing weak dependencies:
 gawk-all-langpacks     aarch64 5.1.0-6.el9_8.1                 appstream 206 k
Skipping packages with conflicts:
(add '--best --allowerasing' to command line to force their upgrade):
 libcurl-minimal        aarch64 7.76.1-40.el9_8.9               baseos    222 k
Skipping packages with broken dependencies:
 curl                   aarch64 7.76.1-40.el9_8.9               baseos    290 k

Transaction Summary
================================================================================
Install   1 Package
Upgrade  44 Packages
Skip      2 Packages

Upgraded:
  wget-1.21.1-11.el9_8.aarch64
Skipped:
  curl-7.76.1-40.el9_8.9.aarch64    libcurl-minimal-7.76.1-40.el9_8.9.aarch64

Complete!
`

const yumSkipBrokenOutput = `Packages skipped because of dependency problems:
    curl-8.3.0-1.amzn2.0.14.x86_64 from amzn2-core
    rpm-libs-4.11.3-48.amzn2.0.8.x86_64 from amzn2-core

Updating:
 glibc                     x86_64    2.26-64.amzn2.0.7      amzn2-core    3.3 M
 tzdata                    noarch    2026f-1.amzn2.0.1      amzn2-core    484 k
Skipped (dependency problems):
 curl                      x86_64    8.3.0-1.amzn2.0.14     amzn2-core    384 k
 rpm                       x86_64    4.11.3-48.amzn2.0.7    amzn2-core    1.2 M
 rpm                       x86_64    4.11.3-48.amzn2.0.8    amzn2-core    1.2 M
 rpm-libs                  x86_64    4.11.3-48.amzn2.0.8    amzn2-core    278 k

Transaction Summary
================================================================================
Upgrade                        12 Packages
Skipped (dependency problems)   6 Packages

Skipped (dependency problems):
  curl.x86_64 0:8.3.0-1.amzn2.0.14
  rpm.x86_64 0:4.11.3-48.amzn2.0.7

Complete!
`

func TestDNFSkippedPackages(t *testing.T) {
	cases := []struct {
		name, out string
		want      []string
	}{
		{"dnf4", dnf4NobestOutput, []string{"libcurl-minimal", "curl"}},
		{"yum", yumSkipBrokenOutput, []string{"curl", "rpm", "rpm-libs"}},
		{"dnf4 wrapped name", "Skipping packages with broken dependencies:\n python3-dnf-plugin-versionlock\n                         noarch  4.3.0-24.el9_8                 baseos     60 k\n curl                   aarch64 7.76.1-40.el9_8.9               baseos    290 k\n\nTransaction Summary\n", []string{"python3-dnf-plugin-versionlock", "curl"}},
		{"nothing skipped", "Upgrading:\n wget aarch64 1.21.1-11.el9_8 appstream 768 k\n\nComplete!\n", nil},
	}
	for _, c := range cases {
		if got := dnfSkippedPackages(c.out); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestNoteDNFSkipped(t *testing.T) {
	var b strings.Builder
	noteDNFSkipped(writerSink{&b}, dnf4NobestOutput, false)
	if got := b.String(); got != "[patchmon] Not updated, held back by a local version lock or exclude: libcurl-minimal, curl\n" {
		t.Errorf("%q", got)
	}
	b.Reset()
	noteDNFSkipped(writerSink{&b}, "Complete!\n", true)
	if b.Len() != 0 {
		t.Errorf("%q", b.String())
	}
}

func TestFirstDNFErrorLineKeepsCause(t *testing.T) {
	out := "Error: \n Problem: cannot install the best update candidate for package pmbroken-1.0-1.noarch\n  - nothing provides pm-missing-dep needed by pmbroken-2.0-1.noarch\n(try to add '--skip-broken' to skip uninstallable packages)\n"
	want := "Problem: cannot install the best update candidate for package pmbroken-1.0-1.noarch - nothing provides pm-missing-dep needed by pmbroken-2.0-1.noarch"
	if got := firstDNFErrorLine(out); got != want {
		t.Errorf("%q", got)
	}
	if got := firstDNFErrorLine("Error: \n Problem: nothing provides libfoo needed by bar\n"); got != "Problem: nothing provides libfoo needed by bar" {
		t.Errorf("%q", got)
	}
}
