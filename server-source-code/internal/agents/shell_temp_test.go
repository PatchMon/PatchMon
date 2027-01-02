//go:build !windows

package agents

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestShellScriptsUseNoFixedTempNames(t *testing.T) {
	fixed := regexp.MustCompile(`/tmp/[A-Za-z0-9_.$-]*|\bcd /tmp\b`)
	for name, script := range map[string][]byte{
		"patchmon_install.sh":        PatchmonInstallScript,
		"patchmon_remove.sh":         PatchmonRemoveScript,
		"direct_host_auto_enroll.sh": DirectHostAutoEnrollScript,
		"proxmox_auto_enroll.sh":     ProxmoxAutoEnrollScript,
	} {
		for _, m := range fixed.FindAllString(string(script), -1) {
			if !strings.HasSuffix(m, ".XXXXXX") {
				t.Errorf("%s uses the fixed path %s", name, m)
			}
		}
	}
}

func TestShellScriptsKeepKeysOffCommandLines(t *testing.T) {
	onArgv := regexp.MustCompile(`(?m)^[^#\n]*-H [\\"']+X-(?:API|Auto-Enrollment)[^\n]*\$[^\n]*`)
	helper := extractShellFunc(t, PatchmonInstallScript, "curl_headers")
	for name, script := range map[string][]byte{
		"patchmon_install.sh":        PatchmonInstallScript,
		"direct_host_auto_enroll.sh": DirectHostAutoEnrollScript,
		"proxmox_auto_enroll.sh":     ProxmoxAutoEnrollScript,
	} {
		if m := onArgv.Find(script); m != nil {
			t.Errorf("%s puts a key in curl's arguments: %s", name, m)
		}
		if got := extractShellFunc(t, script, "curl_headers"); got != helper {
			t.Errorf("curl_headers in %s differs from patchmon_install.sh", name)
		}
	}
	for _, sh := range shells(t) {
		out, err := exec.Command(sh, "-c", helper+`curl_headers A 'plain' B 'q"u\o'`).Output()
		if want := "header = \"A: plain\"\nheader = \"B: q\\\"u\\\\o\"\n"; err != nil || string(out) != want {
			t.Errorf("%s: got %q, want %q (%v)", sh, out, want, err)
		}
	}
}

func TestProxmoxAgentInstallUsesAPrivateDirectory(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}
	fn := extractShellFunc(t, ProxmoxAutoEnrollScript, "curl_headers") + extractShellFunc(t, ProxmoxAutoEnrollScript, "run_agent_install")
	for _, inner := range shells(t) {
		for name, tc := range map[string]struct {
			body, curl string
			code       int
		}{
			"success":        {body: "exit 0", curl: "0", code: 0},
			"installer code": {body: "exit 7", curl: "0", code: 7},
			"download fails": {body: "exit 0", curl: "22", code: 22},
		} {
			t.Run(filepath.Base(inner)+"/"+name, func(t *testing.T) {
				dir := t.TempDir()
				log := filepath.Join(dir, "log")
				stubs := map[string]string{
					"timeout": `shift; exec "$@"`,
					"pct":     `echo "argv $*" >> '` + log + `'; shift 4; exec '` + inner + `' "$@"`,
					"curl": `echo "argv $*" >> '` + log + `'; sed 's/^/config /' >> '` + log + `'
while [ $# -gt 0 ]; do case "$1" in -o) out=$2; shift;; http*) echo "url $1" >> '` + log + `';; esac; shift; done
d=${out%/*}; echo "dir $d $(ls -ld "$d" | cut -c1-10)" >> '` + log + `'
printf '%s\n' 'echo "ran root=$PATCHMON_RUN_AS_ROOT"' '` + tc.body + `' > "$out"; exit ` + tc.curl,
				}
				for n, b := range stubs {
					if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\n"+b+"\n"), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				cmd := exec.Command(bash, "-c", fn+`
CURL_FLAGS='-sS'; run_as_root=true
run_agent_install 101 id1 key1 'https://pm.example.com/i?arch=amd64&x=1'`)
				cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
				out, _ := cmd.CombinedOutput()
				if got := cmd.ProcessState.ExitCode(); got != tc.code {
					t.Errorf("exit %d, want %d: %s", got, tc.code, out)
				}
				if ran := strings.Contains(string(out), "ran root=true"); ran != (tc.curl == "0") {
					t.Errorf("installer ran = %v: %s", ran, out)
				}
				data, err := os.ReadFile(log)
				if err != nil {
					t.Fatalf("%v: %s", err, out)
				}
				for _, want := range []string{`config header = "X-API-ID: id1"`, `config header = "X-API-KEY: key1"`, "url https://pm.example.com/i?arch=amd64&x=1", " drwx------"} {
					if !strings.Contains(string(data), want) {
						t.Errorf("missing %q in %s", want, data)
					}
				}
				if m := regexp.MustCompile(`(?m)^argv .*key1`).Find(data); m != nil {
					t.Errorf("the key is on a command line: %s", m)
				}
				used := regexp.MustCompile(`dir (/tmp/patchmon\.\w+)`).FindStringSubmatch(string(data))
				if used == nil {
					t.Fatalf("no private directory in %s", data)
				}
				if _, err := os.Stat(used[1]); !os.IsNotExist(err) {
					t.Errorf("%s was left behind", used[1])
				}
			})
		}
	}
}
