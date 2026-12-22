package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/jackc/pgx/v5"
)

const (
	AccountLinkNone      = "none"
	AccountLinkActive    = "active"
	AccountLinkReconnect = "reconnect"
	AccountLinkCopied    = "copied"
	AccountLinkLinked    = "linked"
)

var (
	// ErrAccountLinkChanged means the stored server link moved on while a registration was running.
	ErrAccountLinkChanged = errors.New("account link changed concurrently")
	// ErrAccountLinkSession means the session ended, or the account may not use it yet; nothing was saved.
	ErrAccountLinkSession = errors.New("session ended while linking")
	// ErrAccountLinkUserChanged means the account is no longer the one the exchange started with; nothing was saved.
	ErrAccountLinkUserChanged = errors.New("account changed while linking")
)

// AccountLinkServer is one context's server link. The zero revision means no row.
type AccountLinkServer struct {
	Revision        int64
	Status          string
	ClientID        string
	ClientSecretEnc string
	PortalOrigin    string
	Company         string
	ClusterID       string
}

type AccountLinkRegistration struct {
	ClientID        string
	ClientSecretEnc string
	PortalOrigin    string
	ReturnOrigin    string
	Company         string
	ClusterID       string
	ProofDueAt      *time.Time
}

type AccountLinkTokens struct {
	Scopes           []string
	AccessTokenEnc   string
	AccessExpiresAt  time.Time
	RefreshTokenEnc  string
	RefreshExpiresAt time.Time
}

type AccountLinkUser struct {
	UserID       string
	ClientID     string
	GrantID      string
	Status       string
	ContactEmail string
	// ContactSubject is empty for links from before browsers were remembered.
	ContactSubject string
	BrowserKey     string
	AccountLinkTokens
}

// AccountLinkExpect is the account state an exchange started with.
type AccountLinkExpect struct {
	SessionID     string
	Email         string
	PortalSubject *string
}

type AccountLinkRevocation struct {
	ID       int64
	ClientID string
	UserID   string
	TokenEnc string
	// EnrolmentID is set for an enrolment to withdraw, instead of TokenEnc.
	EnrolmentID string
	Attempts    int
	CreatedAt   time.Time
}

type AccountLinkStore struct {
	db database.DBProvider
}

func NewAccountLinkStore(db database.DBProvider) *AccountLinkStore {
	return &AccountLinkStore{db: db}
}

func (s *AccountLinkStore) tx(ctx context.Context, fn func(*db.Queries) error) error {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(d.Queries.WithTx(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *AccountLinkStore) Server(ctx context.Context) (*AccountLinkServer, error) {
	r, err := s.db.DB(ctx).Queries.GetAccountLinkServer(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return &AccountLinkServer{Status: AccountLinkNone}, nil
	}
	if err != nil {
		return nil, err
	}
	return &AccountLinkServer{
		Revision: r.Revision, Status: r.Status, ClientID: strOrEmpty(r.ClientID), ClientSecretEnc: strOrEmpty(r.ClientSecretEnc),
		PortalOrigin: strOrEmpty(r.PortalOrigin), Company: strOrEmpty(r.Company), ClusterID: strOrEmpty(r.ClusterID),
	}, nil
}

// SaveRegistration stores a new credential while the link is still at expectedRevision. Links and queued revocations of any
// other client have already ended, and so have all of them when the portal is another one. Enrolments outlive the client that made them.
func (s *AccountLinkStore) SaveRegistration(ctx context.Context, expectedRevision int64, reg AccountLinkRegistration, audit AuditEntry) error {
	now := pgtime.Now()
	return s.tx(ctx, func(q *db.Queries) error {
		keep := reg.ClientID
		prev, err := q.GetAccountLinkServer(ctx)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil && strOrEmpty(prev.PortalOrigin) != reg.PortalOrigin {
			keep = ""
		}
		n, err := q.SaveAccountLinkRegistration(ctx, db.SaveAccountLinkRegistrationParams{
			ClientID: reg.ClientID, ClientSecretEnc: reg.ClientSecretEnc, PortalOrigin: reg.PortalOrigin, ReturnOrigin: reg.ReturnOrigin,
			Company: nilIfEmpty(reg.Company), ClusterID: nilIfEmpty(reg.ClusterID), ProofDueAt: pgtime.FromPtr(reg.ProofDueAt),
			Now: now, ExpectedRevision: expectedRevision,
		})
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrAccountLinkChanged
		}
		if err := q.SetAccountLinkUsersReconnectExcept(ctx, db.SetAccountLinkUsersReconnectExceptParams{ClientID: keep, Now: now}); err != nil {
			return err
		}
		if keep == "" {
			if err := q.DeleteAllAccountLinkEnrolments(ctx); err != nil {
				return err
			}
		}
		if err := q.DeleteAccountLinkOutboxExcept(ctx, keep); err != nil {
			return err
		}
		return insertAuditLog(ctx, q, audit)
	})
}

func (s *AccountLinkStore) RecordServerOK(ctx context.Context, clientID, company string, proofDueAt *time.Time) error {
	return s.db.DB(ctx).Queries.RecordAccountLinkServerOK(ctx, db.RecordAccountLinkServerOKParams{
		ProofDueAt: pgtime.FromPtr(proofDueAt), Company: nilIfEmpty(company), Now: pgtime.Now(), ClientID: clientID,
	})
}

func (s *AccountLinkStore) RecordServerError(ctx context.Context, code string) error {
	return s.db.DB(ctx).Queries.RecordAccountLinkServerError(ctx, db.RecordAccountLinkServerErrorParams{LastError: code, Now: pgtime.Now()})
}

// SetServerReconnect drops clientID's credential.
func (s *AccountLinkStore) SetServerReconnect(ctx context.Context, clientID, code string, audit AuditEntry) error {
	return s.tx(ctx, func(q *db.Queries) error {
		n, err := q.SetAccountLinkServerReconnect(ctx, db.SetAccountLinkServerReconnectParams{LastError: code, Now: pgtime.Now(), ClientID: clientID})
		if err != nil || n == 0 {
			return err
		}
		return insertAuditLog(ctx, q, audit)
	})
}

// CheckCluster compares the stored cluster identifier with current, which must not be empty. A difference proves a copy, unless this
// context never registered: the copied credential, links and queued revocations are deleted unsent.
func (s *AccountLinkStore) CheckCluster(ctx context.Context, current string, audit AuditEntry) (copied bool, err error) {
	srv, err := s.Server(ctx)
	if err != nil {
		return false, err
	}
	switch {
	case srv.Status == AccountLinkCopied:
		return true, nil
	case current == "" || srv.ClusterID == current:
		return false, nil
	case srv.ClusterID == "" || srv.ClientID == "":
		return false, s.db.DB(ctx).Queries.SetAccountLinkCluster(ctx, current)
	}
	err = s.tx(ctx, func(q *db.Queries) error {
		n, err := q.SetAccountLinkServerCopied(ctx, db.SetAccountLinkServerCopiedParams{Now: pgtime.Now(), ClusterID: current})
		if err != nil || n == 0 {
			return err
		}
		if err := q.DeleteAllAccountLinkUsers(ctx); err != nil {
			return err
		}
		if err := q.DeleteAllAccountLinkEnrolments(ctx); err != nil {
			return err
		}
		if err := q.DeleteAllAccountLinkOutbox(ctx); err != nil {
			return err
		}
		return insertAuditLog(ctx, q, audit)
	})
	return err == nil, err
}

// MoveCluster accepts current as the cluster of a database that was on from. The old credential, links and queued revocations are deleted unsent.
func (s *AccountLinkStore) MoveCluster(ctx context.Context, from, current string, audit AuditEntry) (moved bool, err error) {
	err = s.tx(ctx, func(q *db.Queries) error {
		n, err := q.MoveAccountLinkCluster(ctx, db.MoveAccountLinkClusterParams{ClusterID: current, FromClusterID: from, Now: pgtime.Now()})
		if err != nil || n == 0 {
			return err
		}
		if err := q.DeleteAllAccountLinkUsers(ctx); err != nil {
			return err
		}
		if err := q.DeleteAllAccountLinkEnrolments(ctx); err != nil {
			return err
		}
		if err := q.DeleteAllAccountLinkOutbox(ctx); err != nil {
			return err
		}
		moved = true
		return insertAuditLog(ctx, q, audit)
	})
	return moved && err == nil, err
}

func (s *AccountLinkStore) Link(ctx context.Context, userID string) (*AccountLinkUser, error) {
	r, err := s.db.DB(ctx).Queries.GetAccountLinkUser(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &AccountLinkUser{
		UserID: r.UserID, ClientID: r.ClientID, GrantID: r.GrantID, Status: r.Status, ContactEmail: r.ContactEmail,
		ContactSubject: strOrEmpty(r.ContactSubject), BrowserKey: r.BrowserKey,
		AccountLinkTokens: AccountLinkTokens{
			Scopes: strings.Fields(r.Scopes), AccessTokenEnc: strOrEmpty(r.AccessTokenEnc), AccessExpiresAt: r.AccessExpiresAt.Time,
			RefreshTokenEnc: strOrEmpty(r.RefreshTokenEnc), RefreshExpiresAt: r.RefreshExpiresAt.Time,
		},
	}, nil
}

// SaveLink stores a new person link if the session is still live and the account is still the one the exchange started
// with, both read under the user lock that every reset, deactivation and edit takes. It returns the browser key now stored: the
// one the link had when the same portal contact comes back, else l.BrowserKey.
func (s *AccountLinkStore) SaveLink(ctx context.Context, l AccountLinkUser, expect AccountLinkExpect, audit AuditEntry) (browserKey string, err error) {
	err = s.tx(ctx, func(q *db.Queries) error {
		if browserKey, err = saveLinkTx(ctx, q, l, expect, "assertion"); err != nil {
			return err
		}
		return insertAuditLog(ctx, q, audit)
	})
	if err != nil {
		return "", err
	}
	return browserKey, nil
}

func lockLinking(ctx context.Context, q *db.Queries, userID string, expect AccountLinkExpect) (email string, err error) {
	if err := q.LockUserForRevocation(ctx, userID); err != nil {
		return "", err
	}
	u, err := q.LockAccountLinkSession(ctx, db.LockAccountLinkSessionParams{SessionID: expect.SessionID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrAccountLinkSession
	}
	if err != nil {
		return "", err
	}
	if u.TfaEnrolmentPending || u.PasswordChangePending {
		return "", ErrAccountLinkSession
	}
	if u.Email != expect.Email || !sameStringPtr(u.PortalSubject, expect.PortalSubject) {
		return "", ErrAccountLinkUserChanged
	}
	return u.Email, nil
}

func saveLinkTx(ctx context.Context, q *db.Queries, l AccountLinkUser, expect AccountLinkExpect, origin string) (string, error) {
	email, err := lockLinking(ctx, q, l.UserID, expect)
	if err != nil {
		return "", err
	}
	if _, err := q.LockAccountLinkServerClient(ctx, l.ClientID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrAccountLinkChanged
		}
		return "", err
	}
	return q.SaveAccountLinkUser(ctx, db.SaveAccountLinkUserParams{
		UserID: l.UserID, ClientID: l.ClientID, GrantID: l.GrantID, Origin: origin, ContactEmail: l.ContactEmail, LinkedUserEmail: email,
		Scopes: strings.Join(l.Scopes, " "), AccessTokenEnc: l.AccessTokenEnc, AccessExpiresAt: pgtime.From(l.AccessExpiresAt),
		RefreshTokenEnc: l.RefreshTokenEnc, RefreshExpiresAt: pgtime.From(l.RefreshExpiresAt), Now: pgtime.Now(),
		BrowserKey: l.BrowserKey, ContactSubject: l.ContactSubject,
	})
}

func sameStringPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// SaveRefresh stores a refreshed pair only if the stored refresh token is still sentRefreshEnc.
func (s *AccountLinkStore) SaveRefresh(ctx context.Context, userID, grantID, sentRefreshEnc string, t AccountLinkTokens) (bool, error) {
	n, err := s.db.DB(ctx).Queries.SaveAccountLinkRefresh(ctx, db.SaveAccountLinkRefreshParams{
		Scopes: strings.Join(t.Scopes, " "), AccessTokenEnc: t.AccessTokenEnc, AccessExpiresAt: pgtime.From(t.AccessExpiresAt),
		RefreshTokenEnc: t.RefreshTokenEnc, RefreshExpiresAt: pgtime.From(t.RefreshExpiresAt), Now: pgtime.Now(),
		UserID: userID, GrantID: grantID, SentRefreshTokenEnc: sentRefreshEnc,
	})
	return n == 1, err
}

// SetScopes replaces the scopes of one grant while they are still held.
func (s *AccountLinkStore) SetScopes(ctx context.Context, userID, grantID string, held, scopes []string) error {
	return s.db.DB(ctx).Queries.SetAccountLinkUserScopes(ctx, db.SetAccountLinkUserScopesParams{
		UserID: userID, GrantID: grantID, HeldScopes: strings.Join(held, " "), Scopes: strings.Join(scopes, " "), Now: pgtime.Now(),
	})
}

// SetLinkReconnect drops the tokens of one grant and writes audit when it was still linked.
func (s *AccountLinkStore) SetLinkReconnect(ctx context.Context, userID, grantID string, audit AuditEntry) error {
	return s.tx(ctx, func(q *db.Queries) error {
		n, err := q.SetAccountLinkUserReconnect(ctx, db.SetAccountLinkUserReconnectParams{UserID: userID, GrantID: grantID, Now: pgtime.Now()})
		if err != nil || n == 0 {
			return err
		}
		return insertAuditLog(ctx, q, audit)
	})
}

// DeleteLink ends a person link; the grant is queued for revocation by the table's trigger.
func (s *AccountLinkStore) DeleteLink(ctx context.Context, userID string) error {
	return s.db.DB(ctx).Queries.DeleteAccountLinkUser(ctx, userID)
}

// QueueRevocation adds a grant to the outbox.
func (s *AccountLinkStore) QueueRevocation(ctx context.Context, clientID, userID, tokenEnc string) error {
	return s.db.DB(ctx).Queries.AddAccountLinkOutboxGrant(ctx, db.AddAccountLinkOutboxGrantParams{ClientID: clientID, UserID: userID, TokenEnc: tokenEnc})
}

func (s *AccountLinkStore) DueRevocations(ctx context.Context, limit int32) ([]AccountLinkRevocation, error) {
	rows, err := s.db.DB(ctx).Queries.ListAccountLinkOutboxDue(ctx, db.ListAccountLinkOutboxDueParams{Now: pgtime.Now(), MaxRows: limit})
	if err != nil {
		return nil, err
	}
	out := make([]AccountLinkRevocation, len(rows))
	for i, r := range rows {
		out[i] = AccountLinkRevocation{ID: r.ID, ClientID: r.ClientID, UserID: strOrEmpty(r.UserID), TokenEnc: strOrEmpty(r.TokenEnc), EnrolmentID: strOrEmpty(r.EnrolmentID), Attempts: int(r.Attempts), CreatedAt: r.CreatedAt.Time}
	}
	return out, nil
}

func (s *AccountLinkStore) RetryRevocation(ctx context.Context, id int64, next time.Time) error {
	return s.db.DB(ctx).Queries.RetryAccountLinkOutbox(ctx, db.RetryAccountLinkOutboxParams{NextAttemptAt: pgtime.From(next), ID: id})
}

func (s *AccountLinkStore) DropRevocation(ctx context.Context, id int64) error {
	return s.db.DB(ctx).Queries.DeleteAccountLinkOutbox(ctx, id)
}

// Purge ends links whose refresh token has expired or whose role lost every permission that uses one, ends enrolments that are over,
// and drops outbox rows created before outboxBefore.
func (s *AccountLinkStore) Purge(ctx context.Context, outboxBefore time.Time) error {
	q := s.db.DB(ctx).Queries
	if err := q.ExpireAccountLinkUsers(ctx, pgtime.Now()); err != nil {
		return err
	}
	if err := q.DeleteAccountLinkUsersWithoutPermission(ctx); err != nil {
		return err
	}
	now := time.Now()
	codesBefore := pgtime.From(now.Add(-EnrolmentOpenFor))
	if err := q.RestoreAccountLinkEarlierWaits(ctx, db.RestoreAccountLinkEarlierWaitsParams{CodesBefore: codesBefore, Now: pgtime.From(now)}); err != nil {
		return err
	}
	if err := q.DeleteEndedAccountLinkEnrolments(ctx, db.DeleteEndedAccountLinkEnrolmentsParams{CodesBefore: codesBefore, Now: pgtime.From(now)}); err != nil {
		return err
	}
	return q.DeleteAccountLinkOutboxBefore(ctx, pgtime.From(outboxBefore))
}
