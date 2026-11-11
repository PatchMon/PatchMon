package system

import (
	"errors"
	"strings"
	"testing"
)

func lookOnly(found ...string) func(string) (string, error) {
	return func(name string) (string, error) {
		for _, f := range found {
			if f == name {
				return "/usr/sbin/" + name, nil
			}
		}
		return "", errors.New("not found")
	}
}

func TestRebootCommand(t *testing.T) {
	cases := []struct {
		name   string
		target RebootTarget
		want   string
	}{
		{"systemd", RebootTarget{GOOS: "linux", Systemd: true, LookPath: lookOnly("systemctl", "shutdown", "reboot")}, "/usr/sbin/systemctl reboot"},
		{"openrc", RebootTarget{GOOS: "linux", LookPath: lookOnly("shutdown", "reboot")}, "/usr/sbin/shutdown -r now"},
		{"busybox", RebootTarget{GOOS: "linux", LookPath: lookOnly("reboot")}, "/usr/sbin/reboot"},
		{"systemd without systemctl on PATH", RebootTarget{GOOS: "linux", Systemd: true, LookPath: lookOnly("reboot")}, "/usr/sbin/reboot"},
		{"freebsd", RebootTarget{GOOS: "freebsd", LookPath: lookOnly("shutdown")}, "/usr/sbin/shutdown -r now"},
		{"darwin", RebootTarget{GOOS: "darwin", LookPath: lookOnly("shutdown")}, "/usr/sbin/shutdown -r now"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			argv, err := RebootCommand(tc.target, 30)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(argv, " "); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	argv, err := RebootCommand(RebootTarget{GOOS: "windows"}, 45)
	if err != nil || !strings.HasSuffix(argv[0], "shutdown.exe") || strings.Join(argv[1:], " ") != "/r /t 45 /c PatchMon" {
		t.Fatalf("windows: %v %v", argv, err)
	}
	if _, err := RebootCommand(RebootTarget{GOOS: "linux", LookPath: lookOnly()}, 0); !errors.Is(err, ErrNoRebootCommand) {
		t.Fatalf("no command: %v", err)
	}
}
