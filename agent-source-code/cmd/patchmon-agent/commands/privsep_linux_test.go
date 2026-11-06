//go:build linux

package commands

import (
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
		want   bool
		reason bool
	}{
		{"systemd unit start", 0, false, harden.InitSystemd, map[string]string{"INVOCATION_ID": "x"}, "", true, false},
		{"already marked", 0, true, harden.InitSystemd, map[string]string{"INVOCATION_ID": "x"}, "", false, false},
		{"not root", 990, false, harden.InitSystemd, map[string]string{"INVOCATION_ID": "x"}, "", false, false},
		{"manual root run", 0, false, harden.InitSystemd, nil, "0::/user.slice", false, false},
		{"old systemd", 0, false, harden.InitSystemd, nil, "0::/system.slice/patchmon-agent.service", false, true},
		{"openrc service", 0, false, harden.InitOpenRC, map[string]string{"RC_SVCNAME": "patchmon-agent"}, "", true, false},
		{"openrc manual", 0, false, harden.InitOpenRC, nil, "", false, false},
		{"cron install", 0, false, harden.InitNone, map[string]string{"INVOCATION_ID": "x"}, "", false, false},
	}
	for _, c := range cases {
		got, reason := conversionDecision(c.euid, c.marked, c.ini, env(c.env), c.cgroup)
		if got != c.want || (reason != "") != c.reason {
			t.Errorf("%s: got %v %q", c.name, got, reason)
		}
	}
}
