package commands

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/hypervisor"
	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/privileged"
)

const (
	capabilityGuestJobs = "guest-jobs"

	guestJobMemory      = 24 * time.Hour
	guestJobMaxRecords  = 5000
	guestJobMaxFile     = 32 << 20
	guestJobWaiting     = 200
	guestJobParallel    = 4
	guestJobMaxError    = 2000
	guestJobKeptError   = 500
	guestJobClientExtra = 15 * time.Second

	jobStarted   = "started"
	jobSucceeded = "succeeded"
	jobFailed    = "failed"
)

var (
	guestJobResultFor = 10 * time.Minute
	guestJobRetryWait = 5 * time.Second
	guestProofPoll    = 3 * time.Second
)

// nodeWork is held for reading by a patch run and for writing by a guest snapshot, both inside beginPatchRun.
var nodeWork sync.RWMutex

var guestJobOps = map[string]string{
	"read_proof":      privileged.OpGuestReadProof,
	"check":           privileged.OpGuestCheck,
	"snapshot_create": privileged.OpGuestSnapshotCreate,
	"snapshot_status": privileged.OpGuestSnapshotStatus,
	"snapshot_delete": privileged.OpGuestSnapshotDelete,
}

type guestJob struct {
	JobID          string               `json:"job_id"`
	Op             string               `json:"op"`
	Guest          *hypervisor.Identity `json:"guest"`
	Snapshot       *hypervisor.Snapshot `json:"snapshot"`
	ProofSHA256    string               `json:"proof_sha256"`
	TimeoutSeconds int                  `json:"timeout_seconds"`
}

func (j *guestJob) request() (*privileged.Request, error) {
	req := &privileged.Request{Op: guestJobOps[j.Op], Guest: j.Guest, Snapshot: j.Snapshot}
	if req.Op == "" {
		return nil, errors.New("unknown guest job")
	}
	if j.Op == "read_proof" && !hypervisor.ProofPattern.MatchString(j.ProofSHA256) {
		return nil, errors.New("read_proof needs proof_sha256")
	}
	return req, req.Validate()
}

func (j *guestJob) limit(op string) time.Duration {
	limit := guestOpLimits[op]
	if asked := time.Duration(j.TimeoutSeconds) * time.Second; j.TimeoutSeconds > 0 && j.TimeoutSeconds < int(limit/time.Second) {
		limit = asked
	}
	return limit
}

// guestJobStore remembers the jobs this node has seen, so that none runs twice, even after a restart.
type guestJobStore struct {
	mu      sync.Mutex
	path    string
	loaded  bool
	records map[string]*guestJobRecord
	running map[string]bool
}

type guestJobRecord struct {
	SeenAt time.Time              `json:"seen_at"`
	Result *client.GuestJobResult `json:"result,omitempty"`
}

func (s *guestJobStore) load() error {
	if s.loaded {
		return nil
	}
	records, err := readGuestJobs(s.path)
	if err != nil {
		aside := s.path + ".broken"
		if moveErr := os.Rename(s.path, aside); moveErr != nil {
			return fmt.Errorf("%w; it could not be moved aside: %w", err, moveErr)
		}
		logger.WithError(err).Warn("guest_job: the list of earlier jobs cannot be used; it was moved to " + aside + " and a new one starts empty")
		records = nil
	}
	if records == nil {
		records = map[string]*guestJobRecord{}
	}
	s.records, s.running, s.loaded = records, map[string]bool{}, true
	return nil
}

func readGuestJobs(path string) (map[string]*guestJobRecord, error) {
	info, err := os.Lstat(path)
	switch {
	case os.IsNotExist(err):
		return nil, nil
	case err != nil:
		return nil, err
	case !info.Mode().IsRegular():
		return nil, fmt.Errorf("%s is not a regular file", path)
	case info.Size() > guestJobMaxFile:
		return nil, fmt.Errorf("%s is too large", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var records map[string]*guestJobRecord
	if err := json.Unmarshal(data, &records); err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	for id, r := range records {
		if r == nil {
			delete(records, id)
		}
	}
	return records, nil
}

func (s *guestJobStore) save() error {
	data, err := json.Marshal(s.records)
	if err != nil {
		return err
	}
	return replaceFile(s.path, data)
}

// claim records id before its job runs. When id was seen before it returns the answer to send again, or
// nothing while the job still runs.
func (s *guestJobStore) claim(id string) (isNew bool, again *client.GuestJobResult, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return false, nil, err
	}
	if r, seen := s.records[id]; seen {
		switch {
		case s.running[id]:
			return false, nil, nil
		case r.Result != nil:
			return false, r.Result, nil
		}
		return false, failedGuestJob(hypervisor.CodeSnapshotTimeout, "the agent restarted while this job ran, so its outcome is not known"), nil
	}
	for old, r := range s.records {
		if !s.running[old] && time.Since(r.SeenAt) > guestJobMemory {
			delete(s.records, old)
		}
	}
	if len(s.records) >= guestJobMaxRecords {
		return false, nil, errors.New("too many guest jobs in the last 24 hours")
	}
	s.records[id] = &guestJobRecord{SeenAt: time.Now().UTC()}
	if err := s.save(); err != nil {
		delete(s.records, id)
		return false, nil, err
	}
	s.running[id] = true
	return true, nil, nil
}

func (s *guestJobStore) finish(id string, res *client.GuestJobResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.running, id)
	if r := s.records[id]; r != nil {
		kept := *res
		if len(kept.Result) > 0 && kept.Secret {
			// A proof is used once and does not belong on disk.
			kept = *failedGuestJob(hypervisor.CodeProofFailed, "this proof was already read")
		}
		if kept.Error != nil {
			short := shortError(*kept.Error)
			kept.Error = &short
		}
		r.Result = &kept
		if err := s.save(); err != nil {
			logger.WithError(err).Warn("guest_job: the result could not be stored")
		}
	}
}

// shortError cuts an error to guestJobKeptError bytes, so that guestJobMaxRecords of them stay far below guestJobMaxFile.
func shortError(msg string) string {
	msg = logutil.Sanitize(strings.ToValidUTF8(msg, ""))
	if len(msg) <= guestJobKeptError {
		return msg
	}
	return strings.ToValidUTF8(msg[:guestJobKeptError], "")
}

func failedGuestJob(code, msg string) *client.GuestJobResult {
	if r := []rune(msg); len(r) > guestJobMaxError {
		msg = string(r[:guestJobMaxError])
	}
	return &client.GuestJobResult{Status: jobFailed, Code: &code, Error: &msg}
}

type guestJobRunner struct {
	store   *guestJobStore
	policy  func() (privileged.Policy, []string)
	runner  func() privileged.Runner
	client  func() *client.Client
	after   func()
	waiting chan struct{}
	slots   chan struct{}
}

func newGuestJobRunner(path string) *guestJobRunner {
	return &guestJobRunner{
		store:   &guestJobStore{path: path},
		policy:  func() (privileged.Policy, []string) { return loadHostPolicy() },
		runner:  privRunner,
		client:  func() *client.Client { return client.New(cfgManager, logger) },
		after:   requestGuestInventory,
		waiting: make(chan struct{}, guestJobWaiting),
		slots:   make(chan struct{}, guestJobParallel),
	}
}

var guestJobs = sync.OnceValue(func() *guestJobRunner {
	return newGuestJobRunner(filepath.Join(filepath.Dir(cfgManager.GetConfigFile()), "guest-jobs.json"))
})

func (r *guestJobRunner) handle(data []byte) {
	var job guestJob
	if err := json.Unmarshal(data, &job); err != nil || !rebootIDPattern.MatchString(job.JobID) {
		logger.Warn("guest_job: ignored a message without a valid job_id")
		return
	}
	select {
	case r.waiting <- struct{}{}:
	default:
		logger.Warn("guest_job: too many jobs waiting; ignored one")
		return
	}
	go func() {
		defer func() { <-r.waiting }()
		r.process(&job)
	}()
}

func (r *guestJobRunner) process(job *guestJob) {
	log := logger.WithField("job_id", job.JobID).WithField("op", logutil.Sanitize(job.Op))
	c := r.client()
	isNew, again, err := r.store.claim(job.JobID)
	switch {
	case err != nil:
		log.WithError(err).Warn("guest_job: refused, because the job could not be recorded")
		again = failedGuestJob(hypervisor.CodeSnapshotFailed, "the node could not record this job: "+err.Error())
	case !isNew && again == nil:
		log.Info("guest_job: already running")
		return
	}
	if again != nil {
		r.deliver(c, job.JobID, again)
		return
	}
	// Held until the result is stored and sent, because applying a deferred agent update ends the process.
	if privileged.DetachedOp(guestJobOps[job.Op]) {
		end, ok := beginPatchRun()
		if !ok {
			r.finish(c, job.JobID, failedGuestJob(hypervisor.CodeProviderBusy, guestJobRefusal()))
			return
		}
		defer end()
	}
	log.Info("guest_job: started")
	res := r.run(job, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := c.SendGuestJobResult(ctx, job.JobID, &client.GuestJobResult{Status: jobStarted}); err != nil {
			log.WithError(err).Debug("guest_job: could not report the start")
		}
	})
	if res.Status == jobFailed {
		log.WithField("code", *res.Code).WithField("error", logutil.Sanitize(*res.Error)).Warn("guest_job: failed")
	} else {
		log.Info("guest_job: succeeded")
	}
	r.finish(c, job.JobID, res)
}

func (r *guestJobRunner) finish(c *client.Client, id string, res *client.GuestJobResult) {
	r.store.finish(id, res)
	r.after()
	r.deliver(c, id, res)
}

func (r *guestJobRunner) deliver(c *client.Client, id string, res *client.GuestJobResult) {
	deadline := time.Now().Add(guestJobResultFor)
	for wait := guestJobRetryWait; ; wait = min(2*wait, time.Minute) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		err := c.SendGuestJobResult(ctx, id, res)
		cancel()
		if err == nil || client.GuestJobRefused(err) {
			if err != nil {
				logger.WithError(err).WithField("job_id", id).Info("guest_job: the server no longer wants this result")
			}
			return
		}
		if time.Now().Add(wait).After(deadline) {
			logger.WithError(err).WithField("job_id", id).Warn("guest_job: the result could not be delivered")
			return
		}
		time.Sleep(wait)
	}
}

func (r *guestJobRunner) run(job *guestJob, started func()) *client.GuestJobResult {
	req, err := job.request()
	fallback := hypervisor.CodeSnapshotFailed
	if job.Op == "read_proof" {
		fallback = hypervisor.CodeProofFailed
	}
	if err != nil {
		return failedGuestJob(fallback, "the job was refused: "+err.Error())
	}
	// The helper checks this again. An agent without the helper runs the job itself, with no check on the way.
	pol, _ := r.policy()
	if err := pol.Check(req); err != nil {
		return failedGuestJob(hypervisor.CodeRefusedByPolicy, err.Error())
	}
	limit := job.limit(req.Op)
	if req.Detached() {
		if !nodeWork.TryLock() {
			return failedGuestJob(hypervisor.CodeProviderBusy, "this node is being patched, is restarting or is taking another snapshot")
		}
		defer nodeWork.Unlock()
		limit = guestOpLimits[req.Op] + guestJobClientExtra
	} else {
		r.slots <- struct{}{}
		defer func() { <-r.slots }()
	}
	started()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	if job.Op == "read_proof" {
		return r.readProof(ctx, req, job.ProofSHA256)
	}
	res, err := r.runner().Run(ctx, req, nil, nil)
	if err != nil {
		return guestJobFailure(ctx, err, fallback)
	}
	return &client.GuestJobResult{Status: jobSucceeded, Result: res}
}

func (r *guestJobRunner) readProof(ctx context.Context, req *privileged.Request, want string) *client.GuestJobResult {
	var last error
	for {
		res, err := r.runner().Run(ctx, req, nil, nil)
		var got struct {
			Proof string `json:"proof"`
		}
		if err == nil {
			err = json.Unmarshal(res, &got)
		}
		sum := sha256.Sum256([]byte(got.Proof))
		switch {
		case err == nil && hex.EncodeToString(sum[:]) == want:
			return &client.GuestJobResult{Status: jobSucceeded, Result: res, Secret: true}
		case err != nil && ctx.Err() == nil:
			last = err
			if code := guestErrorCode(err, hypervisor.CodeProofFailed); code != hypervisor.CodeProofFailed {
				return failedGuestJob(code, err.Error())
			}
		case err == nil:
			last = errors.New("the guest returned a different proof")
		}
		select {
		case <-ctx.Done():
			if last == nil {
				last = ctx.Err()
			}
			return failedGuestJob(hypervisor.CodeProofFailed, last.Error())
		case <-time.After(guestProofPoll):
		}
	}
}

func guestErrorCode(err error, fallback string) string {
	var remote *privileged.RemoteError
	isRemote := errors.As(err, &remote)
	switch {
	case errors.Is(err, privileged.ErrRefusedByPolicy), isRemote && remote.Code == privileged.ExitPolicy:
		return hypervisor.CodeRefusedByPolicy
	case isRemote && remote.Code == privileged.ExitBusy && remote.Reason == "":
		return hypervisor.CodeProviderBusy
	}
	return hypervisor.CodeOf(err, fallback)
}

// guestJobFailure reports a lost helper or a passed time limit as a timeout, never as a failure: the
// snapshot task may still be running, and the server then asks for snapshot_status.
func guestJobFailure(ctx context.Context, err error, fallback string) *client.GuestJobResult {
	if ctx.Err() != nil || errors.Is(err, privileged.ErrHelperDisconnected) || errors.Is(err, context.DeadlineExceeded) {
		fallback = hypervisor.CodeSnapshotTimeout
	}
	return failedGuestJob(guestErrorCode(err, fallback), err.Error())
}
