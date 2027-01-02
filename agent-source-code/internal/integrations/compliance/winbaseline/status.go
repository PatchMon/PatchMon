package winbaseline

import (
	"fmt"

	"patchmon-agent/pkg/models"
)

// OSLabel names the server and its role, e.g. "Windows Server 2022 (domain member)".
func (s *Scanner) OSLabel() string {
	switch {
	case s == nil || s.host.OSVersion == "":
		return ""
	case s.host.OSYear == 0:
		return "Windows " + s.host.OSVersion
	}
	return fmt.Sprintf("Windows Server %d (%s)", s.host.OSYear, RoleLabel(s.host.Role))
}

// Details describes the scanner for the integration status report.
func (s *Scanner) Details() *models.ComplianceScannerDetails {
	osInfo := s.OSInfo()
	return &models.ComplianceScannerDetails{
		WindowsBaselineAvailable: s.IsAvailable(),
		WindowsBaselineVersion:   s.Version(),
		WindowsBaselineOS:        s.OSLabel(),
		AvailableProfiles:        s.Profiles(),
		OSName:                   osInfo.Name,
		OSVersion:                osInfo.Version,
		OSFamily:                 osInfo.Family,
	}
}

// Components is the component map, status and message for the integration status report.
func (s *Scanner) Components() (map[string]string, string, string) {
	components := map[string]string{"docker-bench": "unavailable", "oscap-docker": "unavailable"}
	if s.IsAvailable() {
		components[ProfileType] = "ready"
		return components, "ready", "Compliance tools ready"
	}
	components[ProfileType] = "unavailable"
	return components, "error", "No security baseline for this system: " + s.UnavailableReason()
}
