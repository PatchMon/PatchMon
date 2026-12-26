//go:build !windows

package handler

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agents"
)

func bashWithArrays(t *testing.T) string {
	t.Helper()
	for _, p := range []string{"bash", "/opt/homebrew/bin/bash", "/usr/local/bin/bash"} {
		if exec.Command(p, "-c", "declare -A x").Run() == nil {
			return p
		}
	}
	t.Skip("bash 4 or later is not available")
	return ""
}

func TestEnrolmentKeyIsNotInheritedByChildren(t *testing.T) {
	const key, secret = "patchmon_ae_key", "s3cr3t-value"
	record := `{ echo "== $(basename "$0") $*"; env; } >> "$LOG"`
	enrolled := `sed 's/^/config /' >> "$LOG"; printf '%s\n' '{"host":{"id":"h1","api_id":"id1","api_key":"key1"}}' 201`
	stubs := map[string]map[string]string{
		"proxmox-lxc": {
			"pct": record + `
case "$1" in
list) printf 'VMID Status Lock Name\n101 running ct\n' ;;
config) echo "hostname: ct" ;;
exec) case "$*" in *"command -v curl"*) echo installed ;; *PATCHMON_*curl*) cat >/dev/null ;; esac ;;
esac`,
			"curl":    record + "\n" + enrolled,
			"jq":      record + "\n" + `case "$*" in *.host.api_id*) echo id1 ;; *.host.api_key*) echo key1 ;; *.host.id*) echo h1 ;; esac`,
			"timeout": `shift; exec "$@"`,
			"sleep":   "",
		},
		"direct-host": {
			"id": "echo 0",
			"curl": record + `
case "$*" in
*auto-enrollment/enroll*) ` + enrolled + ` ;;
*) while [ $# -gt 0 ]; do [ "$1" = -o ] && out=$2; shift; done
   printf '%s\n' '{ echo "== installer"; env; } >> "$LOG"' > "$out"; printf 200 ;;
esac`,
		},
	}
	scripts := map[string][]byte{"proxmox-lxc": agents.ProxmoxAutoEnrollScript, "direct-host": agents.DirectHostAutoEnrollScript}
	child := map[string]string{"proxmox-lxc": "== pct exec 101 -- sh -c", "direct-host": "== installer"}
	for kind, script := range scripts {
		env := []string{"AUTO_ENROLLMENT_KEY=" + key, "AUTO_ENROLLMENT_SECRET=" + secret, "PATCHMON_URL=https://pm.example.com"}
		served := buildEnrollmentScript(script, kind, enrollmentScriptEnv{ServerURL: "https://pm.example.com", TokenKey: key, TokenSecret: secret, CurlFlags: "-s"})
		for name, tc := range map[string]struct {
			script string
			env    []string
		}{
			"served":                      {served, nil},
			"served over the environment": {served, env},
			"run by hand":                 {string(script), env},
		} {
			t.Run(kind+"/"+name, func(t *testing.T) {
				dir := writeStubs(t, stubs[kind])
				log := filepath.Join(dir, "log")
				cmd := exec.Command("sh")
				if kind == "proxmox-lxc" {
					cmd = exec.Command(bashWithArrays(t))
				}
				cmd.Stdin = strings.NewReader(strings.ReplaceAll(tc.script, "/etc/patchmon", filepath.Join(dir, "etc")))
				cmd.Env = append([]string{"PATH=" + dir + ":" + os.Getenv("PATH"), "LOG=" + log, "TMPDIR=" + dir}, tc.env...)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
				b, err := os.ReadFile(log)
				if err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
				data := string(b)
				if !strings.Contains(data, child[kind]) {
					t.Fatalf("%q never ran:\n%s\n%s", child[kind], out, data)
				}
				for header, v := range map[string]string{"X-Auto-Enrollment-Key": key, "X-Auto-Enrollment-Secret": secret} {
					if !strings.Contains(data, `config header = "`+header+": "+v+`"`) {
						t.Errorf("curl did not get %s on stdin", header)
					}
				}
				if m := regexp.MustCompile(`(?m)^(?:==|\w+=).*(?:` + key + `|` + secret + `).*$`).FindString(data); m != "" {
					t.Errorf("a child process got the enrolment key: %s", m)
				}
			})
		}
	}
}
