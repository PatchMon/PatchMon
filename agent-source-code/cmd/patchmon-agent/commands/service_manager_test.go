package commands

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
)

func TestOnlyARunningSystemdRestartsTheAgent(t *testing.T) {
	running := t.TempDir()
	missing := filepath.Join(running, "missing")
	for name, tc := range map[string]struct {
		runtime string
		tools   []string
		want    string
	}{
		"systemd runs": {running, []string{"systemctl"}, managerSystemd},
		"systemctl installed, systemd not running": {missing, []string{"systemctl"}, managerNone},
		"the same with OpenRC":                     {missing, []string{"systemctl", "rc-service"}, managerOpenRC},
		"OpenRC":                                   {missing, []string{"rc-service"}, managerOpenRC},
		"no service manager":                       {missing, nil, managerNone},
		"runtime folder without systemctl":         {running, nil, managerNone},
	} {
		look := func(tool string) (string, error) {
			if slices.Contains(tc.tools, tool) {
				return "/usr/bin/" + tool, nil
			}
			return "", errors.New("not found")
		}
		if got := serviceManager(tc.runtime, look); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

// restartService ends the process, so a test can only see what it asks.
func TestARestartAsksWhichServiceManagerRuns(t *testing.T) {
	calls := callsIn(t, "version_update.go", "restartService")
	if len(calls["serviceManager"]) != 1 {
		t.Fatalf("restartService calls serviceManager %d times, want once", len(calls["serviceManager"]))
	}
}
