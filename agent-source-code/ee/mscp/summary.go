package mscp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"patchmon-agent/pkg/models"
)

const summaryFile = "/etc/patchmon/mscp_last_scan.json"

// Summary is the outcome of the most recent mSCP scan.
type Summary struct {
	Profile       string    `json:"profile"`
	ProfileID     string    `json:"profile_id"`
	Score         float64   `json:"score"`
	Passed        int       `json:"passed"`
	Failed        int       `json:"failed"`
	Warn          int       `json:"warn"`
	NotApplicable int       `json:"not_applicable"`
	ScannedAt     time.Time `json:"scanned_at"`
}

func summaryFromScan(profileID string, scan *models.ComplianceScan) Summary {
	s := Summary{
		Profile:       scan.ProfileName,
		ProfileID:     profileID,
		Score:         scan.Score,
		Passed:        scan.Passed,
		Failed:        scan.Failed,
		Warn:          scan.Warnings,
		NotApplicable: scan.NotApplicable,
	}
	if scan.CompletedAt != nil {
		s.ScannedAt = *scan.CompletedAt
	}
	return s
}

func writeSummary(path string, s Summary) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mscp_last_scan-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func readSummary(path string) (Summary, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Summary{}, false
	}
	var s Summary
	if err := json.Unmarshal(data, &s); err != nil || s.ProfileID == "" {
		return Summary{}, false
	}
	return s, true
}

// LastScanSummary returns the summary of the most recent mSCP scan, if any.
func LastScanSummary() (Summary, bool) {
	return readSummary(summaryFile)
}
