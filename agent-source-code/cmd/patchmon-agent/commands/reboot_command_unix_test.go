//go:build !windows

package commands

import (
	"strings"
	"testing"
	"time"
)

func TestRestartCommandIsStoppedAtItsLimit(t *testing.T) {
	prev := rebootCommandLimit
	rebootCommandLimit = 50 * time.Millisecond
	t.Cleanup(func() { rebootCommandLimit = prev })
	started := time.Now()
	err := runRebootCommand(t.Context(), []string{"/bin/sh", "-c", "exec sleep 30"})
	if err == nil || !strings.Contains(err.Error(), "did not finish within") {
		t.Fatalf("err = %v", err)
	}
	if took := time.Since(started); took > 20*time.Second {
		t.Fatalf("a command that hangs was waited for %v", took)
	}
	rebootCommandLimit = time.Minute
	if err := runRebootCommand(t.Context(), []string{"/bin/sh", "-c", "echo busy; exit 3"}); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("a failing command must keep its output: %v", err)
	}
}
