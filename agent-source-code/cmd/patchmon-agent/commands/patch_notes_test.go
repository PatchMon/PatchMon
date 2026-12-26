package commands

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	prevStart, prevEnded, prevEvery, prevSlowly, prevBoot, prevService := startPatch, patchProcessesEnded, leftRunsEvery, leftRunsSlowly, leftRunsBoot, runsInAgentService
	t.Cleanup(func() {
		leftRunsReport.Lock()
		defer leftRunsReport.Unlock()
		leftRunsMu.Lock()
		defer leftRunsMu.Unlock()
		startPatch, patchProcessesEnded, leftRunsEvery, leftRunsSlowly, leftRunsBoot, runsInAgentService = prevStart, prevEnded, prevEvery, prevSlowly, prevBoot, prevService
		leftRuns = nil
	})
	leftRunsEvery = time.Millisecond
	runsInAgentService = func() bool { return true }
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

// stayConnected reports in the background until the returned func ends the connection.
func (f *noteFixture) stayConnected() (end func()) {
	done, returned := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(returned)
		reportLeftRuns(done)
	}()
	return func() {
		close(done)
		<-returned
	}
}

func (f *noteFixture) eventually(what string, ok func() bool) {
	f.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			f.t.Fatalf("%s did not happen; sent %v with %d notes left", what, f.sent(), f.notes())
		}
	}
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
		if checks++; checks < 2*leftRunsChecks {
			return false, true
		}
		return true, false
	}
	leftRunsSlowly = time.Millisecond
	f.connect()
	if got := f.sent(); checks != 2*leftRunsChecks || len(got) != 1 || f.notes() != 0 {
		t.Fatalf("%d checks, sent %v: a long wait must not end the checks", checks, got)
	}
}

func TestTheChecksGetSlowerAndEndWithTheConnection(t *testing.T) {
	f := newNoteFixture(t)
	f.killedDuringRun()
	var checks atomic.Int32
	patchProcessesEnded = func() (bool, bool) { checks.Add(1); return false, true }
	leftRunsSlowly = time.Hour
	end := f.stayConnected()
	f.eventually("the quick checks", func() bool { return checks.Load() == leftRunsChecks })
	time.Sleep(50 * time.Millisecond)
	if n := checks.Load(); n != leftRunsChecks {
		t.Fatalf("%d checks, want a pause after %d", n, leftRunsChecks)
	}
	end()
	end = f.stayConnected()
	end()
	if len(f.sent()) != 0 || f.notes() != 1 {
		t.Fatalf("sent %v with %d notes left", f.sent(), f.notes())
	}
	gone := make(chan struct{})
	close(gone)
	before := checks.Load()
	reportLeftRuns(gone)
	if checks.Load() != before {
		t.Fatal("a lost connection must end the checks")
	}
}

func TestARunOfAnAgentStartedByHandWaitsForANewBoot(t *testing.T) {
	f := newNoteFixture(t)
	runsInAgentService = func() bool { return false }
	f.killedDuringRun()
	before, after := time.Now().Add(-time.Hour), time.Now().Add(time.Minute)
	f.host(&before, true, true)
	f.connect()
	if len(f.sent()) != 0 || f.notes() != 1 {
		t.Fatalf("sent %v: systemd ends nothing that an agent started by hand left behind", f.sent())
	}
	f.host(&after, false, false)
	f.connect()
	if got := f.sent(); len(got) != 1 || f.notes() != 0 {
		t.Fatalf("after a new boot: sent %v", got)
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

func TestAReportThatCannotBeDeliveredIsTriedAgain(t *testing.T) {
	f := newNoteFixture(t)
	f.killedDuringRun()
	f.host(nil, true, false)
	f.answer(http.StatusServiceUnavailable)
	end := f.stayConnected()
	f.eventually("a second try", func() bool { return len(f.sent()) > 1 })
	f.answer(http.StatusOK)
	f.eventually("the report", func() bool { return f.notes() == 0 })
	end()

	f.killedDuringRun()
	f.answer(http.StatusServiceUnavailable)
	tries := len(f.sent())
	end = f.stayConnected()
	f.eventually("a try", func() bool { return len(f.sent()) > tries })
	end()
	if f.notes() != 1 {
		t.Fatal("the note must stay for the next connection")
	}
	tries = len(f.sent())
	f.restart()
	f.answer(http.StatusOK)
	backoff := time.Millisecond
	_, _ = connectOnce(make(chan wsMsg, 1), &backoff)
	deadline := time.Now().Add(10 * time.Second)
	for f.notes() != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := f.sent(); len(got) != tries+1 || f.notes() != 0 {
		t.Fatalf("sent %v with %d notes left after the next connection", got, f.notes())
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

// The service loop itself cannot run in a test: it starts collectors that call this machine's package managers.
func TestTheServiceLoopReadsAndWritesTheNotes(t *testing.T) {
	calls := callsIn(t, "serve.go", "runServiceLoop")
	for _, name := range []string{"loadLeftRuns", "FlushPatchResults", "wsLoop", "beginPatchRun", "runNotedPatch"} {
		if len(calls[name]) != 1 {
			t.Fatalf("runServiceLoop calls %s %d times, want once", name, len(calls[name]))
		}
	}
	if load := calls["loadLeftRuns"][0]; load > calls["FlushPatchResults"][0] || load > calls["wsLoop"][0] {
		t.Error("the notes must be read before results are replayed and before the agent connects")
	}
	if calls["runNotedPatch"][0] < calls["beginPatchRun"][0] {
		t.Error("the note must be written only for a run that may start")
	}
	for _, name := range []string{"startPatch", "runPatch", "runPatchWindows", "runPatchMacOS"} {
		if len(calls[name]) != 0 {
			t.Errorf("runServiceLoop calls %s without a note", name)
		}
	}
}

// callsIn returns where the function calls others, by the name of what it calls.
func callsIn(t *testing.T, path, function string) map[string][]token.Pos {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	calls := map[string][]token.Pos{}
	for _, d := range file.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != function {
			continue
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				switch f := call.Fun.(type) {
				case *ast.Ident:
					calls[f.Name] = append(calls[f.Name], call.Pos())
				case *ast.SelectorExpr:
					calls[f.Sel.Name] = append(calls[f.Sel.Name], call.Pos())
				}
			}
			return true
		})
	}
	return calls
}

// A patch run needs the package manager of the host, so only its order can be checked here.
func TestAPatchRunAnnouncesItsStopAndWaitsForALostHelper(t *testing.T) {
	for path, fn := range map[string]string{"serve.go": "runPatch", "patch_macos_darwin.go": "runPatchMacOS"} {
		calls := callsIn(t, path, fn)
		work := "runPatchRequest"
		if fn == "runPatchMacOS" {
			work = "RunPlan"
		}
		if len(calls["announceStop"]) != 1 || len(calls[work]) != 1 || len(calls["announced"]) == 0 {
			t.Fatalf("%s: announceStop %d, %s %d, announced %d", fn, len(calls["announceStop"]), work, len(calls[work]), len(calls["announced"]))
		}
		if calls["announceStop"][0] > calls[work][0] || calls["announced"][0] < calls[work][0] {
			t.Errorf("%s: the stop must be announced for as long as the work lasts", fn)
		}
	}
	calls := callsIn(t, "serve.go", "runPatch")
	if len(calls["helperGone"]) != 1 || len(calls["waitForPackageWork"]) != 1 || calls["waitForPackageWork"][0] < calls["runPatchRequest"][0] || calls["packageWork"][0] > calls["runPatchRequest"][0] {
		t.Error("runPatch must wait for what a lost helper has left at work")
	}
}
