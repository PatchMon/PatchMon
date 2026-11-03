package macos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Paths of the installer tools used to install Homebrew.
const (
	PkgutilPath   = "/usr/sbin/pkgutil"
	SpctlPath     = "/usr/sbin/spctl"
	InstallerPath = "/usr/sbin/installer"
)

// HomebrewPkgTeamID is the Developer ID Installer team that signs Homebrew's
// official .pkg. Changing it means trusting a different signer.
const HomebrewPkgTeamID = "927JGANW46"

const (
	homebrewReleaseURL = "https://api.github.com/repos/Homebrew/brew/releases/latest"
	homebrewAssetURL   = "https://github.com/Homebrew/brew/releases/download/"
	maxHomebrewPkgSize = 1 << 30
)

// ErrInstallDeferred means the install should wait for a later cycle rather
// than count as a failure.
var ErrInstallDeferred = errors.New("install deferred")

// ErrRateLimited means the GitHub API refused the request for now.
var ErrRateLimited = errors.New("GitHub API rate limited")

// HomebrewPkgAsset is the .pkg attached to a Homebrew release.
type HomebrewPkgAsset struct {
	Tag  string
	Name string
	URL  string
	Size int64
}

var homebrewPkgNameRe = regexp.MustCompile(`^Homebrew(-[0-9A-Za-z.]+)?\.pkg$`)

// ParseHomebrewRelease picks the installer package from GitHub release JSON.
func ParseHomebrewRelease(data []byte) (HomebrewPkgAsset, error) {
	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
			Size int64  `json:"size"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(data, &rel); err != nil {
		return HomebrewPkgAsset{}, fmt.Errorf("parse Homebrew release: %w", err)
	}
	for _, a := range rel.Assets {
		if !homebrewPkgNameRe.MatchString(a.Name) {
			continue
		}
		if !strings.HasPrefix(a.URL, homebrewAssetURL) || strings.Contains(a.URL, "..") {
			return HomebrewPkgAsset{}, fmt.Errorf("unexpected Homebrew download URL %q", a.URL)
		}
		if a.Size <= 0 || a.Size > maxHomebrewPkgSize {
			return HomebrewPkgAsset{}, fmt.Errorf("unexpected Homebrew package size %d", a.Size)
		}
		return HomebrewPkgAsset{Tag: rel.TagName, Name: a.Name, URL: a.URL, Size: a.Size}, nil
	}
	return HomebrewPkgAsset{}, errors.New("the latest Homebrew release has no .pkg")
}

// PkgSignature is what `pkgutil --check-signature` reports.
type PkgSignature struct {
	AppleDistribution bool
	Notarized         bool
	Leaf              string
	TeamID            string
}

var (
	pkgutilLeafRe   = regexp.MustCompile(`(?m)^\s*1\.\s+(.+?)\s*$`)
	teamIDRe        = regexp.MustCompile(`\(([A-Z0-9]{10})\)$`)
	spctlAcceptedRe = regexp.MustCompile(`(?m):\s*accepted\s*$`)
)

// ParsePkgutilSignature reads `pkgutil --check-signature` output.
func ParsePkgutilSignature(out string) PkgSignature {
	sig := PkgSignature{
		AppleDistribution: strings.Contains(out, "Status: signed by a developer certificate issued by Apple for distribution"),
		Notarized:         strings.Contains(out, "Notarization: trusted by the Apple notary service"),
	}
	if m := pkgutilLeafRe.FindStringSubmatch(out); m != nil {
		sig.Leaf = m[1]
		if t := teamIDRe.FindStringSubmatch(sig.Leaf); t != nil {
			sig.TeamID = t[1]
		}
	}
	return sig
}

// CheckHomebrewSignature requires a notarised Developer ID Installer signature
// from the pinned Homebrew team.
func CheckHomebrewSignature(sig PkgSignature) error {
	switch {
	case !sig.AppleDistribution:
		return errors.New("package is not signed with an Apple distribution certificate")
	case !sig.Notarized:
		return errors.New("package is not notarised")
	case !strings.HasPrefix(sig.Leaf, "Developer ID Installer: "):
		return fmt.Errorf("package is signed by %q, not a Developer ID Installer", sig.Leaf)
	case sig.TeamID != HomebrewPkgTeamID:
		return fmt.Errorf("package is signed by team %q, expected %s", sig.TeamID, HomebrewPkgTeamID)
	}
	return nil
}

// CheckSpctlInstall requires Gatekeeper to accept the package as a notarised
// Developer ID install from the pinned team.
func CheckSpctlInstall(out string) error {
	if !spctlAcceptedRe.MatchString(out) {
		return errors.New("gatekeeper did not accept the package")
	}
	if !strings.Contains(out, "source=Notarized Developer ID") {
		return errors.New("gatekeeper does not report a notarised Developer ID source")
	}
	if !strings.Contains(out, "origin=Developer ID Installer: ") || !strings.Contains(out, "("+HomebrewPkgTeamID+")") {
		return errors.New("gatekeeper reports an unexpected package origin")
	}
	return nil
}

// InstallHomebrewPkg downloads Homebrew's latest signed .pkg, verifies it and
// runs Apple's installer. beforeInstall runs just before installer so the
// caller can re-check who is logged in.
func InstallHomebrewPkg(ctx context.Context, beforeInstall func() error) error {
	hc := &http.Client{
		Timeout: 20 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" || len(via) > 5 {
				return errors.New("refusing non-HTTPS or excessive redirect")
			}
			return nil
		},
	}
	meta, err := httpGetCapped(ctx, hc, homebrewReleaseURL, 1<<20)
	if err != nil {
		return fmt.Errorf("fetch Homebrew release: %w", err)
	}
	asset, err := ParseHomebrewRelease(meta)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "patchmon-homebrew-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	pkg := filepath.Join(dir, "Homebrew.pkg")
	if err := downloadExact(ctx, hc, asset.URL, pkg, asset.Size); err != nil {
		return fmt.Errorf("download %s: %w", asset.Name, err)
	}
	sigCmd, cancelSig := commandCtx(ctx, quickTimeout, PkgutilPath, "--check-signature", pkg)
	sigOut, _ := sigCmd.Output()
	cancelSig()
	if err := CheckHomebrewSignature(ParsePkgutilSignature(string(sigOut))); err != nil {
		return err
	}
	spctlCmd, cancelSpctl := commandCtx(ctx, quickTimeout, SpctlPath, "-a", "-vv", "-t", "install", pkg)
	spctlOut, _ := spctlCmd.CombinedOutput()
	cancelSpctl()
	if err := CheckSpctlInstall(string(spctlOut)); err != nil {
		return err
	}
	if err := beforeInstall(); err != nil {
		return err
	}
	instCmd, cancelInst := commandCtx(ctx, 30*time.Minute, InstallerPath, "-pkg", pkg, "-target", "/")
	out, err := instCmd.CombinedOutput()
	cancelInst()
	if err != nil {
		return fmt.Errorf("installer: %w: %s", err, lastLine(string(out)))
	}
	return nil
}

func httpGetCapped(ctx context.Context, hc *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden, http.StatusTooManyRequests:
		return nil, fmt.Errorf("%w (HTTP %d)", ErrRateLimited, resp.StatusCode)
	default:
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

func downloadExact(ctx context.Context, hc *http.Client, url, dest string, size int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(f, io.LimitReader(resp.Body, size+1))
	if err := f.Close(); err != nil && copyErr == nil {
		copyErr = err
	}
	if copyErr != nil {
		return copyErr
	}
	if n != size {
		return fmt.Errorf("got %d bytes, expected %d", n, size)
	}
	return nil
}

func commandCtx(ctx context.Context, timeout time.Duration, name string, args ...string) (*exec.Cmd, context.CancelFunc) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	cmd := exec.CommandContext(cctx, name, args...)
	cmd.WaitDelay = killDelay
	return cmd, cancel
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
