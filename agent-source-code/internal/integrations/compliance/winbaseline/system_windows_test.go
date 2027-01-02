//go:build windows

package winbaseline

import (
	"context"
	"testing"

	"github.com/sirupsen/logrus"
	"golang.org/x/sys/windows"
)

func TestScanThisServer(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("reading security settings needs an elevated process")
	}
	s := New(logrus.New())
	if !s.IsAvailable() {
		t.Skip(s.UnavailableReason())
	}
	scan, err := s.Run(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range scan.Results {
		if r.Status == "error" {
			t.Errorf("%s %s: %s", r.RuleID, r.Title, r.Finding)
		}
	}
	t.Logf("%s: %d rules, %d passed, %d failed", RoleLabel(s.host.Role), scan.TotalRules, scan.Passed, scan.Failed)
}
