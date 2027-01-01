package store

import (
	"context"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/google/uuid"
)

func TestWindowsScanIsStoredWhateverWasThereBefore(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := hostctx.WithDB(context.Background(), d)
	hostID, profileID := uuid.NewString(), uuid.NewString()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO hosts (id, api_id, api_key, friendly_name, os_type, os_version, updated_at) VALUES ($1, $1, 'k', 'win', 'Windows', '10.0', NOW())`, []any{hostID}},
		{`INSERT INTO compliance_profiles (id, name, type, updated_at) VALUES ($1, $2, 'docker-bench', NOW())`, []any{profileID, WindowsProfileName}},
		{`INSERT INTO compliance_rules (id, profile_id, rule_ref, title, remediation) VALUES ($1, $2, 'CCE-1-1', 'Old', 'run this')`, []any{uuid.NewString(), profileID}},
	} {
		if _, err := d.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	done, err := NewComplianceStore(d).SubmitScan(ctx, hostID, "", true, false, []SubmittedScan{{
		ProfileName: WindowsProfileName, ProfileType: BenchmarkWindows, Status: "completed",
		Results: []SubmittedScanResult{
			{RuleRef: "CCE-1-1", Title: "New", Status: "fail", Remediation: "run that"},
			{RuleRef: "CCE-2-2", Title: "Other", Status: "constructor"},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(done) != 1 || done[0].ResultsStored != 2 {
		t.Fatalf("stored %+v, want one scan with two results", done)
	}
	var profileType, title string
	var ruleText, resultText *string
	if err := d.RawQueryRow(ctx, `SELECT p.type, r.title, r.remediation, res.remediation FROM compliance_profiles p
		JOIN compliance_rules r ON r.profile_id = p.id JOIN compliance_results res ON res.rule_id = r.id WHERE p.id = $1 AND r.rule_ref = 'CCE-1-1'`, profileID).
		Scan(&profileType, &title, &ruleText, &resultText); err != nil {
		t.Fatal(err)
	}
	if profileType != BenchmarkWindows || title != "New" || ruleText != nil || resultText != nil {
		t.Errorf("got type %q, title %q, remediation %v and %v", profileType, title, ruleText, resultText)
	}
	var status string
	if err := d.RawQueryRow(ctx, `SELECT res.status FROM compliance_results res JOIN compliance_rules r ON r.id = res.rule_id WHERE r.rule_ref = 'CCE-2-2'`).Scan(&status); err != nil || status != "error" {
		t.Errorf("an unknown result status is stored as %q, %v", status, err)
	}
}
