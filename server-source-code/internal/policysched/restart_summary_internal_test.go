package policysched

import "testing"

func TestRestartSummaryCountsHostsWaitingForARestart(t *testing.T) {
	waiting := []string{"a: " + restartPendingText, "b: offline", "c: " + restartPendingText}
	if got := restartSummary(waiting); got != "2 hosts are waiting for a restart (restart them, or skip them or override the ring); " {
		t.Errorf("summary %q", got)
	}
	if got := restartSummary([]string{"b: offline"}); got != "" {
		t.Errorf("no restart, no summary: %q", got)
	}
}
