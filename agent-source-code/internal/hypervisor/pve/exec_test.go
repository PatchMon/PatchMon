//go:build !windows

package pve

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRunIsBoundedAndClean(t *testing.T) {
	t.Setenv("PERL5LIB", "/tmp/evil")
	out, err := run(context.Background(), 1000, "/usr/bin/env")
	if err != nil || strings.Contains(string(out), "PERL5LIB") {
		t.Errorf("environment: %q %v", out, err)
	}
	out, err = run(context.Background(), 1000, "/bin/echo", "$(id)", ";", "`id`")
	if err != nil || string(out) != "$(id) ; `id`\n" {
		t.Errorf("arguments must not reach a shell: %q %v", out, err)
	}
	start := time.Now()
	bounded, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if out, err := run(bounded, 100, "/usr/bin/head", "-c", "3000000", "/dev/zero"); !errors.Is(err, errOutputTooLarge) || out != nil {
		t.Errorf("too much output: %d bytes, %v", len(out), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := run(ctx, 100, "/bin/sleep", "30"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("time limit: %v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Error("the command was not stopped")
	}
	if _, err := run(context.Background(), 100, "/bin/ls", "/does-not-exist"); err == nil || !strings.Contains(err.Error(), "does-not-exist") {
		t.Errorf("stderr must be in the error: %v", err)
	}
}
