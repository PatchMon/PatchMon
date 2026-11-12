package compliance

import (
	"context"
	"errors"
	"testing"

	"patchmon-agent/internal/privileged"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

func TestLocalPolicyCheckStopsInProcessWork(t *testing.T) {
	refusal := errors.New("refused by policy.yaml")
	var seen []string
	SetLocalPolicyCheck(func(req *privileged.Request) error {
		seen = append(seen, req.Op)
		return refusal
	})
	t.Cleanup(func() { SetLocalPolicyCheck(nil) })

	bench := &DockerBenchScanner{logger: logrus.New(), available: true}
	if _, err := bench.RunScan(context.Background()); !errors.Is(err, refusal) {
		t.Errorf("Docker Bench scan: %v", err)
	}
	if err := bench.EnsureInstalled(); !errors.Is(err, refusal) {
		t.Errorf("Docker Bench pre-pull: %v", err)
	}
	oscap := &OpenSCAPScanner{logger: logrus.New(), available: true}
	if _, err := oscap.RunScanWithOptions(context.Background(), &models.ComplianceScanOptions{}); !errors.Is(err, refusal) {
		t.Errorf("OpenSCAP scan: %v", err)
	}
	if err := oscap.EnsureInstalled(); !errors.Is(err, refusal) {
		t.Errorf("OpenSCAP install: %v", err)
	}
	want := map[string]bool{privileged.OpDockerBench: true, privileged.OpOscapScan: true, privileged.OpComplianceInstall: true}
	for _, op := range seen {
		delete(want, op)
	}
	if len(want) != 0 {
		t.Errorf("ops never checked: %v (seen %v)", want, seen)
	}
}

func TestLocalPolicyCheckSeesTheWholeScanRequest(t *testing.T) {
	var seen []privileged.Request
	refusal := errors.New("refused by policy.yaml")
	SetLocalPolicyCheck(func(req *privileged.Request) error {
		seen = append(seen, *req)
		return refusal
	})
	t.Cleanup(func() { SetLocalPolicyCheck(nil) })

	oscap := &OpenSCAPScanner{logger: logrus.New(), available: true}
	if _, err := oscap.RunScanWithOptions(context.Background(), &models.ComplianceScanOptions{EnableRemediation: true, FetchRemoteResources: true}); !errors.Is(err, refusal) {
		t.Fatalf("scan: %v", err)
	}
	if len(seen) != 1 || seen[0].Op != privileged.OpOscapScan || !seen[0].Remediate || !seen[0].FetchRemote {
		t.Fatalf("the check did not get the remediation and remote fetch flags: %+v", seen)
	}

	docker := &OscapDockerScanner{logger: logrus.New(), available: true}
	if _, err := docker.ScanImage(context.Background(), "alpine:3"); !errors.Is(err, refusal) {
		t.Errorf("image scan: %v", err)
	}
	if _, err := docker.ScanContainer(context.Background(), "web"); !errors.Is(err, refusal) {
		t.Errorf("container scan: %v", err)
	}
	if _, err := docker.ScanAllImages(context.Background()); !errors.Is(err, refusal) {
		t.Errorf("all-images scan: %v", err)
	}
	if len(seen) != 4 {
		t.Fatalf("oscap-docker scans were not all checked: %+v", seen)
	}
}
