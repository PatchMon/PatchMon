package commands

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/config"
	"patchmon-agent/internal/integrations"
	"patchmon-agent/internal/integrations/compliance"
	"patchmon-agent/internal/integrations/docker"
	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/packages"
	"patchmon-agent/internal/pkgversion"
	"patchmon-agent/internal/privileged"
	"patchmon-agent/internal/procgroup"
	"patchmon-agent/internal/system"
	"patchmon-agent/internal/utils"
	"patchmon-agent/internal/winsec"
	"patchmon-agent/pkg/models"

	"github.com/gorilla/websocket"
	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// serveCmd runs the agent as a long-lived service
var serveCmd = &cobra.Command{
	Use:          "serve",
	Short:        "Run the agent as a service with async updates",
	SilenceUsage: true,
	RunE: func(_ *cobra.Command, _ []string) error {
		if err := checkPrivilege(); err != nil {
			return err
		}
		if err := refuseRootOnConvertedHost(true); err != nil {
			return err
		}
		return runAsService()
	},
}

func init() {
	rootCmd.AddCommand(serveCmd)
}

var agentKnownHostsAppendMu sync.Mutex

// agentKnownHostsPath returns the PatchMon-managed known_hosts path, kept beside
// the agent config file so pinned keys persist with the rest of the agent state.
func agentKnownHostsPath() string {
	return filepath.Join(filepath.Dir(cfgManager.GetConfigFile()), "known_hosts")
}

// agentHostKeyCallback returns a trust-on-first-use SSH host key callback backed
// by path. An unknown host is pinned and accepted; a host whose key no longer
// matches the pinned key is rejected as a possible man-in-the-middle. It never
// accepts an arbitrary key.
func agentHostKeyCallback(path string) (ssh.HostKeyCallback, error) {
	if err := ensureAgentKnownHostsFile(path); err != nil {
		return nil, err
	}
	inner, err := knownhosts.New(path)
	if err != nil {
		return nil, fmt.Errorf("load known_hosts %s: %w", path, err)
	}
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		cbErr := inner(hostname, remote, key)
		if cbErr == nil {
			return nil
		}
		var keyErr *knownhosts.KeyError
		if errors.As(cbErr, &keyErr) && len(keyErr.Want) == 0 {
			if pinErr := appendAgentKnownHost(path, hostname, key); pinErr != nil {
				return fmt.Errorf("pin host key for %s: %w", hostname, pinErr)
			}
			return nil
		}
		return fmt.Errorf("host key verification failed for %s (possible man-in-the-middle): %w", hostname, cbErr)
	}, nil
}

func ensureAgentKnownHostsFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create known_hosts dir: %w", err)
	}
	f, err := openOwnedNoFollow(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("create known_hosts file: %w", err)
	}
	return f.Close()
}

func appendAgentKnownHost(path, hostname string, key ssh.PublicKey) error {
	agentKnownHostsAppendMu.Lock()
	defer agentKnownHostsAppendMu.Unlock()
	f, err := openOwnedNoFollow(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = f.WriteString(knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key) + "\n")
	return err
}

// syncIntegrationStatus reconciles config.yml with the integration state the
// server reports at startup.
//
// Compliance is three-state on the server (disabled / on-demand / enabled) but
// only two-state in the integrations map, so the boolean alone cannot say
// whether scans are scheduled. It is synced from compliance_mode, and the
// boolean is used only for a server too old to send that field.
func syncIntegrationStatus(integrationResp *models.IntegrationStatusResponse) {
	configUpdated := false
	serverComplianceMode, serverSentComplianceMode := config.ParseComplianceMode(integrationResp.ComplianceMode)
	if integrationResp.ComplianceMode != "" && !serverSentComplianceMode {
		logger.WithField("compliance_mode", logutil.Sanitize(integrationResp.ComplianceMode)).
			Warn("Unknown compliance mode from server, keeping local compliance configuration")
	}

	for integrationName, serverEnabled := range integrationResp.Integrations {
		// The boolean cannot express on-demand, so compliance is left to the
		// mode whenever the server sends one. A mode that failed to parse is
		// skipped here too: falling back to the boolean would write the
		// scheduled state this whole change exists to stop writing.
		if integrationName == "compliance" && integrationResp.ComplianceMode != "" {
			continue
		}
		configEnabled := cfgManager.IsIntegrationEnabled(integrationName)
		if serverEnabled != configEnabled {
			logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
				"integration":  integrationName,
				"config_value": configEnabled,
				"server_value": serverEnabled,
			})).Info("Integration status differs, updating config.yml")

			if err := cfgManager.SetIntegrationEnabled(integrationName, serverEnabled); err != nil {
				logger.WithError(err).Warn("Failed to save integration status to config.yml")
			} else {
				configUpdated = true
				logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
					"integration": integrationName,
					"enabled":     serverEnabled,
				})).Info("Updated integration status in config.yml")
			}
		}
	}

	// Sync the compliance mode from server (when server sends one)
	if serverSentComplianceMode {
		configMode := cfgManager.GetComplianceMode()
		if serverComplianceMode != configMode {
			logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
				"config_value": string(configMode),
				"server_value": string(serverComplianceMode),
			})).Info("Compliance mode differs, updating config.yml")

			if err := cfgManager.SetComplianceMode(serverComplianceMode); err != nil {
				logger.WithError(err).Warn("Failed to save compliance mode to config.yml")
			} else {
				configUpdated = true
				logger.WithField("mode", string(serverComplianceMode)).Info("Updated compliance mode in config.yml")
			}
		}
	}

	// Sync compliance scanner toggles from server (when server sends them)
	if integrationResp.ComplianceOpenscapEnabled != nil || integrationResp.ComplianceDockerBenchEnabled != nil {
		configOpenscap := cfgManager.GetComplianceOpenscapEnabled()
		configDockerBench := cfgManager.GetComplianceDockerBenchEnabled()
		serverOpenscap := configOpenscap
		serverDockerBench := configDockerBench
		if integrationResp.ComplianceOpenscapEnabled != nil {
			serverOpenscap = *integrationResp.ComplianceOpenscapEnabled
		}
		if integrationResp.ComplianceDockerBenchEnabled != nil {
			serverDockerBench = *integrationResp.ComplianceDockerBenchEnabled
		}
		if serverOpenscap != configOpenscap || serverDockerBench != configDockerBench {
			logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
				"config_openscap": configOpenscap, "server_openscap": serverOpenscap,
				"config_docker_bench": configDockerBench, "server_docker_bench": serverDockerBench,
			})).Info("Compliance scanner toggles differ, updating config.yml")
			if err := cfgManager.SetComplianceScanners(serverOpenscap, serverDockerBench); err != nil {
				logger.WithError(err).Warn("Failed to save compliance scanner toggles to config.yml")
			} else {
				configUpdated = true
				logger.Info("Updated compliance scanner toggles in config.yml")
			}
		}
	}

	if configUpdated {
		// Reload config so in-memory state matches the updated file
		if err := cfgManager.LoadConfig(); err != nil {
			logger.WithError(err).Warn("Failed to reload config after integration update")
		} else {
			logger.Info("Config reloaded, integration settings will be applied")
		}
	} else {
		logger.Debug("Integration status matches config, no update needed")
	}
}

// runServiceLoop is the main service loop. stopCh signals shutdown (nil = run forever on Unix)
func runServiceLoop(stopCh <-chan struct{}) error {
	if runtime.GOOS == "darwin" {
		launchdMigratePlist()
		if !waitForMacOSEnrolment(stopCh) {
			return nil
		}
	}

	// Starting on defaults when the file is present but unparseable means an
	// empty patchmon_server, so every call fails and the agent reports nothing.
	// Fail visibly instead of running blind.
	if err := cfgManager.LoadError(); err != nil {
		return fmt.Errorf("config file %s could not be read, refusing to start on defaults: %w", cfgManager.GetConfigFile(), err)
	}

	if err := winsec.EnsureDataDir(); err != nil {
		var u *winsec.UntrustedError
		if errors.As(err, &u) {
			logger.WithField("path", u.Path).WithField("reason", u.Reason).Error("Refusing to start: the agent data directory is not one only SYSTEM and Administrators control. " +
				"Run the PatchMon install command again: it moves the directory aside and rebuilds it. Moving it aside discards credentials.yml, so use an install command from PatchMon, which carries a new enrolment token")
			return fmt.Errorf("refusing to start with an untrusted data directory: %w", err)
		}
		logger.WithError(err).Error("Refusing to start: the agent data directory could not be opened or checked")
		return fmt.Errorf("could not check the agent data directory: %w", err)
	}
	if labelled, err := winsec.DataDirLabelled(); err == nil && !labelled {
		logger.Warn("The agent data directory was created by an older installer and has no integrity label, so the agent cannot tell whether a local user created it first. " +
			"Run the PatchMon install command again to rebuild it")
	}

	// When running as Windows service, allow a brief delay for system initialization
	// (network, filesystem) to be ready after SCM starts the process. This addresses
	// first-start issues where the report task would not run.
	if runtime.GOOS == "windows" && isWindowsService() {
		logger.Info("Windows service detected, waiting briefly for system initialization...")
		time.Sleep(5 * time.Second)
	}

	// Load credentials with retry on Windows service (first start may race with installer)
	var loadErr error
	for attempt := 0; attempt < 3; attempt++ {
		loadErr = cfgManager.LoadCredentials()
		if loadErr == nil {
			break
		}
		if runtime.GOOS == "windows" && isWindowsService() && attempt < 2 {
			logger.WithError(loadErr).Warn("Failed to load credentials, retrying in 2s...")
			time.Sleep(2 * time.Second)
		} else {
			return loadErr
		}
	}
	if loadErr != nil {
		return loadErr
	}

	httpClient := client.New(cfgManager, logger)
	ctx := context.Background()
	if runtime.GOOS == "darwin" {
		if w := installWarning(); w != nil && *w != "" {
			logger.WithField("warning", logutil.Sanitize(*w)).Warn("The agent's install path is not root-only")
		}
		startMacToolsInstaller(ctx)
	}

	// Get api_id for offset calculation
	apiID := cfgManager.GetCredentials().APIID

	// Load interval from config.yml (with default fallback)
	intervalMinutes := cfgManager.GetConfig().UpdateInterval
	if intervalMinutes <= 0 {
		// Default to 60 if not set or invalid
		intervalMinutes = 60
		logger.WithField("interval", intervalMinutes).Info("Using default interval (not set in config)")
	} else {
		logger.WithField("interval", intervalMinutes).Info("Loaded interval from config.yml")
	}

	// Fetch interval from server and update config if different
	if resp, err := httpClient.GetUpdateInterval(ctx); err == nil && resp.UpdateInterval > 0 {
		if resp.UpdateInterval != intervalMinutes {
			logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
				"config_interval": intervalMinutes,
				"server_interval": resp.UpdateInterval,
			})).Info("Server interval differs from config, updating config.yml")

			if err := cfgManager.SetUpdateInterval(resp.UpdateInterval); err != nil {
				logger.WithError(err).Warn("Failed to save interval to config.yml")
			} else {
				intervalMinutes = resp.UpdateInterval
				logger.WithField("interval", intervalMinutes).Info("Updated interval in config.yml")
			}
		}
		applyAptDisableRetries(resp.AptDisableRetries)
	} else if err != nil {
		logger.WithError(err).Warn("Failed to fetch interval from server, using config value")
	}

	// Fetch integration status from server and sync with config.yml
	logger.Info("Syncing integration status from server...")
	if integrationResp, err := httpClient.GetIntegrationStatus(ctx); err == nil && integrationResp.Success {
		syncIntegrationStatus(integrationResp)
	} else if err != nil {
		logger.WithError(err).Warn("Failed to fetch integration status from server, using config values")
	}

	// Load or calculate offset based on api_id to stagger reporting times
	var offset time.Duration
	configOffsetSeconds := cfgManager.GetConfig().ReportOffset

	// Calculate what the offset should be based on current api_id and interval
	calculatedOffset := utils.CalculateReportOffset(apiID, intervalMinutes)
	calculatedOffsetSeconds := int(calculatedOffset.Seconds())

	// Use config offset if it exists and matches calculated value, otherwise recalculate and save
	if configOffsetSeconds > 0 && configOffsetSeconds == calculatedOffsetSeconds {
		offset = time.Duration(configOffsetSeconds) * time.Second
		logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
			"api_id":           apiID,
			"interval_minutes": intervalMinutes,
			"offset_seconds":   offset.Seconds(),
		})).Info("Loaded report offset from config.yml")
	} else {
		// Offset not in config or doesn't match, calculate and save it
		offset = calculatedOffset
		if err := cfgManager.SetReportOffset(calculatedOffsetSeconds); err != nil {
			logger.WithError(err).Warn("Failed to save offset to config.yml")
		} else {
			logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
				"api_id":           apiID,
				"interval_minutes": intervalMinutes,
				"offset_seconds":   offset.Seconds(),
			})).Info("Calculated and saved report offset to config.yml")
		}
	}

	// Send startup ping to notify server that agent has started
	logger.Info("Agent starting up, notifying server...")
	// Startup ping uses nil request body — no hashes available yet (collectors
	// haven't run), and metrics will ride on the first tick's check-in.
	// Server treats this empty-body ping as a legacy heartbeat.
	if resp, err := httpClient.Ping(ctx, nil); err != nil {
		logger.WithError(err).Warn("startup ping failed, will retry")
	} else {
		recordServerCapabilities(resp)
		logger.Info("Startup notification sent to server")
		reconcileHostID(resp.HostID)
	}

	// Start websocket loop FIRST so agent appears online immediately
	logger.Info("Establishing WebSocket connection...")
	messages := make(chan wsMsg, 10)
	dockerEvents := make(chan interface{}, 100)
	go wsLoop(messages)
	go consumeDockerEvents(ctx, dockerEvents)

	// Start integration monitoring (Docker real-time events, etc.)
	startIntegrationMonitoring(ctx, dockerEvents)
	startDockerImageChecks(ctx)

	// Report current integration status on startup (wait a moment for WebSocket)
	go func() {
		time.Sleep(2 * time.Second)
		reportIntegrationStatus(ctx)
	}()

	// Run initial report in background so it doesn't block WebSocket
	go func() {
		logger.Info("Sending initial report on startup (background)...")
		if err := sendReport(false); err != nil {
			warnUnlessStopping(err, "initial report failed")
		} else {
			logger.Info("Initial report sent successfully")
		}
	}()

	var compScheduler *complianceScheduler
	if cfgManager.IsIntegrationEnabled("compliance") && !cfgManager.IsComplianceOnDemandOnly() {
		compScheduler = newComplianceScheduler(cfgManager.GetComplianceScanInterval())
		compScheduler.Start()
		defer compScheduler.Stop()
	}

	// Create ticker with initial interval for package reports
	ticker := time.NewTicker(time.Duration(intervalMinutes) * time.Minute)
	defer ticker.Stop()

	// Wait for offset before starting periodic reports
	// This staggers the reporting times across different agents
	offsetTimer := time.NewTimer(offset)
	defer offsetTimer.Stop()

	// Track whether offset period has passed
	offsetPassed := false

	// Counts periodic ticks that actually ran a check-in, so every
	// forcedFullReportInterval-th one can force a full report.
	var tickCount uint64

	// Track current interval for offset recalculation on updates
	currentInterval := intervalMinutes

	// Create a stop channel that never closes if none provided (for Unix systems)
	effectiveStopCh := stopCh
	if effectiveStopCh == nil {
		effectiveStopCh = make(chan struct{}) // never closed
	}
	startVulnScheduler(effectiveStopCh, apiID)

	for {
		select {
		case <-effectiveStopCh:
			// Shutdown requested
			logger.Info("Shutdown signal received, stopping service...")
			return nil
		case <-offsetTimer.C:
			// Offset period completed, start consuming from ticker normally
			offsetPassed = true
			logger.Debug("Offset period completed, periodic reports will now start")
		case <-ticker.C:
			// Only process ticker events after offset has passed.
			//
			// Periodic ticks use hash-gated check-in: the agent ships
			// per-section content hashes + volatile metrics on /hosts/ping,
			// then sends a partial /hosts/update only for sections the
			// server reports stale. In steady state this collapses each
			// hourly cycle from ~2 MB to ~1 KB.
			//
			// Every forcedFullReportInterval ticks the agent sends a full
			// report regardless of the hash compare, so a desynchronised
			// hash cannot leave a host silently stale indefinitely.
			if offsetPassed {
				tickCount++
				if err := runCheckIn(ctx, shouldForceFullReport(tickCount)); err != nil {
					warnUnlessStopping(err, "periodic check-in failed")
				}
			}
		case m := <-messages:
			switch m.kind {
			case "settings_update":
				if m.interval > 0 && m.interval != currentInterval {
					// Save new interval to config.yml
					if err := cfgManager.SetUpdateInterval(m.interval); err != nil {
						logger.WithError(err).Warn("Failed to save interval to config.yml")
					} else {
						logger.WithField("interval", m.interval).Info("Saved new interval to config.yml")
					}

					// Recalculate offset for new interval and save to config.yml
					newOffset := utils.CalculateReportOffset(apiID, m.interval)
					newOffsetSeconds := int(newOffset.Seconds())
					if err := cfgManager.SetReportOffset(newOffsetSeconds); err != nil {
						logger.WithError(err).Warn("Failed to save offset to config.yml")
					}

					logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
						"old_interval":       currentInterval,
						"new_interval":       m.interval,
						"new_offset_seconds": newOffset.Seconds(),
					})).Info("Recalculated and saved offset for new interval")

					// Stop old ticker
					ticker.Stop()

					// Create new ticker with updated interval
					ticker = time.NewTicker(time.Duration(m.interval) * time.Minute)
					currentInterval = m.interval

					// Reset offset timer for new interval
					offsetTimer.Stop()
					offsetTimer = time.NewTimer(newOffset)
					offsetPassed = false // Reset flag for new interval

					logger.WithField("new_interval", m.interval).Info("interval updated, no report sent")
				}
				if m.complianceScanInterval > 0 && compScheduler != nil {
					if err := cfgManager.SetComplianceScanInterval(m.complianceScanInterval); err != nil {
						logger.WithError(err).Warn("Failed to save compliance scan interval to config.yml")
					} else {
						compScheduler.Reset(m.complianceScanInterval)
						logger.WithField("compliance_scan_interval", m.complianceScanInterval).Info("Compliance scan interval updated")
					}
				}
				if m.packageCacheRefreshMode != "" {
					if err := cfgManager.SetPackageCacheRefresh(m.packageCacheRefreshMode, m.packageCacheRefreshMaxAge); err != nil {
						logger.WithError(err).Warn("Failed to save package cache refresh settings to config.yml")
					} else {
						logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
							"mode":    m.packageCacheRefreshMode,
							"max_age": m.packageCacheRefreshMaxAge,
						})).Info("Package cache refresh settings updated")
					}
				}
				applyAptDisableRetries(m.aptDisableRetries)
			case "report_now":
				if err := sendReport(false); err != nil {
					warnUnlessStopping(err, "report_now failed")
				}
			case "update_agent":
				if _, err := updateAgentUnlessPatching(); errors.Is(err, errUpdateSkipped) {
					logger.WithField("reason", err.Error()).Info("update_agent: update not applied")
				} else if err != nil {
					logger.WithError(err).Warn("update_agent failed; the agent keeps running its current version")
				}
			case "refresh_integration_status":
				logger.Info("Refreshing integration status on server request...")
				go reportIntegrationStatus(ctx)
			case "docker_inventory_refresh":
				logger.Info("Refreshing Docker inventory on server request...")
				go refreshDockerInventory(ctx)
			case "vuln_scan":
				logger.Info("Running vulnerability inventory scan on server request...")
				go runVulnScan("server request", false)
			case "docker_image_check":
				logger.Info("Running Docker image update check on server request...")
				go triggerDockerImageCheck(ctx)
			case "run_patch":
				endPatchRun, ok := beginPatchRun()
				if !ok {
					go rejectPatchRun(m.patchRunID, msgAgentUpdating)
					break
				}
				go func(msg wsMsg) {
					defer endPatchRun()
					var err error
					switch runtime.GOOS {
					case "windows":
						err = runPatchWindows(msg.patchRunID, msg.windowsPatch, msg.patchParseError)
					case "darwin":
						err = runPatchMacOS(msg.patchRunID, msg.patchType, msg.packageNames, msg.dryRun, msg.macosScope)
					default:
						err = runPatch(msg.patchRunID, msg.patchType, msg.packageNames, msg.dryRun, msg.runOptions, msg.packageVersions)
					}
					switch {
					case errors.Is(err, errPatchRunStopped):
						logger.Info("Patch run stopped by user")
					case err != nil:
						logger.WithField("error", logutil.Sanitize(err.Error())).Warn("run_patch failed")
					default:
						logger.Info("run_patch completed successfully")
					}
				}(m)
			case "compliance_scan":
				logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
					"profile_type":       m.profileType,
					"profile_id":         m.profileID,
					"enable_remediation": m.enableRemediation,
				})).Info("Running on-demand compliance scan...")
				scanCtx, scanCancel := context.WithCancel(context.Background())
				queued := &queuedComplianceScan{cancel: scanCancel}
				complianceScanCancelMu.Lock()
				complianceScanQueued[queued] = struct{}{}
				complianceScanCancelMu.Unlock()
				go func(msg wsMsg, ctx context.Context, cancel context.CancelFunc) {
					complianceScanCancelMu.Lock()
					if complianceScanSource == "scheduled" && complianceScanCancel != nil {
						complianceScanCancel()
						logger.Info("Cancelled running scheduled scan to run on-demand scan")
					}
					complianceScanCancelMu.Unlock()

					for i := 0; i < 10; i++ {
						if complianceScanRunning.CompareAndSwap(false, true) {
							break
						}
						select {
						case <-ctx.Done():
							complianceScanCancelMu.Lock()
							delete(complianceScanQueued, queued)
							complianceScanCancelMu.Unlock()
							logger.Info("Compliance scan was cancelled before it started")
							return
						case <-time.After(500 * time.Millisecond):
						}
					}
					if !complianceScanRunning.Load() {
						complianceScanRunning.Store(true)
					}

					complianceScanCancelMu.Lock()
					complianceScanSource = "on-demand"
					complianceScanCancelMu.Unlock()

					defer func() {
						complianceScanCancelMu.Lock()
						complianceScanSource = ""
						complianceScanCancelMu.Unlock()
						complianceScanRunning.Store(false)
					}()

					defer cancel()
					complianceScanCancelMu.Lock()
					delete(complianceScanQueued, queued)
					if ctx.Err() != nil {
						complianceScanCancelMu.Unlock()
						logger.Info("Compliance scan was cancelled before it started")
						return
					}
					complianceScanCancel = cancel
					complianceScanCancelMu.Unlock()
					defer func() {
						complianceScanCancelMu.Lock()
						complianceScanCancel = nil
						complianceScanCancelMu.Unlock()
					}()
					options := &models.ComplianceScanOptions{
						ProfileID:            msg.profileID,
						EnableRemediation:    msg.enableRemediation,
						FetchRemoteResources: msg.fetchRemoteResources,
						OpenSCAPEnabled:      msg.openscapEnabled,
						DockerBenchEnabled:   msg.dockerBenchEnabled,
					}
					if err := runComplianceScanWithOptions(ctx, options); err != nil {
						if errors.Is(err, context.Canceled) {
							logger.Info("Compliance scan was cancelled")
						} else {
							logger.WithError(err).Warn("compliance_scan failed")
						}
					} else {
						if msg.enableRemediation {
							logger.Info("On-demand compliance scan with remediation completed successfully")
						} else {
							logger.Info("On-demand compliance scan completed successfully")
						}
					}
				}(m, scanCtx, scanCancel)
			case "compliance_scan_cancel":
				complianceScanCancelMu.Lock()
				cancelFn := complianceScanCancel
				complianceScanCancel = nil
				for q := range complianceScanQueued {
					q.cancel()
					delete(complianceScanQueued, q)
					if cancelFn == nil {
						cancelFn = func() {}
					}
				}
				complianceScanCancelMu.Unlock()
				if cancelFn != nil {
					cancelFn()
					logger.Info("Compliance scan cancel requested and sent to running scan")
				} else {
					logger.Debug("Compliance scan cancel requested but no scan is running")
				}
			case "reboot_host":
				if ctx, ok := registerReboot(m.rebootID); ok {
					go handleRebootHost(ctx, m.rebootID, m.rebootDelaySeconds)
				}
			case "reboot_cancel":
				handleRebootCancel(m.rebootID)
			case "patch_run_stop":
				if v, ok := patchRunCancels.Load(m.patchRunID); ok {
					if cancelFn, ok := v.(context.CancelFunc); ok && cancelFn != nil {
						patchRunStopped.Store(m.patchRunID, true)
						cancelFn()
						logger.WithField("patch_run_id", logutil.Sanitize(m.patchRunID)).Info("Patch run stop honored; interrupt sent")
					}
				} else {
					logger.WithField("patch_run_id", logutil.Sanitize(m.patchRunID)).Debug("Patch run stop requested but no matching run is active")
				}
			case "upgrade_ssg":
				targetVersion := m.version
				logger.WithField("target_version", targetVersion).Info("Upgrading SSG content packages...")
				go func() {
					if err := upgradeSSGContent(targetVersion); err != nil {
						logger.WithError(err).Warn("upgrade_ssg failed")
					} else {
						logger.Info("SSG content packages upgraded successfully")
					}
				}()
			case "install_scanner":
				if !startInstallScanner(m.jobID) {
					logger.Info("Install scanner already running; it will report its outcome")
					break
				}
				logger.Info("Install scanner requested (OpenSCAP + SSG)...")
				go func() {
					defer finishInstallScanner()
					if err := runInstallScanner(); errors.Is(err, errComplianceDisabled) {
						logger.Info("Install scanner refused: compliance is disabled in config.yml")
					} else if err != nil {
						logger.WithError(err).Warn("install_scanner failed")
					} else {
						logger.Info("Install scanner completed successfully")
					}
				}()
			case "remediate_rule":
				logger.WithField("rule_id", logutil.Sanitize(m.ruleID)).Info("Remediating single rule...")
				go func(ruleID, profileID string) {
					if err := remediateSingleRule(ruleID, profileID); err != nil {
						logger.WithError(err).WithField("rule_id", logutil.Sanitize(ruleID)).Warn("remediate_rule failed")
					} else {
						logger.WithField("rule_id", logutil.Sanitize(ruleID)).Info("Single rule remediation completed")
					}
				}(m.ruleID, m.profileID)
			case "docker_image_scan":
				logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
					"image_name":      m.imageName,
					"container_name":  m.containerName,
					"scan_all_images": m.scanAllImages,
				})).Info("Running Docker image CVE scan...")
				go func(msg wsMsg) {
					if err := runDockerImageScan(msg.imageName, msg.containerName, msg.scanAllImages); err != nil {
						logger.WithError(err).Warn("docker_image_scan failed")
					} else {
						logger.Info("Docker image CVE scan completed successfully")
					}
				}(m)
			case "apply_config":
				if err := applyConfig(m.applyConfig); err != nil {
					logger.WithError(err).Warn("apply_config failed")
				} else {
					logger.Info("apply_config completed, service will restart")
				}
			case "ssh_proxy":
				logger.WithField("session_id", logutil.Sanitize(m.sshProxySessionID)).Info("Handling SSH proxy connection request")
				globalWsConnMu.RLock()
				wsConn := globalWsConn
				globalWsConnMu.RUnlock()
				if wsConn != nil {
					go handleSSHProxy(m, wsConn)
				}
			case "ssh_proxy_input":
				globalWsConnMu.RLock()
				wsConn := globalWsConn
				globalWsConnMu.RUnlock()
				if wsConn != nil {
					handleSSHProxyInput(m, wsConn)
				}
			case "ssh_proxy_resize":
				globalWsConnMu.RLock()
				wsConn := globalWsConn
				globalWsConnMu.RUnlock()
				if wsConn != nil {
					handleSSHProxyResize(m, wsConn)
				}
			case "ssh_proxy_disconnect":
				globalWsConnMu.RLock()
				wsConn := globalWsConn
				globalWsConnMu.RUnlock()
				if wsConn != nil {
					handleSSHProxyDisconnect(m, wsConn)
				}
			case "rdp_proxy":
				logger.WithField("session_id", logutil.Sanitize(m.rdpProxySessionID)).Info("Handling RDP proxy connection request")
				globalWsConnMu.RLock()
				wsConn := globalWsConn
				globalWsConnMu.RUnlock()
				if wsConn != nil {
					handleRDPProxy(m, wsConn)
				}
			case "rdp_proxy_input":
				globalWsConnMu.RLock()
				wsConn := globalWsConn
				globalWsConnMu.RUnlock()
				if wsConn != nil {
					handleRDPProxyInput(m, wsConn)
				}
			case "rdp_proxy_disconnect":
				globalWsConnMu.RLock()
				wsConn := globalWsConn
				globalWsConnMu.RUnlock()
				if wsConn != nil {
					handleRDPProxyDisconnect(m, wsConn)
				}
			}
		}
	}
}

// ssgClientAdapter adapts the agent HTTP client to the SSGContentDownloader interface.
type ssgClientAdapter struct {
	c          *client.Client
	signatures map[string]string
	force      bool
}

func (a *ssgClientAdapter) ForceSSGInstall() bool {
	return a.force
}

func (a *ssgClientAdapter) GetSSGVersion(ctx context.Context) (string, []string, error) {
	resp, err := a.c.GetSSGVersion(ctx)
	if err != nil {
		return "", nil, err
	}
	a.signatures = resp.Signatures
	return resp.Version, resp.Files, nil
}

func (a *ssgClientAdapter) SSGSignature(filename string) string {
	return a.signatures[filename]
}

func (a *ssgClientAdapter) DownloadSSGContent(ctx context.Context, filename, destPath string) error {
	return a.c.DownloadSSGContent(ctx, filename, destPath)
}

// upgradeSSGContent upgrades the SCAP Security Guide content from the PatchMon
// server, which is the agent's only source for it. SSG content is baked into
// the server image at build time; the agent never fetches it from the internet.
// A server with no content is reported as a failure rather than worked around,
// so the operator sees it in the UI instead of the fleet silently drifting.
func upgradeSSGContent(targetVersion string) error {
	return upgradeSSGContentWith(targetVersion, false)
}

func upgradeSSGContentWith(targetVersion string, force bool) error {
	if runtime.GOOS == "darwin" {
		logger.Info("SSG content is not used on macOS; ignoring upgrade_ssg")
		return nil
	}
	httpClient := client.New(cfgManager, logger)
	complianceInteg := compliance.New(logger)

	downloader := &ssgClientAdapter{c: httpClient, force: force}
	if err := complianceInteg.UpgradeSSGContentFromServer(downloader, targetVersion); err != nil {
		logger.WithError(err).Warn("SSG content upgrade from the PatchMon server failed")
		sendComplianceSetupStatus(httpClient, "failed", fmt.Sprintf("SSG content upgrade failed: %v", err))
		return fmt.Errorf("server upgrade: %w", err)
	}

	logger.Info("Sending updated compliance status to backend...")
	sendComplianceSetupStatus(httpClient, "ready", "SSG content upgraded successfully")

	return nil
}

// sendComplianceSetupStatus reports the outcome of a compliance setup step
// along with current scanner details.
func sendComplianceSetupStatus(httpClient *client.Client, status, message string) {
	ctx := context.Background()

	openscapScanner := compliance.NewOpenSCAPScanner(logger)
	scannerDetails := openscapScanner.GetScannerDetails()

	// Check if Docker integration is enabled for Docker Bench and oscap-docker info
	if cfgManager.IsIntegrationEnabled("docker") {
		dockerBenchScanner := compliance.NewDockerBenchScanner(logger)
		scannerDetails.DockerBenchAvailable = dockerBenchScanner.IsAvailable()

		oscapDockerScanner := compliance.NewOscapDockerScanner(logger)
		scannerDetails.OscapDockerAvailable = oscapDockerScanner.IsAvailable()
	}

	if err := httpClient.SendIntegrationSetupStatus(ctx, &models.IntegrationSetupStatus{
		Integration: "compliance",
		Enabled:     cfgManager.IsIntegrationEnabled("compliance"),
		Status:      status,
		Message:     message,
		ScannerInfo: scannerDetails,
	}); err != nil {
		// Don't fail the upgrade just because status update failed
		logger.WithError(err).Warn("Failed to send updated compliance status")
		return
	}

	logger.Info("Updated compliance status sent to backend")
}

var (
	installScannerMu      sync.Mutex
	installScannerRunning bool
	installScannerResend  bool
	installScannerJobID   string
	lastInstallOutcome    atomic.Pointer[models.IntegrationSetupStatus]
)

// startInstallScanner claims the single install slot; a request that loses hands
// the running install its job, and asks for the outcome to be re-reported to it.
func startInstallScanner(jobID string) bool {
	installScannerMu.Lock()
	defer installScannerMu.Unlock()
	installScannerJobID = jobID
	if installScannerRunning {
		installScannerResend = true
		return false
	}
	installScannerRunning = true
	lastInstallOutcome.Store(nil)
	return true
}

// finishInstallScanner holds the slot until every requested re-report is sent, so
// a stale outcome can never land after a newer install has started.
func finishInstallScanner() {
	for {
		installScannerMu.Lock()
		if !installScannerResend {
			installScannerRunning = false
			installScannerMu.Unlock()
			return
		}
		installScannerResend = false
		installScannerMu.Unlock()

		last := lastInstallOutcome.Load()
		if last == nil {
			continue
		}
		resend := *last
		resend.InstallJobID = currentInstallJobID()
		payload := &resend
		httpClient := client.New(cfgManager, logger)
		send := func() error { return httpClient.SendIntegrationSetupStatus(context.Background(), payload) }
		if err := retrySend(installStatusSendAttempts, installStatusRetryDelay, send); err != nil {
			logger.WithError(err).Warn("Failed to re-report install status to server")
		}
	}
}

func currentInstallJobID() string {
	installScannerMu.Lock()
	defer installScannerMu.Unlock()
	return installScannerJobID
}

const (
	installStatusSendAttempts = 3
	installStatusRetryDelay   = 2 * time.Second
)

// retrySend retries send with doubling delays; the server's install job waits
// for the final status, so losing it records a successful install as failed.
func retrySend(attempts int, delay time.Duration, send func() error) error {
	var err error
	for i := range attempts {
		if err = send(); err == nil {
			return nil
		}
		if i < attempts-1 {
			time.Sleep(delay << i)
		}
	}
	return err
}

var errComplianceDisabled = errors.New("compliance integration is disabled")

const installRefusedMessage = "Compliance is disabled on this host; scanner install skipped"

// runInstallScanner installs OpenSCAP and SSG content (apt/dnf install, update SSG) and reports status via HTTP
// Sends granular install events so the frontend can display real-time progress.
func runInstallScanner() error {
	if runtime.GOOS == "darwin" {
		return runInstallMSCP()
	}
	httpClient := client.New(cfgManager, logger)
	ctx := context.Background()
	enabled := cfgManager.IsIntegrationEnabled("compliance")

	events := make([]models.InstallEvent, 0, 8)

	addEvent := func(step, status, message string) {
		events = append(events, models.InstallEvent{
			Step:      step,
			Status:    status,
			Message:   message,
			Timestamp: time.Now().UTC().Format(time.RFC3339),
		})
	}

	sendStatus := func(overallStatus, message string, scannerInfo *models.ComplianceScannerDetails) {
		payload := &models.IntegrationSetupStatus{
			Integration:   "compliance",
			Enabled:       enabled,
			Status:        overallStatus,
			Message:       message,
			InstallEvents: events,
			ScannerInfo:   scannerInfo,
		}
		send := func() error {
			payload.InstallJobID = currentInstallJobID()
			return httpClient.SendIntegrationSetupStatus(ctx, payload)
		}
		if overallStatus == "installing" {
			_ = send()
			return
		}
		final := *payload
		final.InstallEvents = slices.Clone(events)
		lastInstallOutcome.Store(&final)
		if err := retrySend(installStatusSendAttempts, installStatusRetryDelay, send); err != nil {
			logger.WithError(err).Warn("Failed to report final install status to server")
		}
	}

	if !enabled {
		addEvent("complete", "failed", installRefusedMessage)
		sendStatus("disabled", installRefusedMessage, nil)
		return errComplianceDisabled
	}

	// Step 1: Detect OS
	addEvent("detect_os", "in_progress", "Detecting operating system...")
	sendStatus("installing", "Detecting operating system...", nil)

	openscapScanner := compliance.NewOpenSCAPScanner(logger)
	osInfo := openscapScanner.GetOSInfo()
	osDesc := fmt.Sprintf("%s %s (%s)", osInfo.Name, osInfo.Version, osInfo.Family)
	if osInfo.Name == "" {
		osDesc = "unknown OS"
	}

	// Mark detect_os done
	events[len(events)-1] = models.InstallEvent{
		Step:      "detect_os",
		Status:    "done",
		Message:   fmt.Sprintf("Detected %s", osDesc),
		Timestamp: events[len(events)-1].Timestamp,
	}

	// Step 2: Install OpenSCAP packages
	addEvent("install_openscap", "in_progress", "Installing OpenSCAP packages...")
	sendStatus("installing", "Installing OpenSCAP packages...", nil)

	if err := openscapScanner.EnsureInstalled(); err != nil {
		// Missing content is not a reason to stop. Step 3b below downloads the
		// datastream for this OS from the server, which is the only place
		// Ubuntu 24.04 content comes from: the archive's ssg-debderived ships
		// 16.04 through 22.04 and nothing newer, and apt reports success for it
		// whenever dpkg already has it registered even if the files are absent.
		// Aborting here skipped the one step that fixes the reported problem.
		if !errors.Is(err, compliance.ErrContentMissing) {
			logger.WithError(err).Warn("EnsureInstalled failed")
			events[len(events)-1] = models.InstallEvent{
				Step:      "install_openscap",
				Status:    "failed",
				Message:   fmt.Sprintf("OpenSCAP installation failed: %s", err.Error()),
				Timestamp: events[len(events)-1].Timestamp,
			}
			addEvent("complete", "failed", "Installation failed")
			sendStatus("error", err.Error(), openscapScanner.GetScannerDetails())
			return err
		}
		logger.WithError(err).Info("No SCAP content from packages; continuing to server sync")
		events[len(events)-1] = models.InstallEvent{
			Step:      "install_openscap",
			Status:    "done",
			Message:   "OpenSCAP installed. No usable content from packages, syncing from server",
			Timestamp: events[len(events)-1].Timestamp,
		}
	} else {
		events[len(events)-1] = models.InstallEvent{
			Step:      "install_openscap",
			Status:    "done",
			Message:   "OpenSCAP packages installed successfully",
			Timestamp: events[len(events)-1].Timestamp,
		}
	}

	// Step 3: Verify installation and SSG content
	addEvent("verify_openscap", "in_progress", "Verifying OpenSCAP installation and SSG content...")
	sendStatus("installing", "Verifying OpenSCAP installation...", nil)

	scannerDetails := openscapScanner.GetScannerDetails()
	verifyMsg := "OpenSCAP verified"
	if scannerDetails.OpenSCAPVersion != "" {
		verifyMsg = fmt.Sprintf("OpenSCAP %s verified", scannerDetails.OpenSCAPVersion)
	}
	if scannerDetails.ContentPackage != "" {
		verifyMsg += fmt.Sprintf(", SSG content: %s", scannerDetails.ContentPackage)
	}
	events[len(events)-1] = models.InstallEvent{
		Step:      "verify_openscap",
		Status:    "done",
		Message:   verifyMsg,
		Timestamp: events[len(events)-1].Timestamp,
	}

	// Step 3b: Sync SSG content from PatchMon server (server is single source of truth).
	// This ensures the agent has the same SSG version the server was built with,
	// regardless of what the OS package manager provided.
	//
	// Runs unconditionally, and must stay that way. It is tempting to gate it on
	// ErrContentMissing above, but that error only fires when there is no content
	// file at all. A host with the *wrong* content, Debian 13 carrying only
	// ssg-debian11-ds.xml, returns nil from EnsureInstalled and would silently
	// skip the one step that replaces it.
	addEvent("sync_ssg", "in_progress", "Syncing SSG content from PatchMon server...")
	sendStatus("installing", "Syncing SSG content from server...", nil)

	downloader := &ssgClientAdapter{c: httpClient}
	if err := openscapScanner.UpgradeSSGContentFromServer(downloader, ""); err != nil {
		logger.WithError(err).Warn("Server-based SSG sync failed (package manager version will be used)")
		events[len(events)-1] = models.InstallEvent{
			Step:      "sync_ssg",
			Status:    "skipped",
			Message:   fmt.Sprintf("Server SSG sync skipped: %s", err.Error()),
			Timestamp: events[len(events)-1].Timestamp,
		}
	} else {
		// Re-read scanner details after server sync
		scannerDetails = openscapScanner.GetScannerDetails()
		syncMsg := "SSG content synced from server"
		if scannerDetails.SSGVersion != "" {
			syncMsg = fmt.Sprintf("SSG content synced from server (v%s)", scannerDetails.SSGVersion)
		}
		events[len(events)-1] = models.InstallEvent{
			Step:      "sync_ssg",
			Status:    "done",
			Message:   syncMsg,
			Timestamp: events[len(events)-1].Timestamp,
		}
	}

	// The server sync is the last chance to obtain content, so this is where a
	// content-only failure becomes terminal. Reporting success with no
	// datastream would leave the host claiming a working scanner that cannot
	// scan anything.
	if !openscapScanner.IsAvailable() {
		err := fmt.Errorf("no SCAP content available for %s %s after package install and server sync",
			openscapScanner.GetOSInfo().Name, openscapScanner.GetOSInfo().Version)
		logger.WithError(err).Warn("Scanner install finished without usable content")
		addEvent("complete", "failed", err.Error())
		sendStatus("error", err.Error(), openscapScanner.GetScannerDetails())
		return err
	}

	// Step 4: Docker Bench (if docker enabled)
	dockerIntegrationEnabled := cfgManager.IsIntegrationEnabled("docker")
	if dockerIntegrationEnabled {
		addEvent("docker_bench", "in_progress", "Pre-pulling Docker Bench image...")
		sendStatus("installing", "Pre-pulling Docker Bench image...", nil)

		dockerBenchScanner := compliance.NewDockerBenchScanner(logger)
		if dockerBenchScanner.IsAvailable() {
			if err := dockerBenchScanner.EnsureInstalled(); err != nil {
				logger.WithError(err).Warn("Failed to pre-pull Docker Bench image")
				events[len(events)-1] = models.InstallEvent{
					Step:      "docker_bench",
					Status:    "failed",
					Message:   fmt.Sprintf("Docker Bench image pull failed: %s", err.Error()),
					Timestamp: events[len(events)-1].Timestamp,
				}
			} else {
				scannerDetails.DockerBenchAvailable = true
				events[len(events)-1] = models.InstallEvent{
					Step:      "docker_bench",
					Status:    "done",
					Message:   "Docker Bench image pulled successfully",
					Timestamp: events[len(events)-1].Timestamp,
				}
			}
		} else {
			events[len(events)-1] = models.InstallEvent{
				Step:      "docker_bench",
				Status:    "skipped",
				Message:   "Docker not available on this host",
				Timestamp: events[len(events)-1].Timestamp,
			}
		}

		oscapDockerScanner := compliance.NewOscapDockerScanner(logger)
		scannerDetails.OscapDockerAvailable = oscapDockerScanner.IsAvailable()
	} else {
		addEvent("docker_bench", "skipped", "Docker integration not enabled, skipping Docker Bench setup")
	}

	// Step 5: Complete
	addEvent("complete", "done", "Installation complete - scanner is ready")
	sendStatus("ready", "OpenSCAP and SSG content installed and ready", scannerDetails)

	return nil
}

// remediateSingleRule remediates a single failed compliance rule
func remediateSingleRule(ruleID, profileID string) error {
	if ruleID == "" {
		return fmt.Errorf("rule ID is required")
	}

	logger.WithField("rule_id", logutil.Sanitize(ruleID)).Info("Starting single rule remediation")

	// Create compliance integration to run remediation
	complianceInteg := compliance.New(logger)
	if !complianceInteg.IsAvailable() {
		return fmt.Errorf("compliance scanning not available on this system")
	}

	if profileID == "" {
		profileID = "level1_server"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	options := &models.ComplianceScanOptions{
		ProfileID:         profileID,
		RuleID:            ruleID,
		EnableRemediation: true,
	}

	logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
		"profile_id": options.ProfileID,
		"rule_id":    options.RuleID,
	})).Info("Running single rule remediation with oscap")

	_, err := complianceInteg.CollectWithOptions(ctx, options)
	if err != nil {
		return fmt.Errorf("remediation failed: %w", err)
	}

	logger.WithField("rule_id", logutil.Sanitize(ruleID)).Info("Single rule remediation completed successfully")
	return nil
}

// reportIntegrationStatus reports the current status of all enabled integrations
// This ensures the server knows about integration states and scanner capabilities
// Called on startup and periodically based on server settings
func reportIntegrationStatus(ctx context.Context) {
	logger.Debug("Reporting integration status...")

	// Create HTTP client for API calls
	httpClient := client.New(cfgManager, logger)

	// Report compliance integration status if enabled
	if cfgManager.IsIntegrationEnabled("compliance") && runtime.GOOS == "darwin" {
		reportMSCPIntegrationStatus(ctx, httpClient)
	} else if cfgManager.IsIntegrationEnabled("compliance") {
		// Create scanners to check actual availability
		openscapScanner := compliance.NewOpenSCAPScanner(logger)
		dockerBenchScanner := compliance.NewDockerBenchScanner(logger)
		oscapDockerScanner := compliance.NewOscapDockerScanner(logger)

		// Get scanner details (includes OS info, profiles, etc.)
		scannerDetails := openscapScanner.GetScannerDetails()

		// Build components status map based on ACTUAL availability
		components := make(map[string]string)

		// Check OpenSCAP availability
		if openscapScanner.IsAvailable() {
			components["openscap"] = "ready"
		} else {
			components["openscap"] = "failed"
		}

		// Check Docker integration and related tools
		dockerIntegrationEnabled := cfgManager.IsIntegrationEnabled("docker")
		scannerDetails.DockerBenchAvailable = dockerBenchScanner.IsAvailable()

		if dockerIntegrationEnabled {
			if dockerBenchScanner.IsAvailable() {
				components["docker-bench"] = "ready"
				scannerDetails.AvailableProfiles = append(scannerDetails.AvailableProfiles, models.ScanProfileInfo{
					ID:          "docker-bench",
					Name:        "Docker Bench for Security",
					Description: "CIS Docker Benchmark security checks",
					Type:        "docker-bench",
				})
			} else {
				components["docker-bench"] = "failed"
			}

			// Check oscap-docker for container image CVE scanning
			scannerDetails.OscapDockerAvailable = oscapDockerScanner.IsAvailable()
			if oscapDockerScanner.IsAvailable() {
				components["oscap-docker"] = "ready"
				scannerDetails.AvailableProfiles = append(scannerDetails.AvailableProfiles, models.ScanProfileInfo{
					ID:          "docker-image-cve",
					Name:        "Docker Image CVE Scan",
					Description: "Scan Docker images for known CVEs using OpenSCAP",
					Type:        "oscap-docker",
					Category:    "docker",
				})
			} else {
				// Check if we're on Ubuntu/Debian where oscap-docker is not supported
				if _, err := exec.LookPath("apt-get"); err == nil {
					// Ubuntu/Debian - oscap-docker requires 'atomic' package which isn't available
					components["oscap-docker"] = "unavailable"
				} else {
					components["oscap-docker"] = "failed"
				}
			}
		} else {
			// Docker integration not enabled - mark as unavailable (not failed)
			components["docker-bench"] = "unavailable"
			components["oscap-docker"] = "unavailable"
		}

		// Determine overall status based on component statuses
		overallStatus := "ready"
		statusMessage := "Compliance tools ready"
		hasReady := false
		hasFailed := false

		for _, status := range components {
			if status == "ready" {
				hasReady = true
			}
			if status == "failed" {
				hasFailed = true
			}
		}

		if hasFailed && hasReady {
			overallStatus = "partial"
			statusMessage = "Some compliance tools failed to install"
		} else if hasFailed && !hasReady {
			overallStatus = "error"
			statusMessage = "All compliance tools failed to install"
		}

		if err := httpClient.SendIntegrationSetupStatus(ctx, &models.IntegrationSetupStatus{
			Integration: "compliance",
			Enabled:     true,
			Status:      overallStatus,
			Message:     statusMessage,
			Components:  components,
			ScannerInfo: scannerDetails,
		}); err != nil {
			logger.WithError(err).Warn("Failed to report compliance status on startup")
		} else {
			logger.WithField("status", overallStatus).Info("Compliance integration status reported")
		}
	}

	if cfgManager.IsIntegrationEnabled("docker") {
		if !useHelper() && docker.New(logger).IsAvailable() {
			noteDockerAccess(dockerAccessReady, "Docker monitoring ready")
		}
		forceDockerAccessReport()
		flushDockerAccess(ctx)
	}
}

// refreshDockerInventory collects and sends Docker inventory data on demand
// Called when the server requests a Docker data refresh
func refreshDockerInventory(ctx context.Context) {
	logger.Info("Starting Docker inventory refresh...")

	// Check if Docker integration is enabled
	if !cfgManager.IsIntegrationEnabled("docker") {
		logger.Warn("Docker integration is not enabled, skipping refresh")
		return
	}

	// Create Docker integration
	dockerInteg := docker.New(logger)
	if !dockerInteg.IsAvailable() {
		logger.Warn("Docker is not available on this system")
		return
	}

	// Collect Docker data with timeout
	collectCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	dockerData, err := dockerInteg.Collect(collectCtx)
	if err != nil {
		logger.WithError(err).Warn("Failed to collect Docker data")
		return
	}

	// Get system info for payload
	systemDetector := system.New(logger)
	hostname, _ := systemDetector.GetHostname()
	machineID := systemDetector.GetMachineID()

	// Extract Docker data from integration data
	data, ok := dockerData.Data.(*models.DockerData)
	if !ok {
		logger.Warn("Failed to extract Docker data from integration")
		return
	}

	// Create payload
	payload := &models.DockerPayload{
		DockerData:   *data,
		Hostname:     hostname,
		MachineID:    machineID,
		AgentVersion: pkgversion.Version,
	}

	logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
		"containers": len(data.Containers),
		"images":     len(data.Images),
		"volumes":    len(data.Volumes),
		"networks":   len(data.Networks),
	})).Info("Sending Docker inventory to server...")

	// Create HTTP client and send data
	httpClient := client.New(cfgManager, logger)
	sendCtx, sendCancel := context.WithTimeout(ctx, 30*time.Second)
	defer sendCancel()

	response, err := httpClient.SendDockerData(sendCtx, payload)
	if err != nil {
		logger.WithError(err).Warn("Failed to send Docker inventory")
		return
	}

	logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
		"containers": response.ContainersReceived,
		"images":     response.ImagesReceived,
		"volumes":    response.VolumesReceived,
		"networks":   response.NetworksReceived,
	})).Info("Docker inventory refresh completed successfully")
}

// startIntegrationMonitoring starts real-time monitoring for integrations that support it
func startIntegrationMonitoring(ctx context.Context, eventChan chan<- interface{}) {
	// Create integration manager
	integrationMgr := integrations.NewManager(logger)

	// Set enabled checker to respect config.yml settings
	integrationMgr.SetEnabledChecker(func(name string) bool {
		return cfgManager.IsIntegrationEnabled(name)
	})

	// Register integrations
	dockerInteg := docker.New(logger)
	integrationMgr.Register(dockerInteg)

	// Start monitoring for real-time integrations
	realtimeIntegrations := integrationMgr.GetRealtimeIntegrations()
	for _, integration := range realtimeIntegrations {
		logger.WithField("integration", integration.Name()).Info("Starting real-time monitoring")

		// Start monitoring in a goroutine
		go func(integ integrations.RealtimeIntegration) {
			if err := integ.StartMonitoring(ctx, eventChan); err != nil {
				logger.WithError(err).Warn("Failed to start integration monitoring")
			}
		}(integration)
	}
}

type wsMsg struct {
	kind                      string
	interval                  int
	complianceScanInterval    int
	packageCacheRefreshMode   string
	packageCacheRefreshMaxAge int
	aptDisableRetries         *bool
	version                   string
	profileType               string // For compliance_scan: openscap, docker-bench, all
	profileID                 string // For compliance_scan: specific XCCDF profile ID
	enableRemediation         bool   // For compliance_scan: enable auto-remediation
	fetchRemoteResources      bool   // For compliance_scan: fetch remote resources
	openscapEnabled           *bool  // For compliance_scan: per-host OpenSCAP scanner toggle
	dockerBenchEnabled        *bool  // For compliance_scan: per-host Docker Bench scanner toggle
	ruleID                    string // For remediate_rule: specific rule ID to remediate
	jobID                     string
	imageName                 string                 // For docker_image_scan: Docker image to scan
	containerName             string                 // For docker_image_scan: Docker container to scan
	scanAllImages             bool                   // For docker_image_scan: scan all images on system
	applyConfig               map[string]interface{} // For apply_config: full config to apply
	// SSH proxy fields
	sshProxySessionID  string // Unique session ID for SSH proxy
	sshProxyHost       string // SSH target host
	sshProxyPort       int    // SSH target port
	sshProxyUsername   string // SSH username
	sshProxyPassword   string // SSH password
	sshProxyPrivateKey string // SSH private key
	sshProxyPassphrase string // SSH private key passphrase
	sshProxyTerminal   string // Terminal type
	sshProxyCols       int    // Terminal columns
	sshProxyRows       int    // Terminal rows
	// run_patch fields
	patchRunID         string
	patchType          string
	packageNames       []string
	dryRun             bool
	windowsPatch       packages.WindowsPatchRequest
	macosScope         packages.MacOSPatchScope
	runOptions         *runOptions
	packageVersions    map[string]string
	patchParseError    string
	sshProxyData       string // SSH input data
	rebootID           string
	rebootDelaySeconds int
	// RDP proxy fields
	rdpProxySessionID string // Unique session ID for RDP proxy
	rdpProxyHost      string // RDP target host (default localhost)
	rdpProxyPort      int    // RDP target port (default 3389)
	rdpProxyData      string // RDP input data (base64)
}

// Input validation patterns for WebSocket message fields
// These prevent command injection by ensuring only safe characters are allowed
var (
	// Profile IDs: alphanumeric, underscores, dots, hyphens (e.g., xccdf_org.ssgproject.content_profile_level1_server)
	validProfileIDPattern = privileged.ProfileIDPattern
	// Rule IDs: same as profile IDs (e.g., xccdf_org.ssgproject.content_rule_audit_rules_...)
	validRuleIDPattern = privileged.RuleIDPattern
	// APT package names. The hyphen must stay escaped: unescaped between two
	// characters it becomes a RANGE and admits / \ ; : and more, which apt
	// would read as a path to a local .deb.
	validAptPackagePattern = privileged.PackageNamePattern
	// Docker image names: alphanumeric, slashes, colons, dots, hyphens, underscores (e.g., ubuntu:22.04, myregistry.io/app:v1)
	validDockerImagePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.\-/:@]*$`)
	// Docker container names: alphanumeric, underscores, hyphens (e.g., my-container, container_1)
	validDockerContainerPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_\-]*$`)
)

// validPatchPackageName keeps the apt pattern for every platform except macOS,
// whose Homebrew names and softwareupdate labels need a separate validator.
func validPatchPackageName(name string) bool {
	if runtime.GOOS == "darwin" {
		return packages.ValidMacOSPackageName(name)
	}
	return validAptPackagePattern.MatchString(name)
}

// validateProfileID validates a compliance profile ID to prevent command injection
func validateProfileID(profileID string) error {
	if profileID == "" {
		return nil // Empty is allowed - will use default
	}
	if len(profileID) > 256 {
		return fmt.Errorf("profile ID too long (max 256 chars)")
	}
	if !validProfileIDPattern.MatchString(profileID) {
		return fmt.Errorf("invalid profile ID: contains disallowed characters")
	}
	return nil
}

// validateRuleID validates a compliance rule ID to prevent command injection
func validateRuleID(ruleID string) error {
	if ruleID == "" {
		return fmt.Errorf("rule ID is required")
	}
	if len(ruleID) > 256 {
		return fmt.Errorf("rule ID too long (max 256 chars)")
	}
	if !validRuleIDPattern.MatchString(ruleID) {
		return fmt.Errorf("invalid rule ID: contains disallowed characters")
	}
	return nil
}

// validateDockerImageName validates a Docker image name to prevent command injection
func validateDockerImageName(imageName string) error {
	if imageName == "" {
		return nil // Empty is allowed when scanning all images
	}
	if len(imageName) > 512 {
		return fmt.Errorf("image name too long (max 512 chars)")
	}
	if !validDockerImagePattern.MatchString(imageName) {
		return fmt.Errorf("invalid Docker image name: contains disallowed characters")
	}
	return nil
}

// validateDockerContainerName validates a Docker container name to prevent command injection
func validateDockerContainerName(containerName string) error {
	if containerName == "" {
		return nil // Empty is allowed when scanning images
	}
	if len(containerName) > 256 {
		return fmt.Errorf("container name too long (max 256 chars)")
	}
	if !validDockerContainerPattern.MatchString(containerName) {
		return fmt.Errorf("invalid Docker container name: contains disallowed characters")
	}
	return nil
}

// ComplianceScanProgress represents a progress update during compliance scanning
type ComplianceScanProgress struct {
	Phase       string  `json:"phase"`        // started, evaluating, parsing, completed, failed
	ProfileName string  `json:"profile_name"` // Name of the profile being scanned
	Message     string  `json:"message"`      // Human-readable progress message
	Progress    float64 `json:"progress"`     // 0-100 percentage (approximate)
	Error       string  `json:"error,omitempty"`
}

// Global channel for compliance scan progress updates
var complianceProgressChan = make(chan ComplianceScanProgress, 10)

// Global WebSocket connection for SSH proxy (set in connectOnce)
var globalWsConn *websocket.Conn
var globalWsConnMu sync.RWMutex
var globalWsWriteMu sync.Mutex

var complianceScanRunning atomic.Bool
var complianceScanCancel context.CancelFunc

type queuedComplianceScan struct{ cancel context.CancelFunc }

// complianceScanQueued holds on-demand scans waiting for the running slot, so a cancel sent right after a trigger still reaches them.
var complianceScanQueued = map[*queuedComplianceScan]struct{}{}
var complianceScanCancelMu sync.Mutex
var complianceScanSource string

func writeWebSocketTextMessage(conn *websocket.Conn, payload []byte) error {
	globalWsWriteMu.Lock()
	defer globalWsWriteMu.Unlock()

	if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		logger.WithError(err).Debug("Failed to set WebSocket write deadline")
	}

	if err := conn.WriteMessage(websocket.TextMessage, payload); err != nil {
		return err
	}
	return nil
}

// patchRunCancels maps patchRunID -> context.CancelFunc for in-flight patch runs.
// Allows the server to request an interrupt via the "patch_run_stop" WS message.
var patchRunCancels sync.Map

// patchRunStopped records patchRunIDs that were explicitly stopped by the server so
// the runner can report stage="cancelled" instead of "failed" after the process exits.
var patchRunStopped sync.Map

var errPatchRunStopped = errors.New("patch run stopped by user")

type complianceScheduler struct {
	interval time.Duration
	stopCh   chan struct{}
	resetCh  chan time.Duration
}

func newComplianceScheduler(intervalMinutes int) *complianceScheduler {
	return &complianceScheduler{
		interval: time.Duration(intervalMinutes) * time.Minute,
		stopCh:   make(chan struct{}),
		resetCh:  make(chan time.Duration, 1),
	}
}

func (cs *complianceScheduler) Start() {
	go cs.loop()
}

func (cs *complianceScheduler) Stop() {
	close(cs.stopCh)
}

func (cs *complianceScheduler) Reset(intervalMinutes int) {
	newInterval := time.Duration(intervalMinutes) * time.Minute
	select {
	case cs.resetCh <- newInterval:
	default:
	}
}

func (cs *complianceScheduler) loop() {
	logger.WithField("compliance_scan_interval_minutes", int(cs.interval.Minutes())).Info("Compliance scheduler started")

	select {
	case <-time.After(30 * time.Second):
	case <-cs.stopCh:
		return
	}

	runScheduledComplianceScan()

	ticker := time.NewTicker(cs.interval)
	defer ticker.Stop()

	for {
		select {
		case <-cs.stopCh:
			logger.Info("Compliance scheduler stopped")
			return
		case newInterval := <-cs.resetCh:
			ticker.Stop()
			cs.interval = newInterval
			ticker = time.NewTicker(cs.interval)
			logger.WithField("compliance_scan_interval_minutes", int(cs.interval.Minutes())).Info("Compliance scan interval updated")
		case <-ticker.C:
			runScheduledComplianceScan()
		}
	}
}

const (
	wsPingPeriod = 30 * time.Second
	wsWriteWait  = 5 * time.Second
)

// Overridable so tests can exercise the timeout paths without real waits.
var (
	wsHandshakeTimeout = 45 * time.Second
	wsPongWait         = 90 * time.Second
	wsDispatchWait     = 5 * time.Second
)

// newWSDialer builds the dialer used for the agent WebSocket.
//
// The fields are copied from DefaultDialer rather than starting from a zero
// Dialer: gorilla only puts a deadline on the socket when HandshakeTimeout is
// non-zero, so a zero value leaves the TLS handshake and the read of the 101
// response completely unbounded. A peer that completes the TCP handshake and
// then stalls (a reverse proxy mid-restart, a backend with no healthy upstream)
// parks wsLoop forever with the socket ESTABLISHED and nothing logged. A nil
// Proxy would also ignore the HTTPS_PROXY the HTTP client honours.
func newWSDialer(skipSSLVerify bool) *websocket.Dialer {
	d := *websocket.DefaultDialer
	d.HandshakeTimeout = wsHandshakeTimeout
	if skipSSLVerify {
		// Operator-gated insecure TLS for lab/air-gapped deployments with
		// self-signed certs. This exposes the agent to man-in-the-middle
		// attacks on command delivery.
		d.TLSClientConfig = &tls.Config{
			InsecureSkipVerify: true,
		}
	}
	return &d
}

// wsControlWriter is the subset of *websocket.Conn that runWSPingLoop needs.
type wsControlWriter interface {
	WriteControl(messageType int, data []byte, deadline time.Time) error
	Close() error
}

// runWSPingLoop proves liveness to the server and, via the pong it elicits,
// is the only thing that re-arms the agent's read deadline.
//
// A failed WriteControl does not mean the socket is gone: gorilla returns a
// plain timeout when another writer still holds the write mutex at the
// deadline, which happens under a proxy burst or TCP backpressure. Returning on
// that error left a live connection with nothing pinging it and nothing
// watching it, so the connection has to be closed to hand over to wsLoop.
func runWSPingLoop(conn wsControlWriter, interval time.Duration, done <-chan struct{}) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(wsWriteWait)); err != nil {
				logger.WithError(err).Warn("WebSocket ping failed; closing connection to force reconnect")
				_ = conn.Close()
				return
			}
		}
	}
}

// configureWSDeadlines arms the read deadline and keeps it armed on any frame
// from the server, not only on pongs. Data proves the link just as well, and
// dropping a busy connection because a pong was late produces a redial the
// server then has to reconcile against the one it already holds.
func configureWSDeadlines(conn *websocket.Conn) {
	extend := func() error {
		return conn.SetReadDeadline(time.Now().Add(wsPongWait))
	}
	_ = extend()
	conn.SetPongHandler(func(string) error { return extend() })
	// Gorilla's default ping handler gives the pong reply a 1s write deadline
	// and discards a timeout without a word, so a busy agent goes silent and
	// the server's own pong wait expires on a healthy connection. Take longer
	// and say something. A timeout is contention on the write mutex rather
	// than a dead socket, so it is tolerated; anything else is returned, which
	// fails the read and hands over to wsLoop.
	conn.SetPingHandler(func(appData string) error {
		_ = extend()
		err := conn.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(wsWriteWait))
		if err == nil || errors.Is(err, websocket.ErrCloseSent) {
			return nil
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			logger.WithError(err).Warn("Failed to send WebSocket pong")
			return nil
		}
		return err
	})
}

// readWSMessage reads one frame and re-arms the read deadline, so that any
// traffic from the server counts as proof of life. See configureWSDeadlines.
func readWSMessage(conn *websocket.Conn) ([]byte, error) {
	_, data, err := conn.ReadMessage()
	if err != nil {
		return nil, err
	}
	_ = conn.SetReadDeadline(time.Now().Add(wsPongWait))
	return data, nil
}

func applyAptDisableRetries(v *bool) {
	if v == nil || *v == cfgManager.GetAptDisableRetries() {
		return
	}
	if err := cfgManager.SetAptDisableRetries(*v); err != nil {
		logger.WithError(err).Warn("Failed to save apt disable_retries to config.yml")
		return
	}
	logger.WithField("apt_disable_retries", *v).Info("Apt disable_retries updated")
}

// dispatchWSMessage hands a decoded message to the service loop.
//
// It must never block indefinitely. While the read loop is parked on this send
// it is not inside ReadMessage, and a Go read deadline only produces an error
// on an attempted read, so an unbounded send disables the connection watchdog
// for as long as the service loop is busy. The service loop runs check-ins and
// reports inline, and proxy input frames fill the buffer in milliseconds.
func dispatchWSMessage(out chan<- wsMsg, m wsMsg) {
	timer := time.NewTimer(wsDispatchWait)
	defer timer.Stop()
	select {
	case out <- m:
	case <-timer.C:
		logger.WithField("type", logutil.Sanitize(m.kind)).Warn("Service loop busy; dropping WebSocket message")
	}
}

func wsLoop(out chan<- wsMsg) {
	backoff := time.Second
	for {
		// connectOnce resets backoff to 1s on successful dial so a long-lived
		// agent that drops its WS (e.g. Windows bouncing TermService/firewall
		// when RDP settings change) reconnects fast instead of waiting out the
		// escalated backoff from its prior drops.
		connected, err := connectOnce(out, &backoff)
		if err != nil {
			logger.WithError(err).Warn("ws disconnected; retrying")
		}
		sleepFor := backoff
		if !connected && backoff < 30*time.Second {
			backoff *= 2
		}
		time.Sleep(sleepFor)
	}
}

func connectOnce(out chan<- wsMsg, backoff *time.Duration) (connected bool, err error) {
	server := cfgManager.GetConfig().PatchmonServer
	if server == "" {
		return false, nil
	}
	apiID := cfgManager.GetCredentials().APIID
	apiKey := cfgManager.GetCredentials().APIKey

	// Convert http(s) -> ws(s)
	wsURL := server
	if strings.HasPrefix(wsURL, "https://") {
		wsURL = "wss://" + strings.TrimPrefix(wsURL, "https://")
	} else if strings.HasPrefix(wsURL, "http://") {
		wsURL = "ws://" + strings.TrimPrefix(wsURL, "http://")
	} else if strings.HasPrefix(wsURL, "wss://") || strings.HasPrefix(wsURL, "ws://") {
		// Already a WebSocket URL, use as-is - no conversion needed
		_ = wsURL // URL is already in correct format, no action needed
	} else {
		// No protocol prefix - assume HTTPS and use WSS
		logger.WithField("server", logutil.Sanitize(server)).Warn("Server URL missing protocol prefix, assuming HTTPS")
		wsURL = "wss://" + wsURL
	}
	if strings.HasSuffix(wsURL, "/") {
		wsURL = strings.TrimRight(wsURL, "/")
	}
	wsURL = wsURL + "/api/" + cfgManager.GetConfig().APIVersion + "/agents/ws"
	header := http.Header{}
	header.Set("X-API-ID", apiID)
	header.Set("X-API-KEY", apiKey)
	caps := []string{capabilityPatchRunOptions, capabilityPinnedVersions}
	if runtime.GOOS == "darwin" {
		caps = append(caps, capabilityMacOSConfirmedUpdates)
	}
	vulnAnnounced := vulnCapable()
	if vulnAnnounced {
		caps = append(caps, "vuln-inventory")
	}
	header.Set("X-Agent-Capabilities", strings.Join(caps, ","))

	skipSSLVerify := cfgManager.GetConfig().SkipSSLVerify || client.IsSkipSSLVerifyEnvSet()
	if skipSSLVerify {
		logger.Warn("TLS verification disabled for WebSocket")
	}
	dialer := newWSDialer(skipSSLVerify)

	conn, _, err := dialer.Dial(wsURL, header)
	if err != nil {
		return false, err
	}
	// Reset reconnect backoff now that the session is live. Without this, a
	// long-lived agent that has escalated backoff from earlier drops would wait
	// the full capped interval on the next disconnect even though the link
	// recovered immediately.
	connected = true
	*backoff = time.Second

	// Create a done channel to signal goroutines to stop when connection closes
	done := make(chan struct{})
	defer func() {
		close(done) // Signal all goroutines to stop
		if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			logger.WithError(err).Warn("Failed to close WebSocket connection")
		}
	}()

	go runWSPingLoop(conn, wsPingPeriod, done)
	if vulnSupported() {
		go watchVulnCapability(vulnAnnounced, time.Minute, vulnCapable, func() { _ = conn.Close() }, done)
	}

	configureWSDeadlines(conn)

	// SECURITY: Limit WebSocket message size to prevent DoS attacks (64KB max)
	conn.SetReadLimit(64 * 1024)

	logger.WithField("url", logutil.Sanitize(wsURL)).Info("WebSocket connected")

	// Store connection globally for SSH proxy handlers
	globalWsConnMu.Lock()
	globalWsConn = conn
	globalWsConnMu.Unlock()
	statusSetConnected(true)
	defer func() {
		globalWsConnMu.Lock()
		globalWsConn = nil
		globalWsConnMu.Unlock()
		closeRDPProxySessionsForConn(conn)
		statusSetConnected(false)
	}()

	// Create a goroutine to send compliance scan progress updates through WebSocket
	go func() {
		// OPTIMIZATION: Add a ticker to prevent goroutine buildup
		ticker := time.NewTicker(1 * time.Minute)
		defer ticker.Stop()

		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				// Periodic health check
				continue
			case progress, ok := <-complianceProgressChan:
				if !ok {
					return // Channel closed
				}
				progressJSON, err := json.Marshal(map[string]interface{}{
					"type":         "compliance_scan_progress",
					"phase":        progress.Phase,
					"profile_name": progress.ProfileName,
					"message":      progress.Message,
					"progress":     progress.Progress,
					"error":        progress.Error,
					"timestamp":    time.Now().Format(time.RFC3339),
				})
				if err != nil {
					logger.WithError(err).Warn("Failed to marshal compliance progress event")
					continue
				}

				if err := writeWebSocketTextMessage(conn, progressJSON); err != nil {
					logger.WithError(err).Debug("Failed to send compliance progress via WebSocket")
					return
				}
				logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
					"phase":   progress.Phase,
					"message": progress.Message,
				})).Debug("Sent compliance progress update via WebSocket")
			}
		}
	}()

	for {
		data, err := readWSMessage(conn)
		if err != nil {
			return connected, err
		}
		var payload struct {
			Type                      string                 `json:"type"`
			UpdateInterval            int                    `json:"update_interval"`
			ComplianceScanInterval    int                    `json:"compliance_scan_interval"`
			PackageCacheRefreshMode   string                 `json:"package_cache_refresh_mode"`
			PackageCacheRefreshMaxAge int                    `json:"package_cache_refresh_max_age"`
			AptDisableRetries         *bool                  `json:"apt_disable_retries"`
			Version                   string                 `json:"version"`
			ProfileType               string                 `json:"profile_type"`           // For compliance_scan
			ProfileID                 string                 `json:"profile_id"`             // For compliance_scan: specific XCCDF profile ID
			EnableRemediation         bool                   `json:"enable_remediation"`     // For compliance_scan
			FetchRemoteResources      bool                   `json:"fetch_remote_resources"` // For compliance_scan
			OpenSCAPEnabled           *bool                  `json:"openscap_enabled"`       // For compliance_scan: per-host toggle
			DockerBenchEnabled        *bool                  `json:"docker_bench_enabled"`   // For compliance_scan: per-host toggle
			RuleID                    string                 `json:"rule_id"`                // For remediate_rule: specific rule to remediate
			JobID                     string                 `json:"job_id"`
			ImageName                 string                 `json:"image_name"`      // For docker_image_scan: Docker image to scan
			ContainerName             string                 `json:"container_name"`  // For docker_image_scan: container to scan
			ScanAllImages             bool                   `json:"scan_all_images"` // For docker_image_scan: scan all images
			Config                    map[string]interface{} `json:"config"`          // For apply_config: full config to apply
			// SSH proxy fields
			SessionID  string `json:"session_id"`  // SSH proxy session ID
			Host       string `json:"host"`        // SSH proxy target host
			Port       int    `json:"port"`        // SSH proxy target port
			Username   string `json:"username"`    // SSH username
			Password   string `json:"password"`    // SSH password
			PrivateKey string `json:"private_key"` // SSH private key
			Passphrase string `json:"passphrase"`  // SSH private key passphrase
			Terminal   string `json:"terminal"`    // Terminal type
			Cols       int    `json:"cols"`        // Terminal columns
			Rows       int    `json:"rows"`        // Terminal rows
			Data       string `json:"data"`        // SSH input data
			// run_patch fields
			PatchRunID      string                        `json:"patch_run_id"`
			PatchType       string                        `json:"patch_type"`
			PackageName     string                        `json:"package_name"`
			PackageNames    []string                      `json:"package_names"`
			DryRun          bool                          `json:"dry_run"`
			Targets         []packages.WindowsPatchTarget `json:"targets"`
			IncludeUpdates  *bool                         `json:"include_updates"`
			MacOSScope      *packages.MacOSPatchScopeJSON `json:"macos_scope"`
			RunOptions      *runOptions                   `json:"run_options"`
			PackageVersions map[string]string             `json:"package_versions"`
			IncludeApps     *bool                         `json:"include_apps"`
			RebootID        string                        `json:"reboot_id"`
			DelaySeconds    int                           `json:"delay_seconds"`
			Reason          string                        `json:"reason"`
		}
		if err := json.Unmarshal(data, &payload); err != nil {
			logger.WithError(err).WithField("message_bytes", len(data)).Warn("Failed to parse WebSocket message")
			continue
		}
		logger.WithField("type", logutil.Sanitize(payload.Type)).Debug("Parsed WebSocket message type")
		switch payload.Type {
		case "settings_update":
			logger.WithField("interval", payload.UpdateInterval).Info("settings_update received")
			dispatchWSMessage(out, wsMsg{kind: "settings_update", interval: payload.UpdateInterval, complianceScanInterval: payload.ComplianceScanInterval, packageCacheRefreshMode: payload.PackageCacheRefreshMode, packageCacheRefreshMaxAge: payload.PackageCacheRefreshMaxAge, aptDisableRetries: payload.AptDisableRetries})
		case "report_now":
			logger.Info("report_now received")
			dispatchWSMessage(out, wsMsg{kind: "report_now"})
		case "update_agent":
			logger.Info("update_agent received")
			dispatchWSMessage(out, wsMsg{kind: "update_agent"})
		case "refresh_integration_status":
			logger.Info("refresh_integration_status received")
			dispatchWSMessage(out, wsMsg{kind: "refresh_integration_status"})
		case "docker_inventory_refresh":
			logger.Info("docker_inventory_refresh received")
			dispatchWSMessage(out, wsMsg{kind: "docker_inventory_refresh"})
		case "vuln_scan":
			logger.Info("vuln_scan received")
			dispatchWSMessage(out, wsMsg{kind: "vuln_scan"})
		case "docker_image_check":
			logger.Info("docker_image_check received")
			dispatchWSMessage(out, wsMsg{kind: "docker_image_check"})
		case "run_patch":
			if payload.PatchRunID == "" {
				logger.Warn("run_patch missing patch_run_id")
				continue
			}
			patchType := payload.PatchType
			if patchType == "" {
				patchType = "patch_all"
			}
			if patchType != "patch_all" && patchType != "patch_package" {
				logger.WithField("patch_type", logutil.Sanitize(patchType)).Warn("Invalid patch_type in run_patch")
				continue
			}
			if runtime.GOOS == "windows" {
				req, rejected, err := packages.NewWindowsPatchRequest(patchType, payload.DryRun, payload.Targets, payload.IncludeUpdates, payload.IncludeApps)
				for _, t := range rejected {
					logger.WithFields(logutil.SanitizeMap(map[string]interface{}{"kind": t.Kind, "id": t.ID})).Warn("Invalid target in run_patch")
				}
				parseErr := ""
				if err != nil {
					parseErr = err.Error()
				}
				logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
					"patch_run_id":    payload.PatchRunID,
					"patch_type":      patchType,
					"targets":         len(req.Targets),
					"include_updates": req.IncludeUpdates,
					"include_apps":    req.IncludeApps,
					"dry_run":         payload.DryRun,
				})).Info("run_patch received")
				dispatchWSMessage(out, wsMsg{
					kind:            "run_patch",
					patchRunID:      payload.PatchRunID,
					patchType:       patchType,
					dryRun:          payload.DryRun,
					windowsPatch:    req,
					patchParseError: parseErr,
				})
				continue
			}
			var packageNames []string
			if len(payload.PackageNames) > 0 {
				for _, n := range payload.PackageNames {
					if validPatchPackageName(n) {
						packageNames = append(packageNames, n)
					} else {
						logger.WithError(fmt.Errorf("invalid package name")).WithField("package_name", logutil.Sanitize(n)).Warn("Invalid package name in run_patch package_names")
					}
				}
				if len(packageNames) == 0 {
					logger.Warn("run_patch package_names had no valid names")
					continue
				}
			} else if payload.PackageName != "" {
				if validPatchPackageName(payload.PackageName) {
					packageNames = []string{payload.PackageName}
				} else {
					logger.WithError(fmt.Errorf("invalid package name")).WithField("package_name", logutil.Sanitize(payload.PackageName)).Warn("Invalid package_name in run_patch")
					continue
				}
			} else if patchType == "patch_package" {
				logger.Warn("run_patch patch_package requires package_name or package_names")
				continue
			}
			logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
				"patch_run_id":  payload.PatchRunID,
				"patch_type":    patchType,
				"package_names": packageNames,
				"dry_run":       payload.DryRun,
			})).Info("run_patch received")
			dispatchWSMessage(out, wsMsg{
				kind:            "run_patch",
				patchRunID:      payload.PatchRunID,
				patchType:       patchType,
				packageNames:    packageNames,
				dryRun:          payload.DryRun,
				macosScope:      payload.MacOSScope.Scope(),
				runOptions:      payload.RunOptions,
				packageVersions: payload.PackageVersions,
			})
		case "compliance_scan":
			// Validate profile ID to prevent command injection
			if err := validateProfileID(payload.ProfileID); err != nil {
				logger.WithError(err).WithField("profile_id", logutil.Sanitize(payload.ProfileID)).Warn("Invalid profile ID in compliance_scan message")
				continue
			}
			profileType := payload.ProfileType
			if profileType == "" {
				profileType = "all"
			}
			logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
				"profile_type":       profileType,
				"profile_id":         payload.ProfileID,
				"enable_remediation": payload.EnableRemediation,
			})).Info("compliance_scan received")
			dispatchWSMessage(out, wsMsg{
				kind:                 "compliance_scan",
				profileType:          profileType,
				profileID:            payload.ProfileID,
				enableRemediation:    payload.EnableRemediation,
				fetchRemoteResources: payload.FetchRemoteResources,
				openscapEnabled:      payload.OpenSCAPEnabled,
				dockerBenchEnabled:   payload.DockerBenchEnabled,
			})
		case "compliance_scan_cancel":
			logger.Info("compliance_scan_cancel received")
			dispatchWSMessage(out, wsMsg{kind: "compliance_scan_cancel"})
		case "reboot_host":
			if !rebootIDPattern.MatchString(payload.RebootID) {
				logger.Warn("reboot_host missing or invalid reboot_id")
				continue
			}
			logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
				"reboot_id": payload.RebootID,
				"reason":    payload.Reason,
			})).Info("reboot_host received")
			dispatchWSMessage(out, wsMsg{kind: "reboot_host", rebootID: payload.RebootID, rebootDelaySeconds: payload.DelaySeconds})
		case "reboot_cancel":
			if !rebootIDPattern.MatchString(payload.RebootID) {
				logger.Warn("reboot_cancel missing or invalid reboot_id")
				continue
			}
			logger.WithField("reboot_id", logutil.Sanitize(payload.RebootID)).Info("reboot_cancel received")
			dispatchWSMessage(out, wsMsg{kind: "reboot_cancel", rebootID: payload.RebootID})
		case "patch_run_stop":
			if payload.PatchRunID == "" {
				logger.Warn("patch_run_stop missing patch_run_id")
				continue
			}
			logger.WithField("patch_run_id", logutil.Sanitize(payload.PatchRunID)).Info("patch_run_stop received")
			dispatchWSMessage(out, wsMsg{kind: "patch_run_stop", patchRunID: payload.PatchRunID})
		case "upgrade_ssg":
			logger.WithField("version", payload.Version).Info("upgrade_ssg received from WebSocket")
			dispatchWSMessage(out, wsMsg{kind: "upgrade_ssg", version: payload.Version})
			logger.Info("upgrade_ssg sent to message channel")
		case "install_scanner":
			logger.Info("install_scanner received from WebSocket")
			dispatchWSMessage(out, wsMsg{kind: "install_scanner", jobID: payload.JobID})
		case "remediate_rule":
			// Validate rule ID to prevent command injection
			if err := validateRuleID(payload.RuleID); err != nil {
				logger.WithError(err).WithField("rule_id", logutil.Sanitize(payload.RuleID)).Warn("Invalid rule ID in remediate_rule message")
				continue
			}
			if err := validateProfileID(payload.ProfileID); err != nil {
				logger.WithError(err).WithField("profile_id", logutil.Sanitize(payload.ProfileID)).Warn("Invalid profile ID in remediate_rule message")
				continue
			}
			logger.WithField("rule_id", logutil.Sanitize(payload.RuleID)).Info("remediate_rule received")
			dispatchWSMessage(out, wsMsg{kind: "remediate_rule", ruleID: payload.RuleID, profileID: payload.ProfileID})
		case "docker_image_scan":
			// Validate Docker image and container names to prevent command injection
			if err := validateDockerImageName(payload.ImageName); err != nil {
				logger.WithError(err).WithField("image_name", logutil.Sanitize(payload.ImageName)).Warn("Invalid image name in docker_image_scan message")
				continue
			}
			if err := validateDockerContainerName(payload.ContainerName); err != nil {
				logger.WithError(err).WithField("container_name", logutil.Sanitize(payload.ContainerName)).Warn("Invalid container name in docker_image_scan message")
				continue
			}
			logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
				"image_name":      payload.ImageName,
				"container_name":  payload.ContainerName,
				"scan_all_images": payload.ScanAllImages,
			})).Info("docker_image_scan received")
			dispatchWSMessage(out, wsMsg{
				kind:          "docker_image_scan",
				imageName:     payload.ImageName,
				containerName: payload.ContainerName,
				scanAllImages: payload.ScanAllImages,
			})
		case "apply_config":
			logger.Info("apply_config received")
			dispatchWSMessage(out, wsMsg{kind: "apply_config", applyConfig: payload.Config})
		case "ssh_proxy":
			// Validate SSH proxy is enabled in config
			if !cfgManager.IsIntegrationEnabled("ssh-proxy-enabled") {
				logger.Warn("SSH proxy requested but not enabled in config.yml")
				// Send error back to backend
				globalWsConnMu.RLock()
				wsConn := globalWsConn
				globalWsConnMu.RUnlock()
				if wsConn != nil {
					// Resolve the config path per-OS so Windows hosts see
					// C:\ProgramData\PatchMon\config.yml, not the Linux path.
					errorMsg := "SSH proxy is not enabled.\n\n" +
						"To enable SSH proxy, edit the file " + cfgManager.GetConfigFile() + " and add the following:\n\n" +
						"integrations:\n" +
						"    ssh-proxy-enabled: true\n\n" +
						"Note: This cannot be pushed from the server to the agent and should require you to manually do this for security reasons."
					sendSSHProxyError(wsConn, payload.SessionID, errorMsg)
				}
				continue
			}
			// Validate session ID
			if payload.SessionID == "" {
				logger.Warn("SSH proxy request missing session_id")
				continue
			}
			// Validate host
			if err := validateSSHProxyHost(payload.Host); err != nil {
				logger.WithError(err).WithField("host", payload.Host).Warn("Invalid SSH proxy host")
				globalWsConnMu.RLock()
				wsConn := globalWsConn
				globalWsConnMu.RUnlock()
				if wsConn != nil {
					sendSSHProxyError(wsConn, payload.SessionID, fmt.Sprintf("Invalid host: %v", err))
				}
				continue
			}
			// Validate port
			if payload.Port < 1 || payload.Port > 65535 {
				logger.WithField("port", payload.Port).Warn("Invalid SSH proxy port")
				globalWsConnMu.RLock()
				wsConn := globalWsConn
				globalWsConnMu.RUnlock()
				if wsConn != nil {
					sendSSHProxyError(wsConn, payload.SessionID, "Invalid port (must be 1-65535)")
				}
				continue
			}
			logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
				"session_id": payload.SessionID,
				"host":       payload.Host,
				"port":       payload.Port,
				"username":   payload.Username,
			})).Info("ssh_proxy received")
			dispatchWSMessage(out, wsMsg{
				kind:               "ssh_proxy",
				sshProxySessionID:  payload.SessionID,
				sshProxyHost:       payload.Host,
				sshProxyPort:       payload.Port,
				sshProxyUsername:   payload.Username,
				sshProxyPassword:   payload.Password,
				sshProxyPrivateKey: payload.PrivateKey,
				sshProxyPassphrase: payload.Passphrase,
				sshProxyTerminal:   payload.Terminal,
				sshProxyCols:       payload.Cols,
				sshProxyRows:       payload.Rows,
			})
		case "ssh_proxy_input":
			if payload.SessionID == "" {
				logger.Warn("ssh_proxy_input missing session_id")
				continue
			}
			dispatchWSMessage(out, wsMsg{
				kind:              "ssh_proxy_input",
				sshProxySessionID: payload.SessionID,
				sshProxyData:      payload.Data,
			})
		case "ssh_proxy_resize":
			if payload.SessionID == "" {
				logger.Warn("ssh_proxy_resize missing session_id")
				continue
			}
			dispatchWSMessage(out, wsMsg{
				kind:              "ssh_proxy_resize",
				sshProxySessionID: payload.SessionID,
				sshProxyCols:      payload.Cols,
				sshProxyRows:      payload.Rows,
			})
		case "ssh_proxy_disconnect":
			if payload.SessionID == "" {
				logger.Warn("ssh_proxy_disconnect missing session_id")
				continue
			}
			dispatchWSMessage(out, wsMsg{
				kind:              "ssh_proxy_disconnect",
				sshProxySessionID: payload.SessionID,
			})
		case "rdp_proxy":
			if !cfgManager.IsIntegrationEnabled("rdp-proxy-enabled") {
				logger.Warn("RDP proxy requested but not enabled in config.yml")
				globalWsConnMu.RLock()
				wsConn := globalWsConn
				globalWsConnMu.RUnlock()
				if wsConn != nil {
					// Resolve the config path per-OS so Windows hosts see
					// C:\ProgramData\PatchMon\config.yml, not the Linux path.
					errorMsg := "RDP proxy is not enabled.\n\n" +
						"To enable RDP proxy, edit the file " + cfgManager.GetConfigFile() + " and add:\n\n" +
						"integrations:\n" +
						"    rdp-proxy-enabled: true\n\n" +
						"Note: This cannot be pushed from the server and requires manual configuration for security."
					sendRDPProxyError(wsConn, payload.SessionID, errorMsg)
				}
				continue
			}
			if payload.SessionID == "" {
				logger.Warn("rdp_proxy request missing session_id")
				continue
			}
			rdpHost := payload.Host
			if rdpHost == "" {
				rdpHost = "localhost"
			}
			if err := validateSSHProxyHost(rdpHost); err != nil {
				logger.WithError(err).WithField("host", logutil.Sanitize(payload.Host)).Warn("Invalid RDP proxy host")
				globalWsConnMu.RLock()
				wsConn := globalWsConn
				globalWsConnMu.RUnlock()
				if wsConn != nil {
					sendRDPProxyError(wsConn, payload.SessionID, fmt.Sprintf("Invalid host: %v", err))
				}
				continue
			}
			port := payload.Port
			if port < 1 || port > 65535 {
				port = 3389
			}
			logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
				"session_id": payload.SessionID,
				"host":       rdpHost,
				"port":       port,
			})).Info("rdp_proxy received")
			dispatchWSMessage(out, wsMsg{
				kind:              "rdp_proxy",
				rdpProxySessionID: payload.SessionID,
				rdpProxyHost:      rdpHost,
				rdpProxyPort:      port,
			})
		case "rdp_proxy_input":
			if payload.SessionID == "" {
				logger.Warn("rdp_proxy_input missing session_id")
				continue
			}
			dispatchWSMessage(out, wsMsg{
				kind:              "rdp_proxy_input",
				rdpProxySessionID: payload.SessionID,
				rdpProxyData:      payload.Data,
			})
		case "rdp_proxy_disconnect":
			if payload.SessionID == "" {
				logger.Warn("rdp_proxy_disconnect missing session_id")
				continue
			}
			dispatchWSMessage(out, wsMsg{
				kind:              "rdp_proxy_disconnect",
				rdpProxySessionID: payload.SessionID,
			})
		default:
			if payload.Type != "" && payload.Type != "connected" {
				logger.WithField("type", logutil.Sanitize(payload.Type)).Warn("Unknown WebSocket message type")
			}
		}
	}
}

// dryRunErrorLinePrefixes must open a line to count. Package names contain
// these substrings: FreeBSD pkg lists "libgpg-error: 1.51" and a dnf table row
// carries perl-Error, neither of which is a failure.
var dryRunErrorLinePrefixes = []string{
	"error:", "error ",
}

// dryRunErrorPhrases count anywhere in the output. Each is specific enough that
// it cannot occur in a package name or a table column, so they carry the cases
// where a tool does not open the line with Error:.
var dryRunErrorPhrases = []string{
	"transaction check error",
	"depsolve error",
	"failed to resolve the transaction",
	"no match for argument",
	"unable to find a match",
	"unable to resolve",
	"no packages available to install",
	"cannot solve problem using sat solver",
	"cannot find package",
	"could not find",
	"could not satisfy dependencies",
	"unresolvable package conflicts",
	"failed to prepare transaction",
	"failed to commit transaction",
	"failed to synchronize",
	"unable to select packages",
	"breaks: world[",
}

// dryRunOutputIndicatesError returns true if the output reports a dependency or
// resolution failure. Used to distinguish "declined" (exit 1, success) from an
// actual failure (exit 1, failure).
//
// A bare "Problem:" is deliberately absent: dnf opens one when it skips a
// broken package and then resolves the rest, which is a successful dry run. A
// fatal dnf problem is introduced by an "Error:" line.
func dryRunOutputIndicatesError(output string) bool {
	lower := strings.ToLower(output)
	for _, p := range dryRunErrorPhrases {
		if strings.Contains(lower, p) {
			return true
		}
	}
	for _, line := range strings.FieldsFunc(lower, func(r rune) bool { return r == '\n' || r == '\r' }) {
		l := strings.TrimSpace(line)
		for _, p := range dryRunErrorLinePrefixes {
			if strings.HasPrefix(l, p) {
				return true
			}
		}
	}
	return false
}

// isDryRunExit1Success returns true if err is exit code 1 with output and the
// output does not indicate a dependency/validation error. dnf/yum --assumeno
// and pkg -n return exit 1 when they "decline" the operation (expected for
// dry-run); we treat that as success. But if the output contains error messages
// (e.g. "Unable to resolve", "Problem:"), we treat it as failure.
func isDryRunExit1Success(err error, output string) bool {
	if strings.TrimSpace(output) == "" {
		return false
	}
	if dryRunOutputIndicatesError(output) {
		return false
	}
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && exitErr.ExitCode() == 1
}

const freeBSDBasePackageName = "freebsd-base"

func getFreeBSDUpdateBinaryPath() (string, error) {
	if path, err := exec.LookPath("freebsd-update"); err == nil {
		return path, nil
	}
	for _, p := range []string{"/usr/sbin/freebsd-update"} {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && (info.Mode()&0111) != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("freebsd-update not found")
}

func freeBSDUpdateOutputHasPendingUpdates(output string) bool {
	if output == "" {
		return false
	}
	if strings.Contains(output, "No updates needed") || strings.Contains(output, "No updates are available") {
		return false
	}
	return strings.Contains(output, "will be updated") || strings.Contains(output, "will be installed")
}

func splitFreeBSDPatchTargets(packageNames []string) ([]string, bool) {
	filtered := make([]string, 0, len(packageNames))
	includeBase := false
	for _, name := range packageNames {
		if strings.EqualFold(strings.TrimSpace(name), freeBSDBasePackageName) {
			includeBase = true
			continue
		}
		filtered = append(filtered, name)
	}
	return filtered, includeBase
}

// formatCmd returns a shell-style "$ command args..." line for display in output.
func formatCmd(name string, args ...string) string {
	parts := append([]string{name}, args...)
	return "$ " + strings.Join(parts, " ") + "\n"
}

// streamSink accumulates stdout+stderr bytes from streaming patch-run commands,
// appends them to a fullOutput builder, and periodically POSTs stage="progress"
// chunks to the server so the UI can render live output.
//
// Flushes happen on: (a) buffer reaching 1 KiB, (b) 250ms since last flush,
// (c) explicit Flush() call (e.g. at command boundaries).
type streamSink struct {
	client     *client.Client
	patchRunID string

	mu         sync.Mutex
	full       *strings.Builder
	pending    strings.Builder
	lastFlush  time.Time
	flushEvery time.Duration
	flushBytes int
}

func newStreamSink(httpClient *client.Client, patchRunID string, full *strings.Builder) *streamSink {
	return &streamSink{
		client:     httpClient,
		patchRunID: patchRunID,
		full:       full,
		lastFlush:  time.Now(),
		flushEvery: 250 * time.Millisecond,
		flushBytes: 1024,
	}
}

// Write records bytes into both the fullOutput builder and the pending flush
// buffer. It triggers a flush when thresholds are reached.
func (s *streamSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	s.full.Write(p)
	s.pending.Write(p)
	shouldFlush := s.pending.Len() >= s.flushBytes || time.Since(s.lastFlush) >= s.flushEvery
	s.mu.Unlock()
	if shouldFlush {
		s.Flush()
	}
	return len(p), nil
}

// WriteString is a convenience wrapper for appending a string.
func (s *streamSink) WriteString(str string) {
	_, _ = s.Write([]byte(str))
}

// Flush sends any buffered bytes to the server as a stage="progress" chunk.
// Uses a background context so a cancelled parent ctx does not prevent the
// final chunk from being sent.
func (s *streamSink) Flush() {
	s.mu.Lock()
	if s.pending.Len() == 0 {
		s.lastFlush = time.Now()
		s.mu.Unlock()
		return
	}
	chunk := s.pending.String()
	s.pending.Reset()
	s.lastFlush = time.Now()
	s.mu.Unlock()

	// A sink with no client only accumulates.
	if s.client == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.client.SendPatchOutput(ctx, s.patchRunID, "progress", chunk, ""); err != nil {
		logger.WithError(err).WithField("patch_run_id", logutil.Sanitize(s.patchRunID)).Debug("Failed to send patch progress chunk")
	}
}

// patchStepWaitDelay is how long a step allows for the process to exit and then
// for its pipes to close. A flush in flight can still outlast it. Set by tests.
var patchStepWaitDelay = 30 * time.Second

// runStreamingPatchStep executes a command, streaming its stdout+stderr into
// the provided sink. On context cancellation it sends SIGINT and allows
// WaitDelay for the process to clean up (rollbacks etc.) before forcing a kill.
//
// It also returns the step's own output, stdout then stderr, each kept whole
// rather than interleaved chronologically. The sink mixes both pipes at
// arbitrary byte boundaries, which is fine for a terminal view but splices
// lines together, so anything parsing the result must read this copy.
func runStreamingPatchStep(ctx context.Context, sink patchSink, env []string, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	return runStreamingPatchCmd(sink, cmd)
}

// runStreamingPatchCmd is runStreamingPatchStep for a command the caller has
// already built with exec.CommandContext, environment and credentials set.
func runStreamingPatchCmd(sink patchSink, cmd *exec.Cmd) (string, error) {
	stdout, stderr, err := runStreamingPatchCmdStreams(sink, cmd)
	return stdout + "\n" + stderr, err
}

// runStreamingPatchStepStdout is runStreamingPatchStep returning only what the command wrote to stdout.
func runStreamingPatchStepStdout(ctx context.Context, sink patchSink, env []string, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	stdout, _, err := runStreamingPatchCmdStreams(sink, cmd)
	return stdout, err
}

func runStreamingPatchCmdStreams(sink patchSink, cmd *exec.Cmd) (string, string, error) {
	var cancelled atomic.Bool
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		cancelled.Store(true)
		if inOwnProcessGroup(cmd) {
			return signalProcessGroup(cmd, procgroup.Stopping())
		}
		// SIGINT on Unix. Windows rejects any signal but Kill, so there the
		// process dies when WaitDelay elapses instead.
		return cmd.Process.Signal(os.Interrupt)
	}
	cmd.WaitDelay = patchStepWaitDelay

	// exec must own the pipes: WaitDelay cannot close one returned by StdoutPipe.
	outStream := &stepStream{sink: sink}
	errStream := &stepStream{sink: sink}
	cmd.Stdout = outStream
	cmd.Stderr = errStream
	if err := cmd.Start(); err != nil {
		return "", "", fmt.Errorf("start: %w", err)
	}

	waitErr := cmd.Wait()
	if cancelled.Load() && inOwnProcessGroup(cmd) {
		_ = signalProcessGroup(cmd, true)
	}
	// The command exited cleanly and only its pipes outlived it, so this is not a
	// step failure. The tail of the output is lost though, and a caller may be
	// parsing it, so say so where an operator will see it. The notice goes to the
	// sink rather than the returned copy, which is what gets parsed.
	if errors.Is(waitErr, exec.ErrWaitDelay) {
		sink.WriteString("\n[patchmon] gave up reading output: a child process is still holding it open\n")
		waitErr = nil
	}
	sink.Flush()
	return outStream.captured(), errStream.captured(), waitErr
}

// stepStream tees one of a command's output streams into the shared sink and
// into a buffer of its own. exec gives each stream its own goroutine, so a
// buffer has one writer and its lines stay whole even though the sink
// interleaves the two streams.
type stepStream struct {
	sink patchSink
	buf  strings.Builder
}

func (s *stepStream) Write(p []byte) (int, error) {
	_, _ = s.sink.Write(p)
	s.buf.Write(p)
	return len(p), nil
}

// captured is safe to call once cmd.Wait has returned, which joins the copy
// goroutines on every path including the WaitDelay one.
func (s *stepStream) captured() string {
	return s.buf.String()
}

// patchRunTrailer returns a short human-readable trailer the agent appends to
// the tail of a patch run's shell output so the live terminal view has a
// clear "this is the end" marker regardless of what the underlying package
// manager printed last. The same text is included in the authoritative
// fullOutput sent with the terminal stage, so users see the trailer whether
// they're reading the live WebSocket buffer or the persisted shell_output.
func patchRunTrailer(wasStopped bool, stepErr error, dryRun bool) string {
	ts := time.Now().UTC().Format(time.RFC3339)
	switch {
	case wasStopped:
		return fmt.Sprintf("\n--- Patch run stopped by user at %s ---\n", ts)
	case stepErr != nil:
		return fmt.Sprintf("\n--- Patch run failed at %s ---\n", ts)
	case dryRun:
		return fmt.Sprintf("\n--- Dry run completed at %s ---\n", ts)
	default:
		return fmt.Sprintf("\n--- Patch run completed at %s ---\n", ts)
	}
}

// dpkgConfOptions stop dpkg prompting on a modified conffile.
var dpkgConfOptions = []string{
	"-o", "Dpkg::Options::=--force-confdef",
	"-o", "Dpkg::Options::=--force-confold",
}

var aptRetriesOff = []string{"-o", "Acquire::Retries=0"}

// aptUpgradeArgs builds the apt-get arguments for a full upgrade.
func aptUpgradeArgs(dryRun, disableRetries bool) []string {
	if dryRun {
		return []string{"-s", "--with-new-pkgs", "upgrade"}
	}
	args := slices.Clone(dpkgConfOptions)
	if disableRetries {
		args = append(args, aptRetriesOff...)
	}
	return append(args, "--with-new-pkgs", "upgrade", "-y")
}

// ucsUpgradeArgs keeps univention-upgrade to the installed release: no App Center app updates
// and no release update, which the inventory and the dry run never show.
func ucsUpgradeArgs(release string) []string {
	return []string{"--noninteractive", "--disable-app-updates", "--updateto", release}
}

// ucsUpgradeRefusal returns why Patch all cannot run univention-upgrade on this host, or "".
func ucsUpgradeRefusal(release string) string {
	if release == "" {
		return "cannot read the installed UCS release from /etc/univention/base.conf, so PatchMon cannot limit univention-upgrade to it. Nothing was changed"
	}
	if _, err := exec.LookPath("univention-upgrade"); err != nil {
		return "univention-upgrade not found on this Univention Corporate Server host. Nothing was changed"
	}
	return ""
}

// aptOnlyUpgradeArgs builds the apt-get arguments for upgrading named packages.
func aptOnlyUpgradeArgs(dryRun, disableRetries bool, packageNames []string) []string {
	if dryRun {
		return append([]string{"-s", "--only-upgrade", "install"}, packageNames...)
	}
	args := slices.Clone(dpkgConfOptions)
	if disableRetries {
		args = append(args, aptRetriesOff...)
	}
	args = append(args, "--only-upgrade", "install", "-y")
	return append(args, packageNames...)
}

// pacmanSelectedPatchUnsupported must match the server's message for the same refusal.
const pacmanSelectedPatchUnsupported = "Arch Linux does not support partial upgrades, so PatchMon cannot patch selected packages on this host. Use Patch all."

// pacmanDryRunUnsupported: pacman -Syu -p still syncs the databases, leaving a partial upgrade behind.
const pacmanDryRunUnsupported = "Arch Linux patch runs cannot be dry-run, because pacman would sync the package databases without upgrading. Use Patch all."

// patchTypeRefusal returns why a patch run cannot go ahead on this package manager, or "".
func patchTypeRefusal(pkgManager, patchType string, dryRun bool) string {
	if pkgManager != "pacman" {
		return ""
	}
	if patchType != "patch_all" {
		return pacmanSelectedPatchUnsupported
	}
	if dryRun {
		return pacmanDryRunUnsupported
	}
	return ""
}

// runPatch runs package manager update and upgrade (patch_all) or install (patch_package).
// Supports apt-get (Debian/Ubuntu), dnf, yum (RHEL-based), pkg (FreeBSD), pacman (Arch),
// apk (Alpine) and zypper (openSUSE, SLES). When dryRun is true, simulates and sends dry_run_completed instead of completed.
func runPatch(patchRunID, patchType string, packageNames []string, dryRun bool, opts *runOptions, versions map[string]string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	// Register cancel fn so the server can request an interrupt via "patch_run_stop".
	patchRunCancels.Store(patchRunID, cancel)
	defer patchRunCancels.Delete(patchRunID)

	httpClient := client.New(cfgManager, logger)
	packageMgr := packages.New(logger, packages.CacheRefreshConfig{
		Mode:   cfgManager.GetPackageCacheRefreshMode(),
		MaxAge: cfgManager.GetPackageCacheRefreshMaxAge(),
	})
	pkgManager := packageMgr.DetectPackageManager()
	req := newPatchRequest(pkgManager, patchType, packageNames, dryRun, cfgManager.GetAptDisableRetries())
	opts.apply(req)
	if len(versions) > 0 {
		if why := pinRefusal(req, versions); why != "" {
			_ = httpClient.SendPatchOutput(ctx, patchRunID, "failed", "", why)
			return errors.New(why)
		}
		req.Versions = make(map[string]string, len(req.Packages))
		for _, n := range req.Packages {
			req.Versions[n] = versions[n]
		}
	}
	if _, failMsg, err := preparePatch(req); err != nil {
		_ = httpClient.SendPatchOutput(ctx, patchRunID, "failed", "", failMsg)
		return err
	}

	if err := httpClient.SendPatchOutput(ctx, patchRunID, "started", "", ""); err != nil {
		logger.WithError(err).Warn("Failed to send patch started to server")
	}

	var fullOutput strings.Builder
	fullOutput.Grow(8192)
	sink := newStreamSink(httpClient, patchRunID, &fullOutput)

	_, stepErr := runPatchRequest(ctx, req, sink)
	if stepErr != nil && stepErr.Error() == packageNamesRequired && !ownPatchRunner(pkgManager) {
		sink.Flush()
		_ = httpClient.SendPatchOutput(ctx, patchRunID, "failed", fullOutput.String(), packageNamesRequired)
		return errors.New(packageNamesRequired)
	}

	// Drain any remaining buffered output before deciding the final stage.
	sink.Flush()

	_, wasStopped := patchRunStopped.LoadAndDelete(patchRunID)

	// Append a short human-readable trailer so users watching the live
	// terminal can tell at a glance that the run has finished instead of
	// guessing whether the last package-manager line is really the end.
	// The trailer is streamed as a final progress chunk AND included in the
	// authoritative shell_output blob we send with the terminal stage, so
	// the same text is present whether the frontend is showing the live
	// buffer or the persisted one.
	trailer := patchRunTrailer(wasStopped, stepErr, dryRun)
	sink.WriteString(trailer)
	sink.Flush()

	var verdict *bool
	if !wasStopped && stepErr == nil && !dryRun {
		verdict = postPatchRebootVerdict()
	}

	// Use a background context for the final status send so a cancelled
	// ctx (from stop) still allows the cancellation record to reach the server.
	finalCtx, finalCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer finalCancel()

	switch {
	case wasStopped:
		if err := httpClient.SendPatchOutput(finalCtx, patchRunID, "cancelled", fullOutput.String(), "stopped by user"); err != nil {
			logger.WithError(err).Warn("Failed to send patch cancelled output to server")
		}
	case stepErr != nil:
		if err := httpClient.SendPatchOutput(finalCtx, patchRunID, "failed", fullOutput.String(), stepErr.Error()); err != nil {
			logger.WithError(err).Warn("Failed to send patch failed output to server")
		}
		return stepErr
	default:
		if err := sendPatchSucceeded(finalCtx, httpClient, patchRunID, dryRun, fullOutput.String(), verdict); err != nil {
			logger.WithError(err).Warn("Failed to send patch output to server")
			return err
		}
	}

	// Post-patch inventory report: runs after success AND after user-triggered
	// stop (a cancelled run may leave packages in a partially-changed state).
	if !dryRun && (wasStopped || stepErr == nil) {
		logger.Info("Sending post-patch report to refresh package lists...")
		reportDone := make(chan error, 1)
		go func() { reportDone <- sendReport(false) }()
		select {
		case err := <-reportDone:
			if err != nil {
				warnUnlessStopping(err, "Post-patch report failed")
			} else {
				logger.Info("Post-patch report sent successfully")
			}
		case <-time.After(2 * time.Minute):
			logger.Warn("Post-patch report timed out after 2 minutes; will retry on next scheduled report")
		}
	}

	if wasStopped {
		return errPatchRunStopped
	}
	return nil
}

type patchEnv struct {
	env                []string
	upgradeBin         string
	freeBSDUpdateBin   string
	freeBSDPkgTargets  []string
	includeFreeBSDBase bool
	ucsUpgrade         bool
	ucsRelease         string
}

func preparePatch(req *privileged.Request) (patchEnv, string, error) {
	var pe patchEnv
	pkgManager, patchType, packageNames, dryRun := req.Manager, patchTypeOf(req), req.Packages, req.DryRun

	if !slices.Contains([]string{"apt", "dnf", "yum", "pkg", "pacman", "apk", "zypper"}, pkgManager) {
		errMsg := fmt.Sprintf("package manager %q not supported for patching (apt, dnf, yum, pkg, pacman, apk, zypper required)", pkgManager)
		return pe, errMsg, fmt.Errorf("%s", errMsg)
	}
	if msg := patchTypeRefusal(pkgManager, patchType, dryRun); msg != "" {
		return pe, msg, errors.New(msg)
	}

	pe.ucsUpgrade = pkgManager == "apt" && patchType == "patch_all" && packages.IsUCS()
	if pe.ucsUpgrade {
		pe.ucsRelease = packages.UCSRelease()
	}

	pe.freeBSDPkgTargets = packageNames
	pe.includeFreeBSDBase = pkgManager == "pkg" && patchType == "patch_all"
	switch pkgManager {
	case "apt":
		if _, err := exec.LookPath("apt-get"); err != nil {
			return pe, "apt-get not found: not a Debian/Ubuntu system or apt not installed", fmt.Errorf("apt-get not found: %w", err)
		}
		if pe.ucsUpgrade {
			if msg := ucsUpgradeRefusal(pe.ucsRelease); msg != "" {
				return pe, msg, errors.New(msg)
			}
		}
		pe.env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
		pe.upgradeBin = "apt-get"
	case "pkg":
		pe.freeBSDPkgTargets, pe.includeFreeBSDBase = splitFreeBSDPatchTargets(packageNames)
		pe.upgradeBin = packages.GetPkgBinaryPath()
		pe.env = append(os.Environ(), "ASSUME_ALWAYS_YES=YES", "PAGER=cat")
		if pe.includeFreeBSDBase {
			var err error
			pe.freeBSDUpdateBin, err = getFreeBSDUpdateBinaryPath()
			if err != nil {
				return pe, "freebsd-update not found: cannot patch FreeBSD base system", fmt.Errorf("freebsd-update not found: %w", err)
			}
		}
	case "apk":
		if _, err := exec.LookPath("apk"); err != nil {
			return pe, "apk not found: Alpine Linux package manager not installed", fmt.Errorf("apk not found: %w", err)
		}
	case "zypper":
		if _, err := exec.LookPath("zypper"); err != nil {
			return pe, "zypper not found: SUSE package manager not installed", fmt.Errorf("zypper not found: %w", err)
		}
	case "pacman":
		if _, err := exec.LookPath("pacman"); err != nil {
			return pe, "pacman not found: Arch Linux package manager not installed", fmt.Errorf("pacman not found: %w", err)
		}
		pe.upgradeBin = "pacman"
	default: // dnf, yum
		if _, err := exec.LookPath(pkgManager); err != nil {
			errMsg := fmt.Sprintf("%s not found: RHEL/Fedora package manager not installed", pkgManager)
			return pe, errMsg, fmt.Errorf("%s not found: %w", pkgManager, err)
		}
		pe.upgradeBin = pkgManager
	}

	// Dry-run classification reads the package manager's own wording, so pin the
	// message locale. Not LC_ALL: that also pins LC_CTYPE, and yum 3 on RHEL 7
	// and Amazon Linux 2 runs on Python 2.7, which then falls back to ascii and
	// dies on non-ASCII repo metadata.
	if pe.env == nil {
		pe.env = os.Environ()
	}
	pe.env = append(pe.env, "LC_MESSAGES=C")
	return pe, "", nil
}

func runPatchSteps(ctx context.Context, req *privileged.Request, grant privileged.Grant, sink patchSink) error {
	pe, _, err := preparePatch(req)
	if err != nil {
		return err
	}
	pkgManager, patchType, packageNames, dryRun, aptDisableRetries := req.Manager, patchTypeOf(req), req.Packages, req.DryRun, req.AptDisableRetries

	// runStep streams a single package-manager command's output and returns
	// (terminalError, shouldAbort). If isDryRunStep is true, exit-1 from tools
	// that use it to signal "changes pending" is accepted as success.
	// lastStepOutput holds the framed output of the step that just ran, for
	// callers that parse it. Reading the sink instead would splice lines.
	var lastStepOutput string
	runStep := func(isDryRunStep bool, errTag, errFmt, name string, args ...string) (error, bool) {
		sink.WriteString(formatCmd(name, args...))
		sink.Flush()
		stepOutput, err := runStreamingPatchStep(ctx, sink, pe.env, name, args...)
		lastStepOutput = stepOutput
		if err == nil {
			return nil, false
		}
		// Classify this step's own output. An earlier step's diagnostics, such as
		// pacman reporting a dead mirror it then recovered from, are not this
		// step's failure.
		if isDryRunStep && isDryRunExit1Success(err, stepOutput) {
			return nil, false
		}
		logger.WithError(err).Warn(errTag + " failed")
		sink.WriteString(fmt.Sprintf("\n[%s error] %s\n", errTag, err.Error()))
		sink.Flush()
		return fmt.Errorf(errFmt, err), true
	}

	var stepErr error

	applyCleanupVerdict(req, grant, false, sink)
	var lockArgs []string
	if pkgManager == "apt" && req.AptLockWaitSeconds > 0 {
		var note string
		lockArgs, note = aptLockArgs(req.AptLockWaitSeconds, installedAptVersion(ctx))
		if note != "" {
			sink.WriteString(runOptionsNote(note))
		}
	}
	apt := func(args ...string) []string { return append(append([]string{}, lockArgs...), args...) }

	if pe.includeFreeBSDBase {
		if err, abort := runStep(false, "freebsd-update fetch", "freebsd-update fetch failed: %w", pe.freeBSDUpdateBin, "fetch", "--not-running-from-cron"); abort {
			stepErr = err
		}
		if stepErr == nil && !dryRun && freeBSDUpdateOutputHasPendingUpdates(lastStepOutput) {
			if err, abort := runStep(false, "freebsd-update install", "freebsd-update install failed: %w", pe.freeBSDUpdateBin, "install"); abort {
				stepErr = err
			}
		}
	}

	ownRunner := pkgManager == "apk" || pkgManager == "zypper"
	switch pkgManager {
	case "apk":
		stepErr = runPatchAPK(ctx, sink, pe.env, patchType, packageNames, dryRun)
	case "zypper":
		stepErr = runPatchZypper(ctx, sink, pe.env, patchType, packageNames, dryRun)
	}

	needsPkgTransaction := !ownRunner && (pkgManager != "pkg" || patchType == "patch_all" || len(pe.freeBSDPkgTargets) > 0)
	if stepErr == nil && needsPkgTransaction {
		// Update package cache
		switch pkgManager {
		case "apt":
			if err, abort := runStep(false, "apt-get update", "apt-get update failed: %w", "apt-get", apt("update", "-qq")...); abort {
				stepErr = err
			}
		case "pkg":
			if err, abort := runStep(false, "pkg update", "pkg update failed: %w", pe.upgradeBin, "update"); abort {
				stepErr = err
			}
		case "pacman":
			// No standalone -Sy: a sync without the upgrade is a partial upgrade, and -Syu syncs itself.
		default:
			// -y/--assumeyes accepts new GPG key imports non-interactively.
			// Without it, dnf prompts "Is this ok [y/N]:" for keys like the
			// PostgreSQL pgdg repo and the patch run hangs/fails.
			if err, abort := runStep(false, pe.upgradeBin+" makecache", pe.upgradeBin+" makecache failed: %w", pe.upgradeBin, "makecache", "-q", "-y"); abort {
				stepErr = err
			}
		}
	}

	if stepErr == nil && !ownRunner {
		if patchType == "patch_all" {
			switch pkgManager {
			case "apt":
				if pe.ucsUpgrade {
					if dryRun {
						if err, abort := runStep(false, "apt-get -s dist-upgrade", "apt-get -s dist-upgrade failed: %w", "apt-get", "-s", "dist-upgrade"); abort {
							stepErr = err
						}
					} else if err, abort := runStep(false, "univention-upgrade", "univention-upgrade failed: %w", "univention-upgrade", ucsUpgradeArgs(pe.ucsRelease)...); abort {
						stepErr = err
					}
					break
				}
				// --with-new-pkgs makes apt-get match what the collector
				// measures. Collection runs /usr/bin/apt (see
				// internal/packages/apt.go), whose upgrade allows new packages;
				// bare `apt-get upgrade` does not, and keeps back anything
				// needing one. A kernel ABI bump needs new packages, so without
				// this flag PatchMon reports the meta-packages as outdated,
				// applies the patch, installs nothing, and reports them as
				// outdated again forever.
				if dryRun {
					if err, abort := runStep(false, "apt-get -s upgrade", "apt-get -s upgrade failed: %w", "apt-get", aptUpgradeArgs(true, aptDisableRetries)...); abort {
						stepErr = err
					}
				} else {
					if err, abort := runStep(false, "apt-get upgrade", "apt-get upgrade failed: %w", "apt-get", apt(aptUpgradeArgs(false, aptDisableRetries)...)...); abort {
						stepErr = err
					}
				}
			case "pkg":
				if dryRun {
					if err, abort := runStep(true, "pkg upgrade -n", "pkg upgrade -n failed: %w", pe.upgradeBin, "upgrade", "-n"); abort {
						stepErr = err
					}
				} else {
					if err, abort := runStep(false, "pkg upgrade", "pkg upgrade failed: %w", pe.upgradeBin, "upgrade", "-y"); abort {
						stepErr = err
					}
				}
			case "pacman":
				if err, abort := runStep(false, "pacman -Syu", "pacman -Syu failed: %w", "pacman", "-Syu", "--noconfirm"); abort {
					stepErr = err
				}
			default: // dnf, yum
				skip := dnfPatchAllSkip(dnfSkipIO{
					bin:      pe.upgradeBin,
					security: grant.SecurityOnly,
					dnf5:     pe.upgradeBin == "dnf" && dnfIsDNF5(),
					locks:    dnfLocalLocks,
					show:     func(args ...string) { sink.WriteString(formatCmd(pe.upgradeBin, args...)) },
					plan: func(args ...string) (string, error) {
						cmd := exec.CommandContext(ctx, pe.upgradeBin, args...)
						cmd.Env = pe.env
						cmd.WaitDelay = patchStepWaitDelay
						out, err := cmd.CombinedOutput()
						if ctx.Err() != nil {
							return string(out), ctx.Err()
						}
						return string(out), err
					},
					note: func(msg string) { sink.WriteString("[patchmon] " + msg + "\n") },
				})
				if dryRun {
					if err, abort := runStep(true, pe.upgradeBin+" upgrade --assumeno", pe.upgradeBin+" upgrade --assumeno failed: %w", pe.upgradeBin, dnfUpgradeArgs(true, grant.SecurityOnly, skip, nil)...); abort {
						stepErr = err
					}
				} else {
					if err, abort := runStep(false, pe.upgradeBin+" upgrade", pe.upgradeBin+" upgrade failed: %w", pe.upgradeBin, dnfUpgradeArgs(false, grant.SecurityOnly, skip, nil)...); abort {
						stepErr = err
					}
				}
				if stepErr == nil && skip != "" {
					noteDNFSkipped(sink, lastStepOutput, dryRun)
				}
			}
		} else {
			if len(packageNames) == 0 {
				sink.Flush()
				return errors.New(packageNamesRequired)
			}
			switch pkgManager {
			case "apt":
				if dryRun {
					args := aptOnlyUpgradeArgs(true, aptDisableRetries, pinned(req, "="))
					if err, abort := runStep(false, "apt-get -s --only-upgrade install", "apt-get -s --only-upgrade install failed: %w", "apt-get", args...); abort {
						stepErr = err
					}
				} else {
					args := apt(aptOnlyUpgradeArgs(false, aptDisableRetries, pinned(req, "="))...)
					if err, abort := runStep(false, "apt-get --only-upgrade install", "apt-get --only-upgrade install failed: %w", "apt-get", args...); abort {
						stepErr = err
					}
				}
			case "pkg":
				if len(pe.freeBSDPkgTargets) > 0 {
					if dryRun {
						args := append([]string{"install", "-n"}, pe.freeBSDPkgTargets...)
						if err, abort := runStep(true, "pkg install -n", "pkg install -n failed: %w", pe.upgradeBin, args...); abort {
							stepErr = err
						}
					} else {
						args := append([]string{"install", "-y"}, pe.freeBSDPkgTargets...)
						if err, abort := runStep(false, "pkg install", "pkg install failed: %w", pe.upgradeBin, args...); abort {
							stepErr = err
						}
					}
				}
			default: // dnf, yum; pacman is refused above
				// "install" on an already-installed package is a no-op on
				// dnf/yum, unlike apt-get install which upgrades it.
				if dryRun {
					args := dnfUpgradeArgs(true, grant.SecurityOnly, "", pinned(req, "-"))
					if err, abort := runStep(true, pe.upgradeBin+" upgrade --assumeno", pe.upgradeBin+" upgrade --assumeno failed: %w", pe.upgradeBin, args...); abort {
						stepErr = err
					}
				} else {
					args := dnfUpgradeArgs(false, grant.SecurityOnly, "", pinned(req, "-"))
					if err, abort := runStep(false, pe.upgradeBin+" upgrade", pe.upgradeBin+" upgrade failed: %w", pe.upgradeBin, args...); abort {
						stepErr = err
					}
				}
			}
		}
	}

	if stepErr == nil && req.WantsCleanup() {
		applyCleanupVerdict(req, grant, true, sink)
	}
	if (stepErr == nil && req.WantsCleanup()) || (req.AptLockWaitSeconds > 0 && pkgManager != "apt") {
		steps, notes := cleanupPlan(pkgManager, pe.upgradeBin, req, lockArgs)
		for _, n := range notes {
			sink.WriteString(runOptionsNote(n))
		}
		if stepErr == nil {
			runCleanup(ctx, sink, pe.env, pkgManager, steps)
		}
	}

	return stepErr
}

// The final stage gets its own deadline, started after the run: a run lasts far longer.
var (
	windowsFinalTimeout = 2 * time.Minute
	runWindowsPatch     = packages.RunWindowsPatch
)

// runPatchWindows runs a Windows patch run. A stop cancels searches and downloads between
// items but never an install in progress.
func runPatchWindows(patchRunID string, req packages.WindowsPatchRequest, parseErr string) error {
	runCtx, runCancel := context.WithTimeout(context.Background(), packages.WindowsRunLimit(req))
	defer runCancel()
	stopCtx, stopCancel := context.WithCancel(runCtx)
	defer stopCancel()
	patchRunCancels.Store(patchRunID, stopCancel)
	defer patchRunCancels.Delete(patchRunID)

	httpClient := client.New(cfgManager, logger)

	if parseErr != "" {
		patchRunStopped.Delete(patchRunID)
		failCtx, failCancel := context.WithTimeout(context.Background(), windowsFinalTimeout)
		defer failCancel()
		if err := httpClient.SendPatchOutput(failCtx, patchRunID, "failed", "", parseErr); err != nil {
			logger.WithError(err).Warn("Failed to send patch failed output to server")
		}
		return errors.New(parseErr)
	}

	if err := httpClient.SendPatchOutput(runCtx, patchRunID, "started", "", ""); err != nil {
		logger.WithError(err).Warn("Failed to send patch started to server")
	}

	var fullOutput strings.Builder
	sink := newStreamSink(httpClient, patchRunID, &fullOutput)
	hooks := packages.WindowsPatchHooks{
		Output: sink.WriteString,
		PostItems: func(items []models.PatchRunItem) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := httpClient.SendPatchRunItems(ctx, patchRunID, items); err != nil {
				logger.WithError(err).WithField("patch_run_id", logutil.Sanitize(patchRunID)).Warn("Failed to send patch run items")
			}
		},
		Stopped: func() bool {
			_, ok := patchRunStopped.Load(patchRunID)
			return ok
		},
		RebootRequired: func() bool {
			required, _ := system.New(logger).CheckRebootRequired()
			return required
		},
	}
	apps := func() []models.Package {
		return packages.NewWindowsManager(logger).UpdatableWingetApps()
	}
	res := runWindowsPatch(runCtx, stopCtx, req, hooks, apps)
	_, wasStopped := patchRunStopped.LoadAndDelete(patchRunID)

	var stageErr error
	if res.Stage == "failed" {
		stageErr = errors.New(res.ErrorMessage)
	}
	sink.WriteString(patchRunTrailer(wasStopped, stageErr, req.DryRun))
	sink.Flush()

	var reboot *bool
	if !req.DryRun {
		reboot = &res.RebootRequired
	}
	finalCtx, finalCancel := context.WithTimeout(context.Background(), windowsFinalTimeout)
	defer finalCancel()
	finalErr := httpClient.SendPatchFinal(finalCtx, patchRunID, res.Stage, fullOutput.String(), res.ErrorMessage, reboot)
	if finalErr != nil {
		logger.WithError(finalErr).Warn("Failed to send Windows patch output to server")
	}

	if !req.DryRun {
		logger.Info("Sending post-patch report to refresh package lists...")
		reportDone := make(chan error, 1)
		go func() { reportDone <- sendReport(false) }()
		select {
		case err := <-reportDone:
			if err != nil {
				warnUnlessStopping(err, "Post-patch report failed")
			} else {
				logger.Info("Post-patch report sent successfully")
			}
		case <-time.After(2 * time.Minute):
			logger.Warn("Post-patch report timed out after 2 minutes; will retry on next scheduled report")
		}
	}

	switch {
	case wasStopped:
		return errPatchRunStopped
	case stageErr != nil:
		return stageErr
	}
	return finalErr
}

// applyConfig applies a full config update from the server and restarts the service.
func applyConfig(cfg map[string]interface{}) error {
	if cfg == nil {
		return fmt.Errorf("config is nil")
	}
	logger.Info("Applying configuration from server...")

	// Apply docker
	if v, ok := cfg["docker"]; ok {
		if b, ok := v.(bool); ok {
			if err := cfgManager.SetIntegrationEnabled("docker", b); err != nil {
				return fmt.Errorf("set docker: %w", err)
			}
			logger.WithField("enabled", b).Info("Docker integration updated")
		}
	}

	// Apply compliance (can be bool, string "on-demand", or nested map)
	complianceVal := cfg["compliance"]
	if complianceVal != nil {
		var mode config.ComplianceMode
		modeVal := complianceVal
		if nm, ok := complianceVal.(map[string]interface{}); ok {
			modeVal = nm["enabled"]
		}
		switch val := modeVal.(type) {
		case bool:
			if val {
				mode = config.ComplianceEnabled
			} else {
				mode = config.ComplianceDisabled
			}
		case string:
			switch val {
			case "on-demand", "on_demand":
				mode = config.ComplianceOnDemand
			case "true":
				mode = config.ComplianceEnabled
			case "false":
				mode = config.ComplianceDisabled
			default:
				mode = config.ComplianceOnDemand
			}
		default:
			logger.WithField("compliance", logutil.Sanitize(fmt.Sprintf("%v", complianceVal))).Warn("Unknown compliance value type, skipping")
		}
		if mode != "" {
			if err := cfgManager.SetComplianceMode(mode); err != nil {
				return fmt.Errorf("set compliance mode: %w", err)
			}
			logger.WithField("mode", logutil.Sanitize(string(mode))).Info("Compliance mode updated")
		}
	}

	// Apply compliance scanner toggles (flat keys or nested under compliance)
	openscap := cfgManager.GetComplianceOpenscapEnabled()
	dockerBench := cfgManager.GetComplianceDockerBenchEnabled()
	if v, ok := cfg["compliance_openscap_enabled"]; ok {
		if b, ok := v.(bool); ok {
			openscap = b
		}
	} else if nm, ok := cfg["compliance"].(map[string]interface{}); ok {
		if v, ok := nm["openscap_enabled"]; ok {
			if b, ok := v.(bool); ok {
				openscap = b
			}
		}
	}
	if v, ok := cfg["compliance_docker_bench_enabled"]; ok {
		if b, ok := v.(bool); ok {
			dockerBench = b
		}
	} else if nm, ok := cfg["compliance"].(map[string]interface{}); ok {
		if v, ok := nm["docker_bench_enabled"]; ok {
			if b, ok := v.(bool); ok {
				dockerBench = b
			}
		}
	}
	if err := cfgManager.SetComplianceScanners(openscap, dockerBench); err != nil {
		return fmt.Errorf("set compliance scanners: %w", err)
	}
	logger.WithFields(logutil.SanitizeMap(map[string]interface{}{"openscap": openscap, "docker_bench": dockerBench})).Info("Compliance scanner toggles updated")

	logger.Info("Config updated, restarting patchmon-agent service...")
	return restartService("", "")
}

// sendComplianceProgress sends a progress update via the global channel
func sendComplianceProgress(phase, profileName, message string, progress float64, errMsg string) {
	select {
	case complianceProgressChan <- ComplianceScanProgress{
		Phase:       phase,
		ProfileName: profileName,
		Message:     message,
		Progress:    progress,
		Error:       errMsg,
	}:
		// Successfully sent
	default:
		// Channel full or no listener, skip to avoid blocking
		logger.Debug("Compliance progress channel full, skipping update")
	}
}

// runComplianceScanWithOptions runs an on-demand compliance scan with options and sends results to server.
// ctx can be cancelled from the server (e.g. user clicks Cancel) to abort the scan.
// Run scan now works for both on-demand and scheduled compliance modes.
func runComplianceScanWithOptions(ctx context.Context, options *models.ComplianceScanOptions) error {
	defer statusRecordCompliance()
	profileName := options.ProfileID
	if profileName == "" {
		profileName = "default"
	}

	// Run scan now works for both on-demand and scheduled compliance modes.
	// Only reject if compliance is disabled.
	if !cfgManager.IsIntegrationEnabled("compliance") {
		sendComplianceProgress("failed", profileName, "Compliance scanning is disabled", 0, "compliance integration is not enabled")
		return fmt.Errorf("compliance integration is not enabled")
	}

	logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
		"profile_id":         options.ProfileID,
		"enable_remediation": options.EnableRemediation,
	})).Info("Starting on-demand compliance scan")

	// Send progress: started
	sendComplianceProgress("started", profileName, "Initializing compliance scan...", 5, "")

	// Create compliance integration
	complianceInteg := compliance.New(logger)
	// Set Docker integration status - Docker Bench only runs if Docker integration is enabled
	complianceInteg.SetDockerIntegrationEnabled(cfgManager.IsIntegrationEnabled("docker"))

	if !complianceInteg.IsAvailable() {
		sendComplianceProgress("failed", profileName, "Compliance scanning not available", 0, "compliance scanning not available on this system")
		return fmt.Errorf("compliance scanning not available on this system")
	}

	// Send progress: evaluating
	evaluatingMsg := "Running OpenSCAP evaluation (this may take several minutes)..."
	if runtime.GOOS == "darwin" {
		evaluatingMsg = "Running NIST mSCP evaluation (this may take a few minutes)..."
	}
	sendComplianceProgress("evaluating", profileName, evaluatingMsg, 15, "")

	// Run the scan with options (25 min max; ctx can cancel earlier)
	scanCtx, timeoutCancel := context.WithTimeout(ctx, 25*time.Minute)
	defer timeoutCancel()

	integrationData, err := complianceInteg.CollectWithOptions(scanCtx, options)
	if errors.Is(err, procgroup.ErrStopping) {
		return err
	}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			sendComplianceProgress("cancelled", profileName, "Scan cancelled", 0, "")
			return err
		}
		sendComplianceProgress("failed", profileName, "Scan failed", 0, err.Error())
		return fmt.Errorf("compliance scan failed: %w", err)
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		sendComplianceProgress("cancelled", profileName, "Scan cancelled", 0, "")
		return ctx.Err()
	}

	// Send progress: parsing
	sendComplianceProgress("parsing", profileName, "Processing scan results...", 80, "")

	// Extract compliance data
	complianceData, ok := integrationData.Data.(*models.ComplianceData)
	if !ok {
		sendComplianceProgress("failed", profileName, "Failed to extract compliance data", 0, "failed to extract compliance data")
		return fmt.Errorf("failed to extract compliance data")
	}

	if len(complianceData.Scans) == 0 {
		logger.Info("No compliance scans to send")
		sendComplianceProgress("completed", profileName, "Scan completed (no results)", 100, "")
		return nil
	}

	// Send progress: sending
	sendComplianceProgress("sending", profileName, "Uploading results to server...", 90, "")

	// Get system info
	systemDetector := system.New(logger)
	hostname, _ := systemDetector.GetHostname()
	machineID := systemDetector.GetMachineID()

	// Create payload
	payload := &models.CompliancePayload{
		ComplianceData: *complianceData,
		Hostname:       hostname,
		MachineID:      machineID,
		AgentVersion:   pkgversion.Version,
		ScanType:       "on-demand",
	}

	// Debug: log what we're about to send
	for i, scan := range payload.Scans {
		statusCounts := map[string]int{}
		for _, r := range scan.Results {
			statusCounts[r.Status]++
		}
		logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
			"scan_index":      i,
			"profile_name":    scan.ProfileName,
			"profile_type":    scan.ProfileType,
			"total_results":   len(scan.Results),
			"result_statuses": statusCounts,
			"scan_passed":     scan.Passed,
			"scan_failed":     scan.Failed,
			"scan_warnings":   scan.Warnings,
			"scan_skipped":    scan.Skipped,
		})).Info("DEBUG: Compliance payload scan details before sending")
	}

	// Send to server
	httpClient := client.New(cfgManager, logger)
	sendCtx, sendCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer sendCancel()

	response, err := httpClient.SendComplianceData(sendCtx, payload)
	if errors.Is(err, procgroup.ErrStopping) {
		return err
	}
	if err != nil {
		sendComplianceProgress("failed", profileName, "Failed to send results", 0, err.Error())
		return fmt.Errorf("failed to send compliance data: %w", err)
	}

	// Send progress: completed with score
	score := float64(0)
	if len(complianceData.Scans) > 0 {
		score = complianceData.Scans[0].Score
	}
	completedMsg := fmt.Sprintf("Scan completed! Score: %.1f%%", score)
	sendComplianceProgress("completed", profileName, completedMsg, 100, "")

	logFields := map[string]interface{}{
		"scans_received": response.ScansReceived,
		"message":        response.Message,
	}
	if options.EnableRemediation {
		logFields["remediation_enabled"] = true
	}
	logger.WithFields(logFields).Info("On-demand compliance scan results sent to server")

	return nil
}

// runDockerImageScan runs a CVE scan on Docker images using oscap-docker
func runDockerImageScan(imageName, containerName string, scanAllImages bool) error {
	logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
		"image_name":      imageName,
		"container_name":  containerName,
		"scan_all_images": scanAllImages,
	})).Info("Starting Docker image CVE scan")

	// Check if Docker integration is enabled
	if !cfgManager.IsIntegrationEnabled("docker") {
		return fmt.Errorf("docker integration is not enabled")
	}

	// Check if compliance integration is enabled (required for oscap-docker)
	if !cfgManager.IsIntegrationEnabled("compliance") {
		return fmt.Errorf("compliance integration is not enabled (required for oscap-docker)")
	}

	// Create oscap-docker scanner
	oscapDockerScanner := compliance.NewOscapDockerScanner(logger)
	if !oscapDockerScanner.IsAvailable() {
		sendComplianceProgress("failed", "Docker Image CVE Scan", "oscap-docker not available", 0, "oscap-docker is not installed or Docker is not running")
		return fmt.Errorf("oscap-docker is not available")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	var scans []*models.ComplianceScan

	if scanAllImages {
		// Scan all Docker images
		sendComplianceProgress("started", "Docker Image CVE Scan", "Scanning all Docker images for CVEs...", 5, "")

		results, err := oscapDockerScanner.ScanAllImages(ctx)
		if err != nil {
			sendComplianceProgress("failed", "Docker Image CVE Scan", "Failed to scan images", 0, err.Error())
			return fmt.Errorf("failed to scan all images: %w", err)
		}
		scans = results
	} else if imageName != "" {
		// Scan specific image
		sendComplianceProgress("started", "Docker Image CVE Scan", fmt.Sprintf("Scanning image %s for CVEs...", imageName), 5, "")

		scan, err := oscapDockerScanner.ScanImage(ctx, imageName)
		if err != nil {
			sendComplianceProgress("failed", "Docker Image CVE Scan", "Failed to scan image", 0, err.Error())
			return fmt.Errorf("failed to scan image %s: %w", imageName, err)
		}
		scans = append(scans, scan)
	} else if containerName != "" {
		// Scan specific container
		sendComplianceProgress("started", "Docker Image CVE Scan", fmt.Sprintf("Scanning container %s for CVEs...", containerName), 5, "")

		scan, err := oscapDockerScanner.ScanContainer(ctx, containerName)
		if err != nil {
			sendComplianceProgress("failed", "Docker Image CVE Scan", "Failed to scan container", 0, err.Error())
			return fmt.Errorf("failed to scan container %s: %w", containerName, err)
		}
		scans = append(scans, scan)
	} else {
		return fmt.Errorf("no image or container specified for scan")
	}

	if len(scans) == 0 {
		sendComplianceProgress("completed", "Docker Image CVE Scan", "No images to scan", 100, "")
		logger.Info("No Docker images to scan")
		return nil
	}

	// Send progress: parsing
	sendComplianceProgress("parsing", "Docker Image CVE Scan", "Processing scan results...", 80, "")

	// Convert pointer slice to value slice for ComplianceData
	scanValues := make([]models.ComplianceScan, len(scans))
	for i, scan := range scans {
		scanValues[i] = *scan
	}

	// Create compliance data structure
	complianceData := &models.ComplianceData{
		Scans: scanValues,
	}

	// Send progress: sending
	sendComplianceProgress("sending", "Docker Image CVE Scan", "Uploading results to server...", 90, "")

	// Get system info
	systemDetector := system.New(logger)
	hostname, _ := systemDetector.GetHostname()
	machineID := systemDetector.GetMachineID()

	// Create payload
	payload := &models.CompliancePayload{
		ComplianceData: *complianceData,
		Hostname:       hostname,
		MachineID:      machineID,
		AgentVersion:   pkgversion.Version,
	}

	// Send to server
	httpClient := client.New(cfgManager, logger)
	sendCtx, sendCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer sendCancel()

	response, err := httpClient.SendComplianceData(sendCtx, payload)
	if err != nil {
		sendComplianceProgress("failed", "Docker Image CVE Scan", "Failed to send results", 0, err.Error())
		return fmt.Errorf("failed to send Docker image scan data: %w", err)
	}

	// Send progress: completed
	totalCVEs := 0
	for _, scan := range scans {
		totalCVEs += scan.Failed
	}
	completedMsg := fmt.Sprintf("Scan completed! Found %d CVEs across %d images", totalCVEs, len(scans))
	sendComplianceProgress("completed", "Docker Image CVE Scan", completedMsg, 100, "")

	logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
		"scans_received": response.ScansReceived,
		"images_scanned": len(scans),
		"cves_found":     totalCVEs,
	})).Info("Docker image CVE scan results sent to server")

	return nil
}

// validateSSHProxyHost validates SSH proxy host to prevent injection
func validateSSHProxyHost(host string) error {
	if host == "" {
		return fmt.Errorf("host is required")
	}
	if len(host) > 255 {
		return fmt.Errorf("host too long (max 255 chars)")
	}
	// Allow localhost, IP addresses, and valid hostnames
	validHostPattern := regexp.MustCompile(`^([a-zA-Z0-9]([a-zA-Z0-9\-]{0,61}[a-zA-Z0-9])?\.)*[a-zA-Z0-9]([a-zA-Z0-9\-]{0,61}[a-zA-Z0-9])?$|^localhost$|^(\d{1,3}\.){3}\d{1,3}$`)
	if !validHostPattern.MatchString(host) {
		return fmt.Errorf("invalid host format")
	}
	// Deny link-local literals (169.254.0.0/16, fe80::/10): these reach cloud
	// instance metadata services and are never a legitimate proxy target.
	if ip := net.ParseIP(host); ip != nil && (ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()) {
		return fmt.Errorf("link-local addresses are not allowed")
	}
	return nil
}

// SSH proxy session management
type sshProxySession struct {
	client    *ssh.Client
	session   *ssh.Session
	stdin     io.WriteCloser
	stdout    io.Reader
	stderr    io.Reader
	conn      *websocket.Conn
	sessionID string
	mu        sync.Mutex
}

var sshProxySessions = make(map[string]*sshProxySession)
var sshProxySessionsMu sync.RWMutex

// sendSSHProxyMessage sends a message to backend via WebSocket
func sendSSHProxyMessage(conn *websocket.Conn, msgType string, sessionID string, data interface{}) {
	msg := map[string]interface{}{
		"type":       msgType,
		"session_id": sessionID,
	}
	if data != nil {
		msg["data"] = data
	}
	if msgType == "ssh_proxy_error" {
		if errMsg, ok := data.(string); ok {
			msg["message"] = errMsg
		}
	}
	msgJSON, err := json.Marshal(msg)
	if err != nil {
		logger.WithError(err).Error("Failed to marshal SSH proxy message")
		return
	}
	if err := writeWebSocketTextMessage(conn, msgJSON); err != nil {
		logger.WithError(err).Error("Failed to send SSH proxy message")
	}
}

func sendSSHProxyError(conn *websocket.Conn, sessionID string, message string) {
	sendSSHProxyMessage(conn, "ssh_proxy_error", sessionID, message)
}

func sendSSHProxyData(conn *websocket.Conn, sessionID string, data string) {
	sendSSHProxyMessage(conn, "ssh_proxy_data", sessionID, data)
}

func sendSSHProxyConnected(conn *websocket.Conn, sessionID string) {
	sendSSHProxyMessage(conn, "ssh_proxy_connected", sessionID, nil)
}

func sendSSHProxyClosed(conn *websocket.Conn, sessionID string) {
	sendSSHProxyMessage(conn, "ssh_proxy_closed", sessionID, nil)
}

// handleSSHProxy establishes SSH connection and manages proxy session
func handleSSHProxy(m wsMsg, conn *websocket.Conn) {
	sessionID := m.sshProxySessionID
	host := m.sshProxyHost
	if host == "" {
		host = "localhost"
	}
	port := m.sshProxyPort
	if port == 0 {
		port = 22
	}
	username := m.sshProxyUsername
	if username == "" {
		username = "root"
	}

	logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
		"session_id": sessionID,
		"host":       host,
		"port":       port,
		"username":   username,
	})).Info("Establishing SSH proxy connection")

	hostKeyCB, err := agentHostKeyCallback(agentKnownHostsPath())
	if err != nil {
		logger.WithError(err).Error("Failed to initialise SSH host key verification")
		sendSSHProxyError(conn, sessionID, "Failed to initialise host key verification")
		return
	}

	// Create SSH client config
	config := &ssh.ClientConfig{
		User:            username,
		HostKeyCallback: hostKeyCB,
		Timeout:         20 * time.Second,
	}

	// Set up authentication
	if m.sshProxyPrivateKey != "" {
		// Use private key authentication
		signer, err := ssh.ParsePrivateKey([]byte(m.sshProxyPrivateKey))
		if err != nil && m.sshProxyPassphrase != "" {
			// Try with passphrase
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(m.sshProxyPrivateKey), []byte(m.sshProxyPassphrase))
		}
		if err != nil {
			logger.WithError(err).Error("Failed to parse SSH private key")
			sendSSHProxyError(conn, sessionID, fmt.Sprintf("Failed to parse private key: %v", err))
			return
		}
		config.Auth = []ssh.AuthMethod{ssh.PublicKeys(signer)}
	} else if m.sshProxyPassword != "" {
		// Use password authentication
		config.Auth = []ssh.AuthMethod{ssh.Password(m.sshProxyPassword)}
	} else {
		sendSSHProxyError(conn, sessionID, "No authentication method provided (password or private key required)")
		return
	}

	// Connect to SSH server
	address := net.JoinHostPort(host, strconv.Itoa(port))
	client, err := ssh.Dial("tcp", address, config)
	if err != nil {
		logger.WithError(err).Error("Failed to connect to SSH server")
		sendSSHProxyError(conn, sessionID, fmt.Sprintf("Failed to connect: %v", err))
		return
	}

	// Create session
	session, err := client.NewSession()
	if err != nil {
		if closeErr := client.Close(); closeErr != nil {
			logger.WithError(closeErr).Warn("Failed to close SSH client after session creation error")
		}
		logger.WithError(err).Error("Failed to create SSH session")
		sendSSHProxyError(conn, sessionID, fmt.Sprintf("Failed to create session: %v", err))
		return
	}

	// Set up terminal
	terminal := m.sshProxyTerminal
	if terminal == "" {
		terminal = "xterm-256color"
	}
	cols := m.sshProxyCols
	if cols == 0 {
		cols = 80
	}
	rows := m.sshProxyRows
	if rows == 0 {
		rows = 24
	}

	// Request PTY
	if err := session.RequestPty(terminal, rows, cols, ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}); err != nil {
		if closeErr := session.Close(); closeErr != nil {
			logger.WithError(closeErr).Warn("Failed to close session after PTY request error")
		}
		if closeErr := client.Close(); closeErr != nil {
			logger.WithError(closeErr).Warn("Failed to close client after PTY request error")
		}
		logger.WithError(err).Error("Failed to request PTY")
		sendSSHProxyError(conn, sessionID, fmt.Sprintf("Failed to request PTY: %v", err))
		return
	}

	// Set up stdin, stdout, stderr
	stdin, err := session.StdinPipe()
	if err != nil {
		if closeErr := session.Close(); closeErr != nil {
			logger.WithError(closeErr).Warn("Failed to close session after stdin pipe error")
		}
		if closeErr := client.Close(); closeErr != nil {
			logger.WithError(closeErr).Warn("Failed to close client after stdin pipe error")
		}
		logger.WithError(err).Error("Failed to get stdin pipe")
		sendSSHProxyError(conn, sessionID, fmt.Sprintf("Failed to get stdin: %v", err))
		return
	}

	stdout, err := session.StdoutPipe()
	if err != nil {
		if closeErr := stdin.Close(); closeErr != nil {
			logger.WithError(closeErr).Warn("Failed to close stdin after stdout pipe error")
		}
		if closeErr := session.Close(); closeErr != nil {
			logger.WithError(closeErr).Warn("Failed to close session after stdout pipe error")
		}
		if closeErr := client.Close(); closeErr != nil {
			logger.WithError(closeErr).Warn("Failed to close client after stdout pipe error")
		}
		logger.WithError(err).Error("Failed to get stdout pipe")
		sendSSHProxyError(conn, sessionID, fmt.Sprintf("Failed to get stdout: %v", err))
		return
	}

	stderr, err := session.StderrPipe()
	if err != nil {
		if closeErr := stdin.Close(); closeErr != nil {
			logger.WithError(closeErr).Warn("Failed to close stdin after stderr pipe error")
		}
		if closeErr := session.Close(); closeErr != nil {
			logger.WithError(closeErr).Warn("Failed to close session after stderr pipe error")
		}
		if closeErr := client.Close(); closeErr != nil {
			logger.WithError(closeErr).Warn("Failed to close client after stderr pipe error")
		}
		logger.WithError(err).Error("Failed to get stderr pipe")
		sendSSHProxyError(conn, sessionID, fmt.Sprintf("Failed to get stderr: %v", err))
		return
	}

	// Start shell
	if err := session.Shell(); err != nil {
		if closeErr := stdin.Close(); closeErr != nil {
			logger.WithError(closeErr).Warn("Failed to close stdin after shell start error")
		}
		if closeErr := session.Close(); closeErr != nil {
			logger.WithError(closeErr).Warn("Failed to close session after shell start error")
		}
		if closeErr := client.Close(); closeErr != nil {
			logger.WithError(closeErr).Warn("Failed to close client after shell start error")
		}
		logger.WithError(err).Error("Failed to start shell")
		sendSSHProxyError(conn, sessionID, fmt.Sprintf("Failed to start shell: %v", err))
		return
	}

	// Create session object
	proxySession := &sshProxySession{
		client:    client,
		session:   session,
		stdin:     stdin,
		stdout:    stdout,
		stderr:    stderr,
		conn:      conn,
		sessionID: sessionID,
	}

	// Store session
	sshProxySessionsMu.Lock()
	sshProxySessions[sessionID] = proxySession
	sshProxySessionsMu.Unlock()

	// Send connected message
	sendSSHProxyConnected(conn, sessionID)

	// Forward stdout to WebSocket
	go func() {
		buffer := make([]byte, 4096)
		for {
			n, err := stdout.Read(buffer)
			if n > 0 {
				sendSSHProxyData(conn, sessionID, string(buffer[:n]))
			}
			if err != nil {
				if err != io.EOF {
					logger.WithError(err).Error("Error reading from SSH stdout")
				}
				break
			}
		}
		// Clean up on stdout close
		handleSSHProxyDisconnect(wsMsg{sshProxySessionID: sessionID}, conn)
	}()

	// Forward stderr to WebSocket
	go func() {
		buffer := make([]byte, 4096)
		for {
			n, err := stderr.Read(buffer)
			if n > 0 {
				sendSSHProxyData(conn, sessionID, string(buffer[:n]))
			}
			if err != nil {
				if err != io.EOF {
					logger.WithError(err).Error("Error reading from SSH stderr")
				}
				break
			}
		}
	}()

	// Wait for session to end
	go func() {
		err := session.Wait()
		if err != nil {
			logger.WithError(err).Debug("SSH session ended with error")
		}
		handleSSHProxyDisconnect(wsMsg{sshProxySessionID: sessionID}, conn)
	}()
}

// handleSSHProxyInput sends input to SSH session
func handleSSHProxyInput(m wsMsg, _ *websocket.Conn) {
	sshProxySessionsMu.RLock()
	proxySession, exists := sshProxySessions[m.sshProxySessionID]
	sshProxySessionsMu.RUnlock()

	if !exists {
		logger.WithField("session_id", logutil.Sanitize(m.sshProxySessionID)).Warn("SSH proxy session not found for input")
		return
	}

	proxySession.mu.Lock()
	defer proxySession.mu.Unlock()

	if proxySession.stdin != nil {
		if _, err := proxySession.stdin.Write([]byte(m.sshProxyData)); err != nil {
			logger.WithError(err).Error("Failed to write to SSH stdin")
		}
	}
}

// handleSSHProxyResize resizes SSH terminal
func handleSSHProxyResize(m wsMsg, _ *websocket.Conn) {
	sshProxySessionsMu.RLock()
	proxySession, exists := sshProxySessions[m.sshProxySessionID]
	sshProxySessionsMu.RUnlock()

	if !exists {
		logger.WithField("session_id", logutil.Sanitize(m.sshProxySessionID)).Warn("SSH proxy session not found for resize")
		return
	}

	cols := m.sshProxyCols
	if cols == 0 {
		cols = 80
	}
	rows := m.sshProxyRows
	if rows == 0 {
		rows = 24
	}

	if proxySession.session != nil {
		if err := proxySession.session.WindowChange(rows, cols); err != nil {
			logger.WithError(err).Error("Failed to resize SSH terminal")
		}
	}
}

// handleSSHProxyDisconnect closes SSH session
func handleSSHProxyDisconnect(m wsMsg, conn *websocket.Conn) {
	sshProxySessionsMu.Lock()
	proxySession, exists := sshProxySessions[m.sshProxySessionID]
	if exists {
		delete(sshProxySessions, m.sshProxySessionID)
	}
	sshProxySessionsMu.Unlock()

	if !exists {
		return
	}

	logger.WithField("session_id", logutil.Sanitize(m.sshProxySessionID)).Info("Closing SSH proxy session")

	// Close stdin
	if proxySession.stdin != nil {
		if err := proxySession.stdin.Close(); err != nil {
			logger.WithError(err).Warn("Failed to close SSH proxy stdin")
		}
	}

	// Close session
	if proxySession.session != nil {
		if err := proxySession.session.Close(); err != nil {
			logger.WithError(err).Warn("Failed to close SSH proxy session")
		}
	}

	// Close client
	if proxySession.client != nil {
		if err := proxySession.client.Close(); err != nil {
			logger.WithError(err).Warn("Failed to close SSH proxy client")
		}
	}

	// Send closed message
	sendSSHProxyClosed(conn, m.sshProxySessionID)
}

// RDP proxy session management (raw TCP stream to localhost:3389)
type rdpProxySession struct {
	// tcp is read without mu so a close never waits behind a blocked Write.
	tcp       atomic.Pointer[net.Conn]
	conn      *websocket.Conn
	sessionID string
	mu        sync.Mutex
}

func (ps *rdpProxySession) tcpConnection() net.Conn {
	if c := ps.tcp.Load(); c != nil {
		return *c
	}
	return nil
}

var rdpProxySessions = make(map[string]*rdpProxySession)
var rdpProxySessionsMu sync.RWMutex

func sendRDPProxyMessage(conn *websocket.Conn, msgType string, sessionID string, data interface{}) {
	msg := map[string]interface{}{
		"type":       msgType,
		"session_id": sessionID,
	}
	if data != nil {
		msg["data"] = data
	}
	if msgType == "rdp_proxy_error" {
		if errMsg, ok := data.(string); ok {
			msg["message"] = errMsg
		}
	}
	msgJSON, err := json.Marshal(msg)
	if err != nil {
		logger.WithError(err).Error("Failed to marshal RDP proxy message")
		return
	}
	if err := writeWebSocketTextMessage(conn, msgJSON); err != nil {
		logger.WithError(err).Error("Failed to send RDP proxy message")
	}
}

func sendRDPProxyError(conn *websocket.Conn, sessionID string, message string) {
	sendRDPProxyMessage(conn, "rdp_proxy_error", sessionID, message)
}

func sendRDPProxyData(conn *websocket.Conn, sessionID string, data string) {
	sendRDPProxyMessage(conn, "rdp_proxy_data", sessionID, data)
}

func sendRDPProxyConnected(conn *websocket.Conn, sessionID string) {
	sendRDPProxyMessage(conn, "rdp_proxy_connected", sessionID, nil)
}

func sendRDPProxyClosed(conn *websocket.Conn, sessionID string) {
	sendRDPProxyMessage(conn, "rdp_proxy_closed", sessionID, nil)
}

func handleRDPProxy(m wsMsg, conn *websocket.Conn) {
	sessionID := m.rdpProxySessionID
	host := m.rdpProxyHost
	if host == "" {
		host = "localhost"
	}
	port := m.rdpProxyPort
	if port <= 0 {
		port = 3389
	}

	logger.WithFields(logutil.SanitizeMap(map[string]interface{}{
		"session_id": sessionID,
		"host":       host,
		"port":       port,
	})).Info("Establishing RDP proxy connection")

	// Registered synchronously, before the dial goroutine, so an rdp_proxy_disconnect
	// processed right after this message is not lost.
	proxySession := &rdpProxySession{
		conn:      conn,
		sessionID: sessionID,
	}
	rdpProxySessionsMu.Lock()
	rdpProxySessions[sessionID] = proxySession
	rdpProxySessionsMu.Unlock()

	go dialRDPProxy(proxySession, host, port)
}

func dialRDPProxy(proxySession *rdpProxySession, host string, port int) {
	sessionID := proxySession.sessionID
	conn := proxySession.conn
	// Dial localhost:3389. Kept at 8s so the server's 12s handshake budget has
	// room for the WebSocket round trip; a slow-to-accept TermService still gets
	// through, and an actually-closed port fails fast with a specific error
	// (rdp_port_unreachable) instead of a generic agent-timeout.
	address := net.JoinHostPort(host, strconv.Itoa(port))
	tcpConn, err := net.DialTimeout("tcp", address, 8*time.Second)
	if err != nil {
		rdpProxySessionsMu.Lock()
		if rdpProxySessions[sessionID] == proxySession {
			delete(rdpProxySessions, sessionID)
		}
		rdpProxySessionsMu.Unlock()
		logger.WithError(err).Error("Failed to connect to RDP server")
		sendRDPProxyError(conn, sessionID, fmt.Sprintf("Failed to connect: %v", err))
		return
	}

	rdpProxySessionsMu.Lock()
	if rdpProxySessions[sessionID] != proxySession {
		rdpProxySessionsMu.Unlock()
		_ = tcpConn.Close()
		logger.WithField("session_id", logutil.Sanitize(sessionID)).Info("RDP proxy session cancelled before it connected")
		return
	}
	proxySession.tcp.Store(&tcpConn)
	rdpProxySessionsMu.Unlock()

	sendRDPProxyConnected(conn, sessionID)

	// Forward TCP -> WebSocket (base64)
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := tcpConn.Read(buf)
			if n > 0 {
				sendRDPProxyData(conn, sessionID, base64.StdEncoding.EncodeToString(buf[:n]))
			}
			if err != nil {
				if err != io.EOF {
					logger.WithError(err).Debug("RDP proxy TCP read error")
				}
				break
			}
		}
		handleRDPProxyDisconnect(wsMsg{rdpProxySessionID: sessionID}, conn)
	}()

	// Wait for disconnect
	go func() {
		// Keep session alive until explicitly disconnected
		rdpProxySessionsMu.RLock()
		_, exists := rdpProxySessions[sessionID]
		rdpProxySessionsMu.RUnlock()
		for exists {
			time.Sleep(1 * time.Second)
			rdpProxySessionsMu.RLock()
			_, exists = rdpProxySessions[sessionID]
			rdpProxySessionsMu.RUnlock()
		}
	}()
}

func handleRDPProxyInput(m wsMsg, _ *websocket.Conn) {
	rdpProxySessionsMu.RLock()
	proxySession, exists := rdpProxySessions[m.rdpProxySessionID]
	rdpProxySessionsMu.RUnlock()

	if !exists {
		logger.WithField("session_id", logutil.Sanitize(m.rdpProxySessionID)).Warn("RDP proxy session not found for input")
		return
	}

	decoded, err := base64.StdEncoding.DecodeString(m.rdpProxyData)
	if err != nil {
		logger.WithError(err).Warn("Failed to decode RDP proxy input")
		return
	}

	proxySession.mu.Lock()
	defer proxySession.mu.Unlock()

	if tcpConn := proxySession.tcpConnection(); tcpConn != nil {
		if _, err := tcpConn.Write(decoded); err != nil {
			logger.WithError(err).Error("Failed to write to RDP TCP connection")
		}
	}
}

func handleRDPProxyDisconnect(m wsMsg, conn *websocket.Conn) {
	sessionID := m.rdpProxySessionID

	rdpProxySessionsMu.Lock()
	proxySession, exists := rdpProxySessions[sessionID]
	if exists {
		delete(rdpProxySessions, sessionID)
	}
	rdpProxySessionsMu.Unlock()

	if !exists {
		logger.WithField("session_id", logutil.Sanitize(sessionID)).Debug("RDP proxy session already closed")
		return
	}

	logger.WithField("session_id", logutil.Sanitize(sessionID)).Info("Closing RDP proxy session")

	if tcpConn := proxySession.tcpConnection(); tcpConn != nil {
		if err := tcpConn.Close(); err != nil {
			logger.WithError(err).Warn("Failed to close RDP proxy TCP connection")
		}
	}

	sendRDPProxyClosed(conn, sessionID)
}

// closeRDPProxySessionsForConn closes every RDP session bound to a WebSocket
// that has gone away; their data can no longer reach the server.
func closeRDPProxySessionsForConn(conn *websocket.Conn) {
	rdpProxySessionsMu.Lock()
	var stale []*rdpProxySession
	for id, ps := range rdpProxySessions {
		if ps.conn == conn {
			stale = append(stale, ps)
			delete(rdpProxySessions, id)
		}
	}
	rdpProxySessionsMu.Unlock()
	for _, ps := range stale {
		if tcpConn := ps.tcpConnection(); tcpConn != nil {
			_ = tcpConn.Close()
		}
	}
	if len(stale) > 0 {
		logger.WithField("sessions", len(stale)).Info("Closed RDP proxy sessions after WebSocket disconnect")
	}
}
