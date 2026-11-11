//go:build !windows

package macos

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	collectKindPkg     = "pkg"
	collectKindReceipt = "receipt"
	maxCollectedFiles  = 64
	collectDirPrefix   = "net.patchmon.appstore-"
	staleCollectAge    = time.Hour
)

type collectedFile struct {
	path string
	kind string
}

type fileKey struct{ dev, ino uint64 }

type downloadCollector struct {
	src, priv string
	seen      map[fileKey]bool
	files     []collectedFile
}

func collectAppStoreDownload(cacheDir, adamID string, in io.Reader, out io.Writer, poll, limit time.Duration) error {
	if !ValidAdamID(adamID) {
		return fmt.Errorf("invalid App Store app ID %q", adamID)
	}
	sweepCollectDirs(cacheDir)
	priv, err := os.MkdirTemp(cacheDir, collectDirPrefix)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(priv) }()
	if err := os.Chmod(priv, 0o700); err != nil {
		return err
	}
	cmds := make(chan string, 1)
	go func() {
		defer close(cmds)
		if line, err := bufio.NewReader(in).ReadString('\n'); err == nil {
			cmds <- strings.TrimSpace(line)
		}
	}()
	c := &downloadCollector{src: filepath.Join(cacheDir, "com.apple.appstore", adamID), priv: priv, seen: map[fileKey]bool{}}
	tick := time.NewTicker(poll)
	defer tick.Stop()
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	for {
		c.scan()
		select {
		case cmd, ok := <-cmds:
			if !ok || cmd != "send" {
				return nil
			}
			c.scan()
			return c.send(out)
		case <-tick.C:
		case <-deadline.C:
			return fmt.Errorf("stopped after %v without being asked for the download", limit)
		}
	}
}

func sweepCollectDirs(cacheDir string) {
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), collectDirPrefix) {
			continue
		}
		info, err := os.Lstat(filepath.Join(cacheDir, e.Name()))
		if err != nil || !info.IsDir() || time.Since(info.ModTime()) < staleCollectAge {
			continue
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) == os.Geteuid() {
			_ = os.RemoveAll(filepath.Join(cacheDir, e.Name()))
		}
	}
}

func (c *downloadCollector) scan() {
	entries, err := os.ReadDir(c.src)
	if err != nil {
		return
	}
	for _, e := range entries {
		kind := ""
		switch name := e.Name(); {
		case name == "receipt":
			kind = collectKindReceipt
		case strings.HasSuffix(name, ".pkg"):
			kind = collectKindPkg
		default:
			continue
		}
		if len(c.files) >= maxCollectedFiles {
			return
		}
		src := filepath.Join(c.src, e.Name())
		info, err := os.Lstat(src)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			continue
		}
		key := fileKey{uint64(st.Dev), st.Ino}
		if c.seen[key] {
			continue
		}
		dst := filepath.Join(c.priv, fmt.Sprintf("%d.%s", len(c.files), kind))
		if err := os.Link(src, dst); err != nil {
			continue
		}
		c.seen[key] = true
		c.files = append(c.files, collectedFile{path: dst, kind: kind})
	}
}

func (c *downloadCollector) newest(kind string, limit int64) (*os.File, int64) {
	var best *os.File
	var bestInfo os.FileInfo
	for _, f := range c.files {
		if f.kind != kind {
			continue
		}
		fd, err := unix.Open(f.path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			continue
		}
		file := os.NewFile(uintptr(fd), f.path)
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
			_ = file.Close()
			continue
		}
		if best != nil && (info.ModTime().Before(bestInfo.ModTime()) || (info.ModTime().Equal(bestInfo.ModTime()) && info.Size() <= bestInfo.Size())) {
			_ = file.Close()
			continue
		}
		if best != nil {
			_ = best.Close()
		}
		best, bestInfo = file, info
	}
	if best == nil {
		return nil, 0
	}
	return best, bestInfo.Size()
}

func (c *downloadCollector) send(out io.Writer) error {
	pkg, pkgSize := c.newest(collectKindPkg, maxAppStorePkgBytes)
	receipt, receiptSize := c.newest(collectKindReceipt, maxAppStoreReceiptBytes)
	for _, f := range []*os.File{pkg, receipt} {
		if f != nil {
			defer func() { _ = f.Close() }()
		}
	}
	if err := writeHandoverMagic(out); err != nil {
		return err
	}
	if pkg == nil || receipt == nil {
		return writeFrame(out, frameKindNone, 0, nil)
	}
	if err := writeFrame(out, frameKindPkg, pkgSize, pkg); err != nil {
		return err
	}
	return writeFrame(out, frameKindReceipt, receiptSize, receipt)
}
