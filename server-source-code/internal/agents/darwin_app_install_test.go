package agents

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const darwinAppStubs = `#!/bin/sh
d=$(dirname "$0")/..
echo "$(basename "$0") $*" >> "$d/calls"
case "$(basename "$0")" in
  codesign)
    case "$1" in
      -dv) [ -f "$d/agent-team" ] && echo "TeamIdentifier=$(cat "$d/agent-team")" >&2; echo "Identifier=net.patchmon.agent" >&2 ;;
      --verify) [ -f "$d/agent-team" ] ;;
    esac ;;
  curl)
    cat > /dev/null
    out=""; prev=""
    for a in "$@"; do [ "$prev" = "-o" ] && out="$a"; prev="$a"; done
    code=$(cat "$d/http-code")
    printf 'pkg' > "$out"
    printf '%s' "$code" ;;
  pkgutil)
    team=$(cat "$d/pkg-team")
    [ -f "$d/pkg-unsigned" ] && { echo 'Package "x":'; echo '   Status: no signature'; exit 1; }
    printf '%s\n' 'Package "PatchMonAgent.pkg":' '   Status: signed by a developer certificate issued by Apple for distribution' \
      '   Notarization: trusted by the Apple notary service' '   Signed with a trusted timestamp on: 2026-11-09 17:17:17 +0000' \
      '   Certificate Chain:' "    1. Developer ID Installer: Example Ltd ($team)" '       Expires: 2027-12-09 14:17:58 +0000' \
      '    2. Developer ID Certification Authority' '    3. Apple Root CA' ;;
  spctl)
    [ -f "$d/gatekeeper-rejects" ] && { echo "$4: rejected"; exit 3; }
    printf '%s\n' "$4: accepted" 'source=Notarized Developer ID' "origin=Developer ID Installer: Example Ltd ($(cat "$d/pkg-team"))" ;;
  installer) [ ! -f "$d/installer-fails" ] ;;
  mktemp)
    if [ -f "$d/loose-tmp" ]; then mkdir -m 755 "$d/bin/.patchmon-pkg.loose"; echo "$d/bin/.patchmon-pkg.loose"; exit 0; fi
    PATH=/usr/bin:/bin exec mktemp "$@" ;;
  patchmon-agent) : ;;
esac
`

func TestDarwinInstallApp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell test")
	}
	fn := logStubs + extractShellFunc(t, PatchmonInstallScript, "darwin_install_app")
	cases := []struct {
		name      string
		setup     map[string]string
		wantOK    bool
		note      string
		installer bool
		restart   bool
	}{
		{name: "notarised package from the agent's team", wantOK: true, installer: true},
		{name: "no package on the server", setup: map[string]string{"http-code": "404"}, note: "the server has no macOS installer package"},
		{name: "server error", setup: map[string]string{"http-code": "500"}, note: "could not be downloaded (HTTP 500)"},
		{name: "package from another team", setup: map[string]string{"pkg-team": "ZZZZZZZZZZ"}, note: "from team ABCDE12345"},
		{name: "unsigned package", setup: map[string]string{"pkg-unsigned": ""}, note: "not a notarised Developer ID Installer package"},
		{name: "Gatekeeper rejects", setup: map[string]string{"gatekeeper-rejects": ""}, note: "Gatekeeper does not accept"},
		{name: "ad-hoc signed agent", setup: map[string]string{"agent-team": "-"}, note: "not signed with a Developer ID"},
		{name: "Installer fails", setup: map[string]string{"installer-fails": ""}, note: "Installer failed", installer: true, restart: true},
		{name: "download directory others can enter", setup: map[string]string{"loose-tmp": ""}, note: "is not a private directory"},
	}
	// Hard links to one file: macOS scans every new executable file on its first exec.
	stub := filepath.Join(t.TempDir(), "stub")
	if err := os.WriteFile(stub, []byte(darwinAppStubs), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sh := range shells(t) {
		for _, tc := range cases {
			t.Run(filepath.Base(sh)+"/"+tc.name, func(t *testing.T) {
				dir := t.TempDir()
				bin := filepath.Join(dir, "bin")
				if err := os.Mkdir(bin, 0o755); err != nil {
					t.Fatal(err)
				}
				for _, n := range []string{"codesign", "curl", "pkgutil", "spctl", "installer", "mktemp", "patchmon-agent"} {
					if err := os.Link(stub, filepath.Join(bin, n)); err != nil {
						t.Fatal(err)
					}
				}
				files := map[string]string{"agent-team": "ABCDE12345", "pkg-team": "ABCDE12345", "http-code": "200"}
				for k, v := range tc.setup {
					files[k] = v
				}
				for k, v := range files {
					if k == "agent-team" && v == "-" {
						continue
					}
					if err := os.WriteFile(filepath.Join(dir, k), []byte(v), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				userTmp := filepath.Join(dir, "user-tmp")
				if err := os.Mkdir(userTmp, 0o777); err != nil {
					t.Fatal(err)
				}
				src := "PATH=" + bin + ":$PATH\nAPI_ID=id API_KEY=key PATCHMON_URL=https://pm.example CURL_FLAGS=\nTMPDIR=" + userTmp + "\n" + fn +
					`if darwin_install_app "$1"; then echo RESULT=ok; else echo "RESULT=fail NOTE=$DARWIN_APP_NOTE"; fi` + "\n"
				out, err := exec.Command(sh, "-c", src, "_", filepath.Join(bin, "patchmon-agent")).CombinedOutput()
				if err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
				calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
				got := string(out)
				if tc.wantOK != strings.Contains(got, "RESULT=ok") || (!tc.wantOK && !strings.Contains(got, tc.note)) {
					t.Fatalf("want ok=%v note %q, got:\n%s", tc.wantOK, tc.note, got)
				}
				if ran := strings.Contains(string(calls), "installer -pkg"); ran != tc.installer {
					t.Errorf("installer ran=%v, want %v\n%s", ran, tc.installer, calls)
				}
				if ran := strings.Contains(string(calls), "patchmon-agent service install"); ran != tc.restart {
					t.Errorf("service install ran=%v, want %v\n%s", ran, tc.restart, calls)
				}
				if strings.Contains(string(calls), "key") {
					t.Errorf("API key reached a command line:\n%s", calls)
				}
				if left, _ := filepath.Glob(filepath.Join(bin, ".patchmon-pkg.*")); len(left) != 0 && !strings.Contains(tc.name, "others can enter") {
					t.Errorf("temporary directory left behind: %v", left)
				}
				if used, _ := os.ReadDir(userTmp); len(used) != 0 {
					t.Errorf("TMPDIR was used: %v", used)
				}
				for _, line := range strings.Split(string(calls), "\n") {
					if strings.HasPrefix(line, "curl ") && !strings.Contains(line, " -o "+bin+"/.patchmon-pkg.") {
						t.Errorf("package not downloaded into the agent directory: %s", line)
					}
				}
				if strings.Contains(tc.name, "others can enter") && strings.Contains(string(calls), "curl ") {
					t.Errorf("downloaded into a directory others can enter:\n%s", calls)
				}
			})
		}
	}
}
