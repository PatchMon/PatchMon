package commands

import (
	"context"
	"errors"
	"fmt"
	"time"

	"patchmon-agent/ee/mscp"
	"patchmon-agent/internal/client"
	"patchmon-agent/pkg/models"
)

func reportMSCPIntegrationStatus(ctx context.Context, httpClient *client.Client) {
	s := mscp.New(logger)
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

func runInstallMSCP() error {
	httpClient := client.New(cfgManager, logger)
	enabled := cfgManager.IsIntegrationEnabled("compliance")
	s := mscp.New(logger)
	now := time.Now().UTC().Format(time.RFC3339)
	events := []models.InstallEvent{{Step: "detect_os", Status: "done", Message: "Detected " + s.OSLabel(), Timestamp: now}}

	status, message := "ready", "NIST mSCP content is built into the agent and ready"
	var runErr error
	var scannerInfo *models.ComplianceScannerDetails
	var components map[string]string
	if !enabled {
		status, message, runErr = "disabled", installRefusedMessage, errComplianceDisabled
		events = []models.InstallEvent{{Step: "complete", Status: "failed", Message: installRefusedMessage, Timestamp: now}}
	} else if s.IsAvailable() {
		events = append(events,
			models.InstallEvent{Step: "verify_mscp", Status: "done", Message: fmt.Sprintf("NIST mSCP %s loaded", s.Version()), Timestamp: now},
			models.InstallEvent{Step: "complete", Status: "done", Message: "Installation complete - scanner is ready", Timestamp: now})
	} else {
		status, message = "error", "NIST mSCP unavailable: "+s.UnavailableReason()
		runErr = errors.New(message)
		events = append(events,
			models.InstallEvent{Step: "verify_mscp", Status: "failed", Message: message, Timestamp: now},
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
