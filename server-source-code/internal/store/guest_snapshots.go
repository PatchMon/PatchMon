package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// Audit events for guest links and snapshots.
const (
	AuditHypervisorLinkVerified    = "hypervisor_link_verified"
	AuditGuestSnapshotCreated      = "guest_snapshot_created"
	AuditGuestSnapshotFailed       = "guest_snapshot_failed"
	AuditGuestSnapshotDeleted      = "guest_snapshot_deleted"
	AuditGuestSnapshotClosed       = "guest_snapshot_closed"
	AuditGuestThawConfirmed        = "guest_thaw_confirmed"
	AuditPatchedWithoutSnapshot    = "patched_without_snapshot"
	AuditPolicySavedHostsNotReady  = "policy_saved_hosts_not_ready"
	guestJobSlack                  = time.Minute
	guestJobQueueWait              = 2 * time.Hour
	guestJobTurnWait               = 3 * time.Minute
	snapshotAskEvery               = time.Minute
	snapshotAskLater               = 10 * time.Minute
	snapshotAskOftenFor            = 30 * time.Minute
	stuckFrom                      = 2
	nodeClockSkew                  = 5 * time.Minute
	nodeClockWrong                 = 24 * time.Hour
	unhealthySnapshotKeep          = 7 * 24 * time.Hour
	maxGuestJobError               = 2000
	guestJobKeep                   = 30 * 24 * time.Hour
	oneSnapshotChangePerNodeUnique = "guest_jobs_one_change_per_node"
)

// Steps of a run with actions.
const (
	StepGuestCheck    = "guest_check"
	StepGuestSnapshot = "guest_snapshot"
	StepHealthCheck   = "health_check"
)

// Guest job operations.
const (
	GuestJobReadProof      = "read_proof"
	GuestJobCheck          = "check"
	GuestJobSnapshotCreate = "snapshot_create"
	GuestJobSnapshotStatus = "snapshot_status"
	GuestJobSnapshotDelete = "snapshot_delete"
)

var guestJobTimeouts = map[string]time.Duration{
	GuestJobReadProof:      45 * time.Second,
	GuestJobCheck:          time.Minute,
	GuestJobSnapshotCreate: 10 * time.Minute,
	GuestJobSnapshotStatus: 30 * time.Second,
	GuestJobSnapshotDelete: 10 * time.Minute,
}

// MaxGuestReads is how many jobs that change nothing a node is asked for at a time: it runs no more side by side, and the time
// limit of a job counts from sending.
const MaxGuestReads = 4

// IsGuestRead reports whether a job changes nothing on the node.
func IsGuestRead(op string) bool {
	return op != GuestJobSnapshotCreate && op != GuestJobSnapshotDelete
}

// ErrJobNotActive is returned for a result of a job that is not open or belongs to another node.
var ErrJobNotActive = errors.New("guest job is not active")

// GuestJobSnapshot is the snapshot part of a guest job.
type GuestJobSnapshot struct {
	Name        string     `json:"name"`
	Ref         *string    `json:"ref"`
	RunID       string     `json:"run_id"`
	TakenAt     *time.Time `json:"taken_at"`
	DeleteAfter time.Time  `json:"delete_after"`
}

// GuestJobMessage is what a node is sent.
type GuestJobMessage struct {
	Type           string              `json:"type"`
	JobID          string              `json:"job_id"`
	Op             string              `json:"op"`
	Guest          hypervisor.Identity `json:"guest"`
	Snapshot       *GuestJobSnapshot   `json:"snapshot"`
	ProofSHA256    *string             `json:"proof_sha256"`
	TimeoutSeconds int                 `json:"timeout_seconds"`
}

type guestJobSpec struct {
	op, nodeID, hostID string
	guestID            string
	guest              hypervisor.Identity
	snapshot           *GuestJobSnapshot
	snapshotID         *string
	runID              *string
	requestedBy        *string
	proof              *string
	// queueUntil bounds how long the job may wait for its turn; zero means guestJobQueueWait.
	queueUntil time.Time
}

// insertGuestJob returns an empty ID when the job is a proof and another proof of the host is under way.
func insertGuestJob(ctx context.Context, q *db.Queries, now time.Time, s guestJobSpec) (string, error) {
	id := uuid.NewString()
	msg := GuestJobMessage{Type: "guest_job", JobID: id, Op: s.op, Guest: s.guest, Snapshot: s.snapshot, TimeoutSeconds: int(guestJobTimeouts[s.op] / time.Second)}
	if s.proof != nil {
		sum := sha256.Sum256([]byte(*s.proof))
		h := hex.EncodeToString(sum[:])
		msg.ProofSHA256 = &h
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return "", err
	}
	deadline := s.queueUntil
	if deadline.IsZero() {
		deadline = now.Add(guestJobQueueWait)
	}
	n, err := q.InsertGuestJob(ctx, db.InsertGuestJobParams{ID: id, NodeHostID: s.nodeID, HostID: s.hostID, Op: s.op, Request: raw, Proof: s.proof,
		PatchRunID: s.runID, SnapshotID: s.snapshotID, GuestID: nilIfEmpty(s.guestID), RequestedByUserID: s.requestedBy, DeadlineAt: timestamptz(deadline), CreatedAt: timestamptz(now)})
	if err != nil || n == 0 {
		return "", err
	}
	return id, nil
}

// ProofFor says what a proof is for: a run, a snapshot whose guest moved, or a person who asked to verify the link.
type ProofFor struct {
	RunID, SnapshotID, UserID *string
}

// ProofUnderWay reports whether a proof of the host is being read. Another would overwrite it inside the guest.
func ProofUnderWay(ctx context.Context, q *db.Queries, hostID string) (jobID string, err error) {
	id, err := q.GetOpenGuestJob(ctx, db.GetOpenGuestJobParams{HostID: hostID, Op: GuestJobReadProof})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// StartProof queues a job that reads a new random proof from the guest. The proof itself goes to the guest's agent. The ID is
// empty when another proof of the host is under way.
func StartProof(ctx context.Context, q *db.Queries, now time.Time, g hypervisor.ProofGuest, why ProofFor) (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	proof := hex.EncodeToString(b[:])
	return insertGuestJob(ctx, q, now, guestJobSpec{op: GuestJobReadProof, nodeID: g.NodeID(), hostID: g.HostID(), guestID: g.GuestID(), guest: g.Identity(), proof: &proof,
		runID: why.RunID, snapshotID: why.SnapshotID, requestedBy: why.UserID, queueUntil: now.Add(guestJobTimeouts[GuestJobReadProof])})
}

// StartCheck queues a live check of the guest and its storage.
func StartCheck(ctx context.Context, q *db.Queries, now time.Time, g hypervisor.ActionGuest, runID string) (string, error) {
	return insertGuestJob(ctx, q, now, guestJobSpec{op: GuestJobCheck, nodeID: g.NodeID(), hostID: g.HostID(), guestID: g.GuestID(), guest: g.Identity(), runID: &runID,
		queueUntil: now.Add(guestJobTimeouts[GuestJobCheck])})
}

// SnapshotName is the name every PatchMon snapshot has: a node refuses any other.
func SnapshotName(now time.Time, runID string) string {
	return "patchmon-" + now.UTC().Format("20060102T1504") + "-" + runID[:8]
}

// StartSnapshot records a snapshot as being made and queues it. ok is false when the guest already has one. canFreeze is what
// the check before it said, or nil when it said nothing.
func StartSnapshot(ctx context.Context, q *db.Queries, now time.Time, g hypervisor.ActionGuest, runID string, deleteAfter, queueUntil time.Time, canFreeze *bool) (snapshotID, jobID string, ok bool, err error) {
	identity, err := json.Marshal(g.Identity())
	if err != nil {
		return "", "", false, err
	}
	snapshotID = uuid.NewString()
	hostID, nodeID := g.HostID(), g.NodeID()
	name := SnapshotName(now, runID)
	n, err := q.InsertGuestSnapshot(ctx, db.InsertGuestSnapshotParams{ID: snapshotID, HostID: &hostID, NodeHostID: &nodeID, PatchRunID: &runID, RunID: runID,
		HostName: g.HostName(), NodeName: g.NodeName(), ExternalID: g.Identity().ExternalID, Kind: g.Identity().Kind, Platform: g.Platform(), IDLabel: g.IDLabel(), Identity: identity, Name: name,
		DeleteAfter: timestamptz(deleteAfter), CreatedAt: timestamptz(now), CanFreeze: canFreeze})
	if err != nil || n == 0 {
		return "", "", false, err
	}
	jobID, err = insertGuestJob(ctx, q, now, guestJobSpec{op: GuestJobSnapshotCreate, nodeID: nodeID, hostID: hostID, guestID: g.GuestID(), guest: g.Identity(), runID: &runID, snapshotID: &snapshotID,
		snapshot: &GuestJobSnapshot{Name: name, RunID: runID, DeleteAfter: deleteAfter.UTC()}, queueUntil: queueUntil})
	return snapshotID, jobID, err == nil, err
}

func snapshotJob(ctx context.Context, q *db.Queries, now time.Time, op string, s db.GuestSnapshot, runID *string) (string, error) {
	g, err := hypervisor.SnapshotGuest(s)
	if err != nil {
		return "", err
	}
	return insertGuestJob(ctx, q, now, guestJobSpec{op: op, nodeID: g.NodeID(), hostID: g.HostID(), guest: g.Identity(), snapshotID: &s.ID, runID: runID,
		snapshot: &GuestJobSnapshot{Name: s.Name, Ref: s.Ref, RunID: s.RunID, TakenAt: pgtime.PtrTz(s.TakenAt), DeleteAfter: s.DeleteAfter.Time.UTC()}})
}

func AskAboutSnapshot(ctx context.Context, q *db.Queries, now time.Time, s db.GuestSnapshot, runID string) (string, error) {
	return snapshotJob(ctx, q, now, GuestJobSnapshotStatus, s, &runID)
}

// MoveSnapshot records that a snapshot's guest, and the snapshot with it, is on the node of g now. Only a guest that has
// just been proved may be passed. It returns false when another snapshot is recorded there under the same guest ID.
func MoveSnapshot(ctx context.Context, q *db.Queries, s *db.GuestSnapshot, g hypervisor.ActionGuest, now time.Time) (bool, error) {
	n, err := q.MoveSnapshotToNode(ctx, db.MoveSnapshotToNodeParams{ID: s.ID, NodeHostID: g.NodeID(), NodeName: g.NodeName(), Now: timestamptz(now)})
	if err != nil || n == 0 {
		return false, err
	}
	*s, err = q.GetGuestSnapshot(ctx, s.ID)
	return err == nil, err
}

// movedTo returns a snapshot's guest when it can prove itself on another node than the one the snapshot was made on.
func movedTo(ctx context.Context, q *db.Queries, s db.GuestSnapshot) (*hypervisor.ActionGuest, error) {
	if s.HostID == nil || s.NodeHostID == nil {
		return nil, nil
	}
	g, err := hypervisor.VerifiedGuest(ctx, q, *s.HostID)
	if errors.Is(err, hypervisor.ErrNotVerified) {
		return nil, nil
	}
	if err != nil || g.NodeID() == *s.NodeHostID || !g.ByProof() || !SnapshotIsOf(s, g) {
		return nil, err
	}
	return &g, nil
}

// followGuest asks the node that a snapshot's guest has moved to for a proof, and reports whether to wait for it. Until that
// node has proved that it holds the guest, nothing is asked or removed there.
func followGuest(ctx context.Context, q *db.Queries, now time.Time, s db.GuestSnapshot) (bool, error) {
	g, err := movedTo(ctx, q, s)
	if err != nil || g == nil {
		return false, err
	}
	if taken, err := q.SnapshotOfGuestOnNode(ctx, db.SnapshotOfGuestOnNodeParams{ID: s.ID, NodeHostID: g.NodeID(), ExternalID: s.ExternalID}); err != nil || taken {
		return false, err
	}
	if open, err := ProofUnderWay(ctx, q, *s.HostID); err != nil || open != "" {
		return true, err
	}
	_, err = StartProof(ctx, q, now, g.ForProof(), ProofFor{SnapshotID: &s.ID})
	return true, err
}

// GuestSnapshotsStore keeps guest jobs and snapshots.
type GuestSnapshotsStore struct {
	db database.DBProvider
}

// NewGuestSnapshotsStore creates the store.
func NewGuestSnapshotsStore(d database.DBProvider) *GuestSnapshotsStore {
	return &GuestSnapshotsStore{db: d}
}

// Tx runs fn in one transaction.
func (s *GuestSnapshotsStore) Tx(ctx context.Context, fn func(q *db.Queries) error) error {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(d.Queries.WithTx(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Queued lists the jobs that wait to be sent, those of runs and snapshots first.
func (s *GuestSnapshotsStore) Queued(ctx context.Context, now time.Time) ([]db.ListQueuedGuestJobsRow, error) {
	return s.db.DB(ctx).Queries.ListQueuedGuestJobs(ctx, timestamptz(now))
}

// ReadsUnderWay counts for each node the jobs it was sent that change nothing.
func (s *GuestSnapshotsStore) ReadsUnderWay(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.DB(ctx).Queries.ListGuestReadsUnderWay(ctx)
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.NodeHostID] = int(r.Jobs)
	}
	return out, err
}

// KeepQueued gives jobs more time whose node is connected but busy with others.
func (s *GuestSnapshotsStore) KeepQueued(ctx context.Context, ids []string, now time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	return s.db.DB(ctx).Queries.KeepGuestJobsQueued(ctx, db.KeepGuestJobsQueuedParams{Ids: ids, Until: timestamptz(now.Add(guestJobTurnWait)), Soon: timestamptz(now.Add(guestJobTurnWait - time.Minute)), LongestSeconds: guestJobQueueWait.Seconds()})
}

// Claim marks a queued job as sent and returns what to send. It returns nil when another process took it, or when the node
// is already making or removing a snapshot, or has enough to read.
func (s *GuestSnapshotsStore) Claim(ctx context.Context, id, op string, now time.Time) (*db.ClaimGuestJobRow, error) {
	row, err := s.db.DB(ctx).Queries.ClaimGuestJob(ctx, db.ClaimGuestJobParams{ID: id, Now: timestamptz(now), DeadlineAt: timestamptz(now.Add(guestJobTimeouts[op] + guestJobSlack)), Reads: MaxGuestReads})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == oneSnapshotChangePerNodeUnique {
		return nil, nil
	}
	return nilIfNoRows(&row, err)
}

// Unclaim returns a job that could not be sent to the queue. A node runs a job ID once, so sending it again is safe.
func (s *GuestSnapshotsStore) Unclaim(ctx context.Context, id string) error {
	_, err := s.db.DB(ctx).Queries.UnclaimGuestJob(ctx, id)
	return err
}

// GuestJobResult is what a node reports about a job.
type GuestJobResult struct {
	Status string          `json:"status"`
	Result json.RawMessage `json:"result"`
	Code   *string         `json:"code"`
	Error  *string         `json:"error"`
}

// GuestJobEnd says what a finished job belonged to.
type GuestJobEnd struct {
	HostID     string
	PatchRunID *string
}

// Started records that a node began a job.
func (s *GuestSnapshotsStore) Started(ctx context.Context, id, nodeHostID string) error {
	n, err := s.db.DB(ctx).Queries.StartGuestJob(ctx, db.StartGuestJobParams{ID: id, NodeHostID: nodeHostID})
	if err == nil && n == 0 {
		return ErrJobNotActive
	}
	return err
}

// linkTx runs fn, which reads and writes a link, in its turn with everything else that changes links.
func (s *GuestSnapshotsStore) linkTx(ctx context.Context, now time.Time, fn func(q *db.Queries) error) error {
	return matchingTx(ctx, s.db.DB(ctx), now, "", AuditEntry{}, func(q *db.Queries) (bool, error) { return false, fn(q) })
}

// changesLink reports whether a result can change the host's link.
func changesLink(op string, r GuestJobResult) bool {
	return op == GuestJobReadProof || (r.Code != nil && *r.Code == hypervisor.IdentityChanged)
}

// Finish stores a node's result once and applies it to the link or snapshot it is about.
func (s *GuestSnapshotsStore) Finish(ctx context.Context, id, nodeHostID string, r GuestJobResult, now time.Time) (*GuestJobEnd, error) {
	row, err := s.db.DB(ctx).Queries.GetGuestJob(ctx, id)
	job, err := nilIfNoRows(&row, err)
	if err != nil {
		return nil, err
	}
	if job == nil {
		return nil, ErrJobNotActive
	}
	run := s.Tx
	if changesLink(job.Op, r) {
		run = func(ctx context.Context, fn func(q *db.Queries) error) error { return s.linkTx(ctx, now, fn) }
	}
	var end *GuestJobEnd
	err = run(ctx, func(q *db.Queries) error {
		row, err := q.LockGuestJob(ctx, id)
		job, err := nilIfNoRows(&row, err)
		if err != nil {
			return err
		}
		if job == nil || job.NodeHostID != nodeHostID || (job.Status != "sent" && job.Status != "started") {
			return ErrJobNotActive
		}
		end = &GuestJobEnd{HostID: job.HostID, PatchRunID: job.PatchRunID}
		return finishJob(ctx, q, *job, r, now)
	})
	return end, err
}

// Expire ends every job whose time is up. A job that was sent may still have run on the node.
func (s *GuestSnapshotsStore) Expire(ctx context.Context, now time.Time) error {
	ids, err := s.db.DB(ctx).Queries.ListExpiredGuestJobs(ctx, timestamptz(now))
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.Tx(ctx, func(q *db.Queries) error {
			row, err := q.LockGuestJob(ctx, id)
			job, err := nilIfNoRows(&row, err)
			if err != nil || job == nil || job.DeadlineAt.Time.After(now) || !slices.Contains([]string{"queued", "sent", "started"}, job.Status) {
				return err
			}
			return finishJob(ctx, q, *job, GuestJobResult{Status: "timed_out"}, now)
		}); err != nil {
			return err
		}
	}
	return s.db.DB(ctx).Queries.DeleteOldGuestJobs(ctx, timestamptz(now.Add(-guestJobKeep)))
}

// GuestCheckResult is what is kept of a check that found the guest ready.
type GuestCheckResult struct {
	// CanFreeze is false only when the node said that taking a snapshot cannot freeze the guest.
	CanFreeze *bool `json:"can_freeze"`
}

func finishJob(ctx context.Context, q *db.Queries, job db.GuestJob, r GuestJobResult, now time.Time) error {
	code := ""
	if r.Code != nil {
		code = hypervisor.KnownCode(*r.Code, hypervisor.SnapshotFailed)
	}
	if r.Error != nil {
		clean := truncateRunes(sanitizeText(*r.Error), maxGuestJobError)
		r.Error = &clean
	}
	var res struct {
		Proof     string     `json:"proof"`
		Ready     bool       `json:"ready"`
		Code      *string    `json:"code"`
		Ref       string     `json:"ref"`
		TakenAt   *time.Time `json:"taken_at"`
		Frozen    *bool      `json:"frozen"`
		Mounts    *int32     `json:"uncovered_mounts"`
		State     string     `json:"state"`
		Problem   *string    `json:"problem"`
		Since     *time.Time `json:"since"`
		CanFreeze *bool      `json:"can_freeze"`
		Deleted   bool       `json:"deleted"`
		// Thawed is nil from an agent that does not know the field, and null when the node does not know.
		Thawed json.RawMessage `json:"thawed"`
	}
	var snap *db.GuestSnapshot
	if job.SnapshotID != nil && job.Op != GuestJobReadProof {
		row, err := q.LockGuestSnapshot(ctx, *job.SnapshotID)
		if snap, err = nilIfNoRows(&row, err); err != nil {
			return err
		}
	}
	// The helper compares the time and the name before it removes a snapshot, so a wrong one could never be removed.
	plausible := func() bool {
		return snap != nil && res.TakenAt != nil && !res.TakenAt.Before(snap.CreatedAt.Time.Add(-nodeClockWrong)) && !res.TakenAt.After(now.Add(nodeClockWrong)) &&
			(res.Mounts == nil || *res.Mounts >= 0)
	}
	succeeded := r.Status == "succeeded"
	if succeeded && json.Unmarshal(r.Result, &res) != nil {
		succeeded = false
	}
	var thawed *bool
	if succeeded && len(res.Thawed) > 0 && json.Unmarshal(res.Thawed, &thawed) != nil {
		succeeded = false
	}
	switch job.Op {
	case GuestJobReadProof:
		if succeeded = succeeded && job.Proof != nil && subtle.ConstantTimeCompare([]byte(res.Proof), []byte(*job.Proof)) == 1; !succeeded && code == "" && r.Status != "timed_out" {
			code = hypervisor.ProofFailed
		}
		switch code {
		case hypervisor.SnapshotTimeout:
			code = hypervisor.NodeNoAnswer
		case hypervisor.SnapshotFailed:
			code = hypervisor.CheckFailed
		}
	case GuestJobCheck:
		if succeeded && !res.Ready {
			succeeded, code = false, hypervisor.SnapshotFailed
			if res.Code != nil {
				code = hypervisor.KnownCode(*res.Code, hypervisor.SnapshotFailed)
			}
		}
	case GuestJobSnapshotCreate:
		succeeded = succeeded && plausible() && res.Ref == snap.Name
	case GuestJobSnapshotStatus:
		succeeded = succeeded && slices.Contains([]string{"absent", "creating", "ready", "deleting", "failed"}, res.State)
	case GuestJobSnapshotDelete:
		succeeded = succeeded && res.Deleted
	}
	status := "succeeded"
	if !succeeded {
		status = "failed"
		if r.Status == "timed_out" {
			status = "timed_out"
		}
		if code == "" {
			code = hypervisor.SnapshotFailed
			switch {
			case status == "timed_out" && !job.SentAt.Valid && IsGuestRead(job.Op) && job.SnapshotID == nil && job.DeadlineAt.Time.Sub(job.CreatedAt.Time) >= guestJobQueueWait:
				code = hypervisor.ProviderBusy
			case status == "timed_out" && !job.SentAt.Valid:
				code = hypervisor.NodeOffline
			case status == "timed_out" && job.Op == GuestJobReadProof:
				code = hypervisor.NodeNoAnswer
			case status == "timed_out":
				code = hypervisor.SnapshotTimeout
			}
		}
	}
	var stored []byte
	var keep any
	switch {
	case succeeded && job.Op == GuestJobSnapshotStatus:
		keep = map[string]string{"state": res.State}
	case succeeded && job.Op == GuestJobCheck:
		keep = GuestCheckResult{CanFreeze: res.CanFreeze}
	}
	if keep != nil {
		var err error
		if stored, err = json.Marshal(keep); err != nil {
			return err
		}
	}
	if n, err := q.FinishGuestJob(ctx, db.FinishGuestJobParams{ID: job.ID, FromStatus: job.Status, Status: status, Code: nilIfEmpty(code), Error: r.Error, Result: stored, Now: timestamptz(now)}); err != nil || n == 0 {
		return err
	}
	if code == hypervisor.IdentityChanged && job.Op != GuestJobSnapshotDelete && job.Op != GuestJobSnapshotStatus {
		if err := markLinkChanged(ctx, q, job, now); err != nil {
			return err
		}
	}
	switch job.Op {
	case GuestJobReadProof:
		return proofEnded(ctx, q, job, status, code, r.Error, now)
	case GuestJobSnapshotCreate, GuestJobSnapshotStatus, GuestJobSnapshotDelete:
		if snap == nil || strDeref(snap.NodeHostID) != job.NodeHostID {
			return nil
		}
		change := snapshotChange{snap: *snap, code: code, error: r.Error, ref: res.Ref, takenAt: res.TakenAt, frozen: res.Frozen, mounts: res.Mounts, since: res.Since, thawed: thawed, canFreeze: res.CanFreeze, saysThaw: len(res.Thawed) > 0, plausible: plausible(), now: now}
		switch job.Op {
		case GuestJobSnapshotCreate:
			return change.created(ctx, q, succeeded, !job.SentAt.Valid || neverStarted(code))
		case GuestJobSnapshotStatus:
			return change.status(ctx, q, succeeded, res.State, strDeref(res.Problem))
		}
		return change.deleted(ctx, q, succeeded)
	}
	return nil
}

// neverStarted lists the refusals a node gives before it touches the guest. After any other failure the
// snapshot may exist, so the node is asked.
func neverStarted(code string) bool {
	switch code {
	case hypervisor.IdentityChanged, hypervisor.SnapshotsNotAllowed, hypervisor.SnapshotsNotSupported, hypervisor.HypervisorTooOld, hypervisor.StorageUnsupported, hypervisor.StorageTooFull,
		hypervisor.GuestProtected, hypervisor.GuestLocked, hypervisor.GuestPaused, hypervisor.GuestGone, hypervisor.GuestNotHere, hypervisor.SnapshotExists, hypervisor.RefusedByPolicy:
		return true
	}
	return false
}

func mayBeStuck(code string) bool {
	return code == hypervisor.SnapshotFailed || code == hypervisor.SnapshotTimeout || hypervisor.LeavesStuck(code)
}

type snapshotChange struct {
	snap      db.GuestSnapshot
	code      string
	error     *string
	ref       string
	takenAt   *time.Time
	frozen    *bool
	mounts    *int32
	since     *time.Time
	thawed    *bool
	canFreeze *bool
	// saysThaw is false for an agent that does not know about thawing.
	saysThaw bool
	// plausible is false when the snapshot has no time that can be right.
	plausible bool
	now       time.Time
}

// askAt is when to ask about the snapshot again. A node remembers a limited number of jobs, so a state that lasts is asked
// for less often.
func (c snapshotChange) askAt(from time.Time) pgtype.Timestamptz {
	if c.now.Sub(from) < snapshotAskOftenFor {
		return timestamptz(c.now.Add(snapshotAskEvery))
	}
	return timestamptz(c.now.Add(snapshotAskLater))
}

func snapshotAuditMeta(s db.GuestSnapshot) map[string]any {
	meta := map[string]any{"host_name": s.HostName, "node_name": s.NodeName, "external_id": s.ExternalID, "snapshot": s.Name, "patch_run_id": s.RunID}
	if s.HostID != nil {
		meta["host_id"] = *s.HostID
	}
	if s.NodeHostID != nil {
		meta["node_host_id"] = *s.NodeHostID
	}
	return meta
}

func (c snapshotChange) audit(ctx context.Context, q *db.Queries, event string, success bool) error {
	meta := snapshotAuditMeta(c.snap)
	if !success {
		meta["code"] = c.code
	}
	return insertAuditLog(ctx, q, AuditEntry{Event: event, Success: success, Metadata: meta})
}

func (c snapshotChange) present(ctx context.Context, q *db.Queries) error {
	n, err := q.MarkSnapshotPresent(ctx, db.MarkSnapshotPresentParams{ID: c.snap.ID, Ref: &c.ref, TakenAt: timestamptz(*c.takenAt), Frozen: c.frozen, UncoveredMounts: c.mounts})
	if err != nil || n == 0 {
		return err
	}
	return c.audit(ctx, q, AuditGuestSnapshotCreated, true)
}

func (c snapshotChange) failed(ctx context.Context, q *db.Queries) error {
	n, err := q.MarkSnapshotFailed(ctx, db.MarkSnapshotFailedParams{ID: c.snap.ID, Code: &c.code, Error: c.error})
	if err != nil || n == 0 {
		return err
	}
	return c.audit(ctx, q, AuditGuestSnapshotFailed, false)
}

func (c snapshotChange) askAgain(ctx context.Context, q *db.Queries) error {
	from := c.snap.CreatedAt.Time
	row, err := q.GetSnapshotCreateJob(ctx, c.snap.ID)
	if job, err := nilIfNoRows(&row, err); err != nil {
		return err
	} else if job != nil && job.SentAt.Valid {
		from = job.SentAt.Time
	}
	_, err = q.AskSnapshotAgain(ctx, db.AskSnapshotAgainParams{ID: c.snap.ID, At: c.askAt(from)})
	return err
}

// stuck records that the snapshot may have left its guest locked, paused or frozen. One answer can catch a person who is
// removing the snapshot at that moment, so a lock or a pause counts from the second one. The others count at once.
func (c snapshotChange) stuck(ctx context.Context, q *db.Queries, problem string) error {
	c.code = problem
	at, answers := c.now, c.snap.StuckAnswers+1
	if strDeref(c.snap.StuckCode) == problem && c.snap.StuckAt.Valid {
		at = c.snap.StuckAt.Time
	}
	switch problem {
	case hypervisor.TaskHanging:
		if c.since != nil && !c.since.After(c.now) && !c.since.Before(c.snap.CreatedAt.Time.Add(-nodeClockSkew)) {
			at = *c.since
		}
		answers = max(answers, stuckFrom)
	case hypervisor.GuestFrozen:
		answers = max(answers, stuckFrom)
	}
	if problem == hypervisor.GuestFrozen && !c.snap.ThawNeeded {
		if err := q.SetSnapshotThaw(ctx, db.SetSnapshotThawParams{ID: c.snap.ID, Thawed: c.thawed, Needed: true}); err != nil {
			return err
		}
	}
	n, err := q.MarkSnapshotStuck(ctx, db.MarkSnapshotStuckParams{ID: c.snap.ID, Code: &problem, At: timestamptz(at), Answers: answers, AskAt: c.askAt(at)})
	if err != nil || n == 0 || answers < stuckFrom || c.snap.StuckAnswers >= stuckFrom {
		return err
	}
	return c.audit(ctx, q, AuditGuestSnapshotFailed, false)
}

func (c snapshotChange) created(ctx context.Context, q *db.Queries, succeeded, notMade bool) error {
	switch {
	case succeeded:
		return c.present(ctx, q)
	case c.code == hypervisor.ProviderBusy:
		_, err := q.AskSnapshotAgain(ctx, db.AskSnapshotAgainParams{ID: c.snap.ID, At: timestamptz(c.now.Add(snapshotAskEvery)), Code: &c.code})
		return err
	case notMade:
		return c.failed(ctx, q)
	}
	_, err := q.AskSnapshotAgain(ctx, db.AskSnapshotAgainParams{ID: c.snap.ID, At: timestamptz(c.now), Code: &c.code})
	if err == nil && (c.code == hypervisor.GuestFrozen || c.code == hypervisor.TaskHanging) {
		err = c.stuck(ctx, q, c.code)
	}
	return err
}

// status applies what a node says about a snapshot and its guest. While the guest is locked, paused or frozen, nothing else
// about the snapshot is settled, and the node is asked until the guest is normal again.
func (c snapshotChange) status(ctx context.Context, q *db.Queries, succeeded bool, state, problem string) error {
	present := c.snap.State == "present"
	if succeeded {
		var err error
		if problem, err = c.thaw(ctx, q, state, problem); err != nil {
			return err
		}
	}
	switch {
	case succeeded && hypervisor.LeavesStuck(problem):
		return c.stuck(ctx, q, problem)
	case succeeded, c.code == hypervisor.GuestNotHere && !c.snap.ThawNeeded:
		if err := q.ClearSnapshotStuck(ctx, c.snap.ID); err != nil {
			return err
		}
	case present:
		return q.AskAboutStuckSnapshotAgain(ctx, db.AskAboutStuckSnapshotAgainParams{ID: c.snap.ID, At: c.askAt(c.snap.StuckAt.Time)})
	}
	switch {
	case !succeeded && present:
		return nil
	case !succeeded:
		return c.askAgain(ctx, q)
	case !present:
		return c.answered(ctx, q, state)
	case state == "absent":
		return c.missing(ctx, q)
	}
	return nil
}

// thaw keeps a guest that may be frozen as frozen until its node says that it is thawed, or a person does. When the answer to
// the snapshot itself was lost, nobody has said yet whether the guest was thawed. Then only a guest that could not be frozen
// before and after its snapshot, as its node says, does not need it.
func (c *snapshotChange) thaw(ctx context.Context, q *db.Queries, state, problem string) (string, error) {
	needed, confirmed := c.snap.ThawNeeded, c.snap.ThawConfirmed
	isThawed, isFrozen := c.thawed != nil && *c.thawed, problem == hypervisor.GuestFrozen || (c.thawed != nil && !*c.thawed)
	switch {
	case isFrozen:
		needed, confirmed = true, false
	case isThawed:
		needed = false
	case c.saysThaw && !confirmed && !hypervisor.LeavesStuck(problem) && c.snap.State == "creating" && slices.Contains([]string{"ready", "failed", "absent"}, state):
		no := func(b *bool) bool { return b != nil && !*b }
		needed = needed || problem != "" || !no(c.snap.CanFreeze) || !no(c.canFreeze)
	}
	c.snap.ThawNeeded = needed
	if needed && !hypervisor.LeavesStuck(problem) {
		problem = hypervisor.GuestFrozen
	}
	return problem, q.SetSnapshotThaw(ctx, db.SetSnapshotThawParams{ID: c.snap.ID, Thawed: c.thawed, Needed: needed, Confirmed: confirmed})
}

func (c snapshotChange) answered(ctx context.Context, q *db.Queries, state string) error {
	switch state {
	case "ready":
		if !c.plausible {
			return c.askAgain(ctx, q)
		}
		if c.ref == "" {
			c.ref = c.snap.Name
		}
		return c.present(ctx, q)
	case "absent", "failed":
		c.code = hypervisor.SnapshotFailed
		if c.snap.LastCode != nil {
			c.code = *c.snap.LastCode
		}
		return c.failed(ctx, q)
	}
	return c.askAgain(ctx, q)
}

func (c snapshotChange) deleted(ctx context.Context, q *db.Queries, succeeded bool) error {
	if !succeeded {
		wait, failures := deleteRetry(c.snap.Attempts), int32(1)
		if c.code == hypervisor.ProviderBusy {
			wait, failures = snapshotAskEvery, 0
		}
		ask := pgtype.Timestamptz{}
		if mayBeStuck(c.code) {
			ask = timestamptz(c.now)
		}
		_, err := q.ReturnSnapshotDelete(ctx, db.ReturnSnapshotDeleteParams{ID: c.snap.ID, At: timestamptz(c.now.Add(wait)), Failures: failures, Code: &c.code, Error: c.error, AskAt: ask})
		return err
	}
	n, err := q.MarkSnapshotDeleted(ctx, db.MarkSnapshotDeletedParams{ID: c.snap.ID, State: "deleted", Now: timestamptz(c.now)})
	if err != nil || n == 0 {
		return err
	}
	return c.audit(ctx, q, AuditGuestSnapshotDeleted, true)
}

func (c snapshotChange) missing(ctx context.Context, q *db.Queries) error {
	n, err := q.MarkSnapshotMissing(ctx, db.MarkSnapshotMissingParams{ID: c.snap.ID, Now: timestamptz(c.now)})
	if err != nil || n == 0 {
		return err
	}
	return c.audit(ctx, q, AuditGuestSnapshotDeleted, true)
}

func proofEnded(ctx context.Context, q *db.Queries, job db.GuestJob, status, code string, jobError *string, now time.Time) error {
	guestID := strDeref(job.GuestID)
	switch {
	case status == "succeeded" && job.PatchRunID == nil && job.SnapshotID == nil:
		if err := verifyLink(ctx, q, job, now); err != nil {
			return err
		}
	case status == "succeeded":
		if err := q.MarkGuestProved(ctx, db.MarkGuestProvedParams{HostID: job.HostID, GuestID: guestID}); err != nil {
			return err
		}
	case status == "failed" && code == hypervisor.ProofFailed:
		problem, err := q.DropTrustInDoubt(ctx, db.DropTrustInDoubtParams{HostID: job.HostID, GuestID: guestID, Now: timestamptz(now)})
		dropped, err := nilIfNoRows(&problem, err)
		if err != nil {
			return err
		}
		if dropped != nil {
			if err := auditLinkProblem(ctx, q, job, strDeref(problem), code); err != nil {
				return err
			}
		}
	}
	if status == "succeeded" {
		if err := followProof(ctx, q, job, now); err != nil {
			return err
		}
	}
	if job.SnapshotID == nil {
		return nil
	}
	row, err := q.LockGuestSnapshot(ctx, *job.SnapshotID)
	snap, err := nilIfNoRows(&row, err)
	if err != nil || snap == nil || strDeref(snap.NodeHostID) == job.NodeHostID {
		return err
	}
	if status == "succeeded" {
		g, err := movedTo(ctx, q, *snap)
		if err != nil {
			return err
		}
		code = hypervisor.LinkChanged
		if g != nil && g.GuestID() == guestID {
			code = hypervisor.SnapshotExists
		}
	}
	at := timestamptz(now.Add(deleteRetry(snap.Attempts)))
	if snap.State == "creating" {
		_, err = q.AskSnapshotAgain(ctx, db.AskSnapshotAgainParams{ID: snap.ID, At: at})
	} else {
		_, err = q.PostponeSnapshotDelete(ctx, db.PostponeSnapshotDeleteParams{ID: snap.ID, At: at, Code: &code, Error: jobError})
	}
	return err
}

// followProof applies a fresh proof to the host's snapshots. One that was made on another node goes with its guest, and one on
// this node gets the guest's identity of today, because the node compares it before it touches the snapshot.
func followProof(ctx context.Context, q *db.Queries, job db.GuestJob, now time.Time) error {
	var asked GuestJobMessage
	if err := json.Unmarshal(job.Request, &asked); err != nil {
		return err
	}
	g, err := hypervisor.VerifiedGuest(ctx, q, job.HostID)
	if errors.Is(err, hypervisor.ErrNotVerified) {
		return nil
	}
	if err != nil {
		return err
	}
	if g.GuestID() != strDeref(job.GuestID) || g.NodeID() != job.NodeHostID || !sameIdentity(asked.Guest, g.Identity()) {
		return nil
	}
	live, err := q.ListLiveGuestSnapshotsForHost(ctx, &job.HostID)
	if err != nil {
		return err
	}
	for _, snap := range live {
		if snap, err = q.LockGuestSnapshot(ctx, snap.ID); err != nil {
			return err
		}
		if strDeref(snap.NodeHostID) == g.NodeID() || !SnapshotIsOf(snap, g) {
			continue
		}
		if changing, err := q.SnapshotIsChanging(ctx, snap.ID); err != nil {
			return err
		} else if changing {
			continue
		}
		if _, err := MoveSnapshot(ctx, q, &snap, g, now); err != nil {
			return err
		}
	}
	identity, err := json.Marshal(g.Identity())
	if err != nil {
		return err
	}
	return q.SetSnapshotIdentity(ctx, db.SetSnapshotIdentityParams{Identity: identity, NodeHostID: g.NodeID(), ExternalID: g.Identity().ExternalID, Kind: g.Identity().Kind, HostID: g.HostID()})
}

func deleteRetry(failures int32) time.Duration {
	switch failures {
	case 0:
		return 5 * time.Minute
	case 1:
		return 15 * time.Minute
	case 2:
		return time.Hour
	}
	return 6 * time.Hour
}

func markLinkChanged(ctx context.Context, q *db.Queries, job db.GuestJob, now time.Time) error {
	n, err := q.MarkLinkChanged(ctx, db.MarkLinkChangedParams{HostID: job.HostID, Now: timestamptz(now)})
	if err != nil || n == 0 {
		return err
	}
	return auditLinkProblem(ctx, q, job, hypervisor.ProblemChanged, hypervisor.IdentityChanged)
}

func auditLinkProblem(ctx context.Context, q *db.Queries, job db.GuestJob, problem, code string) error {
	return insertAuditLog(ctx, q, AuditEntry{Event: AuditHypervisorLinkProblem, Success: true,
		Metadata: map[string]any{"host_id": job.HostID, "node_host_id": job.NodeHostID, "problem": problem, "code": code, "automatic": true}})
}

// verifyLink trusts the link a proof was asked for, unless the link has moved to another guest since.
func verifyLink(ctx context.Context, q *db.Queries, job db.GuestJob, now time.Time) error {
	g, err := hypervisor.GuestToProve(ctx, q, job.HostID)
	if errors.Is(err, hypervisor.ErrNotVerified) {
		return nil
	}
	if err != nil {
		return err
	}
	var asked GuestJobMessage
	if err := json.Unmarshal(job.Request, &asked); err != nil {
		return err
	}
	if g.GuestID() != strDeref(job.GuestID) || g.NodeID() != job.NodeHostID || !sameIdentity(asked.Guest, g.Identity()) {
		return nil
	}
	return trustLink(ctx, q, g, hypervisor.VerifiedByProof, job.RequestedByUserID, AuditEntry{ActorUserID: strDeref(job.RequestedByUserID)}, now)
}

func sameIdentity(a, b hypervisor.Identity) bool {
	return a.ExternalID == b.ExternalID && a.Kind == b.Kind && strDeref(a.HardwareUUID) == strDeref(b.HardwareUUID) && hypervisor.SameUID(a.PlatformUID, b.PlatformUID) && slices.Equal(a.MACs, b.MACs)
}

func strDeref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func trustLink(ctx context.Context, q *db.Queries, g hypervisor.ProofGuest, by string, userID *string, audit AuditEntry, now time.Time) error {
	id := g.Identity()
	n, err := q.MarkLinkVerified(ctx, db.MarkLinkVerifiedParams{HostID: g.HostID(), GuestID: ptrTo(g.GuestID()), VerifiedBy: &by, VerifiedByUserID: userID, Now: timestamptz(now),
		PinnedClusterKey: ptrTo(g.ClusterKey()), PinnedExternalID: &id.ExternalID, PinnedUuid: id.HardwareUUID, PinnedUid: id.PlatformUID})
	if err != nil || n == 0 {
		return err
	}
	audit.Event, audit.Success = AuditHypervisorLinkVerified, true
	audit.Metadata = map[string]any{"host_id": g.HostID(), "node_host_id": g.NodeID(), "external_id": id.ExternalID, "verified_by": by}
	return insertAuditLog(ctx, q, audit)
}

// ErrVerifyRunning is returned when a proof for the host is already under way.
var ErrVerifyRunning = errors.New("a verification is already under way")

// Verify asks for a proof of a host's link and returns the job.
func (s *GuestSnapshotsStore) Verify(ctx context.Context, hostID, userID string, now time.Time) (string, error) {
	var id string
	err := s.linkTx(ctx, now, func(q *db.Queries) error {
		g, err := hypervisor.GuestToProve(ctx, q, hostID)
		if err != nil {
			return err
		}
		if id, err = ProofUnderWay(ctx, q, hostID); err != nil {
			return err
		} else if id != "" {
			return ErrVerifyRunning
		}
		if id, err = StartProof(ctx, q, now, g, ProofFor{UserID: nilIfEmpty(userID)}); err == nil && id == "" {
			err = ErrVerifyRunning
		}
		return err
	})
	return id, err
}

// ErrConfirmMismatch is returned when a person typed the ID of another guest, or nothing the guest reports agrees.
var (
	ErrConfirmMismatch   = errors.New("the typed ID is not the ID of the linked guest")
	ErrConfirmNoEvidence = errors.New("nothing the host reports matches the guest")
	ErrConfirmAmbiguous  = errors.New("more than one guest matches the host")
	ErrConfirmOtherHost  = errors.New("another host matches the guest")
)

// maxGuestsCompared is enough for a guest and every silent node that still lists it. More count as other guests.
const maxGuestsCompared = 64

// hostMatches says what a host shares a UUID or MAC with: the guest it is linked to, another guest, and whether another host
// shares one with that guest.
type hostMatches struct {
	guest, otherGuest, otherHost bool
}

func matchesOf(ctx context.Context, q *db.Queries, now time.Time, hostID, guestID string) (m hostMatches, err error) {
	rows, err := q.ListGuestsThatMatchHost(ctx, db.ListGuestsThatMatchHostParams{HostID: hostID, Picked: guestID, RowLimit: maxGuestsCompared + 1})
	if err != nil {
		return m, err
	}
	guests := make([]hypervisor.Guest, len(rows))
	for i, r := range rows {
		guests[i] = matchGuest(db.ListGuestsForMatchingRow(r))
	}
	m.guest = len(guests) > 0 && guests[0].ID == guestID
	m.otherGuest = len(guests) > maxGuestsCompared || hypervisor.OtherMatch(now, guests, guestID)
	m.otherHost, err = q.AnotherHostMatchesGuest(ctx, db.AnotherHostMatchesGuestParams{HostID: hostID, GuestID: guestID})
	return m, err
}

// Confirm trusts a link on a person's word. Host and guest must still share a UUID or MAC, and neither with any other.
func (s *GuestSnapshotsStore) Confirm(ctx context.Context, hostID, guestID, externalID string, audit AuditEntry, now time.Time) error {
	return s.linkTx(ctx, now, func(q *db.Queries) error {
		g, err := hypervisor.GuestToProve(ctx, q, hostID)
		if err != nil {
			return err
		}
		if g.GuestID() != guestID {
			return hypervisor.ErrNotVerified
		}
		if g.Identity().ExternalID != externalID {
			return ErrConfirmMismatch
		}
		m, err := matchesOf(ctx, q, now, hostID, guestID)
		switch {
		case err != nil:
			return err
		case m.otherGuest:
			return ErrConfirmAmbiguous
		case !m.guest:
			return ErrConfirmNoEvidence
		case m.otherHost:
			return ErrConfirmOtherHost
		}
		return trustLink(ctx, q, g, hypervisor.VerifiedByPerson, nilIfEmpty(audit.ActorUserID), audit, now)
	})
}

// VerifyState is what the link card needs to offer Verify and Confirm.
type VerifyState struct {
	CanVerify, CanConfirm bool
	Verifying             bool
	ProblemCode           string
}

// VerifyState reports whether a host's link can be verified or confirmed now, and why the last proof failed.
func (s *GuestSnapshotsStore) VerifyState(ctx context.Context, hostID string, now time.Time) (VerifyState, error) {
	q := s.db.DB(ctx).Queries
	var st VerifyState
	g, err := hypervisor.GuestToProve(ctx, q, hostID)
	if errors.Is(err, hypervisor.ErrNotVerified) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st.CanVerify = true
	m, err := matchesOf(ctx, q, now, hostID, g.GuestID())
	if err != nil {
		return st, err
	}
	st.CanConfirm = m.guest && !m.otherGuest && !m.otherHost
	row, err := q.GetLastVerifyJob(ctx, hostID)
	last, err := nilIfNoRows(&row, err)
	if err != nil || last == nil {
		return st, err
	}
	st.Verifying = last.Status == "queued" || last.Status == "sent" || last.Status == "started"
	if last.Code != nil && (last.Status == "failed" || last.Status == "timed_out") {
		st.ProblemCode = *last.Code
	}
	return st, nil
}

// HostsToVerify lists the hosts linked to a node's running guests whose link is not verified.
func (s *GuestSnapshotsStore) HostsToVerify(ctx context.Context, nodeHostID string) ([]string, error) {
	return s.db.DB(ctx).Queries.ListHostsToVerify(ctx, nodeHostID)
}

// Snapshots lists a host's snapshots, newest first. A node also lists those it holds of hosts that are no longer in PatchMon.
func (s *GuestSnapshotsStore) Snapshots(ctx context.Context, hostID string) ([]db.GuestSnapshot, error) {
	return s.db.DB(ctx).Queries.ListHostSnapshots(ctx, hostID)
}

// Clustered says for each node that is still in PatchMon whether it is part of a cluster.
func (s *GuestSnapshotsStore) Clustered(ctx context.Context, snapshots ...db.GuestSnapshot) (map[string]bool, error) {
	var ids []string
	for _, snap := range snapshots {
		if snap.NodeHostID != nil {
			ids = append(ids, *snap.NodeHostID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.db.DB(ctx).Queries.ListClusteredNodes(ctx, ids)
	out := make(map[string]bool, len(rows))
	for _, r := range rows {
		out[r.HostID] = r.Clustered
	}
	return out, err
}

// Snapshot returns one snapshot, or nil.
func (s *GuestSnapshotsStore) Snapshot(ctx context.Context, id string) (*db.GuestSnapshot, error) {
	row, err := s.db.DB(ctx).Queries.GetGuestSnapshot(ctx, id)
	return nilIfNoRows(&row, err)
}

// OnNode lists the snapshots that are still open on a node. They stay there when it is deleted from PatchMon.
func (s *GuestSnapshotsStore) OnNode(ctx context.Context, nodeHostID string) ([]db.GuestSnapshot, error) {
	rows, err := s.db.DB(ctx).Queries.ListOpenSnapshotsOnNode(ctx, nodeHostID)
	out := make([]db.GuestSnapshot, len(rows))
	for i, r := range rows {
		out[i] = db.GuestSnapshot(r)
	}
	return out, err
}

// ErrNotToConfirm is returned when a guest is not waiting for a person's word that it was thawed, or its node says it is frozen.
var ErrNotToConfirm = errors.New("nothing to confirm about the guest's file systems")

// ConfirmThawed takes a person's word that a guest can write again, when its node cannot tell.
func (s *GuestSnapshotsStore) ConfirmThawed(ctx context.Context, id string, audit AuditEntry, now time.Time) error {
	return s.Tx(ctx, func(q *db.Queries) error {
		snap, err := q.LockGuestSnapshot(ctx, id)
		if err != nil {
			return err
		}
		if n, err := q.ConfirmSnapshotThawed(ctx, db.ConfirmSnapshotThawedParams{ID: id, Now: timestamptz(now)}); err != nil {
			return err
		} else if n == 0 {
			return ErrNotToConfirm
		}
		audit.Event, audit.Success, audit.Metadata = AuditGuestThawConfirmed, true, snapshotAuditMeta(snap)
		return insertAuditLog(ctx, q, audit)
	})
}

// closeNobodys ends the records whose host and node are both no longer in PatchMon: nobody can be asked, and no page shows them.
func (s *GuestSnapshotsStore) closeNobodys(ctx context.Context, now time.Time) error {
	return s.Tx(ctx, func(q *db.Queries) error {
		rows, err := q.CloseSnapshotsNobodyHolds(ctx, timestamptz(now))
		for _, snap := range rows {
			if err != nil {
				break
			}
			meta := snapshotAuditMeta(snap)
			meta["automatic"] = true
			err = insertAuditLog(ctx, q, AuditEntry{Event: AuditGuestSnapshotClosed, Success: true, Metadata: meta})
		}
		return err
	})
}

// ErrSnapshotInUse is returned when a snapshot cannot be removed because a run is using it or it is not there.
var ErrSnapshotInUse = errors.New("the snapshot is not there or a patch run is using it")

// GuestMayExistError says why a snapshot whose guest is not on its node cannot be closed. Since is when the node last sent
// a list, or nil when it sends none. LeftOut is how many guests of the node are not stored.
type GuestMayExistError struct {
	Code, NodeName, IDLabel, ExternalID string
	Since                               *time.Time
	LeftOut                             int32
}

func (e *GuestMayExistError) Error() string {
	return "the guest of the snapshot may still exist: " + e.Code
}

// Message is the reason in one sentence. With names off it leaves out the node's name.
func (e *GuestMayExistError) Message(names bool) string {
	guest, node := e.IDLabel+" "+e.ExternalID, e.NodeName
	if e.Code == hypervisor.GuestElsewhere {
		if !names {
			node = "another node"
		}
		return guest + " is on " + node + ". Verify the link of its host, and PatchMon can remove the snapshot there."
	}
	if !names {
		node = "A node of the cluster"
	}
	switch {
	case e.LeftOut == 1:
		return node + " has 1 guest that PatchMon does not store, and it may be " + guest + "."
	case e.LeftOut > 1:
		return node + " has " + strconv.Itoa(int(e.LeftOut)) + " guests that PatchMon does not store, and one of them may be " + guest + "."
	case e.Since == nil:
		return node + " does not send its guest list, so " + guest + " may still be there."
	}
	return node + " has not sent its guest list since " + e.Since.UTC().Format("2 Jan 2006, 15:04 UTC") + ", so " + guest + " may still be there."
}

var errGuestLeft = errors.New("the snapshot's guest is not on its node")

// guestLeftNode reports whether the node's last answer was that it does not have the guest, or another one under its ID.
func guestLeftNode(s db.GuestSnapshot) bool {
	code := strDeref(s.LastCode)
	return code == hypervisor.GuestNotHere || code == hypervisor.IdentityChanged
}

func listedIdentity(s db.GuestSnapshot, g db.ListListedGuestsRow) hypervisor.Identity {
	return hypervisor.Identity{ExternalID: s.ExternalID, Kind: g.Kind, HardwareUUID: g.HardwareUuid, PlatformUID: g.PlatformUid, MACs: g.Macs}
}

// certainlyAnother reports whether a guest with the snapshot's ID is not the one it was taken of. MAC addresses do not
// count: a container can get a new one and keep its snapshot.
func certainlyAnother(s db.GuestSnapshot, is hypervisor.Identity) bool {
	var was hypervisor.Identity
	if json.Unmarshal(s.Identity, &was) != nil {
		return false
	}
	differ := func(a, b *string) bool { return a != nil && b != nil && *a != *b }
	return was.Kind != is.Kind || differ(was.HardwareUUID, is.HardwareUUID) || differ(was.PlatformUID, is.PlatformUID)
}

// provenElsewhere reports whether a snapshot's guest has proved itself on another node.
func provenElsewhere(ctx context.Context, q *db.Queries, s db.GuestSnapshot) (bool, error) {
	g, err := movedTo(ctx, q, s)
	if err != nil || g == nil {
		return false, err
	}
	return q.GuestIsProved(ctx, g.HostID())
}

// Remove starts removing a snapshot a person no longer wants, and returns the state it is in then. When its node said that
// the guest is not there, nothing can be removed: the snapshot is closed if the guest is nowhere in the cluster. It is also
// closed when its node is no longer in PatchMon, because then nobody can be asked, and when the guest is proved on another
// node that already has a snapshot of it on record.
func (s *GuestSnapshotsStore) Remove(ctx context.Context, id string, audit AuditEntry, now time.Time) (state string, err error) {
	if err = s.remove(ctx, id, now); !errors.Is(err, errGuestLeft) {
		return "deleting", err
	}
	return "missing", s.linkTx(ctx, now, func(q *db.Queries) error { return closeSnapshot(ctx, q, id, audit, now) })
}

func closeSnapshot(ctx context.Context, q *db.Queries, id string, audit AuditEntry, now time.Time) error {
	snap, err := q.LockGuestSnapshot(ctx, id)
	if err != nil {
		return err
	}
	if snap.NodeHostID == nil {
		return recordClosed(ctx, q, snap, audit, now)
	}
	if snap.State != "present" {
		return ErrSnapshotInUse
	}
	if proven, err := provenElsewhere(ctx, q, snap); err != nil {
		return err
	} else if proven {
		return recordClosed(ctx, q, snap, audit, now)
	}
	if !guestLeftNode(snap) {
		return ErrSnapshotInUse
	}
	may := func(code, node string, since *time.Time) error {
		return &GuestMayExistError{Code: code, NodeName: node, IDLabel: snap.IDLabel, ExternalID: snap.ExternalID, Since: since}
	}
	nodes, err := q.ListClusterNodes(ctx, *snap.NodeHostID)
	if err != nil {
		return err
	}
	if len(nodes) == 0 {
		return may(hypervisor.ClusterSilent, snap.NodeName, nil)
	}
	ids, names := make([]string, len(nodes)), map[string]string{}
	for i, n := range nodes {
		ids[i], names[n.HostID] = n.HostID, n.NodeLabel
	}
	guests, err := q.ListListedGuests(ctx, db.ListListedGuestsParams{NodeHostIds: ids, ExternalID: snap.ExternalID})
	if err != nil {
		return err
	}
	for _, g := range guests {
		if !certainlyAnother(snap, listedIdentity(snap, g)) {
			return may(hypervisor.GuestElsewhere, names[g.NodeHostID], nil)
		}
	}
	for _, n := range nodes {
		if !n.InventoryAllowed {
			return may(hypervisor.ClusterSilent, n.NodeLabel, nil)
		}
		if now.Sub(n.ReportedAt.Time) > hypervisor.StaleAfter {
			return may(hypervisor.ClusterSilent, n.NodeLabel, &n.ReportedAt.Time)
		}
		if n.LeftOut > 0 {
			return &GuestMayExistError{Code: hypervisor.ClusterSilent, NodeName: n.NodeLabel, IDLabel: snap.IDLabel, ExternalID: snap.ExternalID, LeftOut: n.LeftOut}
		}
	}
	return recordClosed(ctx, q, snap, audit, now)
}

func recordClosed(ctx context.Context, q *db.Queries, snap db.GuestSnapshot, audit AuditEntry, now time.Time) error {
	if n, err := q.MarkSnapshotMissing(ctx, db.MarkSnapshotMissingParams{ID: snap.ID, Now: timestamptz(now)}); err != nil {
		return err
	} else if n == 0 {
		return ErrSnapshotInUse
	}
	// A guest that is restored later under the same ID has to be verified again.
	dropped := int64(0)
	if snap.HostID != nil {
		var err error
		if dropped, err = q.DropTrustOfGoneGuest(ctx, db.DropTrustOfGoneGuestParams{HostID: *snap.HostID, ExternalID: snap.ExternalID, Now: timestamptz(now)}); err != nil {
			return err
		}
	}
	audit.Event, audit.Success, audit.Metadata = AuditGuestSnapshotClosed, true, snapshotAuditMeta(snap)
	audit.Metadata["link_trust_dropped"] = dropped > 0
	return insertAuditLog(ctx, q, audit)
}

func (s *GuestSnapshotsStore) remove(ctx context.Context, id string, now time.Time) error {
	return s.Tx(ctx, func(q *db.Queries) error {
		snap, err := q.LockGuestSnapshot(ctx, id)
		if err != nil {
			return err
		}
		if snap.State == "deleting" && snap.NodeHostID != nil {
			return nil
		}
		if busy, err := q.SnapshotIsInUse(ctx, id); err != nil {
			return err
		} else if busy {
			return ErrSnapshotInUse
		}
		if snap.NodeHostID == nil {
			return errGuestLeft
		}
		if snap.State != "present" {
			return ErrSnapshotInUse
		}
		if waits, err := followGuest(ctx, q, now, snap); err != nil {
			return err
		} else if waits {
			_, err = q.SetSnapshotDeleteAfter(ctx, db.SetSnapshotDeleteAfterParams{ID: id, DeleteAfter: timestamptz(now)})
			return err
		}
		if proven, err := provenElsewhere(ctx, q, snap); err != nil {
			return err
		} else if proven {
			return errGuestLeft
		}
		if snap.AskAt.Valid || snap.StuckCode != nil || snap.ThawNeeded {
			return ErrSnapshotInUse
		}
		if guestLeftNode(snap) {
			listed, err := q.ListListedGuests(ctx, db.ListListedGuestsParams{NodeHostIds: []string{*snap.NodeHostID}, ExternalID: snap.ExternalID})
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(listed, func(g db.ListListedGuestsRow) bool { return snapshotIsOf(snap, listedIdentity(snap, g)) }) {
				return errGuestLeft
			}
		}
		// Due from now on, so that a removal that fails is tried again like any other.
		if _, err := q.SetSnapshotDeleteAfter(ctx, db.SetSnapshotDeleteAfterParams{ID: id, DeleteAfter: timestamptz(now)}); err != nil {
			return err
		}
		return deleteSnapshot(ctx, q, snap, now)
	})
}

func deleteSnapshot(ctx context.Context, q *db.Queries, snap db.GuestSnapshot, now time.Time) error {
	n, err := q.ClaimSnapshotDelete(ctx, snap.ID)
	if err != nil || n == 0 {
		return err
	}
	_, err = snapshotJob(ctx, q, now, GuestJobSnapshotDelete, snap, nil)
	return err
}

// DeleteSnapshot starts removing a snapshot inside a caller's transaction.
func DeleteSnapshot(ctx context.Context, q *db.Queries, snap db.GuestSnapshot, now time.Time) error {
	return deleteSnapshot(ctx, q, snap, now)
}

// Settle asks nodes about snapshots whose outcome is unknown and removes the ones that are due.
func (s *GuestSnapshotsStore) Settle(ctx context.Context, now time.Time) error {
	if err := s.closeNobodys(ctx, now); err != nil {
		return err
	}
	q := s.db.DB(ctx).Queries
	unsettled, err := q.ListUnsettledSnapshots(ctx, timestamptz(now))
	if err != nil {
		return err
	}
	ask, err := q.ListSnapshotsToAskAbout(ctx, timestamptz(now))
	if err != nil {
		return err
	}
	due, err := q.ListSnapshotsToDelete(ctx, timestamptz(now))
	if err != nil {
		return err
	}
	all := unsettled
	for _, r := range ask {
		all = append(all, db.ListUnsettledSnapshotsRow(r))
	}
	for _, r := range due {
		all = append(all, db.ListUnsettledSnapshotsRow(r))
	}
	for _, listed := range all {
		if err := s.Tx(ctx, func(q *db.Queries) error {
			snap, err := q.LockGuestSnapshot(ctx, listed.ID)
			if err != nil {
				return err
			}
			if snap.NodeHostID == nil || snap.State != listed.State {
				return nil
			}
			if open, err := q.SnapshotHasOpenJob(ctx, snap.ID); err != nil || open {
				return err
			}
			if snap.State == "creating" {
				if snap.LastCode != nil && *snap.LastCode == hypervisor.ProviderBusy {
					return tryAgain(ctx, q, snap, now)
				}
				if waits, err := followGuest(ctx, q, now, snap); err != nil || waits {
					return err
				}
				_, err = snapshotJob(ctx, q, now, GuestJobSnapshotStatus, snap, nil)
				return err
			}
			if snap.AskAt.Valid {
				if snap.AskAt.Time.After(now) {
					return nil
				}
				if waits, err := followGuest(ctx, q, now, snap); err != nil || waits {
					return err
				}
				_, err = snapshotJob(ctx, q, now, GuestJobSnapshotStatus, snap, nil)
				return err
			}
			if busy, err := q.SnapshotIsInUse(ctx, snap.ID); err != nil || busy || snap.DeleteAfter.Time.After(now) {
				return err
			}
			if waits, err := followGuest(ctx, q, now, snap); err != nil || waits {
				return err
			}
			return deleteSnapshot(ctx, q, snap, now)
		}); err != nil {
			return err
		}
	}
	return nil
}

// tryAgain asks a node that was busy to make a snapshot, as long as its run still waits for it. The node refused
// before it touched the guest, so there is nothing to look for when the time is up.
func tryAgain(ctx context.Context, q *db.Queries, snap db.GuestSnapshot, now time.Time) error {
	giveUp := func(code string) error {
		return snapshotChange{snap: snap, code: code, now: now}.failed(ctx, q)
	}
	waits, err := q.RunWaitsForSnapshot(ctx, snap.RunID)
	if err != nil {
		return err
	}
	if !waits || snap.HostID == nil || now.Sub(snap.CreatedAt.Time) >= SnapshotBusyLimit {
		return giveUp(hypervisor.ProviderBusy)
	}
	g, err := hypervisor.VerifiedGuest(ctx, q, *snap.HostID)
	if errors.Is(err, hypervisor.ErrNotVerified) || (err == nil && (!SnapshotIsOf(snap, g) || g.NodeID() != *snap.NodeHostID)) {
		return giveUp(hypervisor.LinkChanged)
	}
	if err != nil {
		return err
	}
	_, err = insertGuestJob(ctx, q, now, guestJobSpec{op: GuestJobSnapshotCreate, nodeID: g.NodeID(), hostID: g.HostID(), guestID: g.GuestID(), guest: g.Identity(), runID: &snap.RunID, snapshotID: &snap.ID,
		snapshot: &GuestJobSnapshot{Name: snap.Name, RunID: snap.RunID, DeleteAfter: snap.DeleteAfter.Time.UTC()}, queueUntil: snap.CreatedAt.Time.Add(SnapshotBusyLimit)})
	return err
}

// OverdueSnapshots lists snapshots that should have been removed more than a day ago.
func (s *GuestSnapshotsStore) OverdueSnapshots(ctx context.Context, now time.Time) ([]db.GuestSnapshot, error) {
	return s.db.DB(ctx).Queries.ListOverdueSnapshots(ctx, timestamptz(now.Add(-24*time.Hour)))
}

func (s *GuestSnapshotsStore) StuckSnapshots(ctx context.Context) ([]db.GuestSnapshot, error) {
	return s.db.DB(ctx).Queries.ListStuckSnapshots(ctx)
}

func StuckSnapshotOf(ctx context.Context, q *db.Queries, hostID string) (*db.GuestSnapshot, error) {
	row, err := q.GetStuckSnapshotOfHost(ctx, &hostID)
	return nilIfNoRows(&row, err)
}

// SnapshotStorage lists the storages of guests with a snapshot that were last reported to be from percent full, the fullest first, up to
// perNode of each node and most in all.
func (s *GuestSnapshotsStore) SnapshotStorage(ctx context.Context, from float64, perNode, most int) ([]db.ListLiveSnapshotStorageRow, error) {
	return s.db.DB(ctx).Queries.ListLiveSnapshotStorage(ctx, db.ListLiveSnapshotStorageParams{FromPercent: from, PerNode: int32(perNode), Most: int32(most)})
}

// UnhealthyUntil is how long a snapshot is kept when its run did not end well.
func UnhealthyUntil(now time.Time) pgtype.Timestamptz {
	return timestamptz(now.Add(unhealthySnapshotKeep))
}

// SnapshotQueueWait is how long a snapshot may wait for its node to finish the ones before it, and
// SnapshotBusyLimit how long a run keeps asking a node that says it is busy.
const (
	SnapshotQueueWait = guestJobQueueWait
	SnapshotBusyLimit = 30 * time.Minute
)

// SnapshotIsOf reports whether a stored snapshot belongs to guest g, wherever it runs now.
func SnapshotIsOf(s db.GuestSnapshot, g hypervisor.ActionGuest) bool {
	return snapshotIsOf(s, g.Identity())
}

func snapshotIsOf(s db.GuestSnapshot, is hypervisor.Identity) bool {
	var was hypervisor.Identity
	if json.Unmarshal(s.Identity, &was) != nil {
		return false
	}
	if was.ExternalID != is.ExternalID || was.Kind != is.Kind || strDeref(was.HardwareUUID) != strDeref(is.HardwareUUID) {
		return false
	}
	if was.PlatformUID != nil && is.PlatformUID != nil {
		return *was.PlatformUID == *is.PlatformUID
	}
	return was.HardwareUUID != nil || slices.ContainsFunc(was.MACs, func(m string) bool { return slices.Contains(is.MACs, m) })
}

// WithdrawRunJobs ends the jobs of a run that no node was ever sent, and returns how many there were.
func WithdrawRunJobs(ctx context.Context, q *db.Queries, runID, code string, now time.Time) (int, error) {
	jobs, err := q.LockUnsentRunJobs(ctx, &runID)
	if err != nil {
		return 0, err
	}
	for _, j := range jobs {
		if err := finishJob(ctx, q, j, GuestJobResult{Status: "failed", Code: &code}, now); err != nil {
			return 0, err
		}
	}
	return len(jobs), nil
}

// RunSteps returns a run's steps and the snapshot it made or reused, if any.
func (s *GuestSnapshotsStore) RunSteps(ctx context.Context, runID string) ([]db.PatchRunStep, *db.GuestSnapshot, error) {
	steps, err := s.db.DB(ctx).Queries.ListPatchRunSteps(ctx, runID)
	if err != nil {
		return nil, nil, err
	}
	for _, st := range steps {
		if st.SnapshotID != nil {
			snap, err := s.Snapshot(ctx, *st.SnapshotID)
			return steps, snap, err
		}
	}
	return steps, nil, nil
}
