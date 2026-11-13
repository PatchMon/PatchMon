package commands

import (
	"strings"
	"testing"

	"patchmon-agent/internal/privileged"
)

func planStrings(steps []cleanupStep) []string {
	out := make([]string, len(steps))
	for i, s := range steps {
		line := s.bin + " " + strings.Join(s.args, " ")
		if s.announce {
			line = "would run: " + line
		}
		if s.list != nil {
			line = "list: " + line + " -> " + strings.Join(s.remove([]string{"a", "b"}), " ")
		}
		out[i] = line
	}
	return out
}

func TestCleanupPlanPerManager(t *testing.T) {
	all := privileged.Request{Autoremove: true, Purge: true, CleanCache: true}
	lock := []string{"-o", "DPkg::Lock::Timeout=60"}
	cases := []struct {
		manager, bin string
		dry          bool
		want         []string
		notes        int
	}{
		{"apt", "apt-get", false, []string{"apt-get -o DPkg::Lock::Timeout=60 autoremove -y --purge", "apt-get -o DPkg::Lock::Timeout=60 clean"}, 0},
		{"apt", "apt-get", true, []string{"apt-get -o DPkg::Lock::Timeout=60 -s autoremove --purge", "would run: apt-get -o DPkg::Lock::Timeout=60 clean"}, 0},
		{"dnf", "dnf", false, []string{"dnf autoremove -y", "dnf clean all"}, 1},
		{"yum", "yum", true, []string{"yum autoremove --assumeno", "would run: yum clean all"}, 1},
		{"zypper", "", false, []string{"list: zypper --non-interactive --no-refresh packages --unneeded -> --non-interactive --no-refresh remove a b", "zypper --non-interactive clean"}, 1},
		{"apk", "", false, []string{"apk cache clean"}, 2},
		{"pacman", "pacman", false, []string{"list: pacman -Qdtq -> -Rns --noconfirm a b", "pacman -Sc --noconfirm"}, 1},
		{"pkg", "/usr/sbin/pkg", false, []string{"/usr/sbin/pkg autoremove -y", "/usr/sbin/pkg clean -y"}, 1},
		{"pkg", "/usr/sbin/pkg", true, []string{"/usr/sbin/pkg autoremove -n", "/usr/sbin/pkg clean -n"}, 1},
	}
	for _, c := range cases {
		req := all
		req.DryRun = c.dry
		var l []string
		if c.manager == "apt" {
			l = lock
		}
		steps, notes := cleanupPlan(c.manager, c.bin, &req, l)
		if got := planStrings(steps); strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s dry=%v:\n%s\nwant:\n%s", c.manager, c.dry, strings.Join(got, "\n"), strings.Join(c.want, "\n"))
		}
		if len(notes) != c.notes {
			t.Errorf("%s: notes %v, want %d", c.manager, notes, c.notes)
		}
	}
	steps, notes := cleanupPlan("apt", "apt-get", &privileged.Request{Purge: true}, nil)
	if len(steps) != 0 || len(notes) != 1 || !strings.Contains(notes[0], "autoremove is off") {
		t.Errorf("purge alone on apt: %v %v", planStrings(steps), notes)
	}
	if _, notes := cleanupPlan("dnf", "dnf", &privileged.Request{AptLockWaitSeconds: 30}, nil); len(notes) != 1 || !strings.Contains(notes[0], "only to apt") {
		t.Errorf("lock wait on dnf: %v", notes)
	}
}

func TestRunOptionParsers(t *testing.T) {
	zypper := `Loading repository data...
Reading installed packages...
S  | Repository | Name           | Version | Arch
---+------------+----------------+---------+-------
i  | @System    | libfoo1        | 1.0-1   | x86_64
i  | @System    | python3-unused | 3.1-2   | noarch
`
	if got := parseZypperUnneeded(zypper); strings.Join(got, ",") != "libfoo1,python3-unused" {
		t.Errorf("zypper unneeded = %v", got)
	}
	if got := parseZypperUnneeded("No packages found.\n"); len(got) != 0 {
		t.Errorf("zypper none = %v", got)
	}
	if got := parseLines("orphan1\norphan2\n\n"); strings.Join(got, ",") != "orphan1,orphan2" {
		t.Errorf("pacman orphans = %v", got)
	}
	if got := parseAptVersion("apt 2.4.11 (amd64)\nSupported modules:\n"); got != "2.4.11" {
		t.Errorf("apt version = %q", got)
	}
	for have, want := range map[string]bool{"2.4.11": true, "1.9.11": true, "1.9.10": false, "1.8.2.3": false, "2.0": true, "": false, "1.9.11ubuntu1": true} {
		if versionAtLeast(have, minAptLockTimeout) != want {
			t.Errorf("versionAtLeast(%q) != %v", have, want)
		}
	}
	if args, note := aptLockArgs(120, "2.6.1"); strings.Join(args, " ") != "-o DPkg::Lock::Timeout=120" || note != "" {
		t.Errorf("lock args on new apt: %v %q", args, note)
	}
	if args, note := aptLockArgs(120, "1.8.2"); args != nil || !strings.Contains(note, "1.9.11") {
		t.Errorf("lock args on old apt: %v %q", args, note)
	}
	big, neg := 99999, -5
	req := &privileged.Request{}
	(&runOptions{Autoremove: true, AptLockWaitSeconds: &big}).apply(req)
	if !req.Autoremove || req.AptLockWaitSeconds != privileged.MaxAptLockWaitSeconds {
		t.Errorf("apply: %+v", req)
	}
	(&runOptions{AptLockWaitSeconds: &neg}).apply(req)
	if req.AptLockWaitSeconds != 0 {
		t.Errorf("negative lock wait: %d", req.AptLockWaitSeconds)
	}
	var none *runOptions
	none.apply(req)
}

func TestCleanupRefusalHelperAndLocal(t *testing.T) {
	req := &privileged.Request{Op: privileged.OpPkgPatch, Manager: "apt", Kind: privileged.KindAll, CleanCache: true}
	if got := cleanupRefusal(req, privileged.Grant{PolicyPath: "/etc/patchmon/policy.yaml", CleanupRefusal: "no"}); got != "no" {
		t.Errorf("helper refusal = %q", got)
	}
	if got := cleanupRefusal(req, privileged.Grant{PolicyPath: "/etc/patchmon/policy.yaml"}); got != "" {
		t.Errorf("helper allows = %q", got)
	}
	withHostPolicy(t, privileged.Policy{Mode: privileged.ModeFull})
	if got := cleanupRefusal(req, privileged.Grant{}); got != "" {
		t.Errorf("local with no policy.yaml = %q", got)
	}
	withHostPolicy(t, privileged.Policy{Mode: privileged.ModeFull, FromFile: true, AllowPackageCleanup: false, PackageCleanupSet: true})
	if got := cleanupRefusal(req, privileged.Grant{}); !strings.Contains(got, "allow_package_cleanup: false") {
		t.Errorf("local refused = %q", got)
	}
	if got := cleanupRefusal(&privileged.Request{Op: privileged.OpPkgPatch}, privileged.Grant{}); got != "" {
		t.Errorf("no cleanup asked = %q", got)
	}
}
