//go:build !windows

package agents

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const rebootEntry = "@reboot /usr/local/bin/patchmon-agent serve >/dev/null 2>&1\n"

func scriptPart(t *testing.T, script []byte, from, to string) string {
	t.Helper()
	_, rest, ok := strings.Cut(string(script), from)
	part, _, ok2 := strings.Cut(rest, to)
	if !ok || !ok2 {
		t.Fatalf("no part from %q to %q", from, to)
	}
	return part
}

// runWithCrontab runs src with a crontab command that keeps root's crontab in a file, and returns the output and that file.
// The stand-in must always be there: without it src would change the real crontab of whoever runs the tests.
func runWithCrontab(t *testing.T, sh, src, mode, before string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	tab := filepath.Join(dir, "tab")
	if before != "missing" {
		if err := os.WriteFile(tab, []byte(before), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stub := `#!/bin/sh
case "$MODE $1" in
absent*) exit 127 ;;
"unreadable -l") echo "crontab: cannot read: Input/output error" >&2; exit 1 ;;
"busybox -l") [ -e "$TAB" ] || { echo "crontab: can't open 'root': No such file or directory" >&2; exit 1; }; cat "$TAB" ;;
*" -l") [ -e "$TAB" ] || { echo "no crontab for root" >&2; exit 1; }; cat "$TAB" ;;
"refused -") cat >/dev/null; exit 1 ;;
"lost -") cat >/dev/null ;;
*) cat > "$TAB.new"; mv "$TAB.new" "$TAB" ;;
esac
`
	files := map[string]string{"crontab": stub, "patchmon-agent": "#!/bin/sh\n"}
	if mode == "absent" {
		src = strings.ReplaceAll(src, "command -v crontab", "false")
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	src = "set -e\ninfo() { echo \"$1\"; }\nwarning() { echo \"$1\"; }\nsuccess() { echo \"$1\"; }\napply_policy_env() { :; }\n" +
		strings.ReplaceAll(src, "    /usr/local/bin/patchmon-agent serve", "    "+dir+"/patchmon-agent serve") + "\necho \"end $SERVICE_TYPE\"\n"
	cmd := exec.Command(sh, "-c", src)
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "TAB="+tab, "MODE="+mode)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	after, err := os.ReadFile(tab)
	if err != nil {
		return string(out), "missing"
	}
	return string(out), string(after)
}

func TestInstallerReportsACrontabEntryOnlyWhenItIsThere(t *testing.T) {
	const other = "# mine\n\nMAILTO=me\n5 4 * * * /root/backup 100%\\n\n"
	src := extractShellFunc(t, PatchmonInstallScript, "add_crontab_entry") +
		strings.TrimSuffix(strings.TrimSpace(scriptPart(t, PatchmonInstallScript, "    # No init system detected, use crontab as fallback\n", "# Installation complete\n")), "fi")
	for name, tc := range map[string]struct {
		mode, before, after string
		added               bool
	}{
		"no crontab yet":          {"", "missing", rebootEntry, true},
		"no crontab yet, busybox": {"busybox", "missing", rebootEntry, true},
		"empty crontab":           {"", "", rebootEntry, true},
		"other entries":           {"", other, other + rebootEntry, true},
		"entry already there":     {"", rebootEntry + other, other + rebootEntry, true},
		"unreadable crontab":      {"unreadable", other, other, false},
		"write refused":           {"refused", other, other, false},
		"write lost":              {"lost", "missing", "missing", false},
		"no cron installed":       {"absent", "missing", "missing", false},
	} {
		for _, sh := range shells(t) {
			t.Run(name+"/"+filepath.Base(sh), func(t *testing.T) {
				out, after := runWithCrontab(t, sh, src, tc.mode, tc.before)
				if after != tc.after {
					t.Errorf("crontab is %q, want %q", after, tc.after)
				}
				if strings.Contains(out, "Added crontab entry") != tc.added || strings.Contains(out, "will not start after a reboot") == tc.added {
					t.Errorf("wrong report:\n%s", out)
				}
				if want := map[bool]string{true: "end crontab", false: "end none"}[tc.added]; !strings.Contains(out, "started in background") || !strings.Contains(out, want) {
					t.Errorf("the agent was not started or the summary is wrong:\n%s", out)
				}
			})
		}
	}
}

func TestRemovalKeepsOtherCrontabEntries(t *testing.T) {
	src := scriptPart(t, PatchmonRemoveScript, "# Step 2: Remove crontab entries\n", "# Step 3:")
	for name, tc := range map[string]struct{ before, after string }{
		"no crontab":    {"missing", "missing"},
		"empty":         {"", ""},
		"only ours":     {rebootEntry, ""},
		"ours + others": {"MAILTO=me\n" + rebootEntry + "5 4 * * * x\n", "MAILTO=me\n5 4 * * * x\n"},
		"only others":   {"5 4 * * * x\n", "5 4 * * * x\n"},
	} {
		for _, sh := range shells(t) {
			t.Run(name+"/"+filepath.Base(sh), func(t *testing.T) {
				if out, after := runWithCrontab(t, sh, src, "", tc.before); after != tc.after {
					t.Errorf("crontab is %q, want %q\n%s", after, tc.after, out)
				}
			})
		}
	}
}
