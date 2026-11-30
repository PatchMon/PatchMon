package system

import (
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestShutdownArgs(t *testing.T) {
	if got := shutdownArgs("linux", 5, "-c now"); !slices.Equal(got, []string{"-r", "+5", "PatchMon: -c now"}) {
		t.Fatalf("linux %q", got)
	}
	if got := shutdownArgs("windows", 2, "/a"); !slices.Equal(got, []string{"/r", "/t", "120", "/c", "PatchMon: /a"}) {
		t.Fatalf("windows %q", got)
	}
}

func TestRebootMessage(t *testing.T) {
	if got := rebootMessage("a\x1b[2J\nb\u202e\x00"); got != "PatchMon: a [2J b" {
		t.Fatalf("%q", got)
	}
	if got := rebootMessage(" \n"); got != "PatchMon: restart requested" {
		t.Fatalf("%q", got)
	}
	long := rebootMessage(strings.Repeat("é", 500))
	if !utf8.ValidString(long) || utf8.RuneCountInString(long) != len("PatchMon: ")+maxRebootReason {
		t.Fatalf("length %d", utf8.RuneCountInString(long))
	}
}

func TestExecuteRebootRejectsDelay(t *testing.T) {
	for _, d := range []int{-5, 0, 61} {
		if (&Detector{}).ExecuteReboot(d, "") == nil {
			t.Fatalf("delay %d accepted", d)
		}
	}
}

func TestStartReboot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	if err := startReboot(exec.Command("sh", "-c", "exit 0"), 5*time.Second); err != nil {
		t.Fatal(err)
	}
	err := startReboot(exec.Command("sh", "-c", "echo not permitted >&2; exit 1"), 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "not permitted") {
		t.Fatalf("got %v", err)
	}
	slow := exec.Command("sleep", "30")
	if err := startReboot(slow, 50*time.Millisecond); err != nil {
		t.Fatalf("a foreground countdown counts as accepted, got %v", err)
	}
	_ = slow.Process.Kill()
}
