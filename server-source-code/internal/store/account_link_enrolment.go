package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
)

const (
	AccountLinkEnrolling     = "enrolling"
	AccountLinkAwaitingOwner = "awaiting_owner"

	// EnrolmentOpenFor is how long the portal sends new codes for one enrolment.
	EnrolmentOpenFor = 24 * time.Hour
)

// AccountLinkEnrolment is a user's request to join with an emailed code. ExpiresAt is the end of the code, or of the wait for the owner.
type AccountLinkEnrolment struct {
	UserID      string
	ClientID    string
	EnrolmentID string
	Status      string
	ExpiresAt   time.Time
	// Unresolved means a code was given to the portal and nobody knows whether it was accepted.
	Unresolved bool
}

func (s *AccountLinkStore) Enrolment(ctx context.Context, userID string) (*AccountLinkEnrolment, error) {
	r, err := s.db.DB(ctx).Queries.GetAccountLinkEnrolment(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &AccountLinkEnrolment{UserID: r.UserID, ClientID: r.ClientID, EnrolmentID: r.EnrolmentID, Status: r.Status, ExpiresAt: r.ExpiresAt.Time, Unresolved: r.Unresolved}, nil
}

// EarlierWait returns a wait for the owner that a later enrolment replaced here and that is still open as far as we know, or nil.
func (s *AccountLinkStore) EarlierWait(ctx context.Context, userID string) (*AccountLinkEnrolment, error) {
	r, err := s.db.DB(ctx).Queries.GetAccountLinkEnrolmentWait(ctx, db.GetAccountLinkEnrolmentWaitParams{UserID: userID, Now: pgtime.Now()})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &AccountLinkEnrolment{UserID: r.UserID, ClientID: r.ClientID, EnrolmentID: r.EnrolmentID, Status: AccountLinkAwaitingOwner, ExpiresAt: r.OpenUntil.Time}, nil
}

func dropEnrolments(ctx context.Context, q *db.Queries) error {
	if err := q.DeleteAllAccountLinkEnrolments(ctx); err != nil {
		return err
	}
	return q.DeleteAllAccountLinkEnrolmentWaits(ctx)
}

// keepAsWaits remembers the id of one user's enrolment, or of all that ended before codesBefore, before its row goes: the owner may
// still be deciding on it, and it must be withdrawn if the account changes. An unresolved code puts the waits before it in doubt.
func keepAsWaits(ctx context.Context, q *db.Queries, userID *string, codesBefore time.Time) error {
	if err := q.DoubtAccountLinkEnrolmentWaits(ctx, db.DoubtAccountLinkEnrolmentWaitsParams{UserID: userID, CodesBefore: pgtime.From(codesBefore)}); err != nil {
		return err
	}
	return q.KeepAccountLinkEnrolments(ctx, db.KeepAccountLinkEnrolmentsParams{UserID: userID, CodesBefore: pgtime.From(codesBefore), Now: pgtime.Now()})
}

func (s *AccountLinkStore) purgeEnrolments(ctx context.Context) error {
	return s.tx(ctx, func(q *db.Queries) error {
		now := pgtime.Now()
		codesBefore := now.Time.Add(-EnrolmentOpenFor)
		if err := keepAsWaits(ctx, q, nil, codesBefore); err != nil {
			return err
		}
		if err := q.DeleteEndedAccountLinkEnrolments(ctx, db.DeleteEndedAccountLinkEnrolmentsParams{CodesBefore: pgtime.From(codesBefore), Now: now}); err != nil {
			return err
		}
		return q.DeleteEndedAccountLinkEnrolmentWaits(ctx, now)
	})
}

// SaveEnrolment stores a new enrolment under the same checks as SaveLink. The one it replaces may still wait for the owner, so it is kept as a wait.
func (s *AccountLinkStore) SaveEnrolment(ctx context.Context, e AccountLinkEnrolment, expect AccountLinkExpect, audit AuditEntry) error {
	return s.tx(ctx, func(q *db.Queries) error {
		if _, err := lockLinking(ctx, q, e.UserID, expect); err != nil {
			return err
		}
		if err := keepAsWaits(ctx, q, &e.UserID, time.Now()); err != nil {
			return err
		}
		if err := q.SaveAccountLinkEnrolment(ctx, db.SaveAccountLinkEnrolmentParams{
			UserID: e.UserID, ClientID: e.ClientID, EnrolmentID: e.EnrolmentID, ExpiresAt: pgtime.From(e.ExpiresAt),
		}); err != nil {
			return err
		}
		return insertAuditLog(ctx, q, audit)
	})
}

// SetEnrolmentExpiry stores the end of a new code. False means the enrolment has been withdrawn meanwhile.
func (s *AccountLinkStore) SetEnrolmentExpiry(ctx context.Context, userID, enrolmentID string, until time.Time) (bool, error) {
	n, err := s.db.DB(ctx).Queries.SetAccountLinkEnrolmentExpiry(ctx, db.SetAccountLinkEnrolmentExpiryParams{
		UserID: userID, EnrolmentID: enrolmentID, ExpiresAt: pgtime.From(until),
	})
	return n == 1, err
}

// SetEnrolmentUnresolved must be true before a code goes to the portal. False back means the enrolment has been withdrawn meanwhile.
func (s *AccountLinkStore) SetEnrolmentUnresolved(ctx context.Context, userID, enrolmentID string, unresolved bool) (bool, error) {
	n, err := s.db.DB(ctx).Queries.SetAccountLinkEnrolmentUnresolved(ctx, db.SetAccountLinkEnrolmentUnresolvedParams{UserID: userID, EnrolmentID: enrolmentID, Unresolved: unresolved})
	return n == 1, err
}

// SetEnrolmentWaiting records that the owner has to approve. The portal has ended every earlier wait of the user by then.
func (s *AccountLinkStore) SetEnrolmentWaiting(ctx context.Context, userID, enrolmentID string, until time.Time) (ok bool, err error) {
	err = s.tx(ctx, func(q *db.Queries) error {
		n, err := q.SetAccountLinkEnrolmentWaiting(ctx, db.SetAccountLinkEnrolmentWaitingParams{UserID: userID, EnrolmentID: enrolmentID, ExpiresAt: pgtime.From(until)})
		if err != nil || n == 0 {
			return err
		}
		ok = true
		return q.DeleteAccountLinkEnrolmentWaitsOfUser(ctx, userID)
	})
	return ok && err == nil, err
}

// KeepEnrolment ends the code step without withdrawing anything: the portal may have the enrolment waiting for the owner.
func (s *AccountLinkStore) KeepEnrolment(ctx context.Context, userID, enrolmentID string) error {
	return s.tx(ctx, func(q *db.Queries) error {
		if err := keepAsWaits(ctx, q, &userID, time.Now()); err != nil {
			return err
		}
		_, err := q.DeleteAccountLinkEnrolment(ctx, db.DeleteAccountLinkEnrolmentParams{UserID: userID, EnrolmentID: enrolmentID})
		return err
	})
}

// WithdrawEnrolments removes everything the user asked for; the tables' triggers queue the withdrawals.
func (s *AccountLinkStore) WithdrawEnrolments(ctx context.Context, userID string) error {
	return s.tx(ctx, func(q *db.Queries) error { return withdrawEnrolments(ctx, q, userID) })
}

func withdrawEnrolments(ctx context.Context, q *db.Queries, userID string) error {
	if err := q.DeleteAccountLinkEnrolmentsOfUser(ctx, userID); err != nil {
		return err
	}
	return q.DeleteAccountLinkEnrolmentWaitsOfUser(ctx, userID)
}

// QueueEnrolmentCancel withdraws an enrolment that was never stored.
func (s *AccountLinkStore) QueueEnrolmentCancel(ctx context.Context, clientID, userID, enrolmentID string) error {
	return s.db.DB(ctx).Queries.AddAccountLinkOutboxEnrolment(ctx, db.AddAccountLinkOutboxEnrolmentParams{ClientID: clientID, UserID: userID, EnrolmentID: enrolmentID})
}

// SaveEnrolledLink is SaveLink for a link made with an emailed code: the enrolment must still be open, and goes in the same transaction.
func (s *AccountLinkStore) SaveEnrolledLink(ctx context.Context, l AccountLinkUser, expect AccountLinkExpect, enrolmentID string, audits ...AuditEntry) (browserKey string, err error) {
	err = s.tx(ctx, func(q *db.Queries) error {
		browserKey, err = saveLinkTx(ctx, q, l, expect, "enrolment")
		if err != nil {
			return err
		}
		e, err := q.LockAccountLinkEnrolment(ctx, l.UserID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && (e.EnrolmentID != enrolmentID || e.Status != AccountLinkEnrolling)) {
			return ErrAccountLinkUserChanged
		}
		if err != nil {
			return err
		}
		if err := withdrawEnrolments(ctx, q, l.UserID); err != nil {
			return err
		}
		for _, a := range audits {
			if err := insertAuditLog(ctx, q, a); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return browserKey, nil
}
