package convert

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"patchmon-agent/ee/mscp"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testdata = "../../../internal/integrations/compliance/mscp/convert/testdata"

func mustRule(t *testing.T, b *mscp.Bundle, id string) mscp.Rule {
	t.Helper()
	r, ok := b.RuleByID(id)
	require.True(t, ok, "rule %s missing", id)
	return r
}

func mustBaseline(t *testing.T, b *mscp.Bundle, id string) mscp.Baseline {
	t.Helper()
	bl, ok := b.Baseline(id)
	require.True(t, ok, "baseline %s missing", id)
	return bl
}

func TestConvertLegacyLayout(t *testing.T) {
	b, err := Convert(os.DirFS(testdata+"/legacy"), Options{Source: "tahoe_rev3", OSMajor: 26})
	require.NoError(t, err)
	assert.Equal(t, "Tahoe Guidance, Revision 3.0", b.Version)
	assert.Equal(t, 26, b.OSMajor)

	require.Len(t, b.Baselines, 2)
	cis := mustBaseline(t, b, "cis_lvl1")
	assert.Equal(t, "cis_lvl1", cis.ParentValues)
	assert.Equal(t, []string{"os_gatekeeper_enable", "pwpolicy_minimum_length_enforce", "os_login_banner", "supplemental_cis_manual"}, cis.Rules)
	stig := mustBaseline(t, b, "disa_stig")
	assert.Equal(t, "stig", stig.ParentValues)

	gk := mustRule(t, b, "os_gatekeeper_enable")
	assert.Equal(t, "os", gk.Section)
	assert.Equal(t, "/usr/sbin/spctl --status\n", gk.Check)
	assert.Equal(t, mscp.ResultString, gk.ResultType)
	assert.Equal(t, "true", gk.Expected)
	assert.Equal(t, "high", gk.Severity)
	assert.Equal(t, []string{"2.6.5 (level 1)"}, gk.CIS)
	assert.Equal(t, []string{"CM-14"}, gk.NIST)
	assert.Equal(t, []string{"APPL-26-002064"}, gk.STIG)
	assert.True(t, gk.Mobileconfig)
	assert.True(t, gk.HasTag("arm64"))

	pw := mustRule(t, b, "pwpolicy_minimum_length_enforce")
	assert.Equal(t, "Require a Minimum Password Length of 15 Characters", pw.Title)
	assert.Equal(t, mscp.ResultInteger, pw.ResultType)
	assert.Equal(t, "15", pw.Expected)
	assert.Contains(t, pw.Check, "ODV=15")
	assert.Equal(t, "/usr/bin/pwpolicy -setglobalpolicy minChars=15", pw.Fix)
	assert.Equal(t, "15", pw.ODV)
	assert.Nil(t, pw.NIST)

	cisPW := pw.Resolve("cis_lvl1")
	assert.Equal(t, "15", cisPW.Expected)
	assert.Equal(t, "medium", cisPW.Severity)

	stigPW := pw.Resolve("stig")
	assert.Equal(t, "Require a Minimum Password Length of 14 Characters", stigPW.Title)
	assert.Equal(t, "14", stigPW.Expected)
	assert.Contains(t, stigPW.Check, "ODV=14")
	assert.Equal(t, "/usr/bin/pwpolicy -setglobalpolicy minChars=14", stigPW.Fix)
	assert.Equal(t, "high", stigPW.Severity)
	assert.Equal(t, "14", stigPW.ODV)

	assert.Equal(t, "SGVsbG8K", mustRule(t, b, "os_login_banner").Expected)
	assert.Equal(t, "true", mustRule(t, b, "os_bool_rule").Expected)

	sup := mustRule(t, b, "supplemental_cis_manual")
	assert.Empty(t, sup.Check)
	assert.Empty(t, sup.ResultType)
}

func TestConvertV2Layout(t *testing.T) {
	b, err := Convert(os.DirFS(testdata+"/v2"), Options{Source: "release_27.0", OSMajor: 27})
	require.NoError(t, err)
	require.Len(t, b.Baselines, 2)
	assert.Equal(t, []string{"os_gatekeeper_enable", "pwpolicy_minimum_length_enforce"}, mustBaseline(t, b, "cis_lvl1").Rules)
	_, ok := b.RuleByID("os_old_only")
	assert.False(t, ok, "rules without a macOS 27.0 platform entry must be dropped")

	gk := mustRule(t, b, "os_gatekeeper_enable")
	assert.Equal(t, "echo PASS", gk.Check)
	assert.Equal(t, "PASS", gk.Expected)
	assert.Equal(t, "high", gk.Severity)
	assert.Equal(t, []string{"APPL-27-002064"}, gk.STIG)
	assert.Equal(t, []string{"2.6.5 (level 1)"}, gk.CIS)
	assert.Equal(t, []string{"CM-14", "SI-3"}, gk.NIST)
	assert.True(t, gk.Mobileconfig)
	assert.Equal(t, profileFixText, gk.Fix)

	pw := mustRule(t, b, "pwpolicy_minimum_length_enforce")
	assert.Equal(t, "echo version-specific 6", pw.Check)
	assert.Equal(t, "6", pw.Expected)
	assert.Equal(t, "medium", pw.Severity)

	cisPW := pw.Resolve("cis_lvl1")
	assert.Equal(t, "Require a Minimum Password Length of 15 Characters", cisPW.Title)
	assert.Equal(t, "echo version-specific 15", cisPW.Check)
	assert.Equal(t, "15", cisPW.Expected)
	assert.Equal(t, "/usr/bin/pwpolicy -setglobalpolicy minChars=15", cisPW.Fix)

	assert.Equal(t, "14", pw.Resolve("disa_stig").Expected)
}

func TestBundleDropsDiscussionAndRoundTrips(t *testing.T) {
	for _, dir := range []string{"legacy", "v2"} {
		major := 26
		if dir == "v2" {
			major = 27
		}
		b, err := Convert(os.DirFS(testdata+"/"+dir), Options{Source: "x", OSMajor: major})
		require.NoError(t, err)
		raw, err := json.Marshal(b)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), "Apple-licensed")
		assert.NotContains(t, string(raw), "discussion")

		var buf bytes.Buffer
		require.NoError(t, mscp.EncodeBundle(&buf, b))
		got, err := mscp.DecodeBundle(&buf)
		require.NoError(t, err)
		assert.Equal(t, b, got)
	}
}

func TestStringifyResult(t *testing.T) {
	assert.Equal(t, "true", stringifyResult(mscp.ResultBoolean, true, true))
	assert.Equal(t, "false", stringifyResult(mscp.ResultBoolean, false, false))
	assert.Equal(t, "1200", stringifyResult(mscp.ResultInteger, 1200, true))
	assert.Equal(t, "SGVsbG8K", stringifyResult(mscp.ResultBase64, "Hello", true))
	assert.Equal(t, "Hello", stringifyResult(mscp.ResultBase64, "Hello", false))
	assert.Equal(t, "0.5", pyStr(0.5))
	assert.Equal(t, "2.0", pyStr(2.0))
}

func TestUnrecognisedLayout(t *testing.T) {
	_, err := Convert(os.DirFS(testdata+"/v2/src"), Options{OSMajor: 27})
	assert.Error(t, err)
}
