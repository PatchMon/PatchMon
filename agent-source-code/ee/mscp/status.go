package mscp

import "patchmon-agent/pkg/models"

// Details describes the scanner for the integration status report.
func (s *Scanner) Details() *models.ComplianceScannerDetails {
	osInfo := s.OSInfo()
	return &models.ComplianceScannerDetails{
		MSCPAvailable:     s.IsAvailable(),
		MSCPVersion:       s.Version(),
		MSCPOS:            s.OSLabel(),
		AvailableProfiles: s.Profiles(),
		OSName:            osInfo.Name,
		OSVersion:         osInfo.Version,
		OSFamily:          osInfo.Family,
	}
}

// Components is the component map, status and message for the integration status report.
func (s *Scanner) Components() (map[string]string, string, string) {
	components := map[string]string{
		"docker-bench": "unavailable",
		"oscap-docker": "unavailable",
	}
	if s.IsAvailable() {
		components["mscp"] = "ready"
		return components, "ready", "Compliance tools ready"
	}
	components["mscp"] = "failed"
	return components, "error", "NIST mSCP unavailable: " + s.UnavailableReason()
}
