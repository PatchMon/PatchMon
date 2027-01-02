package store

import (
	"context"
	"errors"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Reboot statuses.
const (
	RebootStatusQueued    = "queued"
	RebootStatusSent      = "sent"
	RebootStatusRebooting = "rebooting"
	RebootStatusCompleted = "completed"
	RebootStatusFailed    = "failed"
	RebootStatusRefused   = "refused"
	RebootStatusTimedOut  = "timed_out"
	RebootStatusCancelled = "cancelled"
)

// Reboot sources.
const (
	RebootSourceManual   = "manual"
	RebootSourcePatchRun = "patch_run"
	RebootSourcePolicy   = "policy"
)

// MaxRebootDelaySeconds bounds delay_seconds and stagger_seconds.
const MaxRebootDelaySeconds = 3600

// ErrHostHasActiveReboot is returned when a host already has a queued, sent or rebooting reboot.
var ErrHostHasActiveReboot = errors.New("host already has an active reboot")

const activeRebootIndex = "host_reboots_one_active_per_host"

// RebootsDisabledMessage explains a reboot refused because REBOOTS_ENABLED is false.
const RebootsDisabledMessage = "Reboots are turned off on this server (REBOOTS_ENABLED is false). An administrator can turn them back on in Settings > Environment or the server environment."

// HostRebootsStore records reboot requests and their outcome.
type HostRebootsStore struct {
	db database.DBProvider
}

// NewHostRebootsStore creates a host reboots store.
func NewHostRebootsStore(db database.DBProvider) *HostRebootsStore {
	return &HostRebootsStore{db: db}
}

// NewHostReboot describes a reboot to record.
type NewHostReboot struct {
	HostID         string
	Status         string
	Source         string
	PatchRunID     *string
	RequestedBy    *string
	DelaySeconds   int
	ScheduledAt    *time.Time
	BootTimeBefore *time.Time
	ErrorMessage   *string
	Reason         *string
	// APICredentialID and APICredentialName are the API credential the reboot was asked for with. A reboot after a patch run
	// without them takes those of the run.
	APICredentialID, APICredentialName *string
}

// MaxRebootReasonRunes bounds host_reboots.reason.
const MaxRebootReasonRunes = 500

// Create records a reboot. It returns ErrHostHasActiveReboot when the host already has an active one.
func (s *HostRebootsStore) Create(ctx context.Context, r NewHostReboot) (*db.HostReboot, error) {
	status := r.Status
	if status == "" {
		status = RebootStatusQueued
	}
	params := db.CreateHostRebootParams{
		ID:                uuid.New().String(),
		HostID:            r.HostID,
		Status:            status,
		Source:            r.Source,
		PatchRunID:        r.PatchRunID,
		RequestedByUserID: r.RequestedBy,
		DelaySeconds:      int32(min(max(r.DelaySeconds, 0), MaxRebootDelaySeconds)),
		ScheduledAt:       pgtime.FromPtr(r.ScheduledAt),
		BootTimeBefore:    pgtime.FromPtrTz(r.BootTimeBefore),
		ErrorMessage:      r.ErrorMessage,
		Reason:            r.Reason,
		ApiCredentialID:   r.APICredentialID,
		ApiCredentialName: r.APICredentialName,
	}
	row, err := s.insert(ctx, params)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == activeRebootIndex {
			return nil, ErrHostHasActiveReboot
		}
		return nil, err
	}
	return &row, nil
}

func (s *HostRebootsStore) insert(ctx context.Context, params db.CreateHostRebootParams) (db.HostReboot, error) {
	d := s.db.DB(ctx)
	within := apiscope.Groups(ctx)
	if within == nil && !clientscope.IsClient(ctx) {
		return d.Queries.CreateHostReboot(ctx, params)
	}
	tx, err := clientscope.Begin(ctx, d.Begin)
	if err != nil {
		return db.HostReboot{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	if within != nil {
		if err := lockRunHost(ctx, q, params.HostID); err != nil {
			return db.HostReboot{}, err
		}
		if err := lockWithin(ctx, q, params.HostID, within); err != nil {
			return db.HostReboot{}, err
		}
	}
	row, err := q.CreateHostReboot(ctx, params)
	if err != nil {
		return row, err
	}
	return row, tx.Commit(ctx)
}

// Get returns a reboot by id, or nil when it does not exist.
func (s *HostRebootsStore) Get(ctx context.Context, id string) (*db.HostReboot, error) {
	row, err := s.db.DB(ctx).Queries.GetHostReboot(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// ListForHost returns the host's reboots, newest first.
func (s *HostRebootsStore) ListForHost(ctx context.Context, hostID string, limit int) ([]db.ListHostRebootsRow, error) {
	return s.db.DB(ctx).Queries.ListHostReboots(ctx, db.ListHostRebootsParams{HostID: hostID, Limit: int32(min(max(limit, 1), 200))})
}

// HostHasActive reports whether the host has a queued, sent or rebooting reboot.
func (s *HostRebootsStore) HostHasActive(ctx context.Context, hostID string) (bool, error) {
	return s.db.DB(ctx).Queries.HostHasActiveReboot(ctx, hostID)
}

// QueuedID returns the id of the host's queued reboot that is due, or empty when it has none.
func (s *HostRebootsStore) QueuedID(ctx context.Context, hostID string) (string, error) {
	id, err := s.db.DB(ctx).Queries.GetQueuedHostRebootID(ctx, hostID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// RunHold is the patch run that keeps reboots and settings back on a host. Until is set when the run has ended for
// the server but its agent has not reported that, and is when the server stops waiting for the report.
type RunHold struct {
	RunID, Status    string
	StartedAt, Until *time.Time
}

// Message says what a reboot waits for, and how to get past a run whose end was never reported.
func (h *RunHold) Message() string {
	if h.Until == nil {
		return "A patch run is queued or in progress on this host. Wait for it to finish before rebooting."
	}
	run := "The last patch run on this host"
	if h.StartedAt != nil {
		run = "The patch run that started on this host at " + h.StartedAt.UTC().Format("15:04 UTC on 2 Jan 2006")
	}
	ended := map[string]string{"cancelled": "was stopped", "timed_out": "timed out"}[h.Status]
	if ended == "" {
		ended = "lost its agent"
	}
	return run + " " + ended + ", and the agent has not reported its end, so packages may still be changing. PatchMon waits for that report until " +
		h.Until.UTC().Format("15:04 UTC") + " at the latest. To reboot sooner, restart the host yourself, or complete another patch run on it."
}

func runHold(ctx context.Context, q *db.Queries, hostID string) (*RunHold, error) {
	row, err := q.GetHoldingPatchRun(ctx, hostID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &RunHold{RunID: row.ID, Status: row.Status, StartedAt: pgtime.Ptr(row.StartedAt), Until: pgtime.Ptr(row.HoldUntil)}, nil
}

// PatchRunHold is the patch run a reboot of the host has to wait for, or nil.
func (s *HostRebootsStore) PatchRunHold(ctx context.Context, hostID string) (*RunHold, error) {
	return runHold(ctx, s.db.DB(ctx).Queries, hostID)
}

// MarkSent moves a queued reboot to sent, recording the boot time it must move away from.
func (s *HostRebootsStore) MarkSent(ctx context.Context, id string, bootTime *time.Time) (bool, error) {
	n, err := s.db.DB(ctx).Queries.MarkHostRebootSent(ctx, db.MarkHostRebootSentParams{ID: id, BootTime: pgtime.FromPtrTz(bootTime)})
	return n > 0, err
}

// UndoSent returns a sent reboot to queued when the agent could not be sent it.
func (s *HostRebootsStore) UndoSent(ctx context.Context, id string) error {
	_, err := s.db.DB(ctx).Queries.UndoHostRebootSent(ctx, id)
	return err
}

// MarkRebooting records that the agent accepted the reboot and is about to restart.
func (s *HostRebootsStore) MarkRebooting(ctx context.Context, id, hostID string, bootTime *time.Time) (bool, error) {
	n, err := s.db.DB(ctx).Queries.MarkHostRebootRebooting(ctx, db.MarkHostRebootRebootingParams{ID: id, HostID: hostID, BootTime: pgtime.FromPtrTz(bootTime)})
	return n > 0, err
}

// End moves an active reboot of hostID to a terminal status.
func (s *HostRebootsStore) End(ctx context.Context, id, hostID, status, message string) (bool, error) {
	var msg *string
	if message != "" {
		msg = &message
	}
	n, err := s.db.DB(ctx).Queries.EndHostReboot(ctx, db.EndHostRebootParams{ID: id, HostID: hostID, Status: status, ErrorMessage: msg})
	return n > 0, err
}

// MarkCancelRequested records that a cancel of a sent or rebooting reboot reached the agent.
func (s *HostRebootsStore) MarkCancelRequested(ctx context.Context, id string) error {
	return s.db.DB(ctx).Queries.MarkHostRebootCancelRequested(ctx, id)
}

// Cancel cancels a reboot that has not been sent yet.
func (s *HostRebootsStore) Cancel(ctx context.Context, id string) (bool, error) {
	n, err := s.db.DB(ctx).Queries.CancelHostReboot(ctx, id)
	return n > 0, err
}

// CompleteAfterBoot completes the host's sent or rebooting reboots once its boot time has moved on.
func (s *HostRebootsStore) CompleteAfterBoot(ctx context.Context, hostID string, bootTime time.Time) ([]db.CompleteHostRebootsAfterBootRow, error) {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()
	q := d.Queries.WithTx(tx)
	if err := q.LockHostForDisruption(ctx, hostID); err != nil {
		return nil, err
	}
	rows, err := q.CompleteHostRebootsAfterBoot(ctx, db.CompleteHostRebootsAfterBootParams{
		HostID:   hostID,
		BootTime: pgtime.FromPtrTz(&bootTime),
	})
	if err != nil {
		return nil, err
	}
	return rows, tx.Commit(ctx)
}
