package queue

import "testing"

func TestValidateComplianceScanReadinessBlocksFailedOpenSCAP(t *testing.T) {
	status := []byte(`{"components":{"openscap":"failed","docker-bench":"ready"}}`)

	err := ValidateComplianceScanReadiness(status, "openscap", nil, true, true, false)

	if err == nil {
		t.Fatal("expected failed OpenSCAP scanner to block the scan")
	}
	if err.Error() != "OpenSCAP scanner is failed" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateComplianceScanReadinessAllowsReadyDockerBenchWhenOpenSCAPFailed(t *testing.T) {
	status := []byte(`{"components":{"openscap":"failed","docker-bench":"ready"}}`)

	err := ValidateComplianceScanReadiness(status, "docker-bench", nil, true, true, false)

	if err != nil {
		t.Fatalf("expected Docker Bench scan to be allowed: %v", err)
	}
}

func TestValidateComplianceScanReadinessBlocksDefaultScanWhenEnabledScannerFailed(t *testing.T) {
	status := []byte(`{"components":{"openscap":"failed","docker-bench":"unavailable"}}`)

	err := ValidateComplianceScanReadiness(status, "all", nil, true, false, false)

	if err == nil {
		t.Fatal("expected failed enabled scanner to block default scan")
	}
	if err.Error() != "OpenSCAP scanner is failed" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateComplianceScanReadinessAllowsUnknownStatusForOlderAgents(t *testing.T) {
	err := ValidateComplianceScanReadiness(nil, "openscap", nil, true, false, false)

	if err != nil {
		t.Fatalf("expected missing scanner status to be allowed: %v", err)
	}
}

func TestValidateComplianceScanReadinessBlocksDisabledExplicitScanner(t *testing.T) {
	err := ValidateComplianceScanReadiness(nil, "docker-bench", nil, true, false, false)

	if err == nil {
		t.Fatal("expected disabled Docker Bench scanner to block explicit scan")
	}
	if err.Error() != "docker-bench scanner is disabled for this host" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateComplianceScanReadinessUsesScannerInfoWhenComponentsMissing(t *testing.T) {
	status := []byte(`{"scanner_info":{"openscap_available":false}}`)

	err := ValidateComplianceScanReadiness(status, "openscap", nil, true, false, false)

	if err == nil {
		t.Fatal("expected unavailable OpenSCAP scanner to block the scan")
	}
	if err.Error() != "OpenSCAP scanner is unavailable" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateComplianceScanReadinessMacOS(t *testing.T) {
	ready := []byte(`{"components":{"mscp":"ready"}}`)
	failed := []byte(`{"components":{"mscp":"failed","openscap":"ready"}}`)
	tests := []struct {
		name        string
		status      []byte
		profileType string
		openscap    bool
		dockerBench bool
		wantErr     string
	}{
		{name: "default scan uses mscp", status: ready, profileType: "all", openscap: true},
		{name: "openscap request maps to mscp", status: failed, profileType: "openscap", openscap: true, wantErr: "mSCP (macOS) scanner is failed"},
		{name: "mscp failed blocks default scan", status: failed, profileType: "all", openscap: true, dockerBench: true, wantErr: "mSCP (macOS) scanner is failed"},
		{name: "os benchmark toggle off", status: ready, profileType: "mscp", wantErr: "mSCP (macOS) scanner is disabled for this host"},
		{name: "docker bench refused", status: ready, profileType: "docker-bench", openscap: true, dockerBench: true, wantErr: "docker-bench scanner is not supported on macOS"},
		{name: "docker bench toggle ignored", status: ready, profileType: "all", dockerBench: true, wantErr: "no compliance scanners are enabled for this host"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateComplianceScanReadiness(tt.status, tt.profileType, nil, tt.openscap, tt.dockerBench, true)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tt.wantErr {
				t.Fatalf("got %q, want %q", got, tt.wantErr)
			}
		})
	}
}

func TestRequestedComplianceScannersNeverDefaultsMacOSToOpenSCAP(t *testing.T) {
	for _, pt := range []string{"openscap", "mscp", "cis_lvl1"} {
		if got := requestedComplianceScanners(pt, nil, true); len(got) != 1 || got[0] != "mscp" {
			t.Errorf("macOS %q -> %v", pt, got)
		}
		if got := requestedComplianceScanners(pt, nil, false); len(got) != 1 || got[0] != "openscap" {
			t.Errorf("linux %q -> %v", pt, got)
		}
	}
}
