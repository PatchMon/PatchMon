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

const dnfStubScript = `#!/bin/sh
printf '%s' "${0##*/}" >> "$STUB_LOG"
for a in "$@"; do printf ' [%s]' "$a" >> "$STUB_LOG"; done
echo >> "$STUB_LOG"
case "$*" in
*--disableplugin=versionlock*)
	[ "$STUB_PROBE_EXIT" = 0 ] && { echo "Nothing to do."; exit 0; }
	printf 'Error: \n Problem: nothing provides libfoo needed by bar\n'; exit 1;;
*makecache*) exit 0;;
esac
printf 'Upgrading:\n wget aarch64 1.21.1-11.el9_8 appstream 768 k\nSkipping packages with broken dependencies:\n curl aarch64 7.76.1-40.el9_8.9 baseos 290 k\n\n'
case "$*" in *--assumeno*) exit 1;; esac
[ "$STUB_RUN_EXIT" = 0 ] && echo "Complete!"
exit "$STUB_RUN_EXIT"
`

func TestRunPatchStepsDNFLockWiring(t *testing.T) {
	cases := []struct {
		name        string
		dryRun      bool
		locked      bool
		probeExit   string
		runExit     string
		wantErr     bool
		want        []string
		wantNote    string
		forbidNotes []string
	}{
		{
			name: "no locks: argv as before", runExit: "0",
			want:        []string{"dnf [makecache] [-q] [-y]", "dnf [upgrade] [-y]"},
			forbidNotes: []string{"version locks", "held back"},
		},
		{
			name: "locks: probe then --nobest", locked: true, probeExit: "0", runExit: "0",
			want: []string{
				"dnf [makecache] [-q] [-y]",
				"dnf [upgrade] [--assumeno] [--disableplugin=versionlock] [--disableexcludes=main]",
				"dnf [upgrade] [-y] [--nobest]",
			},
			wantNote: "[patchmon] Not updated, held back by a local version lock or exclude: curl",
		},
		{
			name: "locks, dry run", dryRun: true, locked: true, probeExit: "0", runExit: "0",
			want: []string{
				"dnf [makecache] [-q] [-y]",
				"dnf [upgrade] [--assumeno] [--disableplugin=versionlock] [--disableexcludes=main]",
				"dnf [upgrade] [--assumeno] [--nobest]",
			},
			wantNote: "[patchmon] Would not be updated, held back by a local version lock or exclude: curl",
		},
		{
			name: "locks, run fails: no skip note", locked: true, probeExit: "0", runExit: "1", wantErr: true,
			want: []string{
				"dnf [makecache] [-q] [-y]",
				"dnf [upgrade] [--assumeno] [--disableplugin=versionlock] [--disableexcludes=main]",
				"dnf [upgrade] [-y] [--nobest]",
			},
			forbidNotes: []string{"held back"},
		},
		{
			name: "locks, probe fails: argv as before", locked: true, probeExit: "1", runExit: "0",
			want: []string{
				"dnf [makecache] [-q] [-y]",
				"dnf [upgrade] [--assumeno] [--disableplugin=versionlock] [--disableexcludes=main]",
				"dnf [upgrade] [--assumeno] [--disableplugin=versionlock] [--disableexcludes=all]",
				"dnf [upgrade] [-y]",
			},
			wantNote:    "goes ahead as normal. dnf said: Problem: nothing provides libfoo needed by bar",
			forbidNotes: []string{"held back"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "argv.log")
			if err := os.WriteFile(filepath.Join(dir, "dnf"), []byte(dnfStubScript), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+"/bin:/usr/bin")
			t.Setenv("STUB_LOG", log)
			t.Setenv("STUB_PROBE_EXIT", c.probeExit)
			t.Setenv("STUB_RUN_EXIT", c.runExit)
			prevLocks, prevDNF5 := dnfLocalLocks, dnfIsDNF5
			t.Cleanup(func() { dnfLocalLocks, dnfIsDNF5 = prevLocks, prevDNF5 })
			dnfLocalLocks = func(string) bool { return c.locked }
			dnfIsDNF5 = func() bool { return false }

			var out bytes.Buffer
			req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "dnf", Kind: privileged.KindAll, DryRun: c.dryRun}
			err := runPatchSteps(context.Background(), &req, privileged.Grant{}, writerSink{w: &out})
			if (err != nil) != c.wantErr {
				t.Fatalf("err %v\n%s", err, out.String())
			}
			data, rerr := os.ReadFile(log)
			if rerr != nil {
				t.Fatal(rerr)
			}
			if got := strings.Split(strings.TrimSpace(string(data)), "\n"); strings.Join(got, "\n") != strings.Join(c.want, "\n") {
				t.Fatalf("argv:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"))
			}
			if c.wantNote != "" && !strings.Contains(out.String(), c.wantNote) {
				t.Errorf("missing %q in:\n%s", c.wantNote, out.String())
			}
			for _, n := range c.forbidNotes {
				if strings.Contains(out.String(), n) {
					t.Errorf("unexpected %q in:\n%s", n, out.String())
				}
			}
			if c.locked && !strings.Contains(out.String(), "$ dnf upgrade --assumeno --disableplugin=versionlock --disableexcludes=main") {
				t.Errorf("probe command not shown:\n%s", out.String())
			}
		})
	}
}
