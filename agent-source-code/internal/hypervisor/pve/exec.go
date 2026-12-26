package pve

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"patchmon-agent/internal/logutil"
)

const (
	pveshPath      = "/usr/bin/pvesh"
	maxOutput      = 8 << 20
	maxErrorOutput = 2000
	readTimeout    = 60 * time.Second
)

var (
	errOutputTooLarge = errors.New("the command's output is too large")
	errCommandStuck   = errors.New("an earlier Proxmox command cannot be stopped")
)

// stopGrace is how long a killed command gets to end. One that hangs on /etc/pve may not end at all.
var stopGrace = 10 * time.Second

var stuckCommands atomic.Int32

// The parent's environment is dropped: PERL5LIB and similar would change what pvesh loads as root.
var commandEnv = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "LC_ALL=C"}

// cappedBuffer must not embed bytes.Buffer: io.Copy would use its ReadFrom and skip the limit.
type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
	over  func()
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); len(p) > room {
		b.buf.Write(p[:max(room, 0)])
		if b.over != nil {
			b.over()
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

// run executes one fixed argument list, never a shell, and returns at most limit bytes of its stdout.
func run(ctx context.Context, limit int, argv ...string) ([]byte, error) {
	if stuckCommands.Load() > 0 {
		return nil, errCommandStuck
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stdout := &cappedBuffer{limit: limit, over: func() { cancel(errOutputTooLarge) }}
	stderr := &cappedBuffer{limit: maxErrorOutput}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = commandEnv
	cmd.Dir = "/"
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = 5 * time.Second
	err := waitOrLeave(ctx, cmd.Run)
	if errors.Is(err, errCommandStuck) {
		return nil, fmt.Errorf("%s: %w", argv[0], err)
	}
	if cause := context.Cause(ctx); cause != nil {
		return nil, fmt.Errorf("%s: %w", argv[0], cause)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %s", argv[0], err, logutil.Sanitize(strings.TrimSpace(stderr.buf.String())))
	}
	return stdout.buf.Bytes(), nil
}

// waitOrLeave returns once run does, or errCommandStuck when it has not ended stopGrace after ctx. While a
// command left behind is still there, no other is started.
func waitOrLeave(ctx context.Context, run func() error) error {
	var err error
	done := make(chan struct{})
	go func() {
		err = run()
		close(done)
	}()
	select {
	case <-done:
		return err
	case <-ctx.Done():
	}
	select {
	case <-done:
		return err
	case <-time.After(stopGrace):
		stuckCommands.Add(1)
		go func() {
			<-done
			stuckCommands.Add(-1)
		}()
		return errCommandStuck
	}
}
