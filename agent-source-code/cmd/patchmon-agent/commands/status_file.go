package commands

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"patchmon-agent/ee/macos"
	"patchmon-agent/ee/macpackages"
	"patchmon-agent/ee/mscp"
	"patchmon-agent/internal/config"
	"patchmon-agent/internal/integrations/docker"
	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/pkgversion"
	"patchmon-agent/pkg/models"
)

// statusFilePath is read by the PatchMon Agent menu-bar app. It is world
// readable, so it must never carry credentials.
var statusFilePath = "/Library/Application Support/PatchMon/status.json"

type statusPackageCounts struct {
	Total    int `json:"total"`
	Outdated int `json:"outdated"`
	Security int `json:"security"`
}

type agentStatus struct {
	Version        string              `json:"version"`
	ServerURL      string              `json:"server_url"`
	Hostname       string              `json:"hostname"`
	LogFile        string              `json:"log_file"`
	Enrolled       bool                `json:"enrolled"`
	Connected      bool                `json:"connected"`
	UpdatedAt      *time.Time          `json:"updated_at"`
	LastReportAt   *time.Time          `json:"last_report_at"`
	LastError      *string             `json:"last_error"`
	PackageCounts  statusPackageCounts `json:"package_counts"`
	RebootRequired bool                `json:"reboot_required"`
	EnrolmentLock  bool                `json:"enrolment_locked"`
	Docker         statusDocker        `json:"docker"`
	AppStore       statusAppStore      `json:"app_store"`
	Compliance     statusCompliance    `json:"compliance"`
	MacTools       statusMacTools      `json:"mac_tools"`

	DisconnectedSince *time.Time `json:"disconnected_since"`
	ConnectionError   *string    `json:"connection_error"`
}

type statusMacTools struct {
	Requested bool    `json:"requested"`
	Homebrew  string  `json:"homebrew"`
	LastError *string `json:"last_error"`
}

func statusRecordMacTools(st macos.MacToolsStatus) {
	updateAgentStatus(func(s *agentStatus) {
		s.MacTools = statusMacTools{Requested: st.Requested, Homebrew: st.Homebrew}
		if st.LastError != "" {
			msg := logutil.Sanitize(st.LastError)
			s.MacTools.LastError = &msg
		}
	})
}

type statusDocker struct {
	Available  bool   `json:"available"`
	Runtime    string `json:"runtime"`
	Socket     string `json:"socket"`
	Containers int    `json:"containers"`
	Images     int    `json:"images"`
	Updates    int    `json:"updates"`
}

type statusAppStore struct {
	Apps          int   `json:"apps"`
	Outdated      int   `json:"outdated"`
	AutoUpdate    *bool `json:"auto_update"`
	LookupEnabled bool  `json:"lookup_enabled"`
}

type statusCompliance struct {
	Available  bool       `json:"available"`
	LastScanAt *time.Time `json:"last_scan_at"`
	Profile    string     `json:"profile"`
	Score      float64    `json:"score"`
	Passed     int        `json:"passed"`
	Failed     int        `json:"failed"`
	Warn       int        `json:"warn"`
}

func complianceStatus(sum mscp.Summary, ok bool) statusCompliance {
	if !ok {
		return statusCompliance{}
	}
	c := statusCompliance{Available: true, Profile: sum.Profile, Score: sum.Score, Passed: sum.Passed, Failed: sum.Failed, Warn: sum.Warn}
	if !sum.ScannedAt.IsZero() {
		t := sum.ScannedAt.UTC()
		c.LastScanAt = &t
	}
	return c
}

func statusCountAppStore(pkgs []models.Package) (apps, outdated int) {
	for _, p := range pkgs {
		if p.Category != macpackages.MacOSCategoryAppStore {
			continue
		}
		apps++
		if p.NeedsUpdate {
			outdated++
		}
	}
	return apps, outdated
}

func statusRecordDocker(available bool, ep docker.Endpoint, data *models.DockerData) {
	updateAgentStatus(func(s *agentStatus) {
		s.Docker = statusDocker{Available: available}
		if !available {
			return
		}
		s.Docker.Runtime, s.Docker.Socket = ep.Runtime, ep.Socket
		if data != nil {
			s.Docker.Containers, s.Docker.Images, s.Docker.Updates = len(data.Containers), len(data.Images), len(data.Updates)
		}
	})
}

var (
	statusMu      sync.Mutex
	currentStatus agentStatus
)

func updateAgentStatus(fn func(*agentStatus)) {
	if runtime.GOOS != "darwin" {
		return
	}
	statusMu.Lock()
	defer statusMu.Unlock()
	if prev, ok := readStatusFile(statusFilePath); ok && (cfgManager == nil || prev.ServerURL == cfgManager.GetConfig().PatchmonServer) {
		currentStatus = mergeStatusFile(currentStatus, prev, statusFromService, statusRestored)
	}
	statusRestored = true
	fn(&currentStatus)
	if statusFromService {
		now := time.Now().UTC()
		currentStatus.UpdatedAt = &now
	}
	currentStatus.Version = pkgversion.Version
	if h, err := os.Hostname(); err == nil {
		currentStatus.Hostname = h
	}
	currentStatus.EnrolmentLock, _ = macos.EnrolmentLocked()
	currentStatus.LogFile = config.DefaultLogFilePath()
	if cfgManager != nil {
		cfg := cfgManager.GetConfig()
		currentStatus.ServerURL = cfg.PatchmonServer
		if cfg.LogFile != "" {
			currentStatus.LogFile = cfg.LogFile
		}
	}
	if abs, err := filepath.Abs(currentStatus.LogFile); err == nil {
		currentStatus.LogFile = abs
	}
	if err := writeStatusFile(statusFilePath, currentStatus); err != nil && logger != nil {
		logger.WithError(err).Debug("Failed to write status file")
	}
}

func writeStatusFile(path string, st agentStatus) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".status-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func statusCountPackages(pkgs []models.Package) statusPackageCounts {
	c := statusPackageCounts{Total: len(pkgs)}
	for _, p := range pkgs {
		if !p.NeedsUpdate {
			continue
		}
		c.Outdated++
		if p.IsSecurityUpdate {
			c.Security++
		}
	}
	return c
}

func statusRecordCollection(p *models.ReportPayload) {
	if p == nil {
		return
	}
	updateAgentStatus(func(s *agentStatus) {
		s.PackageCounts = statusCountPackages(p.Packages)
		s.RebootRequired = p.NeedsReboot
		s.AppStore.Apps, s.AppStore.Outdated = statusCountAppStore(p.Packages)
		s.AppStore.AutoUpdate = nil
		if on, known := macos.AppStoreAutoUpdate(); known {
			s.AppStore.AutoUpdate = &on
		}
		if cfgManager != nil {
			s.AppStore.LookupEnabled = cfgManager.GetAppStoreLookupEnabled()
		}
		s.Compliance = complianceStatus(mscp.LastScanSummary())
	})
}

func statusRecordCompliance() {
	updateAgentStatus(func(s *agentStatus) { s.Compliance = complianceStatus(mscp.LastScanSummary()) })
}

func statusRecordReport(err error) {
	updateAgentStatus(func(s *agentStatus) {
		if err != nil {
			msg := logutil.Sanitize(err.Error())
			s.LastError = &msg
			return
		}
		now := time.Now().UTC()
		s.LastReportAt = &now
		s.LastError = nil
	})
}

func statusSetEnrolled(enrolled bool, lastErr error) {
	updateAgentStatus(func(s *agentStatus) {
		s.Enrolled = enrolled
		if enrolled && connectingSince.IsZero() {
			connectingSince = time.Now()
		}
		if lastErr != nil {
			msg := logutil.Sanitize(lastErr.Error())
			s.LastError = &msg
		}
	})
}

// waitForMacOSEnrolment blocks until credentials exist, enrolling from managed
// preferences when present, so an unenrolled Mac does not respawn-loop in launchd.
func waitForMacOSEnrolment(stopCh <-chan struct{}) bool {
	backoff := 30 * time.Second
	for {
		if cfgManager.LoadCredentials() == nil {
			_ = cfgManager.LoadConfig()
			statusSetEnrolled(true, nil)
			return true
		}
		var enrolErr error
		prefs, err := macos.LoadManagedPrefs()
		switch {
		case err == nil:
			opts, optErr := enrollOptionsFromManagedPrefs(prefs)
			if optErr != nil {
				enrolErr = optErr
				break
			}
			logger.Info("Enrolling from managed preferences...")
			_ = cfgManager.LoadConfig()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			enrolErr = runEnrollment(ctx, opts)
			cancel()
			if enrolErr == nil {
				continue
			}
			logger.WithField("error", logutil.Sanitize(enrolErr.Error())).Warn("Enrolment from managed preferences failed")
		case !errors.Is(err, fs.ErrNotExist):
			enrolErr = err
		default:
			logger.Info("Not enrolled yet; waiting for credentials")
		}
		statusSetEnrolled(false, enrolErr)
		select {
		case <-stopCh:
			return false
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 5*time.Minute)
	}
}
