package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/hardware"
	"patchmon-agent/internal/hashing"
	"patchmon-agent/internal/integrations"
	"patchmon-agent/internal/integrations/compliance"
	"patchmon-agent/internal/integrations/docker"
	"patchmon-agent/internal/network"
	"patchmon-agent/internal/packages"
	"patchmon-agent/internal/pkgversion"
	"patchmon-agent/internal/procgroup"
	"patchmon-agent/internal/repositories"
	"patchmon-agent/internal/system"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
)

var reportJSON bool

// reportCmd represents the report command
var reportCmd = &cobra.Command{
	Use:   "report",
	Short: "Report system and package information to server",
	Long:  "Collect and report system, package, and repository information to the PatchMon server.",
	RunE: func(_ *cobra.Command, _ []string) error {
		if err := checkPrivilege(); err != nil {
			return err
		}

		return sendReport(reportJSON)
	},
}

func init() {
	reportCmd.Flags().BoolVar(&reportJSON, "json", false, "Output the JSON report payload to stdout instead of sending to server")
}

// collectedReport holds the result of one full local data collection. Used
// by both sendReport (legacy full-report flow) and runCheckIn (hash-gated
// periodic check-in).
type collectedReport struct {
	Payload  *models.ReportPayload
	StartAt  time.Time
	HasFatal bool
}

// collectReportData runs every collector exactly the way sendReport does,
// then assembles a ReportPayload. Returns a fatal error only if a *required*
// collector failed (os, hostname, packages); soft failures (repos, network)
// are logged and replaced with empty slices, matching the legacy behaviour.
//
// Both sendReport and runCheckIn call this. Keeping the assembly in one
// place means hash computation in runCheckIn can use the exact same data
// the agent would have shipped — drift between the periodic-tick
// canonicalisation and the follow-up partial /hosts/update payload is
// therefore impossible.
func collectReportData() (*collectedReport, error) {
	startTime := time.Now()
	runtime.GC()

	systemDetector := system.New(logger)
	packageMgr := packages.New(logger, cacheRefreshConfig())
	packageMgr.SetAPKSecDBEnabled(cfgManager.GetAPKSecDBEnabled())
	packageMgr.SetAppStoreLookupEnabled(cfgManager.GetAppStoreLookupEnabled())
	repoMgr := repositories.New(logger)
	hardwareMgr := hardware.New(logger)
	networkMgr := network.New(logger)

	var (
		osType, osVersion             string
		osErr                         error
		hostname                      string
		hostnameErr                   error
		architecture                  string
		systemInfo                    models.SystemInfo
		ipAddress                     string
		hardwareInfo                  models.HardwareInfo
		networkInfo                   models.NetworkInfo
		needsReboot                   bool
		rebootReason                  string
		installedKernel               string
		packageList                   []models.Package
		pkgErr                        error
		repoList                      []models.Repository
		repoErr                       error
		machineID, detectedPackageMgr string
	)

	var (
		panicMu    sync.Mutex
		taskPanics = make(map[string]any)
	)

	var wg sync.WaitGroup
	runTask := func(name string, fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					panicMu.Lock()
					taskPanics[name] = r
					panicMu.Unlock()
					logger.WithFields(logrus.Fields{"task": name, "panic": r}).Error("Collector panicked")
				}
			}()
			fn()
		}()
	}

	runTask("os", func() { osType, osVersion, osErr = systemDetector.DetectOS() })
	runTask("hostname", func() { hostname, hostnameErr = systemDetector.GetHostname() })
	runTask("architecture", func() { architecture = systemDetector.GetArchitecture() })
	runTask("systemInfo", func() { systemInfo = systemDetector.GetSystemInfo() })
	runTask("ip", func() { ipAddress = systemDetector.GetIPAddress() })
	runTask("hardware", func() { hardwareInfo = hardwareMgr.GetHardwareInfo() })
	runTask("network", func() {
		networkInfo = networkMgr.GetNetworkInfo()
		if networkInfo.DNSServers == nil {
			networkInfo.DNSServers = []string{}
		}
	})
	runTask("reboot", func() { needsReboot, rebootReason = systemDetector.CheckRebootRequired() })
	runTask("kernel", func() { installedKernel = systemDetector.GetLatestInstalledKernel() })
	runTask("machineID", func() { machineID = systemDetector.GetMachineID() })
	runTask("packageMgr", func() { detectedPackageMgr = packageMgr.DetectPackageManager() })
	runTask("packages", func() { packageList, pkgErr = packageMgr.GetPackages() })
	runTask("repos", func() { repoList, repoErr = repoMgr.GetRepositories() })

	wg.Wait()
	if procgroup.Stopping() {
		return nil, procgroup.ErrStopping
	}

	for _, name := range []string{"os", "hostname", "packages"} {
		if p, ok := taskPanics[name]; ok {
			return nil, fmt.Errorf("%s collector panicked: %v", name, p)
		}
	}
	if osErr != nil {
		return nil, fmt.Errorf("failed to detect OS: %w", osErr)
	}
	if hostnameErr != nil {
		return nil, fmt.Errorf("failed to get hostname: %w", hostnameErr)
	}
	if pkgErr != nil {
		return nil, fmt.Errorf("failed to get packages: %w", pkgErr)
	}
	if repoErr != nil {
		logger.WithError(repoErr).Warn("Failed to get repositories")
		repoList = []models.Repository{}
	}

	if packageList == nil {
		packageList = []models.Package{}
	}
	packageList = withServerSupportedFields(packageList)
	if repoList == nil {
		repoList = []models.Repository{}
	}

	executionTime := time.Since(startTime).Seconds()
	// Same elapsed time, expressed as int milliseconds for the Agent Activity
	// feed (server stores it on update_history.agent_execution_ms). Kept as a
	// pointer so older servers see the field omitted when collection failed.
	executionMs := int(time.Since(startTime).Milliseconds())
	cfg := cfgManager.GetConfig()
	payload := &models.ReportPayload{
		WindowsUpdatesOmitted:  packageMgr.WindowsUpdatesOmitted(),
		Packages:               packageList,
		Repositories:           repoList,
		OSType:                 osType,
		OSVersion:              osVersion,
		Hostname:               hostname,
		IP:                     ipAddress,
		Architecture:           architecture,
		AgentVersion:           pkgversion.Version,
		MachineID:              machineID,
		HostID:                 cfg.HostID,
		ConfigVersion:          cfg.ConfigVersion,
		KernelVersion:          systemInfo.KernelVersion,
		InstalledKernelVersion: installedKernel,
		SELinuxStatus:          systemInfo.SELinuxStatus,
		SystemUptime:           systemInfo.SystemUptime,
		BootTime:               systemInfo.BootTime,
		LoadAverage:            systemInfo.LoadAverage,
		CPUModel:               hardwareInfo.CPUModel,
		CPUCores:               hardwareInfo.CPUCores,
		RAMInstalled:           hardwareInfo.RAMInstalled,
		SwapSize:               hardwareInfo.SwapSize,
		DiskDetails:            hardwareInfo.DiskDetails,
		GatewayIP:              networkInfo.GatewayIP,
		DNSServers:             networkInfo.DNSServers,
		NetworkInterfaces:      networkInfo.NetworkInterfaces,
		ExecutionTime:          executionTime,
		NeedsReboot:            needsReboot,
		RebootReason:           rebootReason,
		InstallWarning:         installWarning(),
		PackageManager:         detectedPackageMgr,
		AgentExecutionMs:       &executionMs,
		HostPermissions:        hostPermissions(),
	}
	return &collectedReport{Payload: payload, StartAt: startTime}, nil
}

// computeReportHashes computes the four "main report" canonical hashes from
// the collected payload. Errors are propagated; an empty hash is never
// returned silently. Caller wires the returned hashes into the agent's
// outbound payload (so the server can stamp them on the host row) and into
// the outbound PingHashes (for the next steady-state hash compare).
func computeReportHashes(p *models.ReportPayload) (models.ReportHashes, error) {
	pkgs, err := hashing.PackagesHash(p.Packages)
	if err != nil {
		return models.ReportHashes{}, fmt.Errorf("packages hash: %w", err)
	}
	repos, err := hashing.ReposHash(p.Repositories)
	if err != nil {
		return models.ReportHashes{}, fmt.Errorf("repos hash: %w", err)
	}
	ifaces, err := hashing.InterfacesHash(p.NetworkInterfaces)
	if err != nil {
		return models.ReportHashes{}, fmt.Errorf("interfaces hash: %w", err)
	}
	return models.ReportHashes{
		PackagesHash:   pkgs,
		ReposHash:      repos,
		InterfacesHash: ifaces,
		HostnameHash:   hashing.HostnameHash(p.Hostname),
	}, nil
}

func sendReport(outputJSON bool) error {
	logger.Debug("Starting report process")

	// Load API credentials only if we're sending the report (not just outputting JSON)
	if !outputJSON {
		logger.Debug("Loading API credentials")
		if err := cfgManager.LoadCredentials(); err != nil {
			logger.WithError(err).Debug("Failed to load credentials")
			return err
		}
	}

	collected, err := collectReportData()
	if err != nil {
		if !outputJSON {
			statusRecordReport(err)
		}
		return err
	}
	payload := collected.Payload
	if !outputJSON {
		statusRecordCollection(payload)
	}

	// Stamp the canonical hashes on every full report so the server's host
	// row gets the up-to-date values. Failure here is logged but not fatal —
	// the payload still goes through; the worst case is the next ping
	// asks for the same content again.
	if hashes, err := computeReportHashes(payload); err != nil {
		logger.WithError(err).Warn("failed to compute canonical report hashes (continuing without)")
	} else {
		payload.Hashes = hashes
	}

	logger.WithFields(logrus.Fields{"osType": payload.OSType, "osVersion": payload.OSVersion}).Info("Detected OS")
	logger.WithFields(logrus.Fields{
		"needs_reboot":     payload.NeedsReboot,
		"reason":           payload.RebootReason,
		"installed_kernel": payload.InstalledKernelVersion,
		"running_kernel":   payload.KernelVersion,
	}).Info("Reboot status check completed")

	logger.WithField("count", len(payload.Packages)).Info("Found packages")
	logger.WithField("count", len(payload.Repositories)).Info("Found repositories")
	logger.WithField("execution_time_seconds", payload.ExecutionTime).Debug("Data collection completed")

	// If --report-json flag is set, output JSON and exit
	if outputJSON {
		jsonData, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return fmt.Errorf("failed to marshal JSON: %w", err)
		}
		if _, err := fmt.Fprintf(os.Stdout, "%s\n", jsonData); err != nil {
			return fmt.Errorf("failed to write JSON output: %w", err)
		}
		return nil
	}

	err = deliverReport(context.Background(), payload)
	statusRecordReport(err)
	return err
}

// deliverReport ships a full /hosts/update payload and runs the post-report
// housekeeping: server-initiated auto-update, the proactive version check,
// and the integration data upload.
//
// Split out of sendReport so the hash-gated check-in can fall back to a full
// report using data it has already collected, instead of paying for a second
// full collection pass (packages alone dominate the tick cost).
func deliverReport(ctx context.Context, payload *models.ReportPayload) error {
	// Send report
	logger.Info("Sending report to PatchMon server...")
	httpClient := client.New(cfgManager, logger)
	response, err := httpClient.SendUpdate(ctx, payload)
	reportBackoff.observe(err)
	if err != nil {
		return fmt.Errorf("failed to send report: %w", err)
	}

	logger.Info("Report sent successfully")
	logger.WithField("count", response.PackagesProcessed).Info("Processed packages")
	reconcileHostID(response.HostID)

	// Handle agent auto-update (server-initiated)
	if response.AutoUpdate != nil && response.AutoUpdate.ShouldUpdate {
		logger.WithFields(logrus.Fields{
			"current": response.AutoUpdate.CurrentVersion,
			"latest":  response.AutoUpdate.LatestVersion,
			"message": response.AutoUpdate.Message,
		}).Info("PatchMon agent update detected")

		logger.Info("Automatically updating PatchMon agent to latest version...")
		if deferred, err := updateAgentUnlessPatching(); errors.Is(err, errUpdateSkipped) {
			logger.WithField("reason", err.Error()).Info("PatchMon agent update not applied")
		} else if err != nil {
			logger.WithError(err).Warn("PatchMon agent update failed; the agent keeps running its current version, and data was sent successfully")
		} else if !deferred {
			logger.Info("PatchMon agent update completed successfully")
			// updateAgent() will exit the process after restart, so we won't reach here
			// But if it does return, skip the update check to prevent loops
			return nil
		}
	} else {
		// Proactive update check after report (with timeout to prevent hanging)
		// Use a WaitGroup to ensure the goroutine completes before function returns
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()

			// Create a context with timeout to prevent indefinite hanging
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()

			// Add a delay to prevent immediate checks after service restart
			// This gives the new process time to fully initialize
			select {
			case <-time.After(5 * time.Second):
				// Continue with update check
			case <-ctx.Done():
				logger.Debug("Update check cancelled due to timeout")
				return
			}

			logger.Info("Checking for agent updates...")
			versionInfo, err := getServerVersionInfo()
			if err != nil {
				logger.WithError(err).Warn("Failed to check for updates after report (non-critical)")
				return
			}
			if versionInfo.HasUpdate {
				logger.WithFields(logrus.Fields{
					"current": versionInfo.CurrentVersion,
					"latest":  versionInfo.LatestVersion,
				}).Info("Update available, automatically updating...")

				if deferred, err := updateAgentUnlessPatching(); errors.Is(err, errUpdateSkipped) {
					logger.WithField("reason", err.Error()).Info("PatchMon agent update not applied")
				} else if err != nil {
					logger.WithError(err).Warn("PatchMon agent update failed; the agent keeps running its current version, and data was sent successfully")
				} else if !deferred {
					logger.Info("PatchMon agent update completed successfully")
					// updateAgent() will exit after restart, so this won't be reached
				}
			} else if versionInfo.AutoUpdateDisabled && versionInfo.LatestVersion != versionInfo.CurrentVersion {
				// Update is available but auto-update is disabled
				logger.WithFields(logrus.Fields{
					"current": versionInfo.CurrentVersion,
					"latest":  versionInfo.LatestVersion,
					"reason":  versionInfo.AutoUpdateDisabledReason,
				}).Info("New update available but auto-update is disabled")
			} else {
				logger.WithField("version", versionInfo.CurrentVersion).Info("Agent is up to date")
			}
		}()
		// Wait for the update check to complete (with the internal timeout)
		wg.Wait()
	}

	// Collect and send integration data (Docker, etc.) separately
	// This ensures failures in integrations don't affect core system reporting
	sendIntegrationData()

	logger.Debug("Report process completed")
	return nil
}

// sendIntegrationData collects and sends data from integrations (Docker, etc.)
func sendIntegrationData() {
	logger.Debug("Starting integration data collection")

	// Create integration manager
	integrationMgr := integrations.NewManager(logger)

	// Set enabled checker to respect config.yml settings
	// Load config first to check integration status
	if err := cfgManager.LoadConfig(); err != nil {
		logger.WithError(err).Warn("Failed to load config for integration check")
	}
	integrationMgr.SetEnabledChecker(func(name string) bool {
		return cfgManager.IsIntegrationEnabled(name)
	})

	// Register available integrations
	dockerInteg := docker.New(logger)
	integrationMgr.Register(dockerInteg)

	// Future: integrationMgr.Register(proxmox.New(logger))
	// Future: integrationMgr.Register(kubernetes.New(logger))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	integrationData := integrationMgr.CollectAll(ctx)

	if len(integrationData) == 0 {
		statusRecordDocker(false, docker.Endpoint{}, nil)
		logger.Debug("No integration data to send")
		return
	}

	// Get system info for integration payloads
	systemDetector := system.New(logger)
	hostname, _ := systemDetector.GetHostname()
	machineID := systemDetector.GetMachineID()

	// Create HTTP client
	httpClient := client.New(cfgManager, logger)

	// Send Docker data if available
	if dockerData, exists := integrationData["docker"]; exists && dockerData.Error == "" {
		if dd, ok := dockerDataOf(dockerData); ok {
			statusRecordDocker(true, dockerInteg.Endpoint(), dd)
		}
		sendDockerData(httpClient, dockerData, hostname, machineID)
	} else {
		statusRecordDocker(false, docker.Endpoint{}, nil)
	}

	// Future: Send other integration data here
}

func collectDockerInventory(ctx context.Context) *models.IntegrationData {
	d := docker.New(logger)
	defer func() { _ = d.Close() }()
	if !d.IsAvailable() {
		statusRecordDocker(false, docker.Endpoint{}, nil)
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	data, err := d.Collect(cctx)
	if err != nil {
		logger.WithError(err).Warn("Failed to collect Docker data")
		statusRecordDocker(true, d.Endpoint(), nil)
		return nil
	}
	if dd, ok := dockerDataOf(data); ok {
		statusRecordDocker(true, d.Endpoint(), dd)
	}
	return data
}

func dockerDataOf(data *models.IntegrationData) (*models.DockerData, bool) {
	if data == nil || data.Error != "" {
		return nil, false
	}
	dd, ok := data.Data.(*models.DockerData)
	return dd, ok && dd != nil
}

func uploadDockerInventory(ctx context.Context) {
	if !cfgManager.IsIntegrationEnabled("docker") {
		return
	}
	data := collectDockerInventory(ctx)
	if data == nil {
		return
	}
	systemDetector := system.New(logger)
	hostname, _ := systemDetector.GetHostname()
	sendDockerData(client.New(cfgManager, logger), data, hostname, systemDetector.GetMachineID())
}

// sendDockerData sends Docker integration data to server
func sendDockerData(httpClient *client.Client, integrationData *models.IntegrationData, hostname, machineID string) {
	// Extract Docker data from integration data
	dockerData, ok := integrationData.Data.(*models.DockerData)
	if !ok {
		logger.Warn("Failed to extract Docker data from integration")
		return
	}

	payload := &models.DockerPayload{
		DockerData:   *dockerData,
		Hostname:     hostname,
		MachineID:    machineID,
		AgentVersion: pkgversion.Version,
	}
	// Stamp the canonical docker hash so the server can store it and
	// hash-gate the docker section on the next ping. Failure is logged
	// but non-fatal — the upload still goes through; the worst case is
	// the next ping requests docker again.
	if dh, err := hashing.DockerHash(dockerData); err != nil {
		logger.WithError(err).Debug("docker hash computation failed; uploading without hash")
	} else {
		payload.DockerHash = dh
		setLastDockerHash(dh)
	}

	logger.WithFields(logrus.Fields{
		"containers": len(dockerData.Containers),
		"images":     len(dockerData.Images),
		"volumes":    len(dockerData.Volumes),
		"networks":   len(dockerData.Networks),
		"updates":    len(dockerData.Updates),
	}).Info("Sending Docker data to server...")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	response, err := httpClient.SendDockerData(ctx, payload)
	if err != nil {
		logger.WithError(err).Warn("Failed to send Docker data (will retry on next report)")
		return
	}

	logger.WithFields(logrus.Fields{
		"containers": response.ContainersReceived,
		"images":     response.ImagesReceived,
		"volumes":    response.VolumesReceived,
		"networks":   response.NetworksReceived,
		"updates":    response.UpdatesFound,
	}).Info("Docker data sent successfully")
}

// sendComplianceData sends compliance scan data to server
func sendComplianceData(httpClient *client.Client, integrationData *models.IntegrationData, hostname, machineID, scanType string) {
	// Extract Compliance data from integration data
	complianceData, ok := integrationData.Data.(*models.ComplianceData)
	if !ok {
		logger.Warn("Failed to extract compliance data from integration")
		return
	}

	if len(complianceData.Scans) == 0 {
		logger.Debug("No compliance scans to send")
		return
	}

	payload := &models.CompliancePayload{
		ComplianceData: *complianceData,
		Hostname:       hostname,
		MachineID:      machineID,
		AgentVersion:   pkgversion.Version,
		ScanType:       scanType,
	}
	// Stamp the canonical compliance hash so the server can hash-gate
	// the compliance section on the next ping.
	if ch, err := hashing.ComplianceHash(complianceData); err != nil {
		logger.WithError(err).Debug("compliance hash computation failed; uploading without hash")
	} else {
		payload.ComplianceHash = ch
		setLastComplianceHash(ch)
	}

	totalRules := 0
	for _, scan := range complianceData.Scans {
		totalRules += scan.TotalRules
	}

	logger.WithFields(logrus.Fields{
		"scans":       len(complianceData.Scans),
		"total_rules": totalRules,
	}).Info("Sending compliance data to server...")

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second) // Longer timeout for compliance
	defer cancel()

	response, err := httpClient.SendComplianceData(ctx, payload)
	if err != nil {
		warnUnlessStopping(err, "Failed to send compliance data (will retry on next report)")
		return
	}

	logger.WithFields(logrus.Fields{
		"scans_received": response.ScansReceived,
		"message":        response.Message,
	}).Info("Compliance data sent successfully")
}

// forcedFullReportInterval is how many periodic ticks may pass before the
// agent sends a full report regardless of what the hash compare said.
//
// Hash-gating fails silently by design: if a stored server-side hash ever
// matched content that is no longer current (a canonicalisation change, a
// half-applied partial, a restored database), the host would look healthy in
// the UI whilst its inventory rotted, with nothing to alert on. A forced full
// report bounds that worst case. 24 ticks is one day at the default 60-minute
// check-in interval, and costs one full report per host per day against the
// pre-2.0.3 rate of one per tick, so it keeps essentially all of the
// bandwidth saving.
const forcedFullReportInterval = 24

// shouldForceFullReport reports whether the given tick must send a full report
// regardless of the hash compare. Ticks are numbered from 1 and count only
// those that actually ran a check-in.
func shouldForceFullReport(tick uint64) bool {
	return tick%forcedFullReportInterval == 0
}

// serverSupportsHashGate reports whether a ping response came from a server
// that implements hash-gated check-in (v2.0.3+).
//
// This check is load-bearing: a pre-2.0.3 server ignores the ping body
// entirely and answers 200 with neither hashGate nor requestFull. Without the
// explicit marker the agent would read that as "steady state, nothing
// changed" and never send a /hosts/update again, while the ping kept bumping
// last_update — a host that looks healthy in the UI whilst its packages,
// repos and interfaces go stale forever.
func serverSupportsHashGate(resp *models.PingResponse) bool {
	return resp != nil && resp.HashGate
}

// runCheckIn is the per-tick hash-gated check-in. It runs all collectors,
// computes per-section hashes, pings the server, and on a non-empty
// requestFull response fires a partial /hosts/update for just the stale
// sections. Docker and compliance staleness routes through their existing
// dedicated endpoints — runCheckIn never bundles those into /hosts/update.
//
// forceFull skips the hash compare and sends a full report for this tick.
// The caller uses it to bound worst-case staleness (see
// forcedFullReportInterval).
//
// On any failure runCheckIn falls back to legacy full-report behaviour so a
// hashing bug, an old server, or a rejected partial cannot dark out the agent.
func runCheckIn(ctx context.Context, forceFull bool) (err error) {
	logger.Debug("Starting hash-gated check-in")
	defer func() { statusRecordReport(err) }()
	if err := cfgManager.LoadCredentials(); err != nil {
		return err
	}
	collected, err := collectReportData()
	if err == nil {
		statusRecordCollection(collected.Payload)
	}
	if err != nil {
		// Hard collector failure (os/hostname/packages panic). Fall through
		// to sendReport-style error propagation — the caller will log and
		// retry on the next tick.
		return err
	}
	payload := collected.Payload

	hashes, hashErr := computeReportHashes(payload)
	if hashErr != nil {
		// Hashing failed — degrade to a full report so the host still gets
		// updated. The next ping with empty hashes will force a full anyway,
		// but doing it inline avoids an extra network round-trip.
		logger.WithError(hashErr).Warn("hash computation failed; falling back to full report")
		if held := reportBackoff.heldError(); held != nil {
			return held
		}
		return deliverReport(ctx, payload)
	}
	payload.Hashes = hashes

	if forceFull && reportBackoff.heldError() == nil {
		logger.WithField("every_n_ticks", forcedFullReportInterval).Info("Sending periodic forced full report")
		return deliverReport(ctx, payload)
	}

	dockerHash := lastDockerHash()
	var dockerTick *models.IntegrationData
	if cfgManager.IsIntegrationEnabled("docker") {
		dockerTick = collectDockerInventory(ctx)
		if dd, ok := dockerDataOf(dockerTick); ok {
			if h, err := hashing.DockerHash(dd); err != nil {
				logger.WithError(err).Debug("docker hash computation failed; using last uploaded hash")
			} else {
				dockerHash = h
			}
		}
	}
	complianceHash := lastComplianceHash()

	// Surface agent-side data-collection time on the ping for the server's
	// Agent Activity feed. Reuses the value already computed in
	// collectReportData (collected.StartAt → now would re-time the same
	// thing, so we just forward the payload's value).
	pingReq := &models.PingRequest{
		AgentVersion: pkgversion.Version,
		Hashes: models.PingHashes{
			PackagesHash:   hashes.PackagesHash,
			ReposHash:      hashes.ReposHash,
			InterfacesHash: hashes.InterfacesHash,
			HostnameHash:   hashes.HostnameHash,
			DockerHash:     dockerHash,
			ComplianceHash: complianceHash,
		},
		Metrics: models.PingMetrics{
			CPUCores:       intPtr(payload.CPUCores),
			CPUModel:       strPtrIfNonEmpty(payload.CPUModel),
			RAMInstalled:   float64Ptr(payload.RAMInstalled),
			SwapSize:       float64Ptr(payload.SwapSize),
			DiskDetails:    payload.DiskDetails,
			SystemUptime:   strPtrIfNonEmpty(payload.SystemUptime),
			BootTime:       payload.BootTime,
			LoadAverage:    payload.LoadAverage,
			NeedsReboot:    boolPtr(payload.NeedsReboot),
			RebootReason:   strPtrIfNonEmpty(payload.RebootReason),
			InstallWarning: payload.InstallWarning,
		},
		AgentExecutionMs: payload.AgentExecutionMs,
		HostID:           payload.HostID,
		ConfigVersion:    payload.ConfigVersion,
		MachineID:        payload.MachineID,
		HostPermissions:  payload.HostPermissions,
	}

	httpClient := client.New(cfgManager, logger)
	resp, err := httpClient.Ping(ctx, pingReq)
	if err != nil {
		// Server unreachable / wrong creds — caller logs and retries.
		return fmt.Errorf("check-in ping failed: %w", err)
	}
	recordServerCapabilities(resp)
	reconcileHostID(resp.HostID)

	if !serverSupportsHashGate(resp) {
		// Pre-2.0.3 server. An empty requestFull from it means "unknown",
		// not "nothing changed", so ship the full report we already
		// collected — same content the pre-2.0.3 agent sent every tick.
		logger.Info("Server does not advertise hash-gated check-in (pre-2.0.3), sending full report")
		if held := reportBackoff.heldError(); held != nil {
			return held
		}
		return deliverReport(ctx, payload)
	}

	logger.WithFields(logrus.Fields{
		"requestFull": resp.RequestFull,
	}).Debug("Check-in completed")

	if len(resp.RequestFull) == 0 {
		// Steady state: no work to do. ~1 KB ping is the entire round-trip.
		return nil
	}

	// Partition the request into main-report sections and integration
	// sections. Main-report sections go in one /hosts/update; integrations
	// go through their dedicated endpoints.
	var mainSections []string
	var sendDockerNow, sendComplianceNow bool
	for _, s := range resp.RequestFull {
		switch s {
		case models.SectionPackages, models.SectionRepos, models.SectionInterfaces, models.SectionHostname:
			mainSections = append(mainSections, s)
		case models.SectionDocker:
			sendDockerNow = true
		case models.SectionCompliance:
			sendComplianceNow = true
		}
	}

	var deferredErr error
	if len(mainSections) > 0 {
		fullSent, err := sendMainSections(ctx, httpClient, payload, mainSections)
		switch {
		case errors.Is(err, errReportHeld) || isReportTooLarge(err):
			deferredErr = err
		case err != nil:
			return err
		}
		// deliverReport already uploaded docker inventory via
		// sendIntegrationData; don't send it twice.
		if fullSent {
			sendDockerNow = false
		}
	}

	if sendDockerNow && cfgManager.IsIntegrationEnabled("docker") {
		if dockerTick == nil {
			dockerTick = collectDockerInventory(ctx)
		}
		if dockerTick != nil {
			systemDetector := system.New(logger)
			hostname, _ := systemDetector.GetHostname()
			sendDockerData(httpClient, dockerTick, hostname, systemDetector.GetMachineID())
		}
	}

	if sendComplianceNow && cfgManager.IsIntegrationEnabled("compliance") {
		// Per user decision: run a fresh on-demand scan when the server
		// asks for compliance. The scheduled-scan path is intentionally
		// reused — same compliance integration, same payload shape, just
		// triggered by a ping response instead of a cron tick.
		go runScheduledComplianceScan()
	}

	return deferredErr
}

// sendMainSections sends the stale main-report sections, at most one upload
// per tick once the server has refused a report for its size.
func sendMainSections(ctx context.Context, httpClient *client.Client, payload *models.ReportPayload, sections []string) (fullSent bool, err error) {
	if held := reportBackoff.heldError(); held != nil {
		return false, held
	}
	err = sendPartialReport(ctx, httpClient, payload, sections)
	if err == nil || isReportTooLarge(err) {
		return false, err
	}
	// A rejected partial delivers nothing at all, and the server's
	// stored hashes stay stale, so the next tick would build the
	// same rejected payload — a permanent loop. Retry the tick as a
	// full report instead: it uses the legacy (sections-free) shape,
	// so a partial-specific rejection cannot repeat. A size refusal is
	// excluded above: the full report can only be larger.
	logger.WithError(err).Warn("partial report failed; falling back to a full report for this tick")
	if fullErr := deliverReport(ctx, payload); fullErr != nil {
		return false, fmt.Errorf("partial report failed (%v); full report fallback failed: %w", err, fullErr)
	}
	return true, nil
}

// sendPartialReport ships a /hosts/update payload constrained to the listed
// sections. Empty strings in unrelated payload fields are NOT clobbered —
// the server's COALESCE-guarded UPDATE preserves the previous value for any
// column the partial report doesn't touch.
func sendPartialReport(ctx context.Context, httpClient *client.Client, full *models.ReportPayload, sections []string) error {
	wantPackages, wantRepos, wantInterfaces, wantHostname := false, false, false, false
	for _, s := range sections {
		switch s {
		case models.SectionPackages:
			wantPackages = true
		case models.SectionRepos:
			wantRepos = true
		case models.SectionInterfaces:
			wantInterfaces = true
		case models.SectionHostname:
			wantHostname = true
		}
	}

	partial := &models.ReportPayload{
		// Always-included identity fields. The server's UpdateHostFromReport
		// COALESCEs these with prior values so omitting them is safe; we
		// include them to keep the payload self-describing.
		AgentVersion:  full.AgentVersion,
		MachineID:     full.MachineID,
		HostID:        full.HostID,
		ConfigVersion: full.ConfigVersion,
		OSType:        full.OSType,
		OSVersion:     full.OSVersion,
		Architecture:  full.Architecture,

		// Section payload fields, gated on what was requested.
		Sections: sections,
		Hashes: models.ReportHashes{
			PackagesHash:   full.Hashes.PackagesHash,
			ReposHash:      full.Hashes.ReposHash,
			InterfacesHash: full.Hashes.InterfacesHash,
			HostnameHash:   full.Hashes.HostnameHash,
		},
		// Forward agent-side collection time so the server's Agent Activity
		// row reflects the work that produced this partial.
		AgentExecutionMs: full.AgentExecutionMs,
	}
	if wantPackages {
		partial.Packages = full.Packages
		partial.PackageManager = full.PackageManager
		partial.WindowsUpdatesOmitted = full.WindowsUpdatesOmitted
	} else {
		partial.Packages = nil
	}
	if wantRepos {
		partial.Repositories = full.Repositories
	} else {
		partial.Repositories = nil
	}
	if wantInterfaces {
		partial.IP = full.IP
		partial.GatewayIP = full.GatewayIP
		partial.DNSServers = full.DNSServers
		partial.NetworkInterfaces = full.NetworkInterfaces
	}
	if wantHostname {
		partial.Hostname = full.Hostname
	}

	logger.WithFields(logrus.Fields{
		"sections": sections,
	}).Info("Sending hash-gated partial report")
	_, err := httpClient.SendUpdate(ctx, partial)
	reportBackoff.observe(err)
	if err != nil {
		return fmt.Errorf("send partial report: %w", err)
	}
	return nil
}

// In-process hash cache for docker and compliance. The agent computes a
// canonical hash whenever it uploads docker or compliance data, and ships
// the cached value on subsequent pings so the server can hash-gate. If the
// cache is empty (e.g. agent just started, integration never ran), the hash
// is empty and the server treats the section as stale on the next ping —
// which is the correct cold-start behaviour. The cache is intentionally
// process-lifetime only; restarts trigger one fresh upload, no persistent
// state needed.
var (
	lastHashMu                    sync.Mutex
	cachedDockerHash, cachedCompH string
)

func lastDockerHash() string {
	lastHashMu.Lock()
	defer lastHashMu.Unlock()
	return cachedDockerHash
}

func lastComplianceHash() string {
	lastHashMu.Lock()
	defer lastHashMu.Unlock()
	return cachedCompH
}

func setLastDockerHash(h string) {
	lastHashMu.Lock()
	defer lastHashMu.Unlock()
	cachedDockerHash = h
}

func setLastComplianceHash(h string) {
	lastHashMu.Lock()
	defer lastHashMu.Unlock()
	cachedCompH = h
}

// Tiny helpers used by runCheckIn to lift Go zero-values into pointers when
// building the PingMetrics. Keeping these inline lets the body of runCheckIn
// stay readable.
func intPtr(v int) *int {
	if v == 0 {
		return nil
	}
	return &v
}
func float64Ptr(v float64) *float64 {
	if v == 0 {
		return nil
	}
	return &v
}
func boolPtr(v bool) *bool { return &v }
func strPtrIfNonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func runScheduledComplianceScan() {
	if !cfgManager.IsIntegrationEnabled("compliance") || cfgManager.IsComplianceOnDemandOnly() {
		logger.Debug("Skipping scheduled compliance scan (not in enabled mode)")
		return
	}

	if !complianceScanRunning.CompareAndSwap(false, true) {
		complianceScanCancelMu.Lock()
		source := complianceScanSource
		complianceScanCancelMu.Unlock()
		logger.WithField("running_source", source).Debug("Skipping scheduled compliance scan (scan already running)")
		return
	}

	complianceScanCancelMu.Lock()
	complianceScanSource = "scheduled"
	complianceScanCancelMu.Unlock()
	defer statusRecordCompliance()

	defer func() {
		complianceScanCancelMu.Lock()
		complianceScanSource = ""
		complianceScanCancelMu.Unlock()
		complianceScanRunning.Store(false)
	}()

	startTime := time.Now()
	logger.Info("Starting scheduled compliance scan")

	if err := cfgManager.LoadConfig(); err != nil {
		logger.WithError(err).Warn("Failed to load config for scheduled compliance scan")
	}

	complianceInteg := compliance.New(logger)
	complianceInteg.SetDockerIntegrationEnabled(cfgManager.IsIntegrationEnabled("docker"))
	complianceInteg.SetScannerOptionsGetter(func() (bool, bool) {
		return cfgManager.GetComplianceOpenscapEnabled(), cfgManager.GetComplianceDockerBenchEnabled()
	})

	if !complianceInteg.IsAvailable() {
		// Info, not Debug: at the default level this was the only outcome that
		// printed nothing at all after "Starting scheduled compliance scan", so
		// a host with no scanner was indistinguishable from a hung scan.
		logger.Info("Compliance scanning not available on this system (no scanner or no SCAP content), skipping scheduled scan")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()

	complianceScanCancelMu.Lock()
	complianceScanCancel = cancel
	complianceScanCancelMu.Unlock()
	defer func() {
		complianceScanCancelMu.Lock()
		complianceScanCancel = nil
		complianceScanCancelMu.Unlock()
	}()

	integrationData, err := complianceInteg.Collect(ctx)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			logger.Info("Scheduled compliance scan was cancelled")
		} else {
			warnUnlessStopping(err, "Scheduled compliance scan failed")
		}
		return
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		logger.Info("Scheduled compliance scan was cancelled")
		return
	}

	if integrationData == nil || integrationData.Error != "" {
		if integrationData != nil {
			logger.WithField("error", integrationData.Error).Warn("Scheduled compliance scan returned error")
		}
		return
	}

	systemDetector := system.New(logger)
	hostname, _ := systemDetector.GetHostname()
	machineID := systemDetector.GetMachineID()

	httpClient := client.New(cfgManager, logger)
	sendComplianceData(httpClient, integrationData, hostname, machineID, "scheduled")

	logger.WithField("elapsed_ms", time.Since(startTime).Milliseconds()).Info("Scheduled compliance scan completed")
}

// warnUnlessStopping logs err at Warn, or at Info when the work was abandoned because the agent is stopping.
func warnUnlessStopping(err error, msg string) {
	if errors.Is(err, procgroup.ErrStopping) {
		logger.WithError(err).Info(msg)
		return
	}
	logger.WithError(err).Warn(msg)
}
