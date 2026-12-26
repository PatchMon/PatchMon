package commands

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patchmon-agent/internal/client"

	"github.com/gorilla/websocket"
)

type noteFixture struct {
	t      *testing.T
	mu     sync.Mutex
	stages []string
	status int
}

func newNoteFixture(t *testing.T) *noteFixture {
	t.Helper()
	fakeOutputServer(t)
	f := &noteFixture{t: t, status: http.StatusOK}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if websocket.IsWebSocketUpgrade(r) {
			if conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil); err == nil {
				time.Sleep(300 * time.Millisecond)
				_ = conn.Close()
			}
			return
		}
		var body outputPost
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.stages = append(f.stages, body.Stage+" "+strings.Split(r.URL.Path, "/")[5])
		w.WriteHeader(f.status)
	}))
	t.Cleanup(srv.Close)
	cfgManager.GetConfig().PatchmonServer = srv.URL
	prevStart, prevEnded, prevEvery, prevBoot := startPatch, patchProcessesEnded, leftRunsEvery, leftRunsBoot
	t.Cleanup(func() {
		leftRunsReport.Lock()
		defer leftRunsReport.Unlock()
		leftRunsMu.Lock()
		defer leftRunsMu.Unlock()
		startPatch, patchProcessesEnded, leftRunsEvery, leftRunsBoot = prevStart, prevEnded, prevEvery, prevBoot
		leftRuns = nil
	})
	leftRunsEvery = time.Millisecond
	f.host(nil, false, false)
	return f
}

func (f *noteFixture) host(boot *time.Time, ended, later bool) {
	leftRunsBoot = func() *time.Time { return boot }
	patchProcessesEnded = func() (bool, bool) { return ended, later }
}

func (f *noteFixture) answer(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = status
}

func (f *noteFixture) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.stages)
}

func (f *noteFixture) notes() int {
	f.t.Helper()
	files, err := filepath.Glob(filepath.Join(filepath.Dir(cfgManager.GetConfigFile()), "pending-patch-results", "*", "*.run"))
	if err != nil {
		f.t.Fatal(err)
	}
	return len(files)
}

// killedDuringRun leaves the disk and the memory of an agent that was killed in a run and started again.
func (f *noteFixture) killedDuringRun() {
	f.t.Helper()
	startPatch = func(wsMsg) error { panic("killed") }
	func() {
		defer func() { _ = recover() }()
		_ = runNotedPatch(wsMsg{patchRunID: testRunID})
	}()
	if f.notes() != 1 {
		f.t.Fatal("a run that was cut off must leave its note")
	}
	f.restart()
}

func (f *noteFixture) restart() {
	loadLeftRuns(client.New(cfgManager, logger))
}

func (f *noteFixture) connect() { reportLeftRuns(make(chan struct{})) }

func TestTheNoteLastsAsLongAsThePatchRun(t *testing.T) {
	f := newNoteFixture(t)
	for name, end := range map[string]error{"completed": nil, "failed or refused": errors.New("dpkg error"), "stopped": errPatchRunStopped, "timed out": context.DeadlineExceeded} {
		startPatch = func(wsMsg) error {
			if f.notes() != 1 {
				t.Errorf("%s: no note during the run", name)
			}
			return end
		}
		if err := runNotedPatch(wsMsg{patchRunID: testRunID}); !errors.Is(err, end) {
			t.Errorf("%s: %v, want %v", name, err, end)
		}
		if f.notes() != 0 {
			t.Errorf("%s: the note outlives the run", name)
		}
	}
	startPatch = func(wsMsg) error {
		if f.notes() != 0 {
			t.Error("a dry run holds nothing back and needs no note")
		}
		return nil
	}
	if err := runNotedPatch(wsMsg{patchRunID: testRunID, dryRun: true}); err != nil {
		t.Fatal(err)
	}
}

func TestThePatchRunGoesAheadWithoutANote(t *testing.T) {
	f := newNoteFixture(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(cfgManager.GetConfigFile()), "pending-patch-results"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	ran := false
	startPatch = func(wsMsg) error { ran = true; return nil }
	if err := runNotedPatch(wsMsg{patchRunID: testRunID}); err != nil || !ran || f.notes() != 0 {
		t.Fatalf("ran = %v, %v", ran, err)
	}
}

func TestARunThatWasCutOffIsReportedOnceNothingOfItCanBeAtWork(t *testing.T) {
	before, after := time.Now().Add(-time.Hour), time.Now().Add(time.Minute)
	for name, tc := range map[string]struct {
		boot   *time.Time
		ended  bool
		report bool
	}{
		"crash or restart by hand, systemd ended everything": {&before, true, true},
		"crash, the package manager may still be at work":    {&before, false, false},
		"crash, boot time unknown":                           {nil, false, false},
		"power loss":                                         {&after, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newNoteFixture(t)
			f.killedDuringRun()
			f.host(tc.boot, tc.ended, false)
			f.connect()
			f.connect()
			want, notes := []string{}, 1
			if tc.report {
				want, notes = []string{"interrupted " + testRunID}, 0
			}
			if got := f.sent(); !slices.Equal(got, want) && len(got)+len(want) > 0 || f.notes() != notes {
				t.Fatalf("sent %v with %d notes left, want %v and %d", got, f.notes(), want, notes)
			}
		})
	}
}

func TestAReportWaitsUntilTheHelperHasEnded(t *testing.T) {
	f := newNoteFixture(t)
	f.killedDuringRun()
	checks := 0
	patchProcessesEnded = func() (bool, bool) {
		if checks++; checks < 4 {
			return false, true
		}
		return true, false
	}
	f.connect()
	if got := f.sent(); checks != 4 || len(got) != 1 || f.notes() != 0 {
		t.Fatalf("%d checks, sent %v", checks, got)
	}

	f.killedDuringRun()
	checks = 0
	patchProcessesEnded = func() (bool, bool) { checks++; return false, true }
	f.connect()
	if checks != leftRunsChecks || len(f.sent()) != 1 || f.notes() != 1 {
		t.Fatalf("%d checks, sent %v: the checks must end and the note must stay", checks, f.sent())
	}

	gone := make(chan struct{})
	close(gone)
	checks = 0
	reportLeftRuns(gone)
	if checks != 0 {
		t.Fatal("a lost connection must end the checks")
	}
}

func TestARunThatIsActiveAgainIsNotReported(t *testing.T) {
	f := newNoteFixture(t)
	f.killedDuringRun()
	f.host(nil, true, false)
	startPatch = func(wsMsg) error {
		f.connect()
		return nil
	}
	if err := runNotedPatch(wsMsg{patchRunID: testRunID}); err != nil {
		t.Fatal(err)
	}
	f.connect()
	if got := f.sent(); len(got) != 0 || f.notes() != 0 {
		t.Fatalf("sent %v", got)
	}
}

func TestAReportThatCannotBeDeliveredWaitsForTheNextConnection(t *testing.T) {
	f := newNoteFixture(t)
	f.killedDuringRun()
	f.host(nil, true, true)
	f.answer(http.StatusServiceUnavailable)
	f.connect()
	if got := f.sent(); len(got) != 1 || f.notes() != 1 {
		t.Fatalf("sent %v with %d notes left, want one try and the note", got, f.notes())
	}
	f.restart()
	f.answer(http.StatusOK)
	backoff := time.Millisecond
	_, _ = connectOnce(make(chan wsMsg, 1), &backoff)
	deadline := time.Now().Add(10 * time.Second)
	for f.notes() != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := f.sent(); len(got) != 2 || f.notes() != 0 {
		t.Fatalf("sent %v with %d notes left after the next connection", got, f.notes())
	}
}

func TestAFailedReportIsNotRepeatedWhileAnotherRunWaits(t *testing.T) {
	f := newNoteFixture(t)
	c := client.New(cfgManager, logger)
	boot := time.Now().Add(-time.Hour)
	for id, start := range map[string]time.Time{testRunID: boot.Add(-time.Minute), "22222222-2222-4222-8222-222222222222": boot.Add(time.Minute)} {
		if err := c.NotePatchRun(id, start); err != nil {
			t.Fatal(err)
		}
	}
	f.restart()
	f.host(&boot, false, true)
	f.answer(http.StatusServiceUnavailable)
	f.connect()
	if got := f.sent(); len(got) != 1 || got[0] != "interrupted "+testRunID || f.notes() != 2 {
		t.Fatalf("sent %v with %d notes left, want one try for the run from before the restart", got, f.notes())
	}
}

func TestALostFinalReportIsDeliveredInsteadOfACutOff(t *testing.T) {
	f := newNoteFixture(t)
	f.answer(http.StatusServiceUnavailable)
	startPatch = func(msg wsMsg) error {
		_ = client.New(cfgManager, logger).SendPatchFinal(context.Background(), msg.patchRunID, "completed", "done", "", nil)
		panic("killed before the run had returned")
	}
	func() {
		defer func() { _ = recover() }()
		_ = runNotedPatch(wsMsg{patchRunID: testRunID})
	}()
	f.restart()
	f.answer(http.StatusOK)
	f.host(nil, true, false)
	f.connect()
	if n, err := client.New(cfgManager, logger).FlushPatchResults(context.Background()); err != nil || n != 1 {
		t.Fatalf("replayed %d: %v", n, err)
	}
	if got := f.sent(); len(got) != 2 || got[0] != "completed "+testRunID || got[1] != got[0] {
		t.Fatalf("sent %v, want the real result only", got)
	}
}

func TestEndedWithServices(t *testing.T) {
	const kill = "\nKillMode=control-group\nSendSIGKILL=yes\n"
	agent := "MainPID=42\nActiveState=active\nExecMainStartTimestampMonotonic=1000" + kill
	helper := func(state, start string) string {
		return agent + "\nMainPID=7\nActiveState=" + state + "\nExecMainStartTimestampMonotonic=" + start + kill
	}
	for name, tc := range map[string]struct {
		show         string
		pid          int
		ended, later bool
	}{
		"root agent, no helper":                   {helper("inactive", "0"), 42, true, false},
		"helper has gone":                         {helper("inactive", "500"), 42, true, false},
		"helper failed":                           {helper("failed", "500"), 42, true, false},
		"helper started after the agent":          {helper("active", "1500"), 42, true, false},
		"helper from before the agent":            {helper("active", "500"), 42, false, true},
		"helper from before the agent, ending":    {helper("deactivating", "500"), 42, false, true},
		"agent started by hand":                   {helper("inactive", "0"), 43, false, false},
		"agent's children are left alone":         {strings.Replace(helper("inactive", "0"), "control-group", "process", 1), 42, false, false},
		"helper's children are left alone":        {agent + "\nMainPID=0\nActiveState=inactive\nExecMainStartTimestampMonotonic=0\nKillMode=process\nSendSIGKILL=yes\n", 42, false, false},
		"children may ignore the signal":          {strings.Replace(helper("inactive", "0"), "SendSIGKILL=yes", "SendSIGKILL=no", 1), 42, false, false},
		"an old systemd that names no start time": {helper("active", ""), 42, false, false},
		"one unit only":                           {agent, 42, false, false},
		"no answer":                               {"", 42, false, false},
	} {
		if ended, later := endedWithServices(tc.show, tc.pid); ended != tc.ended || later != tc.later {
			t.Errorf("%s: %v %v, want %v %v", name, ended, later, tc.ended, tc.later)
		}
	}
}
