package privileged

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckLocalAndEffectiveWithoutHelper(t *testing.T) {
	parse := func(s string) Policy {
		p, _ := ParsePolicy([]byte(s))
		return p
	}
	cases := []struct {
		name       string
		policy     Policy
		compliance bool
	}{
		{"no file", DefaultPolicy(), true},
		{"file, allowed", parse("allow_compliance: true\n"), true},
		{"file, refused", parse("allow_compliance: false\n"), false},
		{"file without the key", parse("mode: full\n"), true},
		{"security-only without the key", parse("mode: security-only\n"), false},
		{"security-only with the key", parse("mode: security-only\nallow_compliance: true\n"), true},
		{"report-only", parse("mode: report-only\nallow_compliance: true\n"), false},
		{"untrusted file", ReportOnlyPolicy(), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, op := range []string{OpComplianceInstall, OpSSGUpdate, OpDockerBench} {
				if err := tc.policy.CheckLocal(&Request{Op: op}); (err == nil) != tc.compliance {
					t.Errorf("CheckLocal(%s) = %v, want allowed %v", op, err, tc.compliance)
				}
			}
			e := tc.policy.Effective(false)
			if e.AllowCompliance != tc.compliance {
				t.Errorf("Effective(false).AllowCompliance = %v, want %v", e.AllowCompliance, tc.compliance)
			}
			if !e.AllowDockerSocket {
				t.Errorf("allow_docker_socket only governs the helper's grant, so an agent without it reports true: %+v", e)
			}
		})
	}
}

func TestLoadPolicyRecordsWhetherTheFileExists(t *testing.T) {
	dir := t.TempDir()
	if p, _ := LoadPolicy(filepath.Join(dir, "missing.yaml")); p.FromFile {
		t.Fatalf("a missing file must not count as a policy file: %+v", p)
	}
	path := filepath.Join(dir, "policy.yaml")
	if err := os.WriteFile(path, []byte("allow_compliance: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, _ := LoadPolicy(path)
	if !p.FromFile {
		t.Fatalf("an existing file, trusted or not, must count: %+v", p)
	}
	if err := p.CheckLocal(&Request{Op: OpComplianceInstall}); err == nil {
		t.Fatalf("an existing file that refuses or is untrusted must refuse compliance work")
	}
}

func TestDockerRevokeOnlyWhenThePolicyRefusesTheSocket(t *testing.T) {
	parse := func(s string) Policy {
		p, _ := ParsePolicy([]byte(s))
		return p
	}
	cases := []struct {
		name   string
		policy Policy
		revoke bool
	}{
		{"full, allowed", parse("allow_docker_socket: true\n"), false},
		{"full, refused", parse("allow_docker_socket: false\n"), true},
		{"no key", parse("mode: full\n"), true},
		{"security-only without the key", parse("mode: security-only\n"), true},
		{"security-only with the key", parse("mode: security-only\nallow_docker_socket: true\n"), false},
		{"report-only", parse("mode: report-only\nallow_docker_socket: true\n"), true},
		{"untrusted file", ReportOnlyPolicy(), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.policy.Check(&Request{Op: OpDockerRevoke}); (err == nil) != tc.revoke {
				t.Fatalf("Check(revoke) = %v, want allowed %v", err, tc.revoke)
			}
		})
	}
	if err := (&Request{Op: OpDockerRevoke}).Validate(); err != nil {
		t.Fatalf("a bare revoke request must be valid: %v", err)
	}
	if err := (&Request{Op: OpDockerRevoke, Manager: "apt"}).Validate(); err == nil {
		t.Fatal("a revoke request with fields it does not take must be refused")
	}
}

func TestCheckLocalEnforcesRemediationAndRemoteFetch(t *testing.T) {
	parse := func(s string) Policy {
		p, _ := ParsePolicy([]byte(s))
		return p
	}
	remediate := &Request{Op: OpOscapScan, Remediate: true}
	fetch := &Request{Op: OpOscapScan, FetchRemote: true}
	if err := DefaultPolicy().CheckLocal(remediate); err != nil {
		t.Errorf("no file must keep remediation working: %v", err)
	}
	if err := DefaultPolicy().CheckLocal(fetch); err != nil {
		t.Errorf("no file must keep remote fetch working: %v", err)
	}
	if err := parse("allow_remediation: false\n").CheckLocal(remediate); err == nil {
		t.Error("allow_remediation: false must refuse a remediating scan")
	}
	if err := parse("mode: full\n").CheckLocal(fetch); err == nil {
		t.Error("remote fetch needs allow_remote_scap_fetch: true once a file exists")
	}
	if err := parse("allow_remote_scap_fetch: true\n").CheckLocal(fetch); err != nil {
		t.Errorf("allowed remote fetch refused: %v", err)
	}
	if err := parse("mode: report-only\nallow_compliance: true\nallow_remediation: true\n").CheckLocal(remediate); err == nil {
		t.Error("report-only must refuse remediation")
	}
}
