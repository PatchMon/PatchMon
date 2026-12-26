package commands

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"

	"patchmon-agent/ee/mscp"
	"patchmon-agent/internal/client"
	"patchmon-agent/internal/integrations/compliance/winbaseline"
	"patchmon-agent/pkg/models"
)

type builtInScanner interface {
	IsAvailable() bool
	UnavailableReason() string
	Version() string
	OSLabel() string
	Components() (map[string]string, string, string)
	Details() *models.ComplianceScannerDetails
}

// builtInBenchmark returns the scanner this platform carries inside the agent, its name and its
// install step, or nil where OpenSCAP is used.
func builtInBenchmark() (s builtInScanner, name, step string) {
	switch runtime.GOOS {
	case "darwin":
		return mscp.New(logger), "NIST mSCP", "verify_mscp"
	case "windows":
		return winbaseline.New(logger), "Microsoft security baseline", "verify_windows_baseline"
	}
	return nil, "", ""
}

func reportBuiltInIntegrationStatus(ctx context.Context, httpClient *client.Client, s builtInScanner) {
	components, status, message := s.Components()
	if err := httpClient.SendIntegrationSetupStatus(ctx, &models.IntegrationSetupStatus{
		Integration: "compliance",
		Enabled:     true,
		Status:      status,
		Message:     message,
		Components:  components,
		ScannerInfo: s.Details(),
	}); err != nil {
		logger.WithError(err).Warn("Failed to report compliance status on startup")
		return
	}
	logger.WithField("status", status).Info("Compliance integration status reported")
}

func runInstallBuiltIn(s builtInScanner, name, step string) error {
	httpClient := client.New(cfgManager, logger)
	enabled := cfgManager.IsIntegrationEnabled("compliance")
	now := time.Now().UTC().Format(time.RFC3339)
	events := []models.InstallEvent{{Step: "detect_os", Status: "done", Message: "Detected " + s.OSLabel(), Timestamp: now}}

	status, message := "ready", name+" content is built into the agent and ready"
	var runErr error
	var scannerInfo *models.ComplianceScannerDetails
	var components map[string]string
	if !enabled {
		status, message, runErr = "disabled", installRefusedMessage, errComplianceDisabled
		events = []models.InstallEvent{{Step: "complete", Status: "failed", Message: installRefusedMessage, Timestamp: now}}
	} else if s.IsAvailable() {
		events = append(events,
			models.InstallEvent{Step: step, Status: "done", Message: fmt.Sprintf("%s %s loaded", name, s.Version()), Timestamp: now},
			models.InstallEvent{Step: "complete", Status: "done", Message: "Installation complete - scanner is ready", Timestamp: now})
	} else {
		status, message = "error", name+" unavailable: "+s.UnavailableReason()
		runErr = errors.New(message)
		events = append(events,
			models.InstallEvent{Step: step, Status: "failed", Message: message, Timestamp: now},
			models.InstallEvent{Step: "complete", Status: "failed", Message: "Installation failed", Timestamp: now})
	}

	if enabled {
		components, _, _ = s.Components()
		scannerInfo = s.Details()
	}
	payload := &models.IntegrationSetupStatus{
		Integration:   "compliance",
		Enabled:       enabled,
		Status:        status,
		Message:       message,
		Components:    components,
		InstallEvents: events,
		ScannerInfo:   scannerInfo,
	}
	final := *payload
	lastInstallOutcome.Store(&final)
	send := func() error {
		payload.InstallJobID = currentInstallJobID()
		return httpClient.SendIntegrationSetupStatus(context.Background(), payload)
	}
	if err := retrySend(installStatusSendAttempts, installStatusRetryDelay, send); err != nil {
		logger.WithError(err).Warn("Failed to report final install status to server")
	}
	return runErr
}
