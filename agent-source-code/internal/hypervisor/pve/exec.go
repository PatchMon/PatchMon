package pve

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"patchmon-agent/internal/logutil"
)

const (
	pveshPath      = "/usr/bin/pvesh"
	maxOutput      = 8 << 20
	maxErrorOutput = 2000
	maxTaskOutput  = 64 << 10
	taskOutputDir  = "/run"
	readTimeout    = 60 * time.Second
)

var errOutputTooLarge = errors.New("the command's output is too large")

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
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stdout := &cappedBuffer{limit: limit, over: func() { cancel(errOutputTooLarge) }}
	stderr := &cappedBuffer{limit: maxErrorOutput}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = commandEnv
	cmd.Dir = "/"
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if cause := context.Cause(ctx); cause != nil {
		return nil, fmt.Errorf("%s: %w", argv[0], cause)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %s", argv[0], err, logutil.Sanitize(strings.TrimSpace(stderr.buf.String())))
	}
	return stdout.buf.Bytes(), nil
}

// runTask waits for one fixed argument list without a time limit and never kills it. The output goes to a
// file: Proxmox aborts a task whose output pipe closes, which leaves the guest locked and its disks frozen.
func runTask(argv ...string) (string, error) {
	return runTaskIn(taskOutputDir, argv...)
}

func runTaskIn(dir string, argv ...string) (string, error) {
	f, err := os.CreateTemp(dir, ".patchmon-task-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	if err := os.Remove(f.Name()); err != nil {
		return "", err
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = commandEnv
	cmd.Dir = "/"
	cmd.Stdout, cmd.Stderr = f, f
	err = cmd.Run()
	out, _ := io.ReadAll(io.NewSectionReader(f, 0, maxTaskOutput))
	return string(out), err
}
