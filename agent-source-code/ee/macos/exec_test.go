package macos

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestBoundedCommandUsesAFixedEnvironment(t *testing.T) {
	cmd, cancel := boundedCommand(time.Second, "plutil", "-help")
	defer cancel()
	if len(cmd.Env) != 1 || cmd.Env[0] != "PATH=/usr/bin:/bin:/usr/sbin:/sbin" || cmd.Dir != "/" {
		t.Fatalf("env %q dir %q", cmd.Env, cmd.Dir)
	}
}

func TestCappedOutputRefusesTooMuchOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses /bin/sh")
	}
	cmd, cancel := boundedCommand(10*time.Second, "/bin/sh", "-c", "head -c 5000000 /dev/zero")
	defer cancel()
	if _, err := cappedOutput(cmd); err == nil || !strings.Contains(err.Error(), "printed more than") {
		t.Fatalf("got %v", err)
	}
	cmd, cancel2 := boundedCommand(10*time.Second, "/bin/sh", "-c", "printf ok")
	defer cancel2()
	if out, err := cappedOutput(cmd); err != nil || string(out) != "ok" {
		t.Fatalf("got %q %v", out, err)
	}
}
