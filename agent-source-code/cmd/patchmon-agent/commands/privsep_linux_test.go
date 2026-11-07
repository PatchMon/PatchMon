//go:build linux

package commands

import (
	"errors"
	"strings"
	"testing"

	"patchmon-agent/internal/harden"
)

func TestConversionDecision(t *testing.T) {
	env := func(kv map[string]string) func(string) string {
		return func(k string) string { return kv[k] }
	}
	cases := []struct {
		name   string
		ini    harden.Init
		env    map[string]string
		cgroup string
		parent string
		want   bool
		reason bool
	}{
		{"systemd unit start", harden.InitSystemd, map[string]string{"INVOCATION_ID": "x"}, "", "", true, false},
		{"manual root run", harden.InitSystemd, nil, "0::/user.slice", "bash", false, false},
		{"old systemd, cgroup v2", harden.InitSystemd, nil, "0::/system.slice/patchmon-agent.service\n", "", true, false},
		{"systemd 219, cgroup v1", harden.InitSystemd, nil, al2Cgroup, "", true, false},
		{"systemd 219 manual run from ssh", harden.InitSystemd, nil, al2ShellCgroup, "bash", false, false},
		{"another unit", harden.InitSystemd, nil, "0::/system.slice/patchmon-agent.service.d/x\n", "", false, false},
		{"openrc service", harden.InitOpenRC, nil, "", "supervise-daemon", true, false},
		{"openrc manual from a shell", harden.InitOpenRC, nil, "", "ash", false, true},
		{"cron install", harden.InitNone, map[string]string{"INVOCATION_ID": "x"}, "", "", false, false},
	}
	for _, c := range cases {
		got, reason := conversionDecision(c.ini, env(c.env), c.cgroup, c.parent)
		if got != c.want || (reason != "") != c.reason {
			t.Errorf("%s: got %v %q", c.name, got, reason)
		}
	}
}

func TestRootRefusedOnConvertedHost(t *testing.T) {
	if err := rootRefusal(true, false, harden.InitSystemd); err == nil || !strings.Contains(err.Error(), "systemctl restart patchmon-agent") {
		t.Fatalf("converted systemd host: %v", err)
	}
	if err := rootRefusal(true, false, harden.InitOpenRC); err == nil || !strings.Contains(err.Error(), "rc-service") {
		t.Fatalf("converted OpenRC host: %v", err)
	}
	if rootRefusal(true, true, harden.InitSystemd) != nil || rootRefusal(false, false, harden.InitSystemd) != nil {
		t.Fatal("refused on a root host")
	}
}

func TestParentProcessName(t *testing.T) {
	proc := map[string]string{
		"/proc/self/stat": "4242 (patchmon agent) S 77 4242 4242 0 -1 4194560 100 0 0 0",
		"/proc/77/comm":   "supervise-daemo\n",
	}
	links := map[string]string{"/proc/77/exe": "/sbin/supervise-daemon"}
	read := func(p string) ([]byte, error) {
		v, ok := proc[p]
		if !ok {
			return nil, errors.New("missing")
		}
		return []byte(v), nil
	}
	readlink := func(p string) (string, error) {
		v, ok := links[p]
		if !ok {
			return "", errors.New("missing")
		}
		return v, nil
	}
	if got := parentProcessName(read, readlink); got != "supervise-daemon" {
		t.Fatalf("exe: got %q", got)
	}
	delete(links, "/proc/77/exe")
	if got := parentProcessName(read, readlink); got != "supervise-daemon" {
		t.Fatalf("truncated comm fallback: got %q", got)
	}
	proc["/proc/77/comm"] = "bash\n"
	if got := parentProcessName(read, readlink); got != "bash" {
		t.Fatalf("got %q", got)
	}
	delete(proc, "/proc/self/stat")
	if got := parentProcessName(read, readlink); got != "" {
		t.Fatalf("got %q without /proc", got)
	}
}

func TestReconversionFailureRefusesRoot(t *testing.T) {
	cases := []struct {
		name            string
		marked, asRoot  bool
		res             harden.Result
		err             error
		stop, refusedOK bool
	}{
		{"converted again", true, false, harden.Result{Converted: true}, nil, false, false},
		{"harden error on converted host", true, false, harden.Result{}, errors.New("daemon-reload failed"), true, true},
		{"forced report-only policy", true, false, harden.Result{Skipped: "policy.yaml does not parse"}, nil, true, true},
		{"run_as_root opt-out", true, true, harden.Result{Skipped: "run_as_root"}, nil, false, false},
		{"first conversion fails", false, false, harden.Result{}, errors.New("useradd failed"), false, false},
	}
	for _, c := range cases {
		stop, err := reconversionOutcome(c.marked, c.asRoot, c.res, c.err)
		if stop != c.stop || (err != nil) != c.refusedOK {
			t.Errorf("%s: stop=%v err=%v", c.name, stop, err)
		}
		if err != nil && ExitCode(err) != ExitRefusedRoot {
			t.Errorf("%s: exit code %d", c.name, ExitCode(err))
		}
	}
}

const al2Cgroup = `11:cpuset:/
10:devices:/system.slice/patchmon-agent.service
9:memory:/system.slice/patchmon-agent.service
8:blkio:/system.slice/patchmon-agent.service
7:cpu,cpuacct:/system.slice/patchmon-agent.service
6:pids:/system.slice/patchmon-agent.service
1:name=systemd:/system.slice/patchmon-agent.service
`

const al2ShellCgroup = `10:devices:/system.slice/patchmon-agent.service
7:cpu,cpuacct:/system.slice/patchmon-agent.service
1:name=systemd:/user.slice/user-1000.slice/session-3.scope
`
