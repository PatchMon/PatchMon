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
}

func (s *AccountLinkStore) Enrolment(ctx context.Context, userID string) (*AccountLinkEnrolment, error) {
	r, err := s.db.DB(ctx).Queries.GetAccountLinkEnrolment(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &AccountLinkEnrolment{UserID: r.UserID, ClientID: r.ClientID, EnrolmentID: r.EnrolmentID, Status: r.Status, ExpiresAt: r.ExpiresAt.Time}, nil
}

// SaveEnrolment stores a new enrolment under the same checks as SaveLink. A wait for the owner that it replaces stays open at the portal,
// so its id is kept: both are withdrawn when the row goes.
func (s *AccountLinkStore) SaveEnrolment(ctx context.Context, e AccountLinkEnrolment, expect AccountLinkExpect, audit AuditEntry) error {
	return s.tx(ctx, func(q *db.Queries) error {
		if _, err := lockLinking(ctx, q, e.UserID, expect); err != nil {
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

// SetEnrolmentWaiting records that the owner has to approve. The portal has ended any earlier wait by then.
func (s *AccountLinkStore) SetEnrolmentWaiting(ctx context.Context, userID, enrolmentID string, until time.Time) (bool, error) {
	n, err := s.db.DB(ctx).Queries.SetAccountLinkEnrolmentWaiting(ctx, db.SetAccountLinkEnrolmentWaitingParams{
		UserID: userID, EnrolmentID: enrolmentID, ExpiresAt: pgtime.From(until),
	})
	return n == 1, err
}

// EndEnrolment removes an enrolment; the table's trigger queues its withdrawal.
func (s *AccountLinkStore) EndEnrolment(ctx context.Context, userID, enrolmentID string) error {
	_, err := s.db.DB(ctx).Queries.DeleteAccountLinkEnrolment(ctx, db.DeleteAccountLinkEnrolmentParams{UserID: userID, EnrolmentID: enrolmentID})
	return err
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
		if _, err := q.DeleteAccountLinkEnrolment(ctx, db.DeleteAccountLinkEnrolmentParams{UserID: l.UserID, EnrolmentID: enrolmentID}); err != nil {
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
