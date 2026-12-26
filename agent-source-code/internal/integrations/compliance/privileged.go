package compliance

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"patchmon-agent/internal/privileged"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

// PrivilegedOps runs the scanner operations that need root, for an agent that is not root.
type PrivilegedOps interface {
	Install(ctx context.Context, scanner string) error
	OpenSCAPScan(ctx context.Context, options *models.ComplianceScanOptions) (*models.ComplianceScan, error)
	InstallSSG(ctx context.Context, file, version, signature string) error
	DockerBench(ctx context.Context, pullOnly bool) (*models.ComplianceScan, error)
}

type opsHolder struct{ ops PrivilegedOps }

var privOps atomic.Pointer[opsHolder]

// SetPrivilegedOps routes root-only scanner work through ops. Nil restores in-process execution.
func SetPrivilegedOps(ops PrivilegedOps) {
	if ops == nil {
		privOps.Store(nil)
		return
	}
	privOps.Store(&opsHolder{ops: ops})
}

type localCheckHolder struct {
	check func(*privileged.Request) error
}

var localCheck atomic.Pointer[localCheckHolder]

// SetLocalPolicyCheck vets the root-only scanner work this process does itself. Nil turns the check off.
func SetLocalPolicyCheck(check func(*privileged.Request) error) {
	if check == nil {
		localCheck.Store(nil)
		return
	}
	localCheck.Store(&localCheckHolder{check: check})
}

func checkLocal(req *privileged.Request) error {
	if h := localCheck.Load(); h != nil {
		return h.check(req)
	}
	return nil
}

func scanRequest(options *models.ComplianceScanOptions) *privileged.Request {
	req := &privileged.Request{Op: privileged.OpOscapScan}
	if options != nil {
		req.Remediate = options.EnableRemediation
		req.FetchRemote = options.FetchRemoteResources
	}
	return req
}

func privilegedOps() PrivilegedOps {
	if h := privOps.Load(); h != nil {
		return h.ops
	}
	return nil
}

func hasDNFOrYum() bool {
	if _, err := exec.LookPath("dnf"); err == nil {
		return true
	}
	_, err := exec.LookPath("yum")
	return err == nil
}

var (
	ssgStageDir      = privileged.SSGStageDir
	helperContentDir = privileged.SSGContentDir
)

// SSGSignatureSource is a downloader that also has the signature the server sent for a datastream.
type SSGSignatureSource interface {
	SSGSignature(filename string) string
}

// SSGForcedInstall is a downloader that asks for the content to be installed even at the same version.
type SSGForcedInstall interface {
	ForceSSGInstall() bool
}

func forceSSGInstall(d SSGContentDownloader) bool {
	f, ok := d.(SSGForcedInstall)
	return ok && f.ForceSSGInstall()
}

func helperSSGVersion() string {
	data, err := os.ReadFile(filepath.Join(helperContentDir, ".ssg-version"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// installSignedSSG downloads a datastream into stageDir and hands it to install, which checks its signature.
func installSignedSSG(ctx context.Context, stageDir string, install func(ctx context.Context, file, version, signature string) error, downloader SSGContentDownloader, filename, version string) error {
	signature := ""
	if src, ok := downloader.(SSGSignatureSource); ok {
		signature = src.SSGSignature(filename)
	}
	if signature == "" {
		return fmt.Errorf("the server sent no signature for %s, and this host only installs signed SCAP content", filename)
	}
	if !privileged.ValidSSGFile(filename) {
		return fmt.Errorf("server offered an SSG file name this agent will not install: %q", filename)
	}
	if !privileged.ValidSSGVersion(version) {
		return fmt.Errorf("server reported an SSG version this agent will not record: %q", version)
	}
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		return fmt.Errorf("failed to create SSG staging directory: %w", err)
	}
	staged := filepath.Join(stageDir, filename)
	_ = os.Remove(staged)
	defer func() { _ = os.Remove(staged) }()
	if err := downloader.DownloadSSGContent(ctx, filename, staged); err != nil {
		return fmt.Errorf("failed to download SSG content: %w", err)
	}
	if err := install(ctx, filename, version, signature); err != nil {
		return fmt.Errorf("failed to install SSG content: %w", err)
	}
	return nil
}

// InstallScanner installs scanner packages in this process. The helper calls it.
func InstallScanner(ctx context.Context, logger *logrus.Logger, scanner string) error {
	switch scanner {
	case privileged.ScannerOpenSCAP:
		return NewOpenSCAPScanner(logger).InstallPackages()
	case privileged.ScannerOpenSCAPContainers:
		pm := ""
		if _, err := exec.LookPath("dnf"); err == nil {
			pm = "dnf"
		} else if _, err := exec.LookPath("yum"); err == nil {
			pm = "yum"
		} else {
			return errors.New("openscap-containers is only packaged for dnf and yum hosts")
		}
		ictx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		out, err := exec.CommandContext(ictx, pm, "install", "-y", "openscap-containers").CombinedOutput()
		if err != nil {
			return fmt.Errorf("failed to install openscap-containers: %w - %s", err, truncateOutput(out))
		}
		return nil
	}
	return fmt.Errorf("unknown scanner %q", scanner)
}

// RunDockerBench runs, or with pullOnly only pre-pulls, Docker Bench in this process. The helper calls it.
func RunDockerBench(ctx context.Context, logger *logrus.Logger, pullOnly bool) (*models.ComplianceScan, error) {
	s := NewDockerBenchScanner(logger)
	if pullOnly {
		return nil, s.EnsureInstalled()
	}
	return s.RunScan(ctx)
}
