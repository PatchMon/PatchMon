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
		euid   int
		marked bool
		ini    harden.Init
		env    map[string]string
		cgroup string
		parent string
		want   bool
		reason bool
	}{
		{"systemd unit start", 0, false, harden.InitSystemd, map[string]string{"INVOCATION_ID": "x"}, "", "", true, false},
		{"already marked", 0, true, harden.InitSystemd, map[string]string{"INVOCATION_ID": "x"}, "", "", false, false},
		{"not root", 990, false, harden.InitSystemd, map[string]string{"INVOCATION_ID": "x"}, "", "", false, false},
		{"manual root run", 0, false, harden.InitSystemd, nil, "0::/user.slice", "", false, false},
		{"old systemd", 0, false, harden.InitSystemd, nil, "0::/system.slice/patchmon-agent.service", "", false, true},
		{"openrc service", 0, false, harden.InitOpenRC, nil, "", "supervise-daemon", true, false},
		{"openrc manual from a shell", 0, false, harden.InitOpenRC, nil, "", "ash", false, true},
		{"cron install", 0, false, harden.InitNone, map[string]string{"INVOCATION_ID": "x"}, "", "", false, false},
	}
	for _, c := range cases {
		got, reason := conversionDecision(c.euid, c.marked, c.ini, env(c.env), c.cgroup, c.parent)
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
		"/proc/77/comm":   "supervise-daemon\n",
	}
	read := func(p string) ([]byte, error) {
		v, ok := proc[p]
		if !ok {
			return nil, errors.New("missing")
		}
		return []byte(v), nil
	}
	if got := parentProcessName(read); got != "supervise-daemon" {
		t.Fatalf("got %q", got)
	}
	proc["/proc/77/comm"] = "bash\n"
	if got := parentProcessName(read); got != "bash" {
		t.Fatalf("got %q", got)
	}
	delete(proc, "/proc/self/stat")
	if got := parentProcessName(read); got != "" {
		t.Fatalf("got %q without /proc", got)
	}
}
