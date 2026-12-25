//go:build darwin

package mscp

import (
	"context"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
)

func TestZshExecutorTimeout(t *testing.T) {
	s := newScanner(logrus.New(), &Bundle{}, Host{}, zshExecutor)
	s.ruleTimeout = 300 * time.Millisecond
	start := time.Now()
	res := s.evaluate(context.Background(), Rule{ID: "slow", Check: "sleep 5; echo done", ResultType: ResultString, Expected: "done"})
	if res.Status != "error" || res.Finding != "Check timed out after 300ms" {
		t.Fatalf("got %q %q", res.Status, res.Finding)
	}
	if time.Since(start) > 4*time.Second {
		t.Fatalf("timeout not enforced: %s", time.Since(start))
	}
}

func TestZshExecutorEnvAndExitCode(t *testing.T) {
	out, code, err := zshExecutor(context.Background(), `echo "$CURRENT_USER:$PATH"; exit 3`, []string{"PATH=/usr/bin:/bin", "CURRENT_USER=alice"})
	if err != nil || code != 3 || out != "alice:/usr/bin:/bin\n" {
		t.Fatalf("out=%q code=%d err=%v", out, code, err)
	}
}

func TestSmokeCISLevel1(t *testing.T) {
	if os.Getenv("MSCP_SMOKE") == "" {
		t.Skip("set MSCP_SMOKE=1 to run the live scan")
	}
	s := New(logrus.New())
	if !s.IsAvailable() {
		t.Fatalf("unavailable: %s", s.UnavailableReason())
	}
	s.summaryPath = t.TempDir() + "/summary.json"
	scan, err := s.Run(context.Background(), DefaultProfile)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s on %s (%s, user %q): total=%d pass=%d fail=%d warn=%d skip=%d na=%d score=%.1f",
		scan.ProfileName, s.OSLabel(), s.Version(), s.host.ConsoleUser, scan.TotalRules, scan.Passed, scan.Failed, scan.Warnings, scan.Skipped, scan.NotApplicable, scan.Score)
	errs := 0
	lines := []string{}
	for _, r := range scan.Results {
		if r.Status == "error" {
			errs++
		}
		if os.Getenv("MSCP_SMOKE") == "v" {
			lines = append(lines, r.Status+" "+r.RuleID+" actual="+r.Actual+" expected="+r.Expected+" "+r.Finding)
		}
	}
	sort.Strings(lines)
	for _, l := range lines {
		t.Log(l)
	}
	t.Logf("errors=%d", errs)
}

func TestEmbeddedDataMatchesSHA256SUMS(t *testing.T) {
	sums := readSHA256SUMS(t)
	entries, err := bundles.ReadDir("data")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(sums) {
		t.Fatalf("embedded %d bundles, SHA256SUMS lists %d", len(entries), len(sums))
	}
	for _, e := range entries {
		data, err := bundles.ReadFile("data/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		if got := hashHex(data); got != sums[e.Name()] {
			t.Errorf("%s: sha256 %s, SHA256SUMS has %s", e.Name(), got, sums[e.Name()])
		}
	}
}
