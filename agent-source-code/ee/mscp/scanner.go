package mscp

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

// ProfileType is the profile_type reported for mSCP scans.
const ProfileType = "mscp"

// DefaultProfile is the baseline scanned when none is requested.
const DefaultProfile = "cis_lvl1"

const (
	defaultRuleTimeout = 30 * time.Second
	defaultConcurrency = 4
	maxActualLen       = 2000
)

// ErrUnknownProfile is returned when a requested baseline is not in the bundle.
var ErrUnknownProfile = errors.New("unknown mSCP profile")

// Executor runs a check script and returns its stdout and exit status.
type Executor func(ctx context.Context, script string, env []string) (stdout string, exitCode int, err error)

// Host describes the machine being scanned.
type Host struct {
	OSVersion   string
	OSMajor     int
	Arch        string
	ConsoleUser string
	ConsoleUID  string
}

// Scanner evaluates mSCP baselines on the local host.
type Scanner struct {
	logger      *logrus.Logger
	bundle      *Bundle
	host        Host
	exec        Executor
	ruleTimeout time.Duration
	concurrency int
	reason      string
	summaryPath string
	now         func() time.Time
	stopping    func() bool
}

type profileMeta struct {
	name     string
	category string
}

var profileNames = map[string]profileMeta{
	"cis_lvl1":          {"CIS Level 1 (via NIST mSCP mapping)", "cis"},
	"cis_lvl2":          {"CIS Level 2 (via NIST mSCP mapping)", "cis"},
	"800-53r5_low":      {"NIST 800-53r5 Low", "nist"},
	"800-53r5_moderate": {"NIST 800-53r5 Moderate", "nist"},
	"800-53r5_high":     {"NIST 800-53r5 High", "nist"},
	"800-171":           {"NIST 800-171", "nist"},
	"cmmc_lvl1":         {"CMMC Level 1", "cmmc"},
	"cmmc_lvl2":         {"CMMC Level 2", "cmmc"},
	"disa_stig":         {"DISA STIG", "stig"},
}

var skipTags = []string{"supplemental", "manual", "permanent", "inherent", "n_a", "not_applicable"}

func newScanner(logger *logrus.Logger, b *Bundle, host Host, exec Executor) *Scanner {
	return &Scanner{
		logger:      logger,
		bundle:      b,
		host:        host,
		exec:        exec,
		ruleTimeout: defaultRuleTimeout,
		concurrency: defaultConcurrency,
		summaryPath: summaryFile,
		now:         time.Now,
		stopping:    agentStopping,
	}
}

func unavailable(logger *logrus.Logger, reason string) *Scanner {
	return &Scanner{logger: logger, reason: reason, summaryPath: summaryFile, now: time.Now}
}

// IsAvailable reports whether mSCP content exists for this host.
func (s *Scanner) IsAvailable() bool {
	return s != nil && s.bundle != nil && s.exec != nil
}

// UnavailableReason explains why IsAvailable is false.
func (s *Scanner) UnavailableReason() string {
	if s == nil {
		return "mSCP scanner not initialised"
	}
	return s.reason
}

// Version returns the mSCP release tag the embedded content came from.
func (s *Scanner) Version() string {
	if !s.IsAvailable() {
		return ""
	}
	return s.bundle.Source
}

// OSLabel returns the macOS version the scanner targets, e.g. "macOS 26.6".
func (s *Scanner) OSLabel() string {
	if s == nil || s.host.OSVersion == "" {
		return ""
	}
	return "macOS " + s.host.OSVersion
}

// OSInfo returns OS information for the compliance payload.
func (s *Scanner) OSInfo() models.ComplianceOSInfo {
	if s == nil {
		return models.ComplianceOSInfo{}
	}
	return models.ComplianceOSInfo{Family: "darwin", Name: "macos", Version: s.host.OSVersion}
}

// ProfileIDs lists the baseline ids available on this host.
func (s *Scanner) ProfileIDs() []string {
	if !s.IsAvailable() {
		return nil
	}
	ids := make([]string, 0, len(s.bundle.Baselines))
	for _, bl := range s.bundle.Baselines {
		ids = append(ids, bl.ID)
	}
	return ids
}

// Profiles lists the baselines as scan profiles.
func (s *Scanner) Profiles() []models.ScanProfileInfo {
	if !s.IsAvailable() {
		return nil
	}
	out := make([]models.ScanProfileInfo, 0, len(s.bundle.Baselines))
	for _, bl := range s.bundle.Baselines {
		meta := profileMeta{name: bl.ID}
		if m, ok := profileNames[bl.ID]; ok {
			meta = m
		}
		out = append(out, models.ScanProfileInfo{
			ID:          bl.ID,
			Name:        meta.name,
			Description: fmt.Sprintf("NIST mSCP %s, %d rules", s.bundle.Source, len(bl.Rules)),
			Type:        ProfileType,
			XCCDFId:     bl.ID,
			Category:    meta.category,
		})
	}
	return out
}

// ProfileName returns the display name for a baseline id.
func ProfileName(id string) string {
	if m, ok := profileNames[id]; ok {
		return m.name
	}
	return id
}

// Run evaluates every rule in the baseline and returns the scan.
func (s *Scanner) Run(ctx context.Context, profileID string) (*models.ComplianceScan, error) {
	if !s.IsAvailable() {
		return nil, fmt.Errorf("mSCP scanner unavailable: %s", s.reason)
	}
	if profileID == "" || profileID == "all" {
		profileID = DefaultProfile
	}
	bl, ok := s.bundle.Baseline(profileID)
	if !ok {
		return nil, fmt.Errorf("%w %q for macOS %d (available: %s)", ErrUnknownProfile, profileID, s.host.OSMajor, strings.Join(s.ProfileIDs(), ", "))
	}

	scan := &models.ComplianceScan{
		ProfileName: ProfileName(bl.ID),
		ProfileType: ProfileType,
		Status:      "completed",
		StartedAt:   s.now().UTC(),
	}

	rules := make([]Rule, 0, len(bl.Rules))
	for _, id := range bl.Rules {
		if r, ok := s.bundle.RuleByID(id); ok {
			rules = append(rules, r.Resolve(bl.ParentValues))
		}
	}

	results := make([]models.ComplianceResult, len(rules))
	sem := make(chan struct{}, max(1, s.concurrency))
	var wg sync.WaitGroup
	for i, r := range rules {
		if s.stopping() {
			break
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return nil, ctx.Err()
		}
		wg.Add(1)
		go func(i int, r Rule) {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = s.evaluate(ctx, r)
		}(i, r)
	}
	wg.Wait()
	if s.stopping() {
		return nil, procgroup.ErrStopping
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	scan.Results = results
	tally(scan)
	completed := s.now().UTC()
	scan.CompletedAt = &completed
	if err := writeSummary(s.summaryPath, summaryFromScan(bl.ID, scan)); err != nil {
		s.logger.WithError(err).Debug("Failed to persist mSCP scan summary")
	}
	return scan, nil
}

func tally(scan *models.ComplianceScan) {
	scan.TotalRules = len(scan.Results)
	for _, r := range scan.Results {
		switch r.Status {
		case "pass":
			scan.Passed++
		case "fail":
			scan.Failed++
		case "warn":
			scan.Warnings++
		case "skip":
			scan.Skipped++
		case "notapplicable":
			scan.NotApplicable++
		}
	}
	if applicable := scan.TotalRules - scan.NotApplicable - scan.Skipped; applicable > 0 {
		scan.Score = float64(scan.Passed) / float64(applicable) * 100
	}
}

func (s *Scanner) baseResult(r Rule) models.ComplianceResult {
	return models.ComplianceResult{
		RuleID:      r.ID,
		Title:       r.Title,
		Expected:    r.Expected,
		Section:     r.Section,
		Description: References(r),
		Severity:    MapSeverity(r.Severity),
		Remediation: r.Fix,
	}
}

func (s *Scanner) classify(r Rule) (status, finding string, ok bool) {
	for _, t := range skipTags {
		if r.HasTag(t) {
			return "skip", fmt.Sprintf("Not evaluated automatically: mSCP marks this rule %s", t), true
		}
	}
	if strings.HasPrefix(r.ID, "supplemental") {
		return "skip", "Not evaluated automatically: mSCP marks this rule supplemental", true
	}
	if r.Check == "" || r.ResultType == "" {
		return "skip", "No automated check in mSCP for this rule", true
	}
	if (r.HasTag("arm64") && s.host.Arch != "arm64") || (r.HasTag("i386") && s.host.Arch != "i386") {
		return "notapplicable", "Rule applies to a different CPU architecture", true
	}
	if usesConsoleUser(r.Check) && s.host.ConsoleUser == "" {
		return "notapplicable", "Per-user rule: no user is logged in at the console", true
	}
	return "", "", false
}

func usesConsoleUser(script string) bool {
	return strings.Contains(script, "CURRENT_USER") || strings.Contains(script, "CURR_USER_UID")
}

func (s *Scanner) env() []string {
	return []string{
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin:/usr/libexec",
		"CURRENT_USER=" + s.host.ConsoleUser,
		"CURR_USER_UID=" + s.host.ConsoleUID,
	}
}

func (s *Scanner) run(ctx context.Context, script string) (string, int, error) {
	rctx, cancel := context.WithTimeout(ctx, s.ruleTimeout)
	defer cancel()
	out, code, err := s.exec(rctx, script, s.env())
	if cerr := rctx.Err(); cerr != nil {
		err = cerr
	}
	return strings.TrimSpace(out), code, err
}

func (s *Scanner) evaluate(ctx context.Context, r Rule) models.ComplianceResult {
	res := s.baseResult(r)
	if status, finding, done := s.classify(r); done {
		res.Status = status
		res.Finding = finding
		return res
	}

	out, code, err := s.run(ctx, r.Check)
	if err != nil {
		res.Status = "error"
		res.Finding = execFailure(err, s.ruleTimeout)
		return res
	}
	actual := out
	if r.ResultType == ResultExitCode {
		actual = fmt.Sprint(code)
	}
	res.Actual = truncate(logutil.Sanitize(actual))
	if Matches(r, out, code) {
		res.Status = "pass"
		return res
	}

	res.Status = "fail"
	if ec, ok := effectiveFor(r); ok && (!ec.PerUser || s.host.ConsoleUser != "") {
		eout, _, eerr := s.run(ctx, ec.Script)
		if eerr == nil && eout == ec.Expected {
			res.Status = "warn"
			res.Finding = NotEnforcedFinding
		}
	}
	return res
}

// Matches reports whether a check's output satisfies the rule, comparing as
// strings like mSCP's compliance script.
func Matches(r Rule, stdout string, exitCode int) bool {
	if r.ResultType == ResultExitCode {
		return fmt.Sprint(exitCode) == r.Expected
	}
	return strings.TrimSpace(stdout) == r.Expected
}

func execFailure(err error, timeout time.Duration) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Sprintf("Check timed out after %s", timeout)
	}
	return truncate("Check could not be executed: " + logutil.Sanitize(err.Error()))
}

func truncate(s string) string {
	if len(s) <= maxActualLen {
		return s
	}
	return s[:maxActualLen] + "... (truncated)"
}

// MapSeverity maps mSCP severities onto PatchMon's scale.
func MapSeverity(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "low", "cat iii":
		return "low"
	case "medium", "cat ii":
		return "medium"
	case "high", "cat i":
		return "high"
	case "critical":
		return "critical"
	default:
		return "unknown"
	}
}

// References renders the rule's CIS, NIST and STIG ids as one line.
func References(r Rule) string {
	var parts []string
	if len(r.CIS) > 0 {
		ids := make([]string, 0, len(r.CIS))
		for _, c := range r.CIS {
			if i := strings.Index(c, " ("); i > 0 {
				c = c[:i]
			}
			ids = append(ids, c)
		}
		parts = append(parts, "CIS "+strings.Join(ids, ", "))
	}
	if len(r.NIST) > 0 {
		parts = append(parts, "NIST "+strings.Join(r.NIST, ", "))
	}
	if len(r.STIG) > 0 {
		parts = append(parts, "STIG "+strings.Join(r.STIG, ", "))
	}
	return strings.Join(parts, " · ")
}
