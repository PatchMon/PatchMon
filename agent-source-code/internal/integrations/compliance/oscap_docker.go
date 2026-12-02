package compliance

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/bzip2"
	"context"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"patchmon-agent/internal/logutil"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

// The Docker image CVE scan used to shell out to oscap-docker. That tool
// cannot work any more: it downloads com.redhat.rhsa-RHEL<N>.xml.bz2 from
// www.redhat.com/security/data/oval/, which now returns 404, and on Fedora
// (the only distro that still ships it) it reports every image as "not
// based on RHEL" because the CPE dictionary lost its RHEL definitions.
//
// The scanner now does the same work directly: it exports the image's
// filesystem, reads the RPM database and os-release from it, and evaluates
// Red Hat's current OVAL v2 feed against it with `oscap oval eval` and
// OSCAP_PROBE_ROOT. That only needs the oscap binary the OpenSCAP scanner
// already installs, so it works on Debian/Ubuntu hosts too. The profile
// type stays "oscap-docker" so stored results and the server API keep
// working.

const (
	rhelOVALURLFormat   = "https://security.access.redhat.com/data/oval/v2/RHEL%d/rhel-%d.oval.xml.bz2"
	rhelOVALTTL         = 24 * time.Hour
	rhelOVALMaxDownload = 256 << 20 // compressed feed, ~5 MiB today
	rhelOVALMaxXML      = 1 << 30   // decompressed feed, ~50 MiB today
	imageExtractMaxSize = 2 << 30   // bytes written from one image export
	imageScanSection    = "Container Vulnerabilities"
)

// rhelOVALCacheDir holds the downloaded feeds. A var so tests can point it
// at a temporary directory.
var rhelOVALCacheDir = "/var/cache/patchmon/rhel-oval"

// ErrUnsupportedImage means the image is not RHEL-based, so Red Hat's OVAL
// data cannot say anything about it.
var ErrUnsupportedImage = errors.New("image is not RHEL-based")

// OscapDockerScanner scans Docker images and containers for CVEs with
// OpenSCAP and Red Hat's OVAL data.
type OscapDockerScanner struct {
	logger    *logrus.Logger
	available bool
	client    *http.Client
	cacheDir  string
	feedURL   func(major int) string
	now       func() time.Time
}

// NewOscapDockerScanner creates the scanner and checks its prerequisites.
func NewOscapDockerScanner(logger *logrus.Logger) *OscapDockerScanner {
	s := &OscapDockerScanner{
		logger: logger,
		client: &http.Client{
			Timeout:       10 * time.Minute,
			CheckRedirect: rhelOVALCheckRedirect,
			Transport: &http.Transport{
				Proxy:               http.ProxyFromEnvironment,
				TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
				TLSHandshakeTimeout: 15 * time.Second,
			},
		},
		cacheDir: rhelOVALCacheDir,
		feedURL:  func(major int) string { return fmt.Sprintf(rhelOVALURLFormat, major, major) },
		now:      time.Now,
	}
	s.checkAvailability()
	return s
}

func rhelOVALCheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	if req.URL.Scheme != "https" || req.URL.Host != via[0].URL.Host {
		return fmt.Errorf("refusing redirect to %s://%s", req.URL.Scheme, req.URL.Host)
	}
	return nil
}

// IsAvailable reports whether oscap and a running Docker daemon are present.
func (s *OscapDockerScanner) IsAvailable() bool {
	return s.available
}

func (s *OscapDockerScanner) checkAvailability() {
	s.available = false
	if _, err := exec.LookPath(oscapBinary); err != nil {
		s.logger.Debug("oscap not found - Docker image CVE scanning needs OpenSCAP")
		return
	}
	if _, err := exec.LookPath("docker"); err != nil {
		s.logger.Debug("docker not found - Docker image CVE scanning needs Docker")
		return
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		s.logger.Debug("Docker daemon not responding - Docker image CVE scanning needs Docker")
		return
	}
	s.available = true
}

// ScanImage scans one image. It returns ErrUnsupportedImage (wrapped) when
// the image is not RHEL-based.
func (s *OscapDockerScanner) ScanImage(ctx context.Context, imageName string) (*models.ComplianceScan, error) {
	if err := s.checkTarget(imageName, "image"); err != nil {
		return nil, err
	}
	s.logger.WithField("image", imageName).Info("Scanning Docker image for CVEs...")

	// docker export only works on containers, so create one that never runs.
	out, err := exec.CommandContext(ctx, "docker", "create", "--network", "none", imageName, "patchmon-cve-scan").Output()
	if err != nil {
		return nil, fmt.Errorf("could not create a container from image %s: %w", imageName, commandError(err))
	}
	containerID := strings.TrimSpace(string(out))
	defer func() {
		if rmErr := exec.Command("docker", "rm", "-f", containerID).Run(); rmErr != nil {
			s.logger.WithError(rmErr).WithField("container", containerID).Warn("Could not remove temporary scan container")
		}
	}()

	scan, err := s.scanExport(ctx, containerID, imageName)
	if err != nil {
		return nil, err
	}
	scan.ProfileName = "Docker Image CVE Scan: " + imageName
	return scan, nil
}

// ScanContainer scans the filesystem of an existing container.
func (s *OscapDockerScanner) ScanContainer(ctx context.Context, containerName string) (*models.ComplianceScan, error) {
	if err := s.checkTarget(containerName, "container"); err != nil {
		return nil, err
	}
	s.logger.WithField("container", containerName).Info("Scanning Docker container for CVEs...")
	scan, err := s.scanExport(ctx, containerName, containerName)
	if err != nil {
		return nil, err
	}
	scan.ProfileName = "Docker Container CVE Scan: " + containerName
	return scan, nil
}

// ScanAllImages scans every tagged image. Images that are not RHEL-based
// are returned in skipped rather than failing the run.
func (s *OscapDockerScanner) ScanAllImages(ctx context.Context) (scans []*models.ComplianceScan, skipped []string, err error) {
	if !s.available {
		return nil, nil, fmt.Errorf("docker image CVE scanning is not available (needs oscap and a running Docker daemon)")
	}
	out, err := exec.CommandContext(ctx, "docker", "images", "--format", "{{.Repository}}:{{.Tag}}").Output()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list Docker images: %w", commandError(err))
	}

	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		imageName := strings.TrimSpace(sc.Text())
		if imageName == "" || strings.Contains(imageName, "<none>") {
			continue
		}
		scan, err := s.ScanImage(ctx, imageName)
		if err != nil {
			if ctx.Err() != nil {
				return scans, skipped, ctx.Err()
			}
			if errors.Is(err, ErrUnsupportedImage) {
				s.logger.WithField("image", imageName).Debug("Skipping image that is not RHEL-based")
			} else {
				s.logger.WithError(err).WithField("image", imageName).Warn("Failed to scan image, skipping")
			}
			skipped = append(skipped, imageName)
			continue
		}
		scans = append(scans, scan)
	}
	return scans, skipped, nil
}

func (s *OscapDockerScanner) checkTarget(name, kind string) error {
	if !s.available {
		return fmt.Errorf("docker image CVE scanning is not available (needs oscap and a running Docker daemon)")
	}
	if name == "" {
		return fmt.Errorf("%s name is required", kind)
	}
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("invalid %s name %q", kind, name)
	}
	return nil
}

// scanExport extracts the parts of a container's filesystem the OVAL tests
// read, works out its RHEL release and evaluates the matching feed.
func (s *OscapDockerScanner) scanExport(ctx context.Context, container, target string) (*models.ComplianceScan, error) {
	startTime := s.now()

	// Check the base OS first by copying only os-release, so images that
	// cannot be scanned are skipped without exporting their whole filesystem.
	if _, err := rhelMajor(copyOSRelease(ctx, container)); err != nil {
		return nil, fmt.Errorf("%s: %w", target, err)
	}

	root, err := os.MkdirTemp("", "patchmon-cve-root-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(root) }()

	if err := exportContainer(ctx, container, root); err != nil {
		return nil, fmt.Errorf("could not read the filesystem of %s: %w", target, err)
	}

	osID, versionID := readOSRelease(root)
	major, err := rhelMajor(osID, versionID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", target, err)
	}

	feed, err := s.feedPath(ctx, major)
	if err != nil {
		return nil, fmt.Errorf("could not get Red Hat OVAL data for RHEL %d: %w", major, err)
	}

	vulnerable, evaluated, err := evaluateOVAL(ctx, feed, root)
	if err != nil {
		return nil, err
	}
	advisories, err := readAdvisories(feed, vulnerable)
	if err != nil {
		return nil, fmt.Errorf("could not read advisory details: %w", err)
	}

	scan := buildImageScan(advisories)
	scan.ProfileType = "oscap-docker"
	scan.Status = "completed"
	scan.StartedAt = startTime
	completed := s.now()
	scan.CompletedAt = &completed

	s.logger.WithFields(logrus.Fields{
		"target":      target,
		"rhel":        major,
		"definitions": evaluated,
		"advisories":  len(advisories),
	}).Info("Docker image CVE scan completed")
	return scan, nil
}

// extractPrefixes are the paths inside an image that Red Hat's OVAL tests
// read: rpminfo/rpmverifyfile use the RPM database, textfilecontent54
// reads files under /etc, and os-release identifies the release.
var extractPrefixes = []string{"etc/", "var/lib/rpm/", "usr/lib/sysimage/rpm/", "usr/lib/os-release"}

func wantPath(name string) bool {
	for _, p := range extractPrefixes {
		if name == strings.TrimSuffix(p, "/") || strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func exportContainer(ctx context.Context, container, root string) error {
	cmd := exec.CommandContext(ctx, "docker", "export", container)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	extractErr := extractTar(stdout, root, imageExtractMaxSize)
	// Drain whatever is left so docker export can exit.
	_, _ = io.Copy(io.Discard, stdout)
	waitErr := cmd.Wait()
	if extractErr != nil {
		return extractErr
	}
	if waitErr != nil {
		return fmt.Errorf("docker export: %w: %s", waitErr, logutil.Sanitize(strings.TrimSpace(stderr.String())))
	}
	return nil
}

// extractTar writes the wanted entries of a tar stream under root. Every
// write goes through an os.Root, so nothing can land outside root even by
// way of a symlink. Entry names must be local paths; only directories,
// regular files and symlinks are written, and symlink targets are rewritten
// relative to root (an image's /etc/os-release is usually an absolute link
// to /usr/lib/os-release).
func extractTar(r io.Reader, root string, maxBytes int64) error {
	dst, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer func() { _ = dst.Close() }()

	tr := tar.NewReader(r)
	var written int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
		local := filepath.FromSlash(name)
		if !filepath.IsLocal(local) || !wantPath(name) {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := dst.MkdirAll(local, 0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			if written+hdr.Size > maxBytes {
				return fmt.Errorf("image filesystem is larger than %d bytes in the scanned paths", maxBytes)
			}
			if err := dst.MkdirAll(filepath.Dir(local), 0o700); err != nil {
				return err
			}
			f, err := dst.OpenFile(local, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|os.O_EXCL, 0o600)
			if err != nil {
				if errors.Is(err, os.ErrExist) {
					continue // duplicate entry; keep the first
				}
				return err
			}
			n, err := io.Copy(f, io.LimitReader(tr, hdr.Size))
			closeErr := f.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
			written += n
		case tar.TypeSymlink:
			target := hdr.Linkname
			if !path.IsAbs(target) {
				target = path.Join(path.Dir(name), target)
			}
			targetLocal := filepath.FromSlash(path.Clean(strings.TrimPrefix(target, "/")))
			if !filepath.IsLocal(targetLocal) {
				continue
			}
			rel, err := filepath.Rel(filepath.Dir(local), targetLocal)
			if err != nil {
				continue
			}
			if err := dst.MkdirAll(filepath.Dir(local), 0o700); err != nil {
				return err
			}
			if err := dst.Symlink(rel, local); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
		}
	}
}

// readOSRelease returns ID and VERSION_ID from the extracted image.
func readOSRelease(root string) (id, versionID string) {
	for _, p := range []string{"etc/os-release", "usr/lib/os-release"} {
		full := filepath.Join(root, p)
		// The symlinks written by extractTar stay inside root, but check the
		// resolved path anyway before reading.
		resolved, err := filepath.EvalSymlinks(full)
		if err != nil || !strings.HasPrefix(resolved, evalRoot(root)+string(filepath.Separator)) {
			continue
		}
		data, err := os.ReadFile(resolved)
		if err != nil {
			continue
		}
		return parseOSRelease(data)
	}
	return "", ""
}

// osReleaseMaxSize bounds the os-release file read by copyOSRelease.
const osReleaseMaxSize = 64 << 10

// copyOSRelease reads ID and VERSION_ID with docker cp, which streams only
// the one file. It returns empty values if neither path can be read.
func copyOSRelease(ctx context.Context, container string) (id, versionID string) {
	for _, p := range []string{"/etc/os-release", "/usr/lib/os-release"} {
		out, err := exec.CommandContext(ctx, "docker", "cp", "-L", container+":"+p, "-").Output()
		if err != nil {
			continue
		}
		tr := tar.NewReader(bytes.NewReader(out))
		for {
			hdr, err := tr.Next()
			if err != nil {
				break
			}
			if hdr.Typeflag != tar.TypeReg {
				continue
			}
			data, err := io.ReadAll(io.LimitReader(tr, osReleaseMaxSize))
			if err != nil {
				break
			}
			return parseOSRelease(data)
		}
	}
	return "", ""
}

func parseOSRelease(data []byte) (id, versionID string) {
	for _, line := range strings.Split(string(data), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"'`)
		switch k {
		case "ID":
			id = v
		case "VERSION_ID":
			versionID = v
		}
	}
	return id, versionID
}

func evalRoot(root string) string {
	if r, err := filepath.EvalSymlinks(root); err == nil {
		return r
	}
	return root
}

// rhelMajor accepts only RHEL and UBI images (os-release ID "rhel"). Red
// Hat's definitions also require Red Hat's package signing key, so on
// rebuilds such as Rocky or AlmaLinux every definition would read false and
// the image would wrongly look clean.
func rhelMajor(id, versionID string) (int, error) {
	if id != "rhel" {
		base := strings.TrimSpace(id + " " + versionID)
		if base == "" {
			base = "unknown"
		}
		return 0, fmt.Errorf("%w (base: %s); Red Hat OVAL data only covers RHEL and UBI images", ErrUnsupportedImage, base)
	}
	majorStr, _, _ := strings.Cut(versionID, ".")
	major, err := strconv.Atoi(majorStr)
	if err != nil || major < 6 || major > 99 {
		return 0, fmt.Errorf("%w (unrecognised RHEL version %q)", ErrUnsupportedImage, versionID)
	}
	return major, nil
}

// feedPath returns a decompressed OVAL feed for the release, downloading it
// when the cached copy is older than a day. A stale copy is used if the
// download fails.
func (s *OscapDockerScanner) feedPath(ctx context.Context, major int) (string, error) {
	if err := os.MkdirAll(s.cacheDir, 0o700); err != nil {
		return "", err
	}
	if info, err := os.Lstat(s.cacheDir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("cache path %s is not a directory", s.cacheDir)
	}
	cached := filepath.Join(s.cacheDir, fmt.Sprintf("rhel-%d.oval.xml", major))
	info, statErr := os.Lstat(cached)
	if statErr == nil && !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", cached)
	}
	if statErr == nil && s.now().Sub(info.ModTime()) < rhelOVALTTL {
		return cached, nil
	}

	fetchErr := s.downloadFeed(ctx, s.feedURL(major), cached)
	if fetchErr == nil {
		return cached, nil
	}
	if statErr == nil {
		s.logger.WithError(fetchErr).Warn("Could not refresh Red Hat OVAL data, using the cached copy")
		return cached, nil
	}
	return "", fetchErr
}

func (s *OscapDockerScanner) downloadFeed(ctx context.Context, url, dest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}

	tmp, err := os.CreateTemp(filepath.Dir(dest), ".oval-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()

	compressed := &limitedReader{r: resp.Body, n: rhelOVALMaxDownload}
	n, err := io.Copy(tmp, io.LimitReader(bzip2.NewReader(compressed), rhelOVALMaxXML+1))
	closeErr := tmp.Close()
	if err != nil {
		return fmt.Errorf("reading %s: %w", url, err)
	}
	if closeErr != nil {
		return closeErr
	}
	if n > rhelOVALMaxXML {
		return fmt.Errorf("%s decompresses to more than %d bytes", url, rhelOVALMaxXML)
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dest)
}

// limitedReader fails, rather than silently truncating, past n bytes.
type limitedReader struct {
	r io.Reader
	n int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, fmt.Errorf("download is larger than %d bytes", rhelOVALMaxDownload)
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}

var ovalResultLine = regexp.MustCompile(`^Definition (oval:[A-Za-z0-9._:-]+): (true|false|error|unknown|not evaluated|not applicable)$`)

// evaluateOVAL runs oscap against the extracted root and returns the IDs of
// definitions that are true (the image has an affected package) and the
// number of definitions evaluated.
func evaluateOVAL(ctx context.Context, feed, root string) (map[string]bool, int, error) {
	cmd := exec.CommandContext(ctx, oscapBinary, "oval", "eval", feed)
	cmd.Env = append(os.Environ(), "OSCAP_PROBE_ROOT="+root)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, fmt.Errorf("scan cancelled: %w", ctx.Err())
		}
		return nil, 0, fmt.Errorf("oscap oval eval failed: %w: %s", err, logutil.Sanitize(lastLines(stderr.String(), 3)))
	}
	vulnerable, evaluated := parseOVALEvalOutput(string(out))
	if evaluated == 0 {
		return nil, 0, fmt.Errorf("oscap oval eval reported no results: %s", logutil.Sanitize(lastLines(stderr.String(), 3)))
	}
	return vulnerable, evaluated, nil
}

func parseOVALEvalOutput(out string) (map[string]bool, int) {
	vulnerable := map[string]bool{}
	evaluated := 0
	for _, line := range strings.Split(out, "\n") {
		m := ovalResultLine.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		evaluated++
		if m[2] == "true" {
			vulnerable[m[1]] = true
		}
	}
	return vulnerable, evaluated
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

type ovalAdvisory struct {
	ID       string
	Title    string
	Severity string
	URL      string
	CVEs     []string
}

type ovalDefinition struct {
	ID       string `xml:"id,attr"`
	Metadata struct {
		Title      string `xml:"title"`
		References []struct {
			RefID  string `xml:"ref_id,attr"`
			RefURL string `xml:"ref_url,attr"`
			Source string `xml:"source,attr"`
		} `xml:"reference"`
		Advisory struct {
			Severity string   `xml:"severity"`
			CVEs     []string `xml:"cve"`
		} `xml:"advisory"`
	} `xml:"metadata"`
}

// readAdvisories pulls title, severity and CVEs for the given definitions
// out of the feed, in feed order.
func readAdvisories(feed string, ids map[string]bool) ([]ovalAdvisory, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	f, err := os.Open(feed)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return parseAdvisories(f, ids)
}

func parseAdvisories(r io.Reader, ids map[string]bool) ([]ovalAdvisory, error) {
	dec := xml.NewDecoder(bufio.NewReaderSize(r, 1<<20))
	var out []ovalAdvisory
	for len(out) < len(ids) {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "definition" {
			continue
		}
		var id string
		for _, a := range start.Attr {
			if a.Name.Local == "id" {
				id = a.Value
			}
		}
		if !ids[id] {
			if err := dec.Skip(); err != nil {
				return nil, err
			}
			continue
		}
		var def ovalDefinition
		if err := dec.DecodeElement(&def, &start); err != nil {
			return nil, err
		}
		adv := ovalAdvisory{ID: id, Title: strings.TrimSpace(def.Metadata.Title), Severity: def.Metadata.Advisory.Severity}
		for _, ref := range def.Metadata.References {
			if ref.Source != "CVE" && adv.URL == "" {
				adv.ID, adv.URL = ref.RefID, ref.RefURL
			}
		}
		for _, c := range def.Metadata.Advisory.CVEs {
			if c = strings.TrimSpace(c); c != "" {
				adv.CVEs = append(adv.CVEs, c)
			}
		}
		out = append(out, adv)
	}
	return out, nil
}

func normalizeRedHatSeverity(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "critical":
		return "critical"
	case "important":
		return "high"
	case "moderate":
		return "medium"
	case "low":
		return "low"
	default:
		return "medium"
	}
}

// buildImageScan turns the vulnerable advisories into scan results: one
// failed result per advisory, or a single pass when there are none. The
// score drops 10/5/2/1 points per critical/high/medium/low advisory.
func buildImageScan(advisories []ovalAdvisory) *models.ComplianceScan {
	scan := &models.ComplianceScan{Results: make([]models.ComplianceResult, 0, len(advisories)+1)}
	if len(advisories) == 0 {
		scan.Passed, scan.TotalRules, scan.Score = 1, 1, 100
		scan.Results = append(scan.Results, models.ComplianceResult{
			RuleID:  "no-cves",
			Title:   "No known CVEs found in image",
			Status:  "pass",
			Section: imageScanSection,
		})
		return scan
	}

	penalty := 0
	for _, a := range advisories {
		sev := normalizeRedHatSeverity(a.Severity)
		switch sev {
		case "critical":
			penalty += 10
		case "high":
			penalty += 5
		case "medium":
			penalty += 2
		case "low":
			penalty++
		}
		res := models.ComplianceResult{
			RuleID:      a.ID,
			Title:       a.Title,
			Status:      "fail",
			Severity:    sev,
			Section:     imageScanSection,
			Remediation: "Rebuild the image on an updated base image, or run dnf update in the image build.",
		}
		if len(a.CVEs) > 0 {
			res.Finding = strings.Join(a.CVEs, ", ")
		}
		if a.URL != "" {
			res.Description = a.URL
		}
		scan.Results = append(scan.Results, res)
		scan.Failed++
		scan.TotalRules++
	}
	scan.Score = float64(100 - min(penalty, 100))
	return scan
}

// commandError adds a command's stderr to its error.
func commandError(err error) error {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
		return fmt.Errorf("%w: %s", err, logutil.Sanitize(strings.TrimSpace(string(exitErr.Stderr))))
	}
	return err
}
