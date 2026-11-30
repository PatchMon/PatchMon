package commands

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func stubReboot(t *testing.T, result error) *int {
	t.Helper()
	calls := 0
	prevExec, prevSend := executeReboot, sendRebootResult
	executeReboot = func(int, string) error { calls++; return result }
	t.Cleanup(func() {
		executeReboot, sendRebootResult = prevExec, prevSend
		patchUpdateMu.Lock()
		rebootDue = time.Time{}
		patchUpdateMu.Unlock()
	})
	return &calls
}

func TestRebootRefusedDuringPatchRunOrAgentUpdate(t *testing.T) {
	stubAgentUpdater(t)
	calls := stubReboot(t, nil)
	end, _ := beginPatchRun()
	if requestReboot(1, "") == nil {
		t.Fatal("a restart was accepted during a patch run")
	}
	end()
	agentUpdater = func() error {
		if requestReboot(1, "") == nil {
			t.Error("a restart was accepted during an agent update")
		}
		return errors.New("failed")
	}
	_, _ = updateAgentUnlessPatching()
	if *calls != 0 {
		t.Fatalf("shutdown ran %d times", *calls)
	}
}

func TestPendingRebootBlocksRunsUpdatesAndRepeats(t *testing.T) {
	updates := stubAgentUpdater(t)
	calls := stubReboot(t, nil)
	if err := requestReboot(10, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := beginPatchRun(); ok {
		t.Fatal("a patch run started with a restart pending")
	}
	if patchRefusalReason() != msgRebootPending {
		t.Fatal("wrong refusal reason")
	}
	if _, err := updateAgentUnlessPatching(); err == nil || *updates != 0 {
		t.Fatal("an agent update ran with a restart pending")
	}
	if requestReboot(1, "") == nil || *calls != 1 {
		t.Fatal("a second restart was accepted")
	}

	// Cancelled on the host: allowed again once it is well overdue.
	patchUpdateMu.Lock()
	rebootDue = time.Now().Add(-rebootCancelledAfter - time.Second)
	patchUpdateMu.Unlock()
	end, ok := beginPatchRun()
	if !ok {
		t.Fatal("a cancelled restart blocks patch runs forever")
	}
	end()
	if patchRefusalReason() != msgAgentUpdating {
		t.Fatal("wrong refusal reason after the restart lapsed")
	}
}

func TestFailedOrInvalidRebootLeavesNothingPending(t *testing.T) {
	stubAgentUpdater(t)
	calls := stubReboot(t, errors.New("shutdown failed"))
	if requestReboot(1, "") == nil {
		t.Fatal("the failure was lost")
	}
	for _, d := range []int{-1, 0, 61} {
		if requestReboot(d, "") == nil {
			t.Fatalf("delay %d accepted", d)
		}
	}
	if *calls != 1 {
		t.Fatalf("shutdown ran %d times, want 1", *calls)
	}
	end, ok := beginPatchRun()
	if !ok {
		t.Fatal("patch runs blocked after a failed restart")
	}
	end()
}

func TestRebootResultReported(t *testing.T) {
	stubAgentUpdater(t)
	want := errors.New("shutdown failed: no")
	stubReboot(t, want)
	var gotID string
	var got error
	sendRebootResult = func(id string, err error) error { gotID, got = id, err; return nil }
	handleRebootRequest("req", 1, "")
	if gotID != "req" || !errors.Is(got, want) {
		t.Fatalf("reported %q %v", gotID, got)
	}
	for _, tc := range []struct {
		err error
		ok  bool
	}{{nil, true}, {want, false}} {
		raw, err := rebootResultMessage("req", tc.err)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		_, hasErr := m["error"]
		if m["type"] != "reboot_result" || m["request_id"] != "req" || m["ok"] != tc.ok || hasErr == tc.ok {
			t.Fatalf("message %s", raw)
		}
	}
}
