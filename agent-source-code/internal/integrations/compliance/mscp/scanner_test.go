package mscp

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeExec struct {
	mu      sync.Mutex
	outputs map[string]string
	codes   map[string]int
	block   map[string]bool
	fail    map[string]error
	envs    [][]string
}

func (f *fakeExec) run(ctx context.Context, script string, env []string) (string, int, error) {
	f.mu.Lock()
	f.envs = append(f.envs, env)
	out, block, err, code := f.outputs[script], f.block[script], f.fail[script], f.codes[script]
	f.mu.Unlock()
	if block {
		<-ctx.Done()
		return "", -1, errors.New("signal: killed")
	}
	if err != nil {
		return "", -1, err
	}
	return out, code, nil
}

func testBundle() *Bundle {
	return &Bundle{
		Source:  "tahoe_rev3",
		OSMajor: 26,
		Baselines: []Baseline{
			{ID: "cis_lvl1", ParentValues: "cis_lvl1", Rules: []string{
				"pass_rule", "fail_rule", "manual_rule", "arm_rule", "intel_rule", "user_rule",
				"os_gatekeeper_enable", "system_settings_firewall_enable", "slow_rule", "broken_rule",
				"exit_rule", "supplemental_x", "nocheck_rule", "odv_rule", "not_in_bundle",
			}},
			{ID: "disa_stig", ParentValues: "stig", Rules: []string{"odv_rule"}},
			{ID: "custom_thing", Rules: []string{"pass_rule"}},
		},
		Rules: []Rule{
			{ID: "pass_rule", Title: "Pass", Section: "os", Check: "c-pass", ResultType: ResultString, Expected: "true", Severity: "high",
				CIS: []string{"2.6.5 (level 1)"}, NIST: []string{"CM-14", "SI-3"}, STIG: []string{"APPL-26-002064"}, Fix: "do it"},
			{ID: "fail_rule", Title: "Fail", Section: "auth", Check: "c-fail", ResultType: ResultInteger, Expected: "1"},
			{ID: "manual_rule", Check: "c-manual", ResultType: ResultString, Expected: "x", Tags: []string{"manual"}},
			{ID: "arm_rule", Check: "c-arm", ResultType: ResultString, Expected: "x", Tags: []string{"arm64"}},
			{ID: "intel_rule", Check: "c-intel", ResultType: ResultString, Expected: "x", Tags: []string{"i386"}},
			{ID: "user_rule", Check: `defaults read /Users/"$CURRENT_USER"/x`, ResultType: ResultString, Expected: "0"},
			{ID: "os_gatekeeper_enable", Check: "c-gk", ResultType: ResultString, Expected: "true", Severity: "CAT I"},
			{ID: "system_settings_firewall_enable", Check: "c-fw", ResultType: ResultString, Expected: "true"},
			{ID: "slow_rule", Check: "c-slow", ResultType: ResultString, Expected: "x"},
			{ID: "broken_rule", Check: "c-broken", ResultType: ResultString, Expected: "x"},
			{ID: "exit_rule", Check: "c-exit", ResultType: ResultExitCode, Expected: "0"},
			{ID: "supplemental_x", Title: "Supplemental"},
			{ID: "nocheck_rule", Title: "No check", Tags: []string{"cis_lvl1"}},
			{ID: "odv_rule", Check: "c-odv-15", ResultType: ResultInteger, Expected: "15", ODV: "15",
				Variants: map[string]Variant{"stig": {Check: "c-odv-14", Expected: "14", ODV: "14", Severity: "high"}}},
		},
	}
}

func testScanner(t *testing.T, host Host) (*Scanner, *fakeExec) {
	t.Helper()
	gk, _ := effectiveFor(Rule{ID: "os_gatekeeper_enable"})
	fw, _ := effectiveFor(Rule{ID: "system_settings_firewall_enable"})
	f := &fakeExec{
		outputs: map[string]string{
			"c-pass":                                 "true\n",
			"c-fail":                                 "0",
			"c-arm":                                  "x",
			"c-gk":                                   "",
			gk.Script:                                "true\n",
			"c-fw":                                   "",
			fw.Script:                                "false",
			"c-odv-15":                               "  15  ",
			"c-odv-14":                               "14",
			`defaults read /Users/"$CURRENT_USER"/x`: "0",
		},
		codes: map[string]int{"c-exit": 0, "c-fail": 1},
		block: map[string]bool{"c-slow": true},
		fail:  map[string]error{"c-broken": errors.New("exec: \"/bin/zsh\": file not found\x1b[31m")},
	}
	s := newScanner(logrus.New(), testBundle(), host, f.run)
	s.ruleTimeout = 50 * time.Millisecond
	s.summaryPath = filepath.Join(t.TempDir(), "mscp_last_scan.json")
	return s, f
}

func byID(t *testing.T, s *Scanner, profile string) map[string]string {
	t.Helper()
	scan, err := s.Run(context.Background(), profile)
	require.NoError(t, err)
	out := map[string]string{}
	for _, r := range scan.Results {
		out[r.RuleID] = r.Status
	}
	return out
}

func TestRunStatuses(t *testing.T) {
	s, f := testScanner(t, Host{OSVersion: "26.6", OSMajor: 26, Arch: "arm64", ConsoleUser: "alice", ConsoleUID: "501"})
	scan, err := s.Run(context.Background(), "")
	require.NoError(t, err)

	assert.Equal(t, "CIS Level 1 (via NIST mSCP mapping)", scan.ProfileName)
	assert.Equal(t, "mscp", scan.ProfileType)
	assert.Equal(t, "completed", scan.Status)
	require.NotNil(t, scan.CompletedAt)

	want := []struct{ id, status string }{
		{"pass_rule", "pass"}, {"fail_rule", "fail"}, {"manual_rule", "skip"}, {"arm_rule", "pass"},
		{"intel_rule", "notapplicable"}, {"user_rule", "pass"}, {"os_gatekeeper_enable", "warn"},
		{"system_settings_firewall_enable", "fail"}, {"slow_rule", "error"}, {"broken_rule", "error"},
		{"exit_rule", "pass"}, {"supplemental_x", "skip"}, {"nocheck_rule", "skip"}, {"odv_rule", "pass"},
	}
	require.Len(t, scan.Results, len(want), "rules missing from the bundle are dropped and order is preserved")
	for i, w := range want {
		assert.Equal(t, w.id, scan.Results[i].RuleID)
		assert.Equal(t, w.status, scan.Results[i].Status, w.id)
	}

	pass := scan.Results[0]
	assert.Equal(t, "true", pass.Actual)
	assert.Equal(t, "true", pass.Expected)
	assert.Equal(t, "os", pass.Section)
	assert.Equal(t, "high", pass.Severity)
	assert.Equal(t, "do it", pass.Remediation)
	assert.Equal(t, "CIS 2.6.5 · NIST CM-14, SI-3 · STIG APPL-26-002064", pass.Description)

	assert.Equal(t, "unknown", scan.Results[1].Severity)
	assert.Equal(t, NotEnforcedFinding, scan.Results[6].Finding)
	assert.Equal(t, "high", scan.Results[6].Severity)
	assert.Equal(t, "Check timed out after 50ms", scan.Results[8].Finding)
	assert.True(t, strings.HasPrefix(scan.Results[9].Finding, "Check could not be executed: "))
	assert.NotContains(t, scan.Results[9].Finding, "\x1b")

	assert.Equal(t, 5, scan.Passed)
	assert.Equal(t, 2, scan.Failed)
	assert.Equal(t, 1, scan.Warnings)
	assert.Equal(t, 3, scan.Skipped)
	assert.Equal(t, 1, scan.NotApplicable)
	assert.Equal(t, 14, scan.TotalRules)
	assert.InDelta(t, 50.0, scan.Score, 0.01)

	for _, env := range f.envs {
		assert.Equal(t, []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin:/usr/libexec", "CURRENT_USER=alice", "CURR_USER_UID=501"}, env)
	}

	sum, ok := readSummary(s.summaryPath)
	require.True(t, ok)
	assert.Equal(t, "CIS Level 1 (via NIST mSCP mapping)", sum.Profile)
	assert.Equal(t, "cis_lvl1", sum.ProfileID)
	assert.Equal(t, 5, sum.Passed)
	assert.Equal(t, 2, sum.Failed)
	assert.Equal(t, 1, sum.Warn)
	assert.Equal(t, 1, sum.NotApplicable)
	assert.InDelta(t, 50.0, sum.Score, 0.01)
	assert.False(t, sum.ScannedAt.IsZero())
}

func TestRunArchAndConsoleUser(t *testing.T) {
	s, _ := testScanner(t, Host{OSMajor: 26, Arch: "i386"})
	got := byID(t, s, "cis_lvl1")
	assert.Equal(t, "notapplicable", got["arm_rule"])
	assert.Equal(t, "fail", got["intel_rule"])
	assert.Equal(t, "notapplicable", got["user_rule"])
}

func TestRunUsesBaselineVariant(t *testing.T) {
	s, _ := testScanner(t, Host{OSMajor: 26, Arch: "arm64"})
	scan, err := s.Run(context.Background(), "disa_stig")
	require.NoError(t, err)
	require.Len(t, scan.Results, 1)
	r := scan.Results[0]
	assert.Equal(t, "pass", r.Status)
	assert.Equal(t, "14", r.Expected)
	assert.Equal(t, "high", r.Severity)
	assert.Equal(t, "DISA STIG", scan.ProfileName)
}

func TestRunUnknownProfile(t *testing.T) {
	s, _ := testScanner(t, Host{OSMajor: 26})
	_, err := s.Run(context.Background(), "level1_server")
	assert.ErrorIs(t, err, ErrUnknownProfile)
}

func TestRunCancelled(t *testing.T) {
	s, _ := testScanner(t, Host{OSMajor: 26})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := s.Run(ctx, "cis_lvl1")
	assert.ErrorIs(t, err, context.Canceled)
}

func TestEffectiveWarnNeedsConsoleUserWhenPerUser(t *testing.T) {
	ec, ok := effectiveFor(Rule{ID: "os_terminal_secure_keyboard_enable"})
	require.True(t, ok)
	require.True(t, ec.PerUser)
	f := &fakeExec{outputs: map[string]string{"c": "false", ec.Script: "true"}}
	r := Rule{ID: "os_terminal_secure_keyboard_enable", Check: "c", ResultType: ResultString, Expected: "true"}

	s := newScanner(logrus.New(), &Bundle{}, Host{}, f.run)
	assert.Equal(t, "fail", s.evaluate(context.Background(), r).Status)

	s.host.ConsoleUser = "alice"
	res := s.evaluate(context.Background(), r)
	assert.Equal(t, "warn", res.Status)
	assert.Equal(t, NotEnforcedFinding, res.Finding)
}

func TestEffectiveODVSubstitution(t *testing.T) {
	ec, ok := effectiveFor(Rule{ID: "system_settings_screensaver_timeout_enforce", Expected: "true", ODV: "1200"})
	require.True(t, ok)
	assert.Contains(t, ec.Script, "t <= 1200")
	assert.NotContains(t, ec.Script, "$ODV")
	_, ok = effectiveFor(Rule{ID: "system_settings_screensaver_timeout_enforce"})
	assert.False(t, ok, "an ODV-dependent effective check without a resolved ODV is not used")
	_, ok = effectiveFor(Rule{ID: "no_such_rule"})
	assert.False(t, ok)
}

func TestMatches(t *testing.T) {
	assert.True(t, Matches(Rule{ResultType: ResultString, Expected: "true"}, "true\n", 1))
	assert.False(t, Matches(Rule{ResultType: ResultString, Expected: "true"}, "True", 0))
	assert.True(t, Matches(Rule{ResultType: ResultInteger, Expected: "0"}, " 0 ", 0))
	assert.False(t, Matches(Rule{ResultType: ResultInteger, Expected: "0"}, "", 0))
	assert.True(t, Matches(Rule{ResultType: ResultExitCode, Expected: "0"}, "noise", 0))
	assert.False(t, Matches(Rule{ResultType: ResultExitCode, Expected: "0"}, "", 2))
}

func TestMapSeverity(t *testing.T) {
	for in, want := range map[string]string{
		"low": "low", "Medium": "medium", "high": "high", "critical": "critical",
		"CAT I": "high", "CAT II": "medium", "CAT III": "low", "": "unknown", "odd": "unknown",
	} {
		assert.Equal(t, want, MapSeverity(in), in)
	}
}

func TestProfiles(t *testing.T) {
	s, _ := testScanner(t, Host{OSMajor: 26})
	assert.Equal(t, []string{"cis_lvl1", "disa_stig", "custom_thing"}, s.ProfileIDs())
	p := s.Profiles()
	require.Len(t, p, 3)
	assert.Equal(t, "cis_lvl1", p[0].ID)
	assert.Equal(t, "cis_lvl1", p[0].XCCDFId)
	assert.Equal(t, "mscp", p[0].Type)
	assert.Equal(t, "cis", p[0].Category)
	assert.Equal(t, "CIS Level 1 (via NIST mSCP mapping)", p[0].Name)
	assert.Equal(t, "NIST mSCP tahoe_rev3, 15 rules", p[0].Description)
	assert.Equal(t, "DISA STIG", p[1].Name)
	assert.Equal(t, "stig", p[1].Category)
	assert.Equal(t, "custom_thing", p[2].Name)
	assert.Equal(t, "tahoe_rev3", s.Version())
}

func TestUnavailableScanner(t *testing.T) {
	s := unavailable(logrus.New(), "nope")
	assert.False(t, s.IsAvailable())
	assert.Equal(t, "nope", s.UnavailableReason())
	assert.Nil(t, s.Profiles())
	assert.Empty(t, s.Version())
	_, err := s.Run(context.Background(), "")
	assert.Error(t, err)
}

func TestParseConsoleUser(t *testing.T) {
	out := `<dictionary> {
  GID : 20
  Name : alice
  SessionInfo : <array> {
    0 : <dictionary> {
      kCGSSessionUserNameKey : alice
    }
  }
  UID : 501
}`
	name, uid := parseConsoleUser(out)
	assert.Equal(t, "alice", name)
	assert.Equal(t, "501", uid)

	name, _ = parseConsoleUser("<dictionary> {\n  Name : loginwindow\n  UID : 0\n}")
	assert.Empty(t, name)
	name, _ = parseConsoleUser("  No such key\n")
	assert.Empty(t, name)
	name, _ = parseConsoleUser("  Name : bad;name\n")
	assert.Empty(t, name)
}

func TestReadSummaryMissing(t *testing.T) {
	_, ok := readSummary(filepath.Join(t.TempDir(), "none.json"))
	assert.False(t, ok)
}
