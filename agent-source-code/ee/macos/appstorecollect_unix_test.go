//go:build !windows

package macos

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type collectorRun struct {
	cache, src string
	in         *io.PipeWriter
	out        bytes.Buffer
	done       chan error
}

func startCollector(t *testing.T) *collectorRun {
	t.Helper()
	cache := t.TempDir()
	r := &collectorRun{cache: cache, src: filepath.Join(cache, "com.apple.appstore", "803453959"), done: make(chan error, 1)}
	if err := os.MkdirAll(r.src, 0o700); err != nil {
		t.Fatal(err)
	}
	inR, inW := io.Pipe()
	r.in = inW
	go func() {
		r.done <- collectAppStoreDownload(cache, "803453959", inR, &r.out, 5*time.Millisecond, time.Minute)
	}()
	t.Cleanup(func() { _ = inW.Close() })
	return r
}

func (r *collectorRun) finish(t *testing.T, line string) error {
	t.Helper()
	if line != "" {
		if _, err := io.WriteString(r.in, line); err != nil {
			t.Fatal(err)
		}
	}
	_ = r.in.Close()
	select {
	case err := <-r.done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("collector did not stop")
		return nil
	}
}

func waitCaptured(t *testing.T, cache string, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		dirs, _ := filepath.Glob(filepath.Join(cache, "net.patchmon.appstore-*", "*"))
		if len(dirs) >= n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("collector did not capture %d files", n)
}

func privateDirs(cache string) []string {
	dirs, _ := filepath.Glob(filepath.Join(cache, "net.patchmon.appstore-*"))
	return dirs
}

func TestCollectAppStoreDownloadKeepsDeletedFiles(t *testing.T) {
	r := startCollector(t)
	pkg := filepath.Join(r.src, "rcj123.pkg")
	if err := os.WriteFile(pkg, []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.src, "receipt"), []byte("receipt bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitCaptured(t, r.cache, 2)
	priv := privateDirs(r.cache)
	if len(priv) != 1 {
		t.Fatalf("private dirs %v", priv)
	}
	if info, err := os.Stat(priv[0]); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("private dir mode %v %v", info, err)
	}
	f, err := os.OpenFile(pkg, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(" and complete")
	_ = f.Close()
	if err := os.RemoveAll(r.src); err != nil {
		t.Fatal(err)
	}
	if err := r.finish(t, "send\n"); err != nil {
		t.Fatal(err)
	}
	files, err := collectHandover(r.out.Bytes())
	if err != nil || len(files) != 2 || files[0].buf.String() != "partial and complete" || files[1].buf.String() != "receipt bytes" {
		t.Fatalf("handover %v %+v", err, files)
	}
	if left := privateDirs(r.cache); len(left) != 0 {
		t.Errorf("private dir not removed: %v", left)
	}
}

func TestCollectAppStoreDownloadSendsTheNewestPackage(t *testing.T) {
	r := startCollector(t)
	old := filepath.Join(r.src, "old.pkg")
	if err := os.WriteFile(old, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	waitCaptured(t, r.cache, 1)
	if err := os.WriteFile(filepath.Join(r.src, "new.pkg"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.src, "receipt"), []byte("r"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitCaptured(t, r.cache, 3)
	if err := r.finish(t, "send\n"); err != nil {
		t.Fatal(err)
	}
	files, err := collectHandover(r.out.Bytes())
	if err != nil || files[0].buf.String() != "new" {
		t.Fatalf("handover %v %+v", err, files)
	}
}

func TestCollectAppStoreDownloadIgnoresLinksAndSpecialFiles(t *testing.T) {
	r := startCollector(t)
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(r.src, "link.pkg")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(r.src, "receipt")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(r.src, "fifo.pkg"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(r.src, "dir.pkg"), 0o700); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if err := r.finish(t, "send\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := collectHandover(r.out.Bytes()); !errors.Is(err, errNothingCaptured) {
		t.Fatalf("want nothing captured, got %v", err)
	}
}

func TestCollectAppStoreDownloadDiscardsWithoutSend(t *testing.T) {
	for _, line := range []string{"", "stop\n", "send it\n"} {
		r := startCollector(t)
		if err := os.WriteFile(filepath.Join(r.src, "x.pkg"), []byte("p"), 0o644); err != nil {
			t.Fatal(err)
		}
		waitCaptured(t, r.cache, 1)
		if err := r.finish(t, line); err != nil {
			t.Fatal(err)
		}
		if r.out.Len() != 0 || len(privateDirs(r.cache)) != 0 {
			t.Errorf("%q: wrote %q, left %v", line, r.out.String(), privateDirs(r.cache))
		}
	}
}

func TestCollectAppStoreDownloadNeedsBothFiles(t *testing.T) {
	r := startCollector(t)
	if err := os.WriteFile(filepath.Join(r.src, "x.pkg"), []byte("p"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitCaptured(t, r.cache, 1)
	if err := r.finish(t, "send\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := collectHandover(r.out.Bytes()); !errors.Is(err, errNothingCaptured) {
		t.Fatalf("a package without a receipt must not be sent: %v", err)
	}
}

func TestCollectAppStoreDownloadRefusesBadAdamID(t *testing.T) {
	err := collectAppStoreDownload(t.TempDir(), "../x", strings.NewReader(""), io.Discard, time.Millisecond, time.Second)
	if err == nil {
		t.Fatal("bad adam ID accepted")
	}
}

func TestCollectAppStoreDownloadSweepsStaleDirs(t *testing.T) {
	cache := t.TempDir()
	stale := filepath.Join(cache, collectDirPrefix+"old")
	fresh := filepath.Join(cache, collectDirPrefix+"busy")
	other := filepath.Join(cache, "com.example.old")
	for _, d := range []string{stale, fresh, other} {
		if err := os.MkdirAll(filepath.Join(d, "x"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-2 * staleCollectAge)
	for _, d := range []string{stale, other} {
		_ = os.Chtimes(d, past, past)
	}
	if err := collectAppStoreDownload(cache, "1", strings.NewReader(""), io.Discard, time.Millisecond, time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Error("stale collector dir not removed")
	}
	for _, d := range []string{fresh, other} {
		if _, err := os.Stat(d); err != nil {
			t.Errorf("%s removed: %v", d, err)
		}
	}
}
