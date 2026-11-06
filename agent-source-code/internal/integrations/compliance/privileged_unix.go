//go:build !windows

package compliance

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"patchmon-agent/internal/privileged"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

const installedRecord = ".installed"

// InstallStagedSSG installs agent-staged content into the helper's own directory and records its sha256.
func InstallStagedSSG(logger *logrus.Logger, stageDir, file, version string, ownerUID int) error {
	if !privileged.ValidSSGFile(file) {
		return fmt.Errorf("invalid SSG file name %q", file)
	}
	if !privileged.ValidSSGVersion(version) {
		return fmt.Errorf("invalid SSG version %q", version)
	}
	src, err := privileged.OpenStaged(stageDir, file, ownerUID)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()

	if err := os.MkdirAll(helperContentDir, 0o755); err != nil {
		return fmt.Errorf("failed to create content directory: %w", err)
	}
	tmp, err := os.CreateTemp(helperContentDir, ".ssg-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(src, privileged.MaxStagedBytes+1))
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
	if err := os.Rename(tmpName, filepath.Join(helperContentDir, file)); err != nil {
		return err
	}
	records := readInstalledRecords()
	records[file] = hex.EncodeToString(h.Sum(nil))
	if err := writeInstalledRecords(records); err != nil {
		return fmt.Errorf("failed to record installed content: %w", err)
	}
	if err := os.WriteFile(filepath.Join(helperContentDir, ".ssg-version"), []byte(version+"\n"), 0o644); err != nil {
		return fmt.Errorf("failed to write version marker: %w", err)
	}
	logger.WithFields(logrus.Fields{"file": file, "version": version}).Info("Installed SSG content staged by the agent")
	return nil
}

func readInstalledRecords() map[string]string {
	out := map[string]string{}
	data, err := os.ReadFile(filepath.Join(helperContentDir, installedRecord))
	if err != nil {
		return out
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		if name, sum, ok := strings.Cut(strings.TrimSpace(sc.Text()), " "); ok {
			out[name] = sum
		}
	}
	return out
}

func writeInstalledRecords(records map[string]string) error {
	var b strings.Builder
	for name, sum := range records {
		fmt.Fprintf(&b, "%s %s\n", name, sum)
	}
	tmp, err := os.CreateTemp(helperContentDir, ".installed-*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.WriteString(b.String()); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(helperContentDir, installedRecord))
}

func checkHelperContent(contentFile string) (bool, error) {
	if filepath.Dir(contentFile) != filepath.Clean(helperContentDir) {
		return false, nil
	}
	want, ok := readInstalledRecords()[filepath.Base(contentFile)]
	if !ok {
		return true, errors.New("SCAP content in the PatchMon content directory has no install record")
	}
	f, err := os.Open(contentFile)
	if err != nil {
		return true, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return true, err
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return true, errors.New("SCAP content changed since the helper installed it")
	}
	return true, nil
}

// RunOpenSCAPScan runs an OpenSCAP scan in this process. The helper calls it.
func RunOpenSCAPScan(ctx context.Context, logger *logrus.Logger, options *models.ComplianceScanOptions) (*models.ComplianceScan, error) {
	s := NewOpenSCAPScanner(logger)
	if content := s.getContentFile(); content != "" {
		delivered, err := checkHelperContent(content)
		if err != nil {
			return nil, err
		}
		if delivered && options.EnableRemediation {
			return nil, errors.New("remediation was refused: the SCAP content came from the PatchMon server through the agent, not from the distribution, and is not signed")
		}
	}
	return s.RunScanWithOptions(ctx, options)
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
