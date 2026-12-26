// Package compliance provides compliance scanning functionality including OpenSCAP and Docker Bench
package compliance

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"

	"patchmon-agent/ee/mscp"
	"patchmon-agent/internal/integrations/compliance/winbaseline"
	"patchmon-agent/internal/procgroup"
	"patchmon-agent/internal/utils"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

const integrationName = "compliance"

// ErrRemediationUnsupported is returned when remediation is requested on a
// host whose benchmark scanner only reports.
var ErrRemediationUnsupported = errors.New("remediation is not supported on this platform in this release")

// ScannerOptionsGetter returns openscap and docker bench enabled flags for scheduled scans.
// When set, used when CollectWithOptions is called with options=nil.
type ScannerOptionsGetter func() (openscapEnabled, dockerBenchEnabled bool)

// Integration implements the Integration interface for compliance scanning
type Integration struct {
	logger                   *logrus.Logger
	openscap                 *OpenSCAPScanner
	dockerBench              *DockerBenchScanner
	mscp                     *mscp.Scanner
	winBaseline              *winbaseline.Scanner
	dockerIntegrationEnabled bool
	scannerOptionsGetter     ScannerOptionsGetter
}

// New creates a new Compliance integration
func New(logger *logrus.Logger) *Integration {
	return &Integration{
		logger:                   logger,
		openscap:                 NewOpenSCAPScanner(logger),
		dockerBench:              NewDockerBenchScanner(logger),
		mscp:                     mscp.New(logger),
		winBaseline:              winbaseline.New(logger),
		dockerIntegrationEnabled: false,
	}
}

// SetScannerOptionsGetter sets the getter for scanner toggles when options is nil (scheduled scans).
func (c *Integration) SetScannerOptionsGetter(getter ScannerOptionsGetter) {
	c.scannerOptionsGetter = getter
}

// SetDockerIntegrationEnabled sets whether Docker integration is enabled
// Docker Bench scans will only run if this is true AND Docker is available
func (c *Integration) SetDockerIntegrationEnabled(enabled bool) {
	c.dockerIntegrationEnabled = enabled
}

// Name returns the integration name
func (c *Integration) Name() string {
	return integrationName
}

// Priority returns the collection priority (lower = higher priority)
func (c *Integration) Priority() int {
	return 20 // Lower priority than docker (10) since scans can be slow
}

// SupportsRealtime indicates if this integration supports real-time monitoring
func (c *Integration) SupportsRealtime() bool {
	return false // Compliance scans are not real-time
}

// IsAvailable checks if compliance scanning is available on this system
func (c *Integration) IsAvailable() bool {
	// Available if either OpenSCAP or Docker Bench is available
	oscapAvail := c.openscap.IsAvailable()
	dockerBenchAvail := runtime.GOOS != "windows" && c.dockerBench.IsAvailable()
	mscpAvail := c.mscp.IsAvailable()
	winBaselineAvail := c.winBaseline.IsAvailable()

	if oscapAvail {
		c.logger.Debug("OpenSCAP is available for compliance scanning")
	}
	if dockerBenchAvail {
		c.logger.Debug("Docker Bench is available for compliance scanning")
	}
	if mscpAvail {
		c.logger.Debug("NIST mSCP is available for compliance scanning")
	}

	if winBaselineAvail {
		c.logger.Debug("The Microsoft security baseline is available for compliance scanning")
	}

	return oscapAvail || dockerBenchAvail || mscpAvail || winBaselineAvail
}

// MSCP returns the macOS benchmark scanner.
func (c *Integration) MSCP() *mscp.Scanner {
	return c.mscp
}

// Collect gathers compliance scan data
func (c *Integration) Collect(ctx context.Context) (*models.IntegrationData, error) {
	return c.CollectWithOptions(ctx, nil)
}

// CollectWithOptions gathers compliance scan data with scan options (remediation, etc.)
func (c *Integration) CollectWithOptions(ctx context.Context, options *models.ComplianceScanOptions) (*models.IntegrationData, error) {
	startTime := time.Now()

	c.logger.Info("Starting compliance scan collection...")

	// Docker Bench is only available if Docker integration is enabled AND Docker is installed
	dockerBenchEffectivelyAvailable := runtime.GOOS != "darwin" && runtime.GOOS != "windows" && c.dockerIntegrationEnabled && c.dockerBench.IsAvailable()
	mscpAvailable := c.mscp.IsAvailable()

	winBaselineAvailable := c.winBaseline.IsAvailable()

	if (mscpAvailable || runtime.GOOS == "windows") && options != nil && options.EnableRemediation && options.RuleID != "" {
		return nil, ErrRemediationUnsupported
	}

	// Per-host scanner toggles: from options, or from config getter (scheduled scans), or default enabled
	openscapScanEnabled := true
	dockerBenchScanEnabled := true
	if options != nil {
		if options.OpenSCAPEnabled != nil {
			openscapScanEnabled = *options.OpenSCAPEnabled
		}
		if options.DockerBenchEnabled != nil {
			dockerBenchScanEnabled = *options.DockerBenchEnabled
		}
	} else if c.scannerOptionsGetter != nil {
		openscapScanEnabled, dockerBenchScanEnabled = c.scannerOptionsGetter()
	}

	complianceData := &models.ComplianceData{
		Scans:  make([]models.ComplianceScan, 0),
		OSInfo: c.openscap.GetOSInfo(),
		ScannerInfo: models.ComplianceScannerInfo{
			OpenSCAPAvailable:    c.openscap.IsAvailable(),
			OpenSCAPVersion:      c.openscap.GetVersion(),
			DockerBenchAvailable: dockerBenchEffectivelyAvailable,
			AvailableProfiles:    c.openscap.GetAvailableProfiles(),
		},
	}
	if mscpAvailable {
		complianceData.OSInfo = c.mscp.OSInfo()
		complianceData.ScannerInfo.MSCPAvailable = true
		complianceData.ScannerInfo.MSCPVersion = c.mscp.Version()
		complianceData.ScannerInfo.AvailableProfiles = append(complianceData.ScannerInfo.AvailableProfiles, c.mscp.ProfileIDs()...)
	}

	if winBaselineAvailable {
		complianceData.OSInfo = c.winBaseline.OSInfo()
		complianceData.ScannerInfo.WindowsBaselineAvailable = true
		complianceData.ScannerInfo.WindowsBaselineVersion = c.winBaseline.Version()
		complianceData.ScannerInfo.AvailableProfiles = append(complianceData.ScannerInfo.AvailableProfiles, winbaseline.ProfileID)
	}

	// Determine which scans to run based on profile ID
	profileID := ""
	if options != nil && options.ProfileID != "" {
		profileID = options.ProfileID
	}

	// Check if this is a Docker Bench specific scan
	isDockerBenchOnly := profileID == "docker-bench"

	// Run OpenSCAP scan if available, enabled via per-host toggle, and not a Docker Bench only request
	if mscpAvailable && openscapScanEnabled && !isDockerBenchOnly {
		scan, err := c.runMSCP(ctx, profileID, options, startTime)
		if err != nil {
			return nil, err
		}
		complianceData.Scans = append(complianceData.Scans, scan)
	}

	if winBaselineAvailable && openscapScanEnabled && !isDockerBenchOnly {
		scan, err := c.runWindowsBaseline(ctx, profileID, options, startTime)
		if err != nil {
			return nil, err
		}
		complianceData.Scans = append(complianceData.Scans, scan)
	}

	if !mscpAvailable && !winBaselineAvailable && c.openscap.IsAvailable() && openscapScanEnabled && !isDockerBenchOnly {
		var scan *models.ComplianceScan
		var err error

		if options != nil && options.EnableRemediation {
			c.logger.Info("Running OpenSCAP CIS benchmark scan with remediation enabled...")
			scan, err = c.openscap.RunScanWithOptions(ctx, options)
		} else {
			c.logger.Info("Running OpenSCAP CIS benchmark scan...")
			scanProfileID := "level1_server"
			if profileID != "" {
				scanProfileID = profileID
			}
			scan, err = c.openscap.RunScan(ctx, scanProfileID)
		}

		if err != nil {
			c.logger.WithError(err).Warn("OpenSCAP scan failed")
			// Add failed scan result
			complianceData.Scans = append(complianceData.Scans, models.ComplianceScan{
				ProfileName: "level1_server",
				ProfileType: "openscap",
				Status:      "failed",
				StartedAt:   startTime,
				Error:       err.Error(),
			})
		} else {
			complianceData.Scans = append(complianceData.Scans, *scan)
			logFields := logrus.Fields{
				"profile": scan.ProfileName,
				"score":   fmt.Sprintf("%.1f%%", scan.Score),
				"passed":  scan.Passed,
				"failed":  scan.Failed,
			}
			if scan.RemediationApplied {
				logFields["remediation_count"] = scan.RemediationCount
			}
			c.logger.WithFields(logFields).Info("OpenSCAP scan completed")
		}
	}

	// Run Docker Bench scan if Docker integration is enabled AND Docker is available AND per-host toggle allows it
	// Always run if docker-bench profile is specifically selected, or if running all profiles
	runDockerBench := dockerBenchEffectivelyAvailable && dockerBenchScanEnabled && (isDockerBenchOnly || profileID == "" || profileID == "all")
	if runDockerBench {
		c.logger.Info("Running Docker Bench for Security scan...")
		scan, err := c.dockerBench.RunScan(ctx)
		if err != nil {
			c.logger.WithError(err).Warn("Docker Bench scan failed")
			// Add failed scan result with truncated error message
			errMsg := err.Error()
			if len(errMsg) > 500 {
				errMsg = errMsg[:500] + "... (truncated)"
			}
			now := time.Now()
			complianceData.Scans = append(complianceData.Scans, models.ComplianceScan{
				ProfileName: "Docker Bench for Security",
				ProfileType: "docker-bench",
				Status:      "failed",
				StartedAt:   startTime,
				CompletedAt: &now,
				Error:       errMsg,
			})
		} else {
			complianceData.Scans = append(complianceData.Scans, *scan)
			c.logger.WithFields(logrus.Fields{
				"profile":  scan.ProfileName,
				"score":    fmt.Sprintf("%.1f%%", scan.Score),
				"passed":   scan.Passed,
				"failed":   scan.Failed,
				"warnings": scan.Warnings,
			}).Info("Docker Bench scan completed")
		}
	}

	executionTime := time.Since(startTime).Seconds()

	return &models.IntegrationData{
		Name:          c.Name(),
		Enabled:       true,
		Data:          complianceData,
		CollectedAt:   utils.GetCurrentTimeUTC(),
		ExecutionTime: executionTime,
	}, nil
}

func (c *Integration) runMSCP(ctx context.Context, profileID string, options *models.ComplianceScanOptions, startTime time.Time) (models.ComplianceScan, error) {
	if options != nil && options.EnableRemediation {
		c.logger.Warn("Remediation is not supported for macOS in this release; running the scan without it")
	}
	if profileID == "" || profileID == "all" {
		profileID = mscp.DefaultProfile
	}
	c.logger.WithField("profile", profileID).Info("Running NIST mSCP benchmark scan...")
	scan, err := c.mscp.Run(ctx, profileID)
	if errors.Is(err, procgroup.ErrStopping) {
		c.logger.Info("mSCP scan abandoned: the agent is stopping")
		return models.ComplianceScan{}, err
	}
	if err != nil {
		c.logger.WithError(err).Warn("mSCP scan failed")
		now := time.Now()
		return models.ComplianceScan{
			ProfileName: mscp.ProfileName(profileID),
			ProfileType: mscp.ProfileType,
			Status:      "failed",
			StartedAt:   startTime,
			CompletedAt: &now,
			Error:       err.Error(),
		}, nil
	}
	c.logger.WithFields(logrus.Fields{
		"profile":  scan.ProfileName,
		"score":    fmt.Sprintf("%.1f%%", scan.Score),
		"passed":   scan.Passed,
		"failed":   scan.Failed,
		"warnings": scan.Warnings,
	}).Info("mSCP scan completed")
	return *scan, nil
}

func (c *Integration) runWindowsBaseline(ctx context.Context, profileID string, options *models.ComplianceScanOptions, startTime time.Time) (models.ComplianceScan, error) {
	if options != nil && options.EnableRemediation {
		c.logger.Warn("Remediation is not supported on Windows in this release; running the scan without it")
	}
	err := checkLocal(scanRequest(nil))
	var scan *models.ComplianceScan
	if err == nil {
		c.logger.Info("Running the Microsoft security baseline scan...")
		scan, err = c.winBaseline.Run(ctx, profileID)
	}
	if errors.Is(err, procgroup.ErrStopping) || (err != nil && ctx.Err() != nil) {
		return models.ComplianceScan{}, err
	}
	if err != nil {
		c.logger.WithError(err).Warn("Microsoft security baseline scan failed")
		now := time.Now()
		return models.ComplianceScan{
			ProfileName: winbaseline.ProfileName,
			ProfileType: winbaseline.ProfileType,
			Status:      "failed",
			StartedAt:   startTime,
			CompletedAt: &now,
			Error:       err.Error(),
		}, nil
	}
	c.logger.WithFields(logrus.Fields{
		"profile": scan.ProfileName,
		"score":   fmt.Sprintf("%.1f%%", scan.Score),
		"passed":  scan.Passed,
		"failed":  scan.Failed,
	}).Info("Microsoft security baseline scan completed")
	return *scan, nil
}

// UpgradeSSGContentFromServer downloads SSG content from the PatchMon server,
// which is the agent's only source of SSG content. The agent never fetches it
// from the internet: content is baked into the server image at build time.
func (c *Integration) UpgradeSSGContentFromServer(downloader SSGContentDownloader, targetVersion string) error {
	if c.openscap == nil {
		return fmt.Errorf("OpenSCAP scanner not initialized")
	}
	return c.openscap.UpgradeSSGContentFromServer(downloader, targetVersion)
}
