//go:build !windows

package commands

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/hypervisor"
	"patchmon-agent/internal/privileged"
)

const (
	jobID     = "0b8f1c2d-3e4f-4a5b-9c6d-7e8f9a0b1c2d"
	testProof = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
	allowed   = "mode: full\nallow_guest_snapshots: true\n"
)

type snapshotHypervisor struct {
	fakeHypervisor
	mu      sync.Mutex
	calls   []string
	err     error
	proofs  []string
	block   chan struct{}
	started chan struct{}
	ctxErr  error
}

func (f *snapshotHypervisor) called(ctx context.Context, op string) error {
	f.mu.Lock()
	f.calls = append(f.calls, op)
	f.mu.Unlock()
	if f.block != nil {
		close(f.started)
		<-f.block
		f.ctxErr = ctx.Err()
	}
	return f.err
}

func (f *snapshotHypervisor) ReadProof(ctx context.Context, _ hypervisor.Identity) (string, error) {
	err := f.called(ctx, "read_proof")
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.proofs) == 0 {
		return testProof, err
	}
	p := f.proofs[0]
	f.proofs = f.proofs[1:]
	if p == "" {
		return "", hypervisor.Errorf(hypervisor.CodeProofFailed, "not written yet")
	}
	return p, err
}

func (f *snapshotHypervisor) Check(ctx context.Context, _ hypervisor.Identity) (hypervisor.Readiness, error) {
	return hypervisor.Readiness{Ready: true, Storage: []hypervisor.Storage{}}, f.called(ctx, "check")
}

func (f *snapshotHypervisor) CreateSnapshot(ctx context.Context, _ hypervisor.Identity, s hypervisor.Snapshot) (hypervisor.Ref, error) {
	return hypervisor.Ref{Ref: s.Name, TakenAt: "2026-12-30T02:00:14Z", Frozen: true}, f.called(ctx, "create")
}

func (f *snapshotHypervisor) SnapshotStatus(ctx context.Context, _ hypervisor.Identity, _ hypervisor.Snapshot) (hypervisor.State, error) {
	return hypervisor.State{State: "absent"}, f.called(ctx, "status")
}

func (f *snapshotHypervisor) DeleteSnapshot(ctx context.Context, _ hypervisor.Identity, _ hypervisor.Snapshot) error {
	return f.called(ctx, "delete")
}

func (f *snapshotHypervisor) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type jobServer struct {
	mu     sync.Mutex
	posts  []map[string]any
	status int
}

func (s *jobServer) finals() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for _, p := range s.posts {
		if p["status"] != "started" {
			b, _ := json.Marshal(p)
			out = append(out, string(b))
		}
	}
	return out
}

func newJobRunner(t *testing.T, path string) (*guestJobRunner, *jobServer) {
	t.Helper()
	js := &jobServer{status: http.StatusOK}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &body)
		js.mu.Lock()
		defer js.mu.Unlock()
		js.posts = append(js.posts, body)
		if r.URL.Path != "/api/v1/hosts/guest-jobs/"+jobID+"/result" {
			t.Errorf("posted to %s", r.URL.Path)
		}
		w.WriteHeader(js.status)
	}))
	t.Cleanup(srv.Close)
	r := newGuestJobRunner(path)
	c := inventoryClient(t, srv.URL)
	r.client = func() *client.Client { return c }
	r.runner = func() privileged.Runner { return privileged.Local{Handler: privilegedHandler} }
	r.after = func() {}
	prev := guestProofPoll
	guestProofPoll = time.Millisecond
	t.Cleanup(func() { guestProofPoll = prev })
	return r, js
}

func contractJob(t *testing.T, name string) *guestJob {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "guestjobs", name))
	if err != nil {
		t.Fatal(err)
	}
	var j guestJob
	if err := json.Unmarshal(data, &j); err != nil {
		t.Fatal(err)
	}
	if j.Op == "read_proof" {
		sum := sha256.Sum256([]byte(testProof))
		j.ProofSHA256 = hex.EncodeToString(sum[:])
	}
	return &j
}

func TestGuestJobsAnswerAsTheContractSays(t *testing.T) {
	cases := map[string]string{
		"job_read_proof.json":      `{"proof":"` + testProof + `"}`,
		"job_check.json":           `{"can_freeze":false,"code":null,"locked":false,"ready":true,"storage":[],"uncovered_mounts":0}`,
		"job_snapshot_create.json": `{"frozen":true,"ref":"patchmon-20261230T0200-1a2b3c4d","taken_at":"2026-12-30T02:00:14Z","uncovered_mounts":0}`,
		"job_snapshot_status.json": `{"problem":null,"since":null,"state":"absent","taken_at":null,"thawed":null}`,
		"job_snapshot_delete.json": `{"deleted":true}`,
	}
	for name, result := range cases {
		hv := &snapshotHypervisor{}
		useHypervisor(t, hv, allowed)
		path := filepath.Join(t.TempDir(), "jobs.json")
		r, js := newJobRunner(t, path)
		r.process(contractJob(t, name))
		want := `{"code":null,"error":null,"result":` + result + `,"status":"succeeded"}`
		if got := js.finals(); len(got) != 1 || got[0] != want {
			t.Errorf("%s: %v\nwant %s", name, got, want)
		}
		if js.posts[0]["status"] != "started" {
			t.Errorf("%s: %v", name, js.posts[0])
		}
		r.process(contractJob(t, name))
		restarted, js2 := newJobRunner(t, path)
		restarted.process(contractJob(t, name))
		if hv.count() != 1 {
			t.Errorf("%s ran %d times", name, hv.count())
		}
		stored, _ := os.ReadFile(path)
		if name == "job_read_proof.json" {
			if strings.Contains(string(stored), testProof) {
				t.Error("the proof was stored")
			}
			continue
		}
		if a, b := js.finals(), js2.finals(); len(a) != 2 || a[1] != want || len(b) != 1 || b[0] != want {
			t.Errorf("%s repeated: %v %v", name, a, b)
		}
	}
}

func TestAJobCutShortByARestartIsNotRunAgain(t *testing.T) {
	hv := &snapshotHypervisor{}
	useHypervisor(t, hv, allowed)
	path := filepath.Join(t.TempDir(), "jobs.json")
	first, _ := newJobRunner(t, path)
	if isNew, _, err := first.store.claim(jobID); !isNew || err != nil {
		t.Fatal(isNew, err)
	}
	r, js := newJobRunner(t, path)
	r.process(contractJob(t, "job_snapshot_create.json"))
	if got := js.finals(); hv.count() != 0 || len(got) != 1 || !strings.Contains(got[0], `"code":"snapshot_timeout"`) {
		t.Errorf("ran %d times, answered %v", hv.count(), got)
	}
}

func TestAnUnusableJobFileIsMovedAside(t *testing.T) {
	for name, spoil := range map[string]func(path string) error{
		"broken": func(path string) error { return os.WriteFile(path, []byte("{broken"), 0o600) },
		"too large": func(path string) error {
			return errors.Join(os.WriteFile(path, []byte("{}"), 0o600), os.Truncate(path, guestJobMaxFile+1))
		},
		"a link":   func(path string) error { return os.Symlink("/etc/hostname", path) },
		"a folder": func(path string) error { return os.Mkdir(path, 0o700) },
	} {
		hv := &snapshotHypervisor{}
		useHypervisor(t, hv, allowed)
		path := filepath.Join(t.TempDir(), "jobs.json")
		if err := spoil(path); err != nil {
			t.Fatal(err)
		}
		before, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			r, js := newJobRunner(t, path)
			r.process(contractJob(t, "job_snapshot_create.json"))
			if got := js.finals(); hv.count() != 1 || len(got) != 1 || !strings.Contains(got[0], `"status":"succeeded"`) {
				t.Errorf("%s: ran %d times, answered %v", name, hv.count(), got)
			}
		}
		if after, err := os.Lstat(path + ".broken"); err != nil || after.Mode() != before.Mode() || after.Size() != before.Size() {
			t.Errorf("%s: moved aside as %v, %v", name, after, err)
		}
	}
}

func TestTheKeptErrorsOfAFullDayStayReadable(t *testing.T) {
	for name, msg := range map[string]string{
		"escaped by JSON": strings.Repeat("<", 5000),
		"four bytes each": strings.Repeat("\U0001F600", 5000),
		"not text":        strings.Repeat("\xff\x1b[31m\u2028", 5000),
	} {
		path := filepath.Join(t.TempDir(), "jobs.json")
		s := newGuestJobRunner(path).store
		if _, _, err := s.claim(jobID); err != nil {
			t.Fatal(err)
		}
		s.finish(jobID, failedGuestJob(hypervisor.CodeSnapshotFailed, msg))
		info, err := os.Stat(path)
		if err != nil || info.Size()*guestJobMaxRecords > guestJobMaxFile {
			t.Errorf("%s: %v bytes for one job, %v", name, info.Size(), err)
		}
		_, again, err := newGuestJobRunner(path).store.claim(jobID)
		if err != nil || again == nil || again.Error == nil || len(*again.Error) > guestJobKeptError || *again.Code != hypervisor.CodeSnapshotFailed {
			t.Errorf("%s: %+v %v", name, again, err)
		}
	}
}

func TestGuestJobRefusals(t *testing.T) {
	change := func(f func(*guestJob)) *guestJob {
		j := contractJob(t, "job_snapshot_delete.json")
		f(j)
		return j
	}
	same := func(*guestJob) {}
	cases := map[string]struct {
		policy string
		job    *guestJob
		err    error
		code   string
	}{
		"not allowed":         {"mode: full\n", change(same), nil, "refused_by_policy"},
		"report-only":         {"mode: report-only\nallow_guest_snapshots: true\n", change(same), nil, "refused_by_policy"},
		"broken policy":       {"allow_guest_snapshots: 1\n", change(same), nil, "refused_by_policy"},
		"unknown op":          {allowed, change(func(j *guestJob) { j.Op = "rollback" }), nil, "snapshot_failed"},
		"helper op name":      {allowed, change(func(j *guestJob) { j.Op = "system.reboot" }), nil, "snapshot_failed"},
		"no guest":            {allowed, change(func(j *guestJob) { j.Guest = nil }), nil, "snapshot_failed"},
		"no snapshot":         {allowed, change(func(j *guestJob) { j.Snapshot = nil }), nil, "snapshot_failed"},
		"a person's name":     {allowed, change(func(j *guestJob) { j.Snapshot.Name = "before-upgrade" }), nil, "snapshot_failed"},
		"driver refuses":      {allowed, change(same), hypervisor.Errorf("not_our_snapshot", "no"), "not_our_snapshot"},
		"driver breaks":       {allowed, change(same), errors.New("boom"), "snapshot_failed"},
		"snapshot on a check": {allowed, change(func(j *guestJob) { j.Op = "check" }), nil, "snapshot_failed"},
	}
	for name, c := range cases {
		hv := &snapshotHypervisor{err: c.err}
		useHypervisor(t, hv, c.policy)
		r, js := newJobRunner(t, filepath.Join(t.TempDir(), "jobs.json"))
		r.process(c.job)
		if got := js.finals(); len(got) != 1 || !strings.Contains(got[0], `"code":"`+c.code+`"`) || !strings.Contains(got[0], `"result":{}`) {
			t.Errorf("%s: %v", name, got)
		}
		if c.err == nil && hv.count() != 0 {
			t.Errorf("%s: reached the hypervisor", name)
		}
	}
}

func TestReadProofWaitsForTheRightValue(t *testing.T) {
	hv := &snapshotHypervisor{proofs: []string{"", strings.Repeat("0", 64), testProof}}
	useHypervisor(t, hv, allowed)
	r, js := newJobRunner(t, filepath.Join(t.TempDir(), "jobs.json"))
	r.process(contractJob(t, "job_read_proof.json"))
	if got := js.finals(); hv.count() != 3 || !strings.Contains(got[0], testProof) {
		t.Errorf("%d reads, %v", hv.count(), got)
	}
	hv = &snapshotHypervisor{}
	useHypervisor(t, hv, allowed)
	r, js = newJobRunner(t, filepath.Join(t.TempDir(), "jobs.json"))
	j := contractJob(t, "job_read_proof.json")
	j.ProofSHA256, j.TimeoutSeconds = strings.Repeat("0", 64), 1
	r.process(j)
	if got := js.finals(); !strings.Contains(got[0], `"code":"proof_failed"`) || strings.Contains(got[0], testProof) {
		t.Errorf("a stale proof must not be passed on: %v", got)
	}
}

func TestCreateSurvivesADisconnectAndAdmitsOneAtATime(t *testing.T) {
	hv := &snapshotHypervisor{block: make(chan struct{}), started: make(chan struct{})}
	useHypervisor(t, hv, allowed)
	req, err := contractJob(t, "job_snapshot_create.json").request()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := runGuestOperation(ctx, req, "")
		done <- err
	}()
	<-hv.started
	cancel()
	_, err = runGuestOperation(context.Background(), req, "")
	if hypervisor.CodeOf(err, "") != hypervisor.CodeProviderBusy {
		t.Errorf("a second create: %v", err)
	}
	close(hv.block)
	if err := <-done; err != nil || hv.ctxErr != nil {
		t.Errorf("the create was cancelled with its agent: %v %v", err, hv.ctxErr)
	}
}

func TestSnapshotsAndNodeWorkExcludeEachOther(t *testing.T) {
	hv := &snapshotHypervisor{}
	useHypervisor(t, hv, allowed)
	r, js := newJobRunner(t, filepath.Join(t.TempDir(), "jobs.json"))
	nodeWork.RLock()
	r.process(contractJob(t, "job_snapshot_create.json"))
	nodeWork.RUnlock()
	if got := js.finals(); hv.count() != 0 || !strings.Contains(got[0], "provider_busy") {
		t.Errorf("a create while the node is patched: %v", got)
	}

	hv = &snapshotHypervisor{block: make(chan struct{}), started: make(chan struct{})}
	useHypervisor(t, hv, allowed)
	r, _ = newJobRunner(t, filepath.Join(t.TempDir(), "jobs.json"))
	done := make(chan struct{})
	go func() {
		r.process(contractJob(t, "job_snapshot_create.json"))
		close(done)
	}()
	<-hv.started
	if nodeWork.TryRLock() {
		nodeWork.RUnlock()
		t.Error("a patch run must wait for the snapshot")
	}
	if deferred, _ := updateAgentUnlessPatching(); !deferred {
		t.Error("an agent update must wait for the snapshot")
	}
	patchUpdateMu.Lock()
	agentUpdateDeferred = false
	patchUpdateMu.Unlock()
	close(hv.block)
	<-done
}

func TestResultDelivery(t *testing.T) {
	prevFor, prevWait := guestJobResultFor, guestJobRetryWait
	t.Cleanup(func() { guestJobResultFor, guestJobRetryWait = prevFor, prevWait })
	guestJobResultFor, guestJobRetryWait = 20*time.Second, time.Millisecond
	hv := &snapshotHypervisor{}
	useHypervisor(t, hv, allowed)
	r, js := newJobRunner(t, filepath.Join(t.TempDir(), "jobs.json"))
	js.status = http.StatusConflict
	r.process(contractJob(t, "job_check.json"))
	if got := js.finals(); len(got) != 1 {
		t.Errorf("409 is final: %v", got)
	}
	js.mu.Lock()
	js.posts, js.status = nil, http.StatusServiceUnavailable
	js.mu.Unlock()
	go func() {
		for len(js.finals()) < 1 {
			time.Sleep(time.Millisecond)
		}
		js.mu.Lock()
		js.status = http.StatusOK
		js.mu.Unlock()
	}()
	r.deliver(r.client(), jobID, &client.GuestJobResult{Status: jobSucceeded})
	if got := js.finals(); len(got) < 2 {
		t.Errorf("a server error is retried: %v", got)
	}
}

func TestBadGuestJobMessagesAreIgnored(t *testing.T) {
	r, js := newJobRunner(t, filepath.Join(t.TempDir(), "jobs.json"))
	for _, m := range []string{"", "[]", `{"job_id":"../../x","op":"check"}`, `{"op":"check"}`, `{"job_id":1}`, fmt.Sprintf(`{"job_id":%q,"guest":"x"}`, jobID)} {
		r.handle([]byte(m))
	}
	time.Sleep(20 * time.Millisecond)
	if len(js.posts) != 0 {
		t.Errorf("%v", js.posts)
	}
}

func TestGuestProofFile(t *testing.T) {
	prev := guestProofFile
	t.Cleanup(func() { guestProofFile = prev })
	guestProofFile = filepath.Join(t.TempDir(), "guest-proof")
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, guestProofFile); err != nil {
		t.Fatal(err)
	}
	handleGuestProof([]byte(`{"type":"guest_proof","proof":"` + testProof + `","ttl_seconds":120}`))
	info, err := os.Lstat(guestProofFile)
	if err != nil || info.Mode() != 0o600 {
		t.Fatalf("%v %v", info, err)
	}
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Error("the proof was written through a symlink")
	}
	for _, bad := range []string{`{"proof":"x"}`, `{"proof":"` + strings.ToUpper(testProof) + `"}`, `{"proof":"` + testProof + `\nroot"}`, `{`} {
		handleGuestProof([]byte(bad))
	}
	if b, _ := os.ReadFile(guestProofFile); string(b) != testProof+"\n" {
		t.Errorf("%q", b)
	}
	removeGuestProof(strings.Repeat("0", 64))
	if _, err := os.Stat(guestProofFile); err != nil {
		t.Error("the end of an older proof's time must leave a newer one")
	}
	removeGuestProof(testProof)
	if _, err := os.Stat(guestProofFile); !os.IsNotExist(err) {
		t.Error("the proof must be removed")
	}
}
