//go:build !windows

package harden

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"patchmon-agent/internal/privileged"

	logtest "github.com/sirupsen/logrus/hooks/test"
)

type fakeHost struct {
	root          string
	cmds          []string
	owners        map[string][2]int
	tmpOwners     [][2]int
	effectiveUser string
	unitText      string
	fail          string
	tools         []string
	systemd       string
	// refuses makes the check service fail when its unit contains one of these.
	refuses []string
	checked []string
}

func newFakeHost(t *testing.T, ini Init) *fakeHost {
	t.Helper()
	h := &fakeHost{root: t.TempDir(), owners: map[string][2]int{}, tools: []string{"useradd", "groupadd", "usermod", "rc-service"}, effectiveUser: "patchmon"}
	h.write(t, "/etc/passwd", "root:x:0:0:root:/root:/bin/sh\n", 0o644)
	h.write(t, "/etc/group", "root:x:0:\ndocker:x:998:\n", 0o644)
	h.write(t, "/usr/sbin/nologin", "", 0o755)
	h.write(t, "/etc/patchmon/config.yml", "patchmon_server: https://pm\n", 0o600)
	h.write(t, "/etc/patchmon/credentials.yml", "api_id: x\napi_key: y\n", 0o600)
	h.write(t, "/etc/patchmon/logs/patchmon-agent.log", "log\n", 0o600)
	switch ini {
	case InitSystemd:
		if err := os.MkdirAll(h.path("/run/systemd/system"), 0o755); err != nil {
			t.Fatal(err)
		}
		h.write(t, agentUnitPath, "[Service]\nUser=root\nExecStart=/usr/local/bin/patchmon-agent serve\n", 0o644)
	case InitOpenRC:
		h.write(t, agentInitPath, "#!/sbin/openrc-run\ncommand_user=\"root\"\n", 0o755)
	}
	return h
}

func (h *fakeHost) path(p string) string { return filepath.Join(h.root, p) }

func (h *fakeHost) write(t *testing.T, p, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(h.path(p)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.path(p), []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func (h *fakeHost) appendTo(p, line string) error {
	f, err := os.OpenFile(h.path(p), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = f.WriteString(line + "\n")
	return err
}

func (h *fakeHost) run(name string, args ...string) error {
	cmd := strings.TrimSpace(name + " " + strings.Join(args, " "))
	h.cmds = append(h.cmds, cmd)
	if h.fail != "" && strings.HasPrefix(cmd, h.fail) {
		return errors.New("simulated failure: " + cmd)
	}
	if cmd == "systemctl start "+checkUnitName {
		unit, err := os.ReadFile(h.path(checkUnitPath))
		if err != nil {
			return err
		}
		h.checked = append(h.checked, string(unit))
		for _, r := range h.refuses {
			if strings.Contains(string(unit), r) {
				return errors.New("Failed at step NAMESPACE spawning /usr/local/bin/patchmon-agent: Permission denied")
			}
		}
	}
	switch name {
	case "groupadd":
		return h.appendTo("/etc/group", "patchmon:x:990:")
	case "addgroup":
		if args[0] == "-S" {
			return h.appendTo("/etc/group", "patchmon:x:990:")
		}
		return h.rewriteGroup(args[1], args[0])
	case "useradd", "adduser":
		return h.appendTo("/etc/passwd", "patchmon:x:990:990:PatchMon agent:/var/lib/patchmon:/usr/sbin/nologin")
	case "usermod":
		return h.rewriteGroup(args[2], args[3])
	case "gpasswd":
		return h.removeFromGroup(args[2], args[1])
	case "delgroup", "deluser":
		return h.removeFromGroup(args[1], args[0])
	case "rc-service":
		if args[0] == privileged.HelperService {
			if err := os.MkdirAll(filepath.Dir(h.path(privileged.SocketPath)), 0o755); err != nil {
				return err
			}
			return os.WriteFile(h.path(privileged.SocketPath), nil, 0o660)
		}
	}
	return nil
}

func (h *fakeHost) rewriteGroup(group, user string) error {
	data, err := os.ReadFile(h.path("/etc/group"))
	if err != nil {
		return err
	}
	lines := strings.Split(string(data), "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, group+":") {
			if strings.HasSuffix(l, ":") {
				lines[i] = l + user
			} else {
				lines[i] = l + "," + user
			}
		}
	}
	return os.WriteFile(h.path("/etc/group"), []byte(strings.Join(lines, "\n")), 0o644)
}

func (h *fakeHost) removeFromGroup(group, user string) error {
	data, err := os.ReadFile(h.path("/etc/group"))
	if err != nil {
		return err
	}
	lines := strings.Split(string(data), "\n")
	for i, l := range lines {
		if !strings.HasPrefix(l, group+":") {
			continue
		}
		parts := strings.SplitN(l, ":", 4)
		var keep []string
		for _, m := range strings.Split(parts[3], ",") {
			if m != "" && m != user {
				keep = append(keep, m)
			}
		}
		parts[3] = strings.Join(keep, ",")
		lines[i] = strings.Join(parts, ":")
	}
	return os.WriteFile(h.path("/etc/group"), []byte(strings.Join(lines, "\n")), 0o644)
}

func (h *fakeHost) options() Options {
	return Options{
		Root:      h.root,
		GOOS:      "linux",
		Version:   "9.9.9",
		MachineID: func() string { return "4c4c4544-0042-3510-8051-b4c04f4e3532" },
		Run:       h.run,
		LookPath: func(name string) (string, error) {
			if slices.Contains(h.tools, name) {
				return "/usr/sbin/" + name, nil
			}
			return "", errors.New("not found")
		},
		Chown: func(f *os.File, uid, gid int) error {
			rel, _ := filepath.Rel(h.root, f.Name())
			if strings.HasPrefix(filepath.Base(rel), ".patchmon-harden-") {
				h.tmpOwners = append(h.tmpOwners, [2]int{uid, gid})
				return nil
			}
			h.owners["/"+rel] = [2]int{uid, gid}
			return nil
		},
		Restart: func(Init) error { h.cmds = append(h.cmds, "restart"); return nil },
		Output: func(_ string, args ...string) (string, error) {
			if len(args) > 0 && args[0] == "--version" {
				if h.systemd == "fail" {
					return "", errors.New("systemctl: not found")
				}
				if h.systemd == "" {
					return "systemd 255 (255.4-1ubuntu8)\n+PAM +AUDIT\n", nil
				}
				return h.systemd, nil
			}
			if len(args) > 0 && args[0] == "cat" {
				return "[Service]\nUser=patchmon\nExecStart=/usr/local/bin/patchmon-agent serve\n" + h.unitText, nil
			}
			return "User=" + h.effectiveUser + "\n", nil
		},
		LoadPolicy: func(p string) (privileged.Policy, []string) {
			data, err := os.ReadFile(p)
			if err != nil {
				return privileged.DefaultPolicy(), nil
			}
			return privileged.ParsePolicy(data)
		},
		WaitReady: func(Init) error { return nil },
	}
}

func (h *fakeHost) read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(h.path(p))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestHardenSystemdConvertsAndIsIdempotent(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	res, err := Run(h.options())
	if err != nil || !res.Converted || res.Init != InitSystemd {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	unit := h.read(t, agentUnitPath)
	for _, want := range []string{"User=patchmon", "NoNewPrivileges=yes", "ProtectSystem=strict", "ReadWritePaths=-/etc/patchmon -/var/lib/patchmon -/var/cache/patchmon", "CapabilityBoundingSet=\n", "UMask=0077", "Wants=patchmon-helper.socket"} {
		if !strings.Contains(unit, want) {
			t.Errorf("agent unit missing %q", want)
		}
	}
	if !strings.Contains(h.read(t, helperSocketPath), "SocketMode=0660") || !strings.Contains(h.read(t, helperServicePath), "helper --idle-exit=60s") {
		t.Error("helper units not written")
	}
	if got := h.read(t, privileged.MachineIDPath); got != "4c4c4544-0042-3510-8051-b4c04f4e3532\n" {
		t.Errorf("machine-id %q", got)
	}
	if p, _ := privileged.ParsePolicy([]byte(h.read(t, privileged.PolicyPath))); p.Mode != privileged.ModeFull || p.RunAsRoot {
		t.Errorf("policy %+v", p)
	}
	if h.read(t, privileged.MarkerPath) != "9.9.9\n" {
		t.Error("marker missing")
	}
	agent := [2]int{990, 990}
	for p, want := range map[string][2]int{
		"/etc/patchmon":                         {0, 990},
		"/etc/patchmon/config.yml":              agent,
		"/etc/patchmon/credentials.yml":         agent,
		"/etc/patchmon/logs":                    agent,
		"/etc/patchmon/logs/patchmon-agent.log": agent,
		"/var/lib/patchmon":                     agent,
		"/var/lib/patchmon/update":              agent,
		"/var/cache/patchmon":                   {0, 0},
		"/var/cache/patchmon/apk-secdb":         agent,
	} {
		if h.owners[p] != want {
			t.Errorf("%s owned by %v, want %v", p, h.owners[p], want)
		}
	}
	if !slices.Contains(h.tmpOwners, [2]int{0, 990}) {
		t.Error("machine-id not written as root:patchmon")
	}
	info, err := os.Stat(h.path(privileged.ConfigDir))
	if err != nil || info.Mode()&os.ModeSticky == 0 || info.Mode().Perm() != 0o770 {
		t.Errorf("/etc/patchmon mode %v", info.Mode())
	}
	if strings.Contains(h.read(t, "/etc/group"), "docker:x:998:patchmon") {
		t.Error("a fresh conversion must not add patchmon to the docker group")
	}
	enableIdx := slices.Index(h.cmds, "systemctl enable --now patchmon-helper.socket")
	if enableIdx < 0 || h.cmds[len(h.cmds)-1] != "restart" {
		t.Fatalf("commands %v", h.cmds)
	}

	first := h.read(t, agentUnitPath)
	h.cmds = nil
	if res, err := Run(h.options()); err != nil || !res.Converted {
		t.Fatalf("second run: %+v %v", res, err)
	}
	if h.read(t, agentUnitPath) != first {
		t.Error("second run changed the agent unit")
	}
	for _, c := range h.cmds {
		if strings.HasPrefix(c, "useradd") || strings.HasPrefix(c, "groupadd") || strings.HasPrefix(c, "usermod") {
			t.Errorf("second run repeated %q", c)
		}
	}
	if strings.Count(h.read(t, "/etc/passwd"), "\npatchmon:") != 1 {
		t.Error("user created twice")
	}
}

func TestHardenFailureLeavesAgentRunningAsRoot(t *testing.T) {
	for _, failAt := range []string{"useradd", "systemctl enable --now patchmon-helper.socket", "systemctl daemon-reload"} {
		t.Run(failAt, func(t *testing.T) {
			h := newFakeHost(t, InitSystemd)
			before := h.read(t, agentUnitPath)
			h.fail = failAt
			res, err := Run(h.options())
			if err == nil || res.Converted {
				t.Fatalf("res=%+v err=%v", res, err)
			}
			if h.read(t, agentUnitPath) != before {
				t.Error("agent unit changed after a failure")
			}
			if _, err := os.Stat(h.path(privileged.MarkerPath)); err == nil {
				t.Error("marker written after a failure")
			}
			if slices.Contains(h.cmds, "restart") {
				t.Error("agent restarted after a failure")
			}
		})
	}
}

func TestHardenRestoresAgentUnitWhenReloadFails(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	before := h.read(t, agentUnitPath)
	opts := h.options()
	opts.Run = func(name string, args ...string) error {
		if name == "systemctl" && len(args) == 1 && args[0] == "daemon-reload" {
			if strings.Contains(h.read(t, agentUnitPath), "User=patchmon") {
				return errors.New("reload failed")
			}
		}
		return h.run(name, args...)
	}
	if _, err := Run(opts); err == nil {
		t.Fatal("expected failure")
	}
	if h.read(t, agentUnitPath) != before {
		t.Error("agent unit not restored")
	}
	if _, err := os.Stat(h.path(privileged.MarkerPath)); err == nil {
		t.Error("marker left behind")
	}
}

func TestHardenOpenRCWithBusybox(t *testing.T) {
	h := newFakeHost(t, InitOpenRC)
	h.tools = []string{"adduser", "addgroup", "rc-service"}
	h.write(t, privileged.PolicyPath, "mode: full\nallow_docker_socket: true\n", 0o644)
	res, err := Run(h.options())
	if err != nil || !res.Converted || res.Init != InitOpenRC {
		t.Fatalf("res=%+v err=%v cmds=%v", res, err, h.cmds)
	}
	if !strings.Contains(h.read(t, agentInitPath), `command_user="patchmon:patchmon"`) ||
		!strings.Contains(h.read(t, agentInitPath), "need net patchmon-helper") {
		t.Error("agent init script not converted")
	}
	if !strings.Contains(h.read(t, helperInitPath), "--socket-group patchmon") {
		t.Error("helper init script not written")
	}
	for _, want := range []string{"addgroup -S patchmon", "rc-update add patchmon-helper default", "rc-service patchmon-helper restart", "addgroup patchmon docker"} {
		if !slices.ContainsFunc(h.cmds, func(c string) bool { return strings.HasPrefix(c, want) }) {
			t.Errorf("missing %q in %v", want, h.cmds)
		}
	}
}

func TestHardenSkips(t *testing.T) {
	h := newFakeHost(t, InitNone)
	if res, err := Run(h.options()); err != nil || res.Skipped == "" || len(h.cmds) != 0 {
		t.Fatalf("cron host: %+v %v %v", res, err, h.cmds)
	}

	h = newFakeHost(t, InitSystemd)
	opts := h.options()
	opts.GOOS = "freebsd"
	if res, _ := Run(opts); res.Skipped == "" || len(h.cmds) != 0 {
		t.Fatalf("freebsd: %+v", res)
	}

	h = newFakeHost(t, InitSystemd)
	opts = h.options()
	opts.RunAsRootEnv = true
	before := h.read(t, agentUnitPath)
	res, err := Run(opts)
	if err != nil || res.Skipped == "" || h.read(t, agentUnitPath) != before || len(h.cmds) != 0 {
		t.Fatalf("PATCHMON_RUN_AS_ROOT: %+v %v %v", res, err, h.cmds)
	}
	if p, _ := privileged.ParsePolicy([]byte(h.read(t, privileged.PolicyPath))); !p.RunAsRoot {
		t.Fatal("run_as_root not written")
	}
}

func TestHardenDoesNotFollowPlantedSymlinks(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	victim := h.path("/etc/shadow")
	h.write(t, "/etc/shadow", "root:*:1::::::\n", 0o600)
	if err := os.Remove(h.path("/etc/patchmon/config.yml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, h.path("/etc/patchmon/config.yml")); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(h.options()); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.owners["/etc/shadow"]; ok {
		t.Fatal("harden followed a symlink and chowned its target")
	}
	if info, _ := os.Stat(victim); info.Mode().Perm() != 0o600 {
		t.Fatal("harden changed the mode of a symlink target")
	}
}

func TestStatusReportsLayout(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	if _, err := Run(h.options()); err != nil {
		t.Fatal(err)
	}
	s := Status(h.options())
	for _, want := range []string{"Service manager: systemd", "patchmon user:   uid 990", "Agent runs as:   patchmon", "Converted by:    9.9.9"} {
		if !strings.Contains(s, want) {
			t.Errorf("status missing %q:\n%s", want, s)
		}
	}
}

func TestHardenNeverWritesAllowDockerSocketTrue(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	if _, err := Run(h.options()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(h.read(t, "/etc/group"), "docker:x:998:patchmon") {
		t.Fatal("patchmon added to the docker group by a policy harden wrote itself")
	}
	if p, _ := privileged.ParsePolicy([]byte(h.read(t, privileged.PolicyPath))); p.AllowDockerSocket || !p.DockerSocketSet {
		t.Fatalf("harden must write allow_docker_socket: false explicitly: %+v", p)
	}
}

func TestHardenRefusesUnparseablePolicy(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	h.write(t, privileged.PolicyPath, "run_as_root: [oops\n", 0o644)
	before := h.read(t, agentUnitPath)
	res, err := Run(h.options())
	if err != nil || res.Converted || !strings.Contains(res.Skipped, "does not parse") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if h.read(t, agentUnitPath) != before || len(h.cmds) != 0 {
		t.Fatal("converted despite an unparseable policy")
	}
}

func TestHardenAbortsOnSymlinkedManagedDir(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	victim := h.path("/etc/secret")
	h.write(t, "/etc/secret/file", "x", 0o600)
	if err := os.RemoveAll(h.path("/etc/patchmon/logs")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, h.path("/etc/patchmon/logs")); err != nil {
		t.Fatal(err)
	}
	before := h.read(t, agentUnitPath)
	if _, err := Run(h.options()); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("err = %v", err)
	}
	for p := range h.owners {
		if strings.HasPrefix(p, "/etc/secret") {
			t.Fatalf("followed the symlink and chowned %s", p)
		}
	}
	if h.read(t, agentUnitPath) != before {
		t.Fatal("agent unit changed")
	}
}

func TestHardenSkipsHardLinks(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	h.write(t, "/etc/shadow", "root:*:1::::::\n", 0o600)
	if err := os.Link(h.path("/etc/shadow"), h.path("/etc/patchmon/logs/hard.log")); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(h.options()); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.owners["/etc/patchmon/logs/hard.log"]; ok {
		t.Fatal("chowned a hard link")
	}
}

func TestHardenRefusesRootUIDAccount(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	if err := h.appendTo("/etc/passwd", "patchmon:x:0:0::/root:/bin/sh"); err != nil {
		t.Fatal(err)
	}
	if err := h.appendTo("/etc/group", "patchmon:x:0:"); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(h.options()); err == nil || !strings.Contains(err.Error(), "uid or gid 0") {
		t.Fatalf("err = %v", err)
	}
}

func TestHardenRefusesWhenADropInKeepsRoot(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	h.effectiveUser = "root"
	before := h.read(t, agentUnitPath)
	res, err := Run(h.options())
	if err == nil || res.Converted || !strings.Contains(err.Error(), "drop-in") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if h.read(t, agentUnitPath) != before {
		t.Fatal("agent unit not restored")
	}
	if _, err := os.Stat(h.path(privileged.MarkerPath)); err == nil {
		t.Fatal("marker left behind")
	}
}

func TestHardenRefusesAPrivilegedExecPrefix(t *testing.T) {
	for _, line := range []string{"ExecStart=+/usr/local/bin/patchmon-agent serve", "ExecStartPre=!/bin/true", "ExecStart=-!!/bin/x", "ExecStartPost=@+/bin/x y"} {
		h := newFakeHost(t, InitSystemd)
		h.unitText = "[Service]\nExecStart=\n" + line + "\n"
		res, err := Run(h.options())
		if err == nil || res.Converted || !strings.Contains(err.Error(), "runs as root despite User=") {
			t.Fatalf("%s: res=%+v err=%v", line, res, err)
		}
	}
	h := newFakeHost(t, InitSystemd)
	h.unitText = "ExecStart=-/usr/local/bin/patchmon-agent serve\n"
	if res, err := Run(h.options()); err != nil || !res.Converted {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestFailedReconversionKeepsAnExistingMarker(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	if res, err := Run(h.options()); err != nil || !res.Converted {
		t.Fatalf("first conversion: res=%+v err=%v", res, err)
	}
	h.effectiveUser = "root"
	for i := 0; i < 2; i++ {
		if res, err := Run(h.options()); err == nil || res.Converted {
			t.Fatalf("attempt %d: res=%+v err=%v", i, res, err)
		}
		if _, err := os.Lstat(h.path(privileged.MarkerPath)); err != nil {
			t.Fatalf("attempt %d: marker removed from an already converted host", i)
		}
	}
}

func TestPrivilegedExecLine(t *testing.T) {
	cases := map[string]bool{
		"ExecStart=+/bin/x":                                   true,
		"ExecStart=\\\n  !!/bin/x":                            true,
		"ExecStartPre=-\\\n+/bin/x":                           true,
		"ExecPaths=+/usr/bin":                                 false,
		"NoExecPaths=!/tmp":                                   false,
		"ExecStart=/bin/x --flag=+1":                          false,
		"# ExecStart=+/bin/x":                                 false,
		"ExecStart=/usr/local/bin/patchmon-agent \\\n  serve": false,
	}
	for unit, want := range cases {
		if got := privilegedExecLine(unit+"\n") != ""; got != want {
			t.Errorf("%q: got %v, want %v", unit, got, want)
		}
	}
}

func TestRunAsRootEnvExplainsTheNextStart(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	h.write(t, privileged.PolicyPath, "mode: full\n", 0o644)
	opts := h.options()
	opts.RunAsRootEnv = true
	res, err := Run(opts)
	if err != nil || res.Converted || !strings.Contains(res.Skipped, "the next service start converts this host") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	h2 := newFakeHost(t, InitSystemd)
	opts2 := h2.options()
	opts2.RunAsRootEnv = true
	res2, err := Run(opts2)
	if err != nil || res2.Skipped != "PATCHMON_RUN_AS_ROOT=1 is set" {
		t.Fatalf("res=%+v err=%v", res2, err)
	}
}

func TestAgentUnitSandboxFollowsTheSystemdVersion(t *testing.T) {
	if !strings.Contains(agentUnit, strictSandbox) {
		t.Fatal("the agent unit no longer contains the strict sandbox lines agentUnitFor replaces")
	}
	for _, v := range []int{0, 232, 255} {
		u := agentUnitFor(v)
		if !strings.Contains(u, "ProtectSystem=strict\nReadWritePaths=") {
			t.Errorf("systemd %d: ProtectSystem=strict without ReadWritePaths", v)
		}
	}
	for _, v := range []int{219, 231} {
		u := agentUnitFor(v)
		if strings.Contains(u, "ProtectSystem=strict") || strings.Contains(u, "ReadWritePaths") || !strings.Contains(u, "ProtectSystem=full\nReadWriteDirectories=/etc/patchmon\n") {
			t.Errorf("systemd %d unit:\n%s", v, u)
		}
	}
}

func TestHardenWritesTheLegacySandboxOnSystemd219(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	h.systemd = "systemd 219\n+PAM +AUDIT +SELINUX\n"
	if res, err := Run(h.options()); err != nil || !res.Converted {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	unit := h.read(t, agentUnitPath)
	if !strings.Contains(unit, "ProtectSystem=full") || !strings.Contains(unit, "ReadWriteDirectories=/etc/patchmon") || strings.Contains(unit, "ProtectSystem=strict") {
		t.Fatalf("unit on systemd 219:\n%s", unit)
	}
}

func TestUnreadableSystemdVersionWritesTheStrictUnitAndWarns(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	h.systemd = "fail"
	o := h.options()
	logger, hook := logtest.NewNullLogger()
	o.Logger = logger
	if res, err := Run(o); err != nil || !res.Converted {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if unit := h.read(t, agentUnitPath); !strings.Contains(unit, strictSandbox) {
		t.Fatalf("unit:\n%s", unit)
	}
	warned := false
	for _, e := range hook.AllEntries() {
		if strings.Contains(e.Message, "systemd version") {
			warned = true
		}
	}
	if !warned {
		t.Fatal("no warning about the unreadable systemd version")
	}
}

func TestHardenGrantsDockerFromThePolicyItFinds(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	h.write(t, privileged.PolicyPath, "mode: full\nallow_docker_socket: true\n", 0o644)
	if _, err := Run(h.options()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.read(t, "/etc/group"), "docker:x:998:patchmon") {
		t.Fatal("policy.yaml allows the Docker socket, but patchmon was not added to the docker group")
	}
}

func TestHardenDoesNotGrantDockerAgainstThePolicy(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	h.write(t, privileged.PolicyPath, "mode: full\nallow_docker_socket: false\n", 0o644)
	if _, err := Run(h.options()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(h.read(t, "/etc/group"), "docker:x:998:patchmon") {
		t.Fatal("patchmon added to the docker group against allow_docker_socket: false")
	}
}

func TestRevokeDocker(t *testing.T) {
	for _, tools := range [][]string{{"gpasswd"}, {"delgroup"}, {"deluser"}} {
		t.Run(tools[0], func(t *testing.T) {
			h := newFakeHost(t, InitSystemd)
			h.tools = tools
			h.write(t, "/etc/group", "root:x:0:\ndocker:x:998:alice,patchmon,bob\n", 0o644)
			changed, err := RevokeDocker(h.options())
			if err != nil || !changed {
				t.Fatalf("changed=%v err=%v cmds=%v", changed, err, h.cmds)
			}
			if got := h.read(t, "/etc/group"); !strings.Contains(got, "docker:x:998:alice,bob\n") {
				t.Fatalf("group file %q", got)
			}
			if changed, err := RevokeDocker(h.options()); err != nil || changed {
				t.Fatalf("second revoke changed=%v err=%v", changed, err)
			}
		})
	}
	h := newFakeHost(t, InitSystemd)
	h.tools = nil
	h.write(t, "/etc/group", "docker:x:998:patchmon\n", 0o644)
	if _, err := RevokeDocker(h.options()); err == nil {
		t.Fatal("no removal tool must be an error, not a silent success")
	}
}

func TestHardenGivesAPolicyWithASecondLinkAFileOfItsOwn(t *testing.T) {
	const settings = "mode: security-only\n"
	for _, linked := range []bool{true, false} {
		h := newFakeHost(t, InitSystemd)
		h.write(t, privileged.PolicyPath, settings, 0o644)
		before, err := os.Lstat(h.path(privileged.PolicyPath))
		if err != nil {
			t.Fatal(err)
		}
		backup := h.path("/root-backup-policy.yaml")
		if linked {
			if err := os.Link(h.path(privileged.PolicyPath), backup); err != nil {
				t.Fatal(err)
			}
		}
		opts := h.options()
		chown, opened := opts.Chown, false
		opts.Chown = func(f *os.File, uid, gid int) error {
			if f.Name() == h.path(privileged.ConfigDir) {
				opened = true
				if info, err := os.Lstat(h.path(privileged.PolicyPath)); err != nil || info.Sys().(*syscall.Stat_t).Nlink != 1 {
					t.Errorf("the folder is opened while the policy has a second link: %v", err)
				}
			}
			return chown(f, uid, gid)
		}
		if res, err := Run(opts); err != nil || !res.Converted {
			t.Fatalf("res=%+v err=%v", res, err)
		}
		after, err := os.Lstat(h.path(privileged.PolicyPath))
		if err != nil {
			t.Fatal(err)
		}
		if st := after.Sys().(*syscall.Stat_t); st.Nlink != 1 || after.Mode() != 0o644 || h.read(t, privileged.PolicyPath) != settings {
			t.Fatalf("linked=%v: %d links, mode %v", linked, st.Nlink, after.Mode())
		}
		if os.SameFile(before, after) == linked {
			t.Fatalf("linked=%v: same file = %v", linked, !linked)
		}
		if linked {
			if info, err := os.Lstat(backup); err != nil || !os.SameFile(before, info) || h.read(t, "/root-backup-policy.yaml") != settings {
				t.Fatalf("the other link changed: %v", err)
			}
		}
		if !opened {
			t.Fatal("the folder's rights were never set")
		}
	}
}

func TestHardenChecksTheSandboxBeforeTheSwitch(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	o := h.options()
	o.Run = func(name string, args ...string) error {
		if name == "systemctl" && args[0] == "start" && !strings.Contains(h.read(t, agentUnitPath), "User=root") {
			t.Error("the agent unit was switched before the check")
		}
		return h.run(name, args...)
	}
	res, err := Run(o)
	if err != nil || !res.Converted || res.ReducedSandbox || len(h.checked) != 1 {
		t.Fatalf("res=%+v err=%v checks=%d", res, err, len(h.checked))
	}
	_, service, _ := strings.Cut(h.read(t, agentUnitPath), "[Service]\n")
	service, _, _ = strings.Cut(service, "\n[Install]")
	for line := range strings.Lines(service) {
		if strings.HasPrefix(line, "Type=") || strings.HasPrefix(line, "ExecStart=") || strings.HasPrefix(line, "Restart") {
			continue
		}
		if !strings.Contains(h.checked[0], strings.TrimSpace(line)+"\n") {
			t.Errorf("the check leaves out %q", line)
		}
	}
	if strings.Contains(h.checked[0], "Restart") || !strings.Contains(h.checked[0], "Type=oneshot\nExecStart=/usr/local/bin/patchmon-agent --version\nTimeoutStartSec=30\n") {
		t.Errorf("check unit:\n%s", h.checked[0])
	}
	if exists(h.path(checkUnitPath)) {
		t.Error("the check unit was left behind")
	}
	if got := Sandbox(h.options()); got != "full" {
		t.Errorf("sandbox = %q", got)
	}
}

func TestHardenFallsBackToTheReducedSandbox(t *testing.T) {
	for _, systemd := range []string{"systemd 257 (257.9-1)\n", "systemd 219\n"} {
		t.Run(strings.Fields(systemd)[1], func(t *testing.T) {
			h := newFakeHost(t, InitSystemd)
			h.systemd = systemd
			h.refuses = []string{"ProtectSystem=", "PrivateTmp="}
			o := h.options()
			logger, hook := logtest.NewNullLogger()
			o.Logger = logger
			res, err := Run(o)
			if err != nil || !res.Converted || !res.ReducedSandbox {
				t.Fatalf("res=%+v err=%v", res, err)
			}
			unit := h.read(t, agentUnitPath)
			for _, key := range mountOptions {
				if strings.Contains(unit, "\n"+key+"=") {
					t.Errorf("the reduced unit still sets %s", key)
				}
			}
			for _, want := range []string{"User=patchmon", "NoNewPrivileges=yes", "CapabilityBoundingSet=\n", "RestrictNamespaces=yes", "Restart=always", "[Install]\nWantedBy=multi-user.target"} {
				if !strings.Contains(unit, want) {
					t.Errorf("the reduced unit lacks %q", want)
				}
			}
			warnings := 0
			for _, e := range hook.AllEntries() {
				if strings.Contains(e.Message, "reduced sandbox") {
					warnings++
				}
			}
			if warnings != 1 {
				t.Errorf("%d warnings about the reduced sandbox, want 1", warnings)
			}
			if !strings.HasPrefix(Sandbox(h.options()), "reduced: ") || !strings.Contains(Status(h.options()), "Sandbox:         reduced: ") {
				t.Errorf("sandbox = %q", Sandbox(h.options()))
			}
			h.refuses = nil
			if res, err := Run(h.options()); err != nil || res.ReducedSandbox || !strings.Contains(h.read(t, agentUnitPath), "PrivateTmp=yes") || Sandbox(h.options()) != "full" {
				t.Errorf("the next conversion did not go back to the full sandbox: %+v %v", res, err)
			}
		})
	}
}

func TestHardenKeepsTheServiceWhenNoAgentUnitCanStart(t *testing.T) {
	h := newFakeHost(t, InitSystemd)
	before := h.read(t, agentUnitPath)
	h.refuses = []string{"User=patchmon"}
	res, err := Run(h.options())
	if err == nil || !strings.Contains(err.Error(), checkUnitName) || res.Converted {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if h.read(t, agentUnitPath) != before || exists(h.path(checkUnitPath)) || exists(h.path(privileged.MarkerPath)) || exists(h.path(helperSocketPath)) {
		t.Error("the refused conversion changed the services")
	}
	if slices.Contains(h.cmds, "restart") || len(h.checked) != 2 {
		t.Errorf("commands %v, checks %d", h.cmds, len(h.checked))
	}
	if got := Sandbox(h.options()); got != "none, the service runs as root" {
		t.Errorf("sandbox = %q", got)
	}

	h.refuses = nil
	if _, err := Run(h.options()); err != nil {
		t.Fatal(err)
	}
	converted := h.read(t, agentUnitPath)
	h.refuses = []string{"User=patchmon"}
	if _, err := Run(h.options()); err == nil || h.read(t, agentUnitPath) != converted || !exists(h.path(privileged.MarkerPath)) {
		t.Errorf("a converted host lost its agent unit or marker: %v", err)
	}
}

func TestSandboxIsOnlyDescribedOnSystemd(t *testing.T) {
	if got := Sandbox(newFakeHost(t, InitOpenRC).options()); got != "" {
		t.Errorf("sandbox on OpenRC = %q", got)
	}
}

func TestHardenHandsThePatchResultsToTheAgent(t *testing.T) {
	const results = "/etc/patchmon/pending-patch-results"
	agent := [2]int{990, 990}
	h := newFakeHost(t, InitSystemd)
	h.write(t, results+"/enrolment/run.json", "{}", 0o600)
	h.write(t, results+"/enrolment/run.run", "{}", 0o600)
	h.write(t, "/etc/shadow", "secret", 0o600)
	if err := os.Symlink(h.path("/etc/shadow"), h.path(results+"/enrolment/link.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(h.path("/etc"), h.path(results+"/elsewhere")); err != nil {
		t.Fatal(err)
	}
	if res, err := Run(h.options()); err != nil || !res.Converted {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	for _, p := range []string{results, results + "/enrolment", results + "/enrolment/run.json", results + "/enrolment/run.run"} {
		if h.owners[p] != agent {
			t.Errorf("%s owned by %v, want %v", p, h.owners[p], agent)
		}
	}
	for p, mode := range map[string]os.FileMode{results: 0o700, results + "/enrolment": 0o700, results + "/enrolment/run.run": 0o600} {
		if info, err := os.Lstat(h.path(p)); err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s: %v %v, want %v", p, info, err, mode)
		}
	}
	if _, ok := h.owners["/etc/shadow"]; ok {
		t.Error("a symlink was followed")
	}

	fresh := newFakeHost(t, InitSystemd)
	if _, err := Run(fresh.options()); err != nil || fresh.owners[results] != agent {
		t.Fatalf("a host without results: owner %v, %v", fresh.owners[results], err)
	}
}
