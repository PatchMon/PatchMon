//go:build !windows

package compliance

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"patchmon-agent/internal/privileged"

	"github.com/sirupsen/logrus"
)

// InstallStagedSSG installs a datastream staged by one of ownerUIDs and records its version.
func InstallStagedSSG(logger *logrus.Logger, stageDir, file, version string, ownerUIDs ...int) error {
	if !privileged.ValidSSGFile(file) {
		return fmt.Errorf("invalid SSG file name %q", file)
	}
	if !privileged.ValidSSGVersion(version) {
		return fmt.Errorf("invalid SSG version %q", version)
	}
	src, err := openStaged(filepath.Join(stageDir, file), ownerUIDs)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()

	if err := os.MkdirAll(scapContentDir, 0o755); err != nil {
		return fmt.Errorf("failed to create content directory: %w", err)
	}
	tmp, err := os.CreateTemp(scapContentDir, ".ssg-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	n, err := io.Copy(tmp, io.LimitReader(src, privileged.MaxStagedBytes+1))
	if err == nil && n > privileged.MaxStagedBytes {
		err = fmt.Errorf("staged SSG file is larger than %d bytes", privileged.MaxStagedBytes)
	}
	if err == nil {
		err = looksLikeXML(tmp)
	}
	if err == nil {
		err = tmp.Chmod(0o644)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmpName, filepath.Join(scapContentDir, file)); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(scapContentDir, ".ssg-version"), []byte(version+"\n"), 0o644); err != nil {
		return fmt.Errorf("failed to write version marker: %w", err)
	}
	logger.WithFields(logrus.Fields{"file": file, "version": version}).Info("Installed SSG content staged by the agent")
	return nil
}

func looksLikeXML(f *os.File) error {
	buf := make([]byte, 512)
	n, err := f.ReadAt(buf, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	for _, b := range buf[:n] {
		switch b {
		case ' ', '\t', '\r', '\n', 0xEF, 0xBB, 0xBF:
			continue
		case '<':
			return nil
		}
		return errors.New("staged SSG file is not XML")
	}
	return errors.New("staged SSG file is not XML")
}

func openStaged(path string, ownerUIDs []int) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("opening staged file: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, errors.New("staged file is not a regular file")
	}
	if info.Size() > privileged.MaxStagedBytes {
		_ = f.Close()
		return nil, fmt.Errorf("staged file is larger than %d bytes", privileged.MaxStagedBytes)
	}
	if !ownedBy(info, ownerUIDs) {
		_ = f.Close()
		return nil, errors.New("staged file is not owned by the agent user")
	}
	return f, nil
}

func ownedBy(info os.FileInfo, uids []int) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && slices.Contains(uids, int(st.Uid))
}
