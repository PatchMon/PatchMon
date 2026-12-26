package winbaseline

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/procgroup"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

const (
	// ProfileType is the profile_type reported for these scans.
	ProfileType = "windows-baseline"
	// ProfileID is the only profile.
	ProfileID = "ms_azure_server"
	// ProfileName is the profile's display name.
	ProfileName = "Windows Server baseline (adapted from Microsoft Azure)"

	maxActualLen = 2000
)

// ErrBusy is returned while another scan runs in this process.
var ErrBusy = errors.New("a scan of this server is already running")

var running sync.Mutex

// ErrUnknownProfile is returned when another profile is requested.
var ErrUnknownProfile = errors.New("unknown Windows baseline profile")

var errNotJudged = errors.New("the agent does not know the default name of this account in this Windows language")

// Reader reads settings from the host.
type Reader interface {
	Read(ctx context.Context, c Check) (Value, error)
}

// Host describes the server being scanned.
type Host struct {
	OSYear    int
	OSVersion string
	Role      string
}

// Scanner checks the local server against the baseline.
type Scanner struct {
	logger    *logrus.Logger
	bundle    *Bundle
	host      Host
	newReader func() Reader
	reason    string
	stopping  func() bool
	now       func() time.Time
}

func unavailable(logger *logrus.Logger, reason string) *Scanner {
	return &Scanner{logger: logger, reason: reason, now: time.Now}
}

// IsAvailable reports whether there is a baseline for this host.
func (s *Scanner) IsAvailable() bool {
	return s != nil && s.bundle != nil && s.newReader != nil
}

// UnavailableReason explains why IsAvailable is false.
func (s *Scanner) UnavailableReason() string {
	if s == nil {
		return "Windows baseline scanner not initialised"
	}
	return s.reason
}

// Version returns the source of the built-in rules.
func (s *Scanner) Version() string {
	if !s.IsAvailable() {
		return ""
	}
	return s.bundle.Source
}

// OSInfo returns OS information for the compliance payload.
func (s *Scanner) OSInfo() models.ComplianceOSInfo {
	if s == nil {
		return models.ComplianceOSInfo{}
	}
	return models.ComplianceOSInfo{Family: "windows", Name: "windows-server", Version: s.host.OSVersion}
}

// Profiles lists the scan profiles.
func (s *Scanner) Profiles() []models.ScanProfileInfo {
	if !s.IsAvailable() {
		return nil
	}
	return []models.ScanProfileInfo{{
		ID:          ProfileID,
		Name:        ProfileName,
		Description: fmt.Sprintf("Windows Server %d, %s, %d rules", s.bundle.OS, RoleLabel(s.host.Role), len(s.bundle.ForRole(s.host.Role))),
		Type:        ProfileType,
		XCCDFId:     ProfileID,
		Category:    "microsoft",
	}}
}

// RoleLabel names a server role.
func RoleLabel(role string) string {
	switch role {
	case RoleDomainController:
		return "domain controller"
	case RoleMember:
		return "domain member"
	case RoleWorkgroup:
		return "not in a domain"
	}
	return role
}

// Run checks every rule for the server's role.
func (s *Scanner) Run(ctx context.Context, profileID string) (*models.ComplianceScan, error) {
	if !s.IsAvailable() {
		return nil, fmt.Errorf("scanner unavailable: %s", s.UnavailableReason())
	}
	if profileID != "" && profileID != "all" && profileID != ProfileID {
		return nil, fmt.Errorf("%w %q (available: %s)", ErrUnknownProfile, profileID, ProfileID)
	}
	if !running.TryLock() {
		return nil, ErrBusy
	}
	defer running.Unlock()
	rules := s.bundle.ForRole(s.host.Role)
	if len(rules) == 0 {
		return nil, fmt.Errorf("the baseline has no rules for role %q", s.host.Role)
	}
	reader := s.newReader()

	scan := &models.ComplianceScan{ProfileName: ProfileName, ProfileType: ProfileType, Status: "completed", StartedAt: s.now().UTC()}
	scan.Results = make([]models.ComplianceResult, 0, len(rules))
	for _, r := range rules {
		if s.stopping != nil && s.stopping() {
			return nil, procgroup.ErrStopping
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		scan.Results = append(scan.Results, evaluate(ctx, reader, r, r.Expect[s.host.Role]))
	}
	tally(scan)
	completed := s.now().UTC()
	scan.CompletedAt = &completed
	return scan, nil
}

func evaluate(ctx context.Context, reader Reader, r Rule, want Expr) models.ComplianceResult {
	res := models.ComplianceResult{
		RuleID:      r.ID,
		Title:       r.Title,
		Section:     r.Section,
		Severity:    r.Severity,
		Description: r.Check.Where(),
		Expected:    want.Describe(r.Check),
	}
	if r.Check.Kind == KindUnsupported {
		res.Status = "skip"
		res.Finding = "Not checked: the agent cannot read this setting yet"
		return res
	}
	v, err := reader.Read(ctx, r.Check)
	if errors.Is(err, errNotJudged) {
		res.Status = "skip"
		res.Finding = "Not checked: " + err.Error()
		return res
	}
	if err != nil {
		res.Status = "error"
		res.Finding = truncate("The setting could not be read: " + logutil.Sanitize(err.Error()))
		return res
	}
	if v.WrongType != "" {
		res.Status = "fail"
		res.Actual = v.WrongType
		res.Finding = fmt.Sprintf("The value is stored as %s, Windows expects %s", v.WrongType, r.Check.Type)
		return res
	}
	ok, err := want.Match(v)
	res.Actual = truncate(logutil.Sanitize(v.Describe(r.Check)))
	if r.Check.isAccountName() {
		res.Actual, res.Expected = "Not renamed", "Renamed"
		if ok {
			res.Actual = "Renamed"
		}
	}
	switch {
	case err != nil:
		res.Status = "error"
		res.Finding = truncate("The setting could not be compared: " + logutil.Sanitize(err.Error()))
	case ok:
		res.Status = "pass"
	default:
		res.Status = "fail"
	}
	return res
}

func tally(scan *models.ComplianceScan) {
	scan.TotalRules = len(scan.Results)
	for _, r := range scan.Results {
		switch r.Status {
		case "pass":
			scan.Passed++
		case "fail":
			scan.Failed++
		case "skip":
			scan.Skipped++
		}
	}
	if applicable := scan.TotalRules - scan.Skipped; applicable > 0 {
		scan.Score = float64(scan.Passed) / float64(applicable) * 100
	}
}

func truncate(s string) string {
	if len(s) <= maxActualLen {
		return s
	}
	return strings.ToValidUTF8(s[:maxActualLen], "") + "... (truncated)"
}
