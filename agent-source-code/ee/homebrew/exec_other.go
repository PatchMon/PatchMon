//go:build !darwin

package homebrew

import (
	"context"
	"os/exec"
	"time"
)

// Command is only supported on macOS.
func Command(_ context.Context, _ ...string) (*exec.Cmd, func(), error) {
	return nil, func() {}, ErrNotInstalled
}

// Status always reports Homebrew as absent off macOS.
func Status() error { return ErrNotInstalled }

// Run is only supported on macOS.
func Run(_ time.Duration, _ ...string) ([]byte, error) {
	return nil, ErrNotInstalled
}
