//go:build !windows

package handler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agents"
)

// An enrolled host counts as done only when its agent service runs.
func TestEnrolScriptsReinstallAHostWhoseServiceIsDown(t *testing.T) {
	const identity = `printf 'api_id=id1\napi_key=key1\nhost_id=h1\nserver=%s\n' "$SERVER"`
	const installer = `if [ "$FIXED" = 1 ]; then touch "$UP"; echo "PatchMon Agent installation completed successfully!"; exit 0; fi; echo "   226/NAMESPACE"; echo "ERROR: The agent is installed, but its service does not run, so this host is not monitored."; exit 1`
	record := `echo "$(basename "$0") $*" >> "$LOG"`
	stubs := map[string]map[string]string{
		"proxmox-lxc": {
			"pct": `case "$1" in
list) printf 'VMID Status Lock Name\n101 running ct\n' ;;
config) echo "hostname: ct" ;;
exec) shift 3; case "$*" in
  *installed_service_stopped*) "$@" ;;
  *ping_success*) echo ping_success ;;
  *patchmon_identity*) ` + identity + ` ;;
  *install.sh*) cat >/dev/null; echo "install" >> "$LOG"; ` + installer + ` ;;
  *"command -v curl"*) echo installed ;;
  hostname) echo ct ;;
  esac ;;
esac`,
			"timeout": `shift; exec "$@"`,
			"sleep":   "",
			"jq":      "",
		},
		"direct-host": {
			"id":             "echo 0",
			"sleep":          "",
			"uname":          `[ "$1" = -m ] && echo x86_64 || echo Linux`,
			"patchmon-agent": "",
			"rc-service":     `[ -e "$UP" ]`,
			"rc-update":      `[ -n "$OFF" ] || echo " patchmon-agent | default"`,
		},
	}
	type result struct {
		up, fixed, off, server string
		rc                     int
		want, not              []string
		untouched, openrc      bool
	}
	for kind, script := range map[string][]byte{"proxmox-lxc": agents.ProxmoxAutoEnrollScript, "direct-host": agents.DirectHostAutoEnrollScript} {
		cases := map[string]result{
			"service runs":       {up: "1", want: []string{"agent ping successful"}, not: []string{"reinstalling"}},
			"reinstall fixes it": {fixed: "1", want: []string{"service is not running - reinstalling"}, not: []string{"does not run", "agent ping successful"}},
			"service stays down": {rc: 1, want: []string{"service is not running - reinstalling", "its service does not run", "226/NAMESPACE"}, not: []string{"agent ping successful"}},
			"another server":     {server: "https://other.example.com", untouched: true, want: []string{"belongs to another PatchMon server (https://other.example.com)"}, not: []string{"reinstalling"}},
		}
		if kind == "proxmox-lxc" {
			cases["switched off"] = result{off: "1", untouched: true, want: []string{"is disabled, so nothing was changed - skipping", "Skipped because the agent's service is disabled", "systemctl enable --now patchmon-agent.service", "rc-update add patchmon-agent default", "install command from PatchMon again", "Container 101: ct"}, not: []string{"reinstalling", "somebody"}}
		} else {
			off := []string{"The agent's service is disabled, so nothing was changed", "install command from PatchMon again"}
			cases["switched off"] = result{off: "1", untouched: true, want: append(off, "systemctl enable --now patchmon-agent.service"), not: []string{"reinstalling", "rc-update"}}
			cases["switched off, OpenRC"] = result{off: "1", untouched: true, openrc: true, want: append(off, "rc-update add patchmon-agent default && rc-service patchmon-agent start"), not: []string{"reinstalling", "systemctl"}}
			cases["stopped, OpenRC"] = result{fixed: "1", openrc: true, want: []string{"service is not running - reinstalling"}, not: []string{"is disabled"}}
		}
		for name, tc := range cases {
			t.Run(kind+"/"+name, func(t *testing.T) {
				s := map[string]string{
					"systemctl": `case "$*" in is-enabled*) [ -z "$OFF" ] ;; *) [ -e "$UP" ] ;; esac`,
					// Like curl, read the headers to the end: under pipefail an unread pipe fails the call.
					"curl": record + `
case "$*" in *"-K -"*) cat >/dev/null ;; esac
out=; while [ $# -gt 0 ]; do [ "$1" = -o ] && out=$2; shift; done
[ "$out" = /dev/null ] || printf '%s\n' 'echo install >> "$LOG"; ` + installer + `' > "$out"; printf 200`,
				}
				for k, v := range stubs[kind] {
					s[k] = v
				}
				dir := writeStubs(t, s)
				server := tc.server
				if server == "" {
					server = "https://pm.example.com"
				}
				unit := "etc/systemd/system/patchmon-agent.service"
				dirs := []string{"run/systemd/system", "etc/systemd/system", "patchmon"}
				if tc.openrc {
					unit = "etc/init.d/patchmon-agent"
					dirs = []string{"etc/init.d", "patchmon"}
				}
				for _, p := range dirs {
					if err := os.MkdirAll(filepath.Join(dir, p), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				for _, p := range []string{unit, "patchmon/config.yml", "patchmon/credentials.yml", "log"} {
					if err := os.WriteFile(filepath.Join(dir, p), []byte("api_id: id1\napi_key: key1\npatchmon_server: "+server+"\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				up := filepath.Join(dir, "up")
				if tc.up == "1" {
					if err := os.WriteFile(up, nil, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				served := buildEnrollmentScript(script, kind, enrollmentScriptEnv{ServerURL: "https://pm.example.com", TokenKey: "k", TokenSecret: "s", CurlFlags: "-s"})
				served = strings.NewReplacer("/usr/local/bin/patchmon-agent", dir+"/patchmon-agent", "/run/systemd/system", dir+"/run/systemd/system",
					"/etc/systemd/system", dir+"/etc/systemd/system", "/etc/init.d", dir+"/etc/init.d", "/etc/patchmon", dir+"/patchmon", "_pi_me=$(id -u)", "_pi_me="+strconv.Itoa(os.Getuid())).Replace(served)
				cmd := exec.Command("sh")
				if kind == "proxmox-lxc" {
					cmd = exec.Command(bashWithArrays(t))
				}
				cmd.Stdin = strings.NewReader(served)
				cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "LOG=" + filepath.Join(dir, "log"), "TMPDIR=" + dir, "UP=" + up, "FIXED=" + tc.fixed, "OFF=" + tc.off, "SERVER=" + server}
				b, _ := cmd.CombinedOutput()
				out := string(b)
				if rc := cmd.ProcessState.ExitCode(); (rc != 0) != (tc.rc != 0) {
					t.Errorf("exit %d, want %d", rc, tc.rc)
				}
				for _, w := range tc.want {
					if !strings.Contains(out, w) {
						t.Errorf("output lacks %q", w)
					}
				}
				for _, w := range tc.not {
					if strings.Contains(out, w) {
						t.Errorf("output contains %q", w)
					}
				}
				if kind == "proxmox-lxc" && tc.rc != 0 && !strings.Contains(out, "Container 101: ct") {
					t.Error("the summary does not name the container")
				}
				log, _ := os.ReadFile(filepath.Join(dir, "log"))
				if strings.Contains(string(log), "auto-enrollment/enroll") {
					t.Error("the host was enrolled again")
				}
				if installs := strings.Count(string(log), "\ninstall\n"); (installs == 0) != (tc.up != "" || tc.untouched) {
					t.Errorf("%d installs", installs)
				}
				if t.Failed() {
					t.Logf("%s\nlog: %s", out, log)
				}
			})
		}
	}
}
