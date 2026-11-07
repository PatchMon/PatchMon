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
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"patchmon-agent/internal/keystore"
	"patchmon-agent/internal/pkgversion"
	"patchmon-agent/internal/privileged"
	"patchmon-agent/internal/release"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

const installedRecord = ".installed"

var (
	trustedKeys  = func() (release.Trust, error) { return keystore.Default().Trusted() }
	packageQuery = runPackageQuery
)

// InstallStagedSSG installs agent-staged content into the helper's own directory once its signature verifies.
func InstallStagedSSG(logger *logrus.Logger, stageDir, file, version, signature string, ownerUID int) error {
	if !privileged.ValidSSGFile(file) {
		return fmt.Errorf("invalid SSG file name %q", file)
	}
	if !privileged.ValidSSGVersion(version) {
		return fmt.Errorf("invalid SSG version %q", version)
	}
	sig, err := release.Parse([]byte(signature))
	if err == nil && sig.Kind != release.KindSSG {
		err = errors.New("not a SCAP content signature")
	}
	if err == nil {
		var keys release.Trust
		if keys, err = trustedKeys(); err == nil {
			err = sig.Verify(keys)
		}
	}
	if err == nil && (sig.File != file || sig.Version != version) {
		err = fmt.Errorf("signature is for %s %s, not %s %s", sig.File, sig.Version, file, version)
	}
	if err != nil {
		return fmt.Errorf("SCAP content refused: %w", err)
	}
	if current := helperSSGVersion(); current != "" && pkgversion.Compare(version, current) < 0 {
		return fmt.Errorf("SCAP content refused: version %s is older than the installed %s", version, current)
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
	sum := hex.EncodeToString(h.Sum(nil))
	if err == nil && sum != sig.SHA256 {
		err = fmt.Errorf("SCAP content refused: sha256 %s does not match the signed %s", sum, sig.SHA256)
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
	records[file] = sum
	if err := writeInstalledRecords(records); err != nil {
		return fmt.Errorf("failed to record installed content: %w", err)
	}
	if err := os.WriteFile(filepath.Join(helperContentDir, ".ssg-version"), []byte(version+"\n"), 0o644); err != nil {
		return fmt.Errorf("failed to write version marker: %w", err)
	}
	logger.WithFields(logrus.Fields{"file": file, "version": version}).Info("Installed signed SSG content")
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

// contentTrusted accepts content installed from a verified signature, or shipped by an
// installed package and unmodified. Anything else, such as files an older root agent wrote, is refused.
func contentTrusted(contentFile string) error {
	if filepath.Dir(contentFile) == filepath.Clean(helperContentDir) {
		want, ok := readInstalledRecords()[filepath.Base(contentFile)]
		if !ok {
			return fmt.Errorf("%w: %s has no signed install record", privileged.ErrUntrustedContent, contentFile)
		}
		got, err := fileSHA256(contentFile)
		if err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("%w: %s changed since its signed install", privileged.ErrUntrustedContent, contentFile)
		}
		return nil
	}
	if packageOwnedUnmodified(contentFile) {
		return nil
	}
	return fmt.Errorf("%w: %s was not installed by a distribution package or a signed PatchMon update; the agent will fetch signed content from the server", privileged.ErrUntrustedContent, contentFile)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// runPackageQuery returns the output and exit code; err is set only when the command could not run to completion.
func runPackageQuery(name string, args ...string) ([]byte, int, error) {
	if _, err := exec.LookPath(name); err != nil {
		return nil, -1, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, -1, ctx.Err()
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return out, exitErr.ExitCode(), nil
	}
	if err != nil {
		return nil, -1, err
	}
	return out, 0, nil
}

var rpmVerifyLine = regexp.MustCompile(`^(\S{9}|missing)\s+([cdglr]\s+)?/`)

// packageOwnedUnmodified asks dpkg or rpm whether a package owns path and has not seen it
// modified. Any error, timeout or output it cannot read means untrusted.
func packageOwnedUnmodified(path string) bool {
	if out, code, err := packageQuery("dpkg-query", "-S", path); err == nil && code == 0 {
		owner, _, ok := strings.Cut(strings.TrimSpace(string(out)), ":")
		if !ok || owner == "" || strings.ContainsAny(owner, ", ") {
			return false
		}
		verify, code, err := packageQuery("dpkg", "--verify", owner)
		return err == nil && code == 0 && !listsPath(verify, path)
	}
	out, code, err := packageQuery("rpm", "-qf", "--qf", "%{NAME}\n", path)
	if err != nil || code != 0 {
		return false
	}
	owner := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if owner == "" || strings.Contains(owner, " ") {
		return false
	}
	verify, code, err := packageQuery("rpm", "-V", owner)
	switch {
	case err != nil:
		return false
	case code == 0:
		return strings.TrimSpace(string(verify)) == ""
	case code == 1:
		for _, line := range strings.Split(strings.TrimSpace(string(verify)), "\n") {
			if !rpmVerifyLine.MatchString(line) {
				return false
			}
		}
		return !listsPath(verify, path)
	}
	return false
}

func listsPath(out []byte, path string) bool {
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasSuffix(strings.TrimSpace(line), " "+path) {
			return true
		}
	}
	return false
}

// RunOpenSCAPScan runs an OpenSCAP scan in this process with trusted content only. The helper calls it.
func RunOpenSCAPScan(ctx context.Context, logger *logrus.Logger, options *models.ComplianceScanOptions) (*models.ComplianceScan, error) {
	s := NewOpenSCAPScanner(logger)
	if content := s.getContentFile(); content != "" {
		if err := contentTrusted(content); err != nil {
			return nil, err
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
