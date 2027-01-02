package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/safeconv"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// LicenseState is the stored licence state of one context.
type LicenseState struct {
	Revision              int64
	Source                string
	Token                 string
	DocIssuedAt           *time.Time
	HighWaterAt           *time.Time
	ClockHighWaterAt      *time.Time
	LicenceKeyEnc         string
	LicenceKeyHint        string
	ActivationID          string
	ActivationTokenEnc    string
	NextRefreshAt         *time.Time
	LastRefreshAttemptAt  *time.Time
	LastRefreshOkAt       *time.Time
	LastRefreshError      string
	RefreshFailures       int
	RefreshBlockedReason  string
	ServerNotices         []byte
	EnvFileMtime          *time.Time
	TrialRequestID        string
	TrialRequestExpiresAt *time.Time
	TrialEmail            string
	UpdatedAt             *time.Time
	SupportTier           string
	UpdatedByUserID       string
}

// InstallIdentity is the immutable identity of one context's database.
type InstallIdentity struct {
	InstallID   string
	FirstSeenAt time.Time
}

// StoredDocument is a verified licence document to persist.
type StoredDocument struct {
	Source             string
	Token              string
	DocID              string
	LicenceID          string
	Kid                string
	IssuedAt           time.Time
	ExpiresAt          time.Time
	LicenceKeyEnc      string
	LicenceKeyHint     string
	ActivationID       string
	ActivationTokenEnc string
	NextRefreshAt      *time.Time
	ServerNotices      []byte
	SupportTier        string
	EnvFileMtime       *time.Time
	UpdatedByUserID    string
	VerifiedAt         time.Time
}

// RefreshFailure records an unsuccessful licence refresh.
type RefreshFailure struct {
	Error         string
	CountFailure  bool
	BlockedReason string
	NextRefreshAt time.Time
}

// LicenseUsage is the per-context usage reported with a licence.
type LicenseUsage struct {
	ActiveHosts30d int
	TotalHosts     int
	ActiveUsers    int
	ByPlatform     map[string]int
}

// ErrLicenseRevisionChanged means the stored state changed while a refresh was running.
var ErrLicenseRevisionChanged = errors.New("license state changed concurrently")

// LicenseStore reads and writes the per-context licence tables.
type LicenseStore struct {
	db database.DBProvider
}

// NewLicenseStore creates a licence store.
func NewLicenseStore(db database.DBProvider) *LicenseStore {
	return &LicenseStore{db: db}
}

func tsPtr(t pgtype.Timestamp) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

func strOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// InstallIdentity returns the context's install ID.
func (s *LicenseStore) InstallIdentity(ctx context.Context) (*InstallIdentity, error) {
	d := s.db.DB(ctx)
	row, err := d.Queries.GetInstallIdentity(ctx)
	if err != nil {
		return nil, err
	}
	if !row.InstallID.Valid {
		return nil, errors.New("install id is null")
	}
	return &InstallIdentity{InstallID: uuidString(row.InstallID.Bytes), FirstSeenAt: row.FirstSeenAt.Time.UTC()}, nil
}

// Database returns the database that holds this context's licence.
func (s *LicenseStore) Database(ctx context.Context) *database.DB { return s.db.DB(ctx) }

// ClusterIdentifier returns the Postgres cluster's system identifier, or "" when the role may not read it.
func (s *LicenseStore) ClusterIdentifier(ctx context.Context) string {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return ""
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var id string
	if err := tx.QueryRow(ctx, "SELECT system_identifier::text FROM pg_control_system()").Scan(&id); err != nil {
		return ""
	}
	return id
}

// EnsureInstallIdentity recreates a missing install identity row and reports whether it had to.
func (s *LicenseStore) EnsureInstallIdentity(ctx context.Context) (bool, error) {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	if err := q.LicenseSeatLock(ctx); err != nil {
		return false, err
	}
	n, err := q.InsertInstallIdentityIfMissing(ctx)
	if err != nil {
		return false, err
	}
	if err := q.EnsureLicenseStateRow(ctx); err != nil {
		return false, err
	}
	return n > 0, tx.Commit(ctx)
}

func uuidString(b [16]byte) string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// State returns the context's licence state.
func (s *LicenseStore) State(ctx context.Context) (*LicenseState, error) {
	d := s.db.DB(ctx)
	r, err := d.Queries.GetLicenseState(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := d.Queries.EnsureLicenseStateRow(ctx); err != nil {
			return nil, err
		}
		r, err = d.Queries.GetLicenseState(ctx)
	}
	if err != nil {
		return nil, err
	}
	return &LicenseState{
		Revision:              r.Revision,
		Source:                r.Source,
		Token:                 strOrEmpty(r.Token),
		DocIssuedAt:           tsPtr(r.DocIssuedAt),
		HighWaterAt:           tsPtr(r.HighWaterAt),
		ClockHighWaterAt:      tsPtr(r.ClockHighWaterAt),
		LicenceKeyEnc:         strOrEmpty(r.LicenceKeyEnc),
		LicenceKeyHint:        strOrEmpty(r.LicenceKeyHint),
		ActivationID:          strOrEmpty(r.ActivationID),
		ActivationTokenEnc:    strOrEmpty(r.ActivationTokenEnc),
		NextRefreshAt:         tsPtr(r.NextRefreshAt),
		LastRefreshAttemptAt:  tsPtr(r.LastRefreshAttemptAt),
		LastRefreshOkAt:       tsPtr(r.LastRefreshOkAt),
		LastRefreshError:      strOrEmpty(r.LastRefreshError),
		RefreshFailures:       int(r.RefreshFailures),
		RefreshBlockedReason:  strOrEmpty(r.RefreshBlockedReason),
		ServerNotices:         r.ServerNotices,
		EnvFileMtime:          tsPtr(r.EnvFileMtime),
		TrialRequestID:        strOrEmpty(r.TrialRequestID),
		TrialRequestExpiresAt: tsPtr(r.TrialRequestExpiresAt),
		TrialEmail:            strOrEmpty(r.TrialEmail),
		UpdatedAt:             tsPtr(r.UpdatedAt),
		SupportTier:           strOrEmpty(r.SupportTier),
		UpdatedByUserID:       strOrEmpty(r.UpdatedByUserID),
	}, nil
}

// Revision returns the current licence state revision.
func (s *LicenseStore) Revision(ctx context.Context) (int64, error) {
	d := s.db.DB(ctx)
	return d.Queries.GetLicenseRevision(ctx)
}

// StoreDocument replaces the current document and appends it to the history.
func (s *LicenseStore) StoreDocument(ctx context.Context, doc StoredDocument) error {
	return s.storeDocument(ctx, doc, nil)
}

// StoreDocumentAtRevision is StoreDocument only while license_state is still at expectedRevision; otherwise ErrLicenseRevisionChanged.
func (s *LicenseStore) StoreDocumentAtRevision(ctx context.Context, expectedRevision int64, doc StoredDocument) error {
	return s.storeDocument(ctx, doc, &expectedRevision)
}

func (s *LicenseStore) storeDocument(ctx context.Context, doc StoredDocument, expectedRevision *int64) error {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	if err := q.EnsureLicenseStateRow(ctx); err != nil {
		return err
	}
	var lastOK pgtype.Timestamp
	if doc.Source == "online" || doc.Source == "provisioned" {
		lastOK = pgtime.Now()
	}
	if _, err := q.StoreLicenseDocument(ctx, db.StoreLicenseDocumentParams{
		Source:             doc.Source,
		Token:              &doc.Token,
		DocIssuedAt:        pgtime.From(doc.IssuedAt),
		LicenceKeyEnc:      nilIfEmpty(doc.LicenceKeyEnc),
		LicenceKeyHint:     nilIfEmpty(doc.LicenceKeyHint),
		ActivationID:       nilIfEmpty(doc.ActivationID),
		ActivationTokenEnc: nilIfEmpty(doc.ActivationTokenEnc),
		NextRefreshAt:      pgtime.FromPtr(doc.NextRefreshAt),
		LastRefreshOkAt:    lastOK,
		ServerNotices:      doc.ServerNotices,
		SupportTier:        nilIfEmpty(doc.SupportTier),
		EnvFileMtime:       pgtime.FromPtr(doc.EnvFileMtime),
		UpdatedByUserID:    nilIfEmpty(doc.UpdatedByUserID),
		VerifiedAt:         pgtime.From(doc.VerifiedAt),
		ExpectedRevision:   expectedRevision,
	}); err != nil {
		if expectedRevision != nil && errors.Is(err, pgx.ErrNoRows) {
			return ErrLicenseRevisionChanged
		}
		return err
	}
	if err := insertDocument(ctx, q, doc); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func insertDocument(ctx context.Context, q *db.Queries, doc StoredDocument) error {
	if doc.DocID == "" {
		return nil
	}
	return q.InsertLicenseDocument(ctx, db.InsertLicenseDocumentParams{
		DocID:     doc.DocID,
		LicenceID: doc.LicenceID,
		Kid:       doc.Kid,
		Token:     doc.Token,
		Source:    doc.Source,
		IssuedAt:  pgtime.From(doc.IssuedAt),
		ExpiresAt: pgtime.From(doc.ExpiresAt),
	})
}

// StoreRefreshed writes a refreshed document only if the state is still at expectedRevision.
func (s *LicenseStore) StoreRefreshed(ctx context.Context, expectedRevision int64, doc StoredDocument) error {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	n, err := q.StoreRefreshedDocument(ctx, db.StoreRefreshedDocumentParams{
		Token:              &doc.Token,
		DocIssuedAt:        pgtime.From(doc.IssuedAt),
		ActivationID:       nilIfEmpty(doc.ActivationID),
		ActivationTokenEnc: nilIfEmpty(doc.ActivationTokenEnc),
		NextRefreshAt:      pgtime.FromPtr(doc.NextRefreshAt),
		ServerNotices:      doc.ServerNotices,
		SupportTier:        nilIfEmpty(doc.SupportTier),
		VerifiedAt:         pgtime.From(doc.VerifiedAt),
		ExpectedRevision:   expectedRevision,
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrLicenseRevisionChanged
	}
	if err := insertDocument(ctx, q, doc); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RecordRefreshFailure records a failed refresh if the state is still at expectedRevision.
func (s *LicenseStore) RecordRefreshFailure(ctx context.Context, expectedRevision int64, f RefreshFailure) error {
	d := s.db.DB(ctx)
	var next *time.Time
	if !f.NextRefreshAt.IsZero() {
		next = &f.NextRefreshAt
	}
	n, err := d.Queries.RecordRefreshFailure(ctx, db.RecordRefreshFailureParams{
		LastRefreshError:     &f.Error,
		CountFailure:         f.CountFailure,
		RefreshBlockedReason: nilIfEmpty(f.BlockedReason),
		NextRefreshAt:        pgtime.FromPtr(next),
		ExpectedRevision:     expectedRevision,
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrLicenseRevisionChanged
	}
	return nil
}

// Clear removes the current licence, keeping the install identity, high-water marks and history.
func (s *LicenseStore) Clear(ctx context.Context, userID string) error {
	d := s.db.DB(ctx)
	return d.Queries.ClearLicenseState(ctx, nilIfEmpty(userID))
}

// ClearAtRevision removes the current licence only while license_state is still at expectedRevision.
func (s *LicenseStore) ClearAtRevision(ctx context.Context, expectedRevision int64) error {
	n, err := s.db.DB(ctx).Queries.ClearLicenseStateAtRevision(ctx, expectedRevision)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrLicenseRevisionChanged
	}
	return nil
}

// SetPendingTrial records or clears a pending online trial request.
func (s *LicenseStore) SetPendingTrial(ctx context.Context, requestID string, expiresAt *time.Time, email string) error {
	d := s.db.DB(ctx)
	return d.Queries.SetPendingTrial(ctx, db.SetPendingTrialParams{
		TrialRequestID:        nilIfEmpty(requestID),
		TrialRequestExpiresAt: pgtime.FromPtr(expiresAt),
		TrialEmail:            nilIfEmpty(email),
	})
}

// AdvanceClockHighWater raises the observed wall-clock mark.
func (s *LicenseStore) AdvanceClockHighWater(ctx context.Context, observed time.Time) error {
	d := s.db.DB(ctx)
	return d.Queries.AdvanceClockHighWater(ctx, pgtime.From(observed))
}

// AdvanceDocumentHighWater raises the newest licence issue time seen.
func (s *LicenseStore) AdvanceDocumentHighWater(ctx context.Context, issued time.Time) error {
	d := s.db.DB(ctx)
	return d.Queries.AdvanceDocumentHighWater(ctx, pgtime.From(issued))
}

// Prune trims the document history and expired seat ledger rows.
func (s *LicenseStore) Prune(ctx context.Context) error {
	d := s.db.DB(ctx)
	if err := d.Queries.PruneLicenseDocuments(ctx); err != nil {
		return err
	}
	return d.Queries.PruneSeatLedger(ctx)
}

// MachineKey normalises a machine ID for the seat ledger; empty means not ledgered.
func MachineKey(machineID *string) string {
	if machineID == nil {
		return ""
	}
	k := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(sanitizeText(*machineID)), "-", ""))
	if k == "" || strings.HasPrefix(k, "pending") {
		return ""
	}
	return k
}

// TouchSeat records that a machine reported, at most once an hour per machine.
func (s *LicenseStore) TouchSeat(ctx context.Context, machineID *string, hostID string) error {
	key := MachineKey(machineID)
	if key == "" {
		return nil
	}
	d := s.db.DB(ctx)
	return d.Queries.TouchSeatLedger(ctx, db.TouchSeatLedgerParams{MachineKey: key, LastHostID: &hostID})
}

// Usage returns the context's seat count and usage breakdown.
func (s *LicenseStore) Usage(ctx context.Context) (*LicenseUsage, error) {
	d := s.db.DB(ctx)
	return usageFrom(ctx, d.Queries)
}

func usageFrom(ctx context.Context, q *db.Queries) (*LicenseUsage, error) {
	seats, err := q.CountLicenseSeats(ctx)
	if err != nil {
		return nil, err
	}
	total, err := q.CountAllHosts(ctx)
	if err != nil {
		return nil, err
	}
	users, err := q.CountActiveUsers(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.CountActiveHostsByPlatform(ctx)
	if err != nil {
		return nil, err
	}
	by := map[string]int{}
	for _, r := range rows {
		by[r.Platform] += int(r.Hosts)
	}
	return &LicenseUsage{ActiveHosts30d: int(seats), TotalHosts: int(total), ActiveUsers: int(users), ByPlatform: by}, nil
}

// SeatTx is the view of an open seat-locked transaction given to a SeatPolicy.
type SeatTx struct {
	q *db.Queries
}

// MacOrVulnHosts counts, once each, the live macOS hosts and the hosts holding a CVE scanning slot inside the transaction.
func (t SeatTx) MacOrVulnHosts(ctx context.Context) (int, error) {
	return t.MacOrVulnHostsExcept(ctx, "")
}

// MacOrVulnHostsExcept is MacOrVulnHosts without the host hostID.
func (t SeatTx) MacOrVulnHostsExcept(ctx context.Context, hostID string) (int, error) {
	n, err := t.q.CountMacOrVulnHosts(ctx, hostID)
	return int(n), err
}

func (t SeatTx) CVEHosts(ctx context.Context) (int, error) {
	n, err := t.q.CountCveHosts(ctx)
	return int(n), err
}

func (t SeatTx) VulnFeed(ctx context.Context) (status string, answered bool, err error) {
	st, err := t.q.GetVulnFeedState(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return st.Status, st.LastSuccessAt.Valid, err
}

// Seats counts seats inside the transaction.
func (t SeatTx) Seats(ctx context.Context) (int, error) {
	n, err := t.q.CountLicenseSeats(ctx)
	return int(n), err
}

// RecordSeat marks a host as holding a seat inside the transaction, so a parallel admission counts it.
func (t SeatTx) RecordSeat(ctx context.Context, hostID string, machineID *string) error {
	if machineID != nil {
		clean := sanitizeText(*machineID)
		machineID = &clean
		if MachineKey(machineID) == "" {
			machineID = nil
		}
	}
	return t.q.RecordHostSeat(ctx, db.RecordHostSeatParams{ID: hostID, MachineID: machineID})
}

// TotalHosts counts every host row inside the transaction.
func (t SeatTx) TotalHosts(ctx context.Context) (int, error) {
	n, err := t.q.CountAllHosts(ctx)
	return int(n), err
}

// HeldByDeletedMachine reports whether a deleted host with this machine ID still holds a seat.
func (t SeatTx) HeldByDeletedMachine(ctx context.Context, machineID *string) (bool, error) {
	key := MachineKey(machineID)
	if key == "" {
		return false, nil
	}
	return t.q.SeatHeldByDeletedMachine(ctx, key)
}

// PlatformCounts counts seat-holding live hosts per platform inside the transaction.
func (t SeatTx) PlatformCounts(ctx context.Context) (map[string]int, error) {
	rows, err := t.q.CountActiveHostsByPlatform(ctx)
	if err != nil {
		return nil, err
	}
	by := map[string]int{}
	for _, r := range rows {
		by[r.Platform] += int(r.Hosts)
	}
	return by, nil
}

// MarkExpectedPlatform records the platform a host was admitted under.
func (t SeatTx) MarkExpectedPlatform(ctx context.Context, hostID, platform string) error {
	return t.q.SetHostExpectedPlatform(ctx, db.SetHostExpectedPlatformParams{ID: hostID, ExpectedPlatform: &platform})
}

// SeatHost names a host whose read-only state changed.
type SeatHost struct {
	ID    string
	ApiID string
}

// OverLimitCounts is the working and read-only host count of one context.
type OverLimitCounts struct {
	Working            int
	ReadOnly           int
	EarliestReadOnlyAt *time.Time
}

func overLimitCounts(ctx context.Context, q *db.Queries) (OverLimitCounts, error) {
	r, err := q.OverLimitCounts(ctx)
	if err != nil {
		return OverLimitCounts{}, err
	}
	return OverLimitCounts{Working: int(r.Working), ReadOnly: int(r.ReadOnly), EarliestReadOnlyAt: tsPtr(r.EarliestReadOnlyAt)}, nil
}

func (t SeatTx) OverLimit(ctx context.Context) (OverLimitCounts, error) {
	return overLimitCounts(ctx, t.q)
}

func (t SeatTx) MarkNewestReadOnly(ctx context.Context, n int) ([]SeatHost, error) {
	rows, err := t.q.MarkNewestHostsReadOnly(ctx, safeconv.ClampToInt32(n))
	if err != nil {
		return nil, err
	}
	out := make([]SeatHost, len(rows))
	for i, r := range rows {
		out[i] = SeatHost{ID: r.ID, ApiID: r.ApiID}
	}
	return out, nil
}

func (t SeatTx) ReleaseOldestReadOnly(ctx context.Context, n int) ([]SeatHost, error) {
	rows, err := t.q.ReleaseOldestReadOnlyHosts(ctx, safeconv.ClampToInt32(n))
	if err != nil {
		return nil, err
	}
	out := make([]SeatHost, len(rows))
	for i, r := range rows {
		out[i] = SeatHost{ID: r.ID, ApiID: r.ApiID}
	}
	return out, nil
}

func (t SeatTx) ReleaseAllReadOnly(ctx context.Context) ([]SeatHost, error) {
	rows, err := t.q.ReleaseAllReadOnlyHosts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]SeatHost, len(rows))
	for i, r := range rows {
		out[i] = SeatHost{ID: r.ID, ApiID: r.ApiID}
	}
	return out, nil
}

func (s *LicenseStore) OverLimit(ctx context.Context) (OverLimitCounts, error) {
	return overLimitCounts(ctx, s.db.DB(ctx).Queries)
}

// MarkHostReadOnly makes one host read-only and reports whether its state changed.
func (s *LicenseStore) MarkHostReadOnly(ctx context.Context, hostID string) (bool, error) {
	n, err := s.db.DB(ctx).Queries.MarkHostReadOnly(ctx, hostID)
	return n > 0, err
}

// ReadOnlyHost is a host that has been read-only for at least the removal period.
type ReadOnlyHost struct {
	ID           string
	ApiID        string
	FriendlyName string
	Hostname     string
	CreatedAt    time.Time
	ReadOnlyAt   time.Time
}

// ReadOnlyFor lists hosts that have been read-only for at least days.
func (s *LicenseStore) ReadOnlyFor(ctx context.Context, days int) ([]ReadOnlyHost, error) {
	rows, err := s.db.DB(ctx).Queries.ListHostsReadOnlyFor(ctx, safeconv.ClampToInt32(days))
	if err != nil {
		return nil, err
	}
	out := make([]ReadOnlyHost, len(rows))
	for i, r := range rows {
		out[i] = ReadOnlyHost{ID: r.ID, ApiID: r.ApiID, FriendlyName: r.FriendlyName, Hostname: strOrEmpty(r.Hostname), CreatedAt: r.CreatedAt.Time.UTC(), ReadOnlyAt: r.ReadOnlyAt.Time.UTC()}
	}
	return out, nil
}

// DeleteReadOnlyFor deletes a host only while it is still read-only and has been for at least days. The caller asks for
// guests to be matched again.
func (s *LicenseStore) DeleteReadOnlyFor(ctx context.Context, hostID string, days int) (bool, error) {
	n, err := s.db.DB(ctx).Queries.DeleteHostReadOnlyFor(ctx, db.DeleteHostReadOnlyForParams{ID: hostID, Days: safeconv.ClampToInt32(days)})
	return n > 0, err
}

// Read runs fn against the context database without the seat lock.
func (s *LicenseStore) Read(ctx context.Context, fn func(SeatTx) error) error {
	d := s.db.DB(ctx)
	return fn(SeatTx{q: d.Queries})
}

// WithSeatLock runs fn inside a transaction holding the per-database seat lock.
func (s *LicenseStore) WithSeatLock(ctx context.Context, fn func(SeatTx) error) error {
	d := s.db.DB(ctx)
	return withSeatLock(ctx, d, func(q *db.Queries) error { return fn(SeatTx{q: q}) })
}

func withSeatLock(ctx context.Context, d *database.DB, fn func(*db.Queries) error) error {
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	if err := q.LicenseSeatLock(ctx); err != nil {
		return err
	}
	if err := fn(q); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ErrProvisionBusy means another provisioning call for this context holds the lock.
var ErrProvisionBusy = errors.New("licence provisioning already in progress")

// ErrProvisionPoolTooSmall means the context's pool cannot hold the lock and do the work at once.
var ErrProvisionPoolTooSmall = errors.New("licence provisioning needs a database pool of at least 2 connections")

// ProvisionLockTimeout bounds how long a provisioning call holds its lock and the connection for it.
const ProvisionLockTimeout = 45 * time.Second

// WithProvisionLock runs fn under this context's non-waiting provisioning advisory lock (ErrProvisionBusy when held),
// on a context detached from ctx's cancellation so a caller that goes away cannot cut a delivery short.
func (s *LicenseStore) WithProvisionLock(ctx context.Context, fn func(context.Context) error) error {
	lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ProvisionLockTimeout)
	defer cancel()
	d := s.db.DB(lctx)
	if n := d.MaxConns(); n > 0 && n < 2 {
		return ErrProvisionPoolTooSmall
	}
	tx, err := d.BeginApart(lctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(lctx)) }()
	locked, err := d.Queries.WithTx(tx).TryLicenseProvisionLock(lctx)
	if err != nil {
		return err
	}
	if !locked {
		return ErrProvisionBusy
	}
	if err := fn(lctx); err != nil {
		return err
	}
	_ = tx.Commit(context.WithoutCancel(lctx))
	return nil
}

// PoolUsage is the latest usage an external service reported for a pooled licence limit.
type PoolUsage struct {
	Key        string
	Included   *int
	Used       int
	ResetAt    *time.Time
	ReportedAt time.Time
}

// RecordPoolUsage stores the latest reported usage of a pooled limit.
func (s *LicenseStore) RecordPoolUsage(ctx context.Context, u PoolUsage) error {
	d := s.db.DB(ctx)
	var inc *int32
	if u.Included != nil {
		v := safeconv.ClampToInt32(*u.Included)
		inc = &v
	}
	return d.Queries.UpsertPoolUsage(ctx, db.UpsertPoolUsageParams{
		LimitKey: u.Key,
		Included: inc,
		Used:     safeconv.ClampToInt32(u.Used),
		ResetAt:  pgtime.FromPtr(u.ResetAt),
	})
}

// PoolUsage returns the latest reported usage of every pooled limit, keyed by limit.
func (s *LicenseStore) PoolUsage(ctx context.Context) (map[string]PoolUsage, error) {
	d := s.db.DB(ctx)
	rows, err := d.Queries.ListPoolUsage(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]PoolUsage, len(rows))
	for _, r := range rows {
		u := PoolUsage{Key: r.LimitKey, Used: int(r.Used), ResetAt: tsPtr(r.ResetAt), ReportedAt: r.ReportedAt.Time.UTC()}
		if r.Included != nil {
			v := int(*r.Included)
			u.Included = &v
		}
		out[r.LimitKey] = u
	}
	return out, nil
}
