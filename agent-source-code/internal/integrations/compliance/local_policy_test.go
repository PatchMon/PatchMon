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
