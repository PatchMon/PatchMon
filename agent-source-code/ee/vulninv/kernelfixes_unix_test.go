//go:build unix

package vulninv

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestAChangelogIsReadWithALimit(t *testing.T) {
	dir := t.TempDir()
	pipe := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Skip(err)
	}
	for _, path := range []string{pipe, dir, filepath.Join(dir, "none")} {
		if _, err := openChangelog(path); err == nil {
			t.Errorf("%s was opened", path)
		}
	}
	big := packed("linux (2-1) x; urgency=low\n" + strings.Repeat(strings.Repeat("x", 1023)+"\n", maxChangelogBytes>>10) + "linux (1-1) x; urgency=low\n")()
	open := func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(big)), nil }
	if _, ok := installedChangelog(t.Context(), open, "", "1-1", "2-1"); ok {
		t.Error("read past the limit")
	}
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if _, ok := installedChangelog(ctx, func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(packed(signedLog)())), nil }, "", "1-1", "2-1"); ok {
		t.Error("read after its time")
	}
}
