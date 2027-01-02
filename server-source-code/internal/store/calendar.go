package store

import (
	"context"
	"errors"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	CalendarDetailMinimal = "minimal"
	CalendarDetailFull    = "full"
)

var ErrCalendarFeedLimit = errors.New("calendar feed limit reached")

var ErrCalendarAccessRevoked = errors.New("calendar access revoked")

func ValidCalendarDetail(v string) bool {
	return v == CalendarDetailMinimal || v == CalendarDetailFull
}

func calendarMaxDetailOrDefault(v string) string {
	if ValidCalendarDetail(v) {
		return v
	}
	return CalendarDetailMinimal
}

type CalendarFeed struct {
	ID            string
	UserID        string
	Username      string
	OwnerRole     string
	Name          string
	Filter        []byte
	DetailLevel   string
	CreatedAt     time.Time
	UpdatedAt     time.Time
	LastFetchedAt *time.Time
	FetchCount    int64
	LastUserAgent *string
}

type CalendarFeedAuth struct {
	ID          string
	UserID      string
	Name        string
	SecretHash  []byte
	Filter      []byte
	DetailLevel string
}

type CalendarRange struct {
	From, To  time.Time
	Now       time.Time
	PolicyIDs []string
	GroupIDs  []string
	MaxRows   int32
}

type CalendarStore struct {
	db database.DBProvider
}

func NewCalendarStore(db database.DBProvider) *CalendarStore {
	return &CalendarStore{db: db}
}

func (s *CalendarStore) q(ctx context.Context) *db.Queries {
	return s.db.DB(ctx).Queries
}

func feedFromRow(id, userID, username, name string, filter []byte, detail string, created, updated, fetched pgtype.Timestamp, count int64, ua *string) CalendarFeed {
	f := CalendarFeed{ID: id, UserID: userID, Username: username, Name: name, Filter: filter, DetailLevel: detail,
		CreatedAt: created.Time.UTC(), UpdatedAt: updated.Time.UTC(), FetchCount: count, LastUserAgent: ua}
	if fetched.Valid {
		t := fetched.Time.UTC()
		f.LastFetchedAt = &t
	}
	return f
}

func (s *CalendarStore) withFeedAccess(ctx context.Context, userID, sessionID string, fn func(*db.Queries) error) error {
	if sessionID == "" {
		return ErrCalendarAccessRevoked
	}
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	if err := q.LockCalendarFeedsForUser(ctx, userID); err != nil {
		return err
	}
	if _, err := q.LockCalendarFeedAccess(ctx, userID); errors.Is(err, pgx.ErrNoRows) {
		return ErrCalendarAccessRevoked
	} else if err != nil {
		return err
	}
	if _, err := q.LockCalendarFeedSession(ctx, db.LockCalendarFeedSessionParams{SessionID: sessionID, UserID: userID}); errors.Is(err, pgx.ErrNoRows) {
		return ErrCalendarAccessRevoked
	} else if err != nil {
		return err
	}
	if err := fn(q); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *CalendarStore) CreateFeed(ctx context.Context, id, userID, sessionID, name string, secretHash, filter []byte, detail string, maxFeeds int32) (*CalendarFeed, error) {
	var f CalendarFeed
	err := s.withFeedAccess(ctx, userID, sessionID, func(q *db.Queries) error {
		row, err := q.CreateCalendarFeed(ctx, db.CreateCalendarFeedParams{ID: id, UserID: userID, Name: name, SecretHash: secretHash,
			Filter: filter, DetailLevel: detail, MaxFeeds: maxFeeds})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrCalendarFeedLimit
		}
		if err != nil {
			return err
		}
		f = feedFromRow(row.ID, row.UserID, "", row.Name, row.Filter, row.DetailLevel, row.CreatedAt, row.UpdatedAt, row.LastFetchedAt, row.FetchCount, row.LastUserAgent)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &f, nil
}

func (s *CalendarStore) ListFeeds(ctx context.Context, userID string) ([]CalendarFeed, error) {
	rows, err := s.q(ctx).ListCalendarFeedsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]CalendarFeed, 0, len(rows))
	for _, r := range rows {
		out = append(out, feedFromRow(r.ID, r.UserID, "", r.Name, r.Filter, r.DetailLevel, r.CreatedAt, r.UpdatedAt, r.LastFetchedAt, r.FetchCount, r.LastUserAgent))
	}
	return out, nil
}

func (s *CalendarStore) ListAllFeeds(ctx context.Context) ([]CalendarFeed, error) {
	rows, err := s.q(ctx).ListAllCalendarFeeds(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]CalendarFeed, 0, len(rows))
	for _, r := range rows {
		f := feedFromRow(r.ID, r.UserID, r.Username, r.Name, r.Filter, r.DetailLevel, r.CreatedAt, r.UpdatedAt, r.LastFetchedAt, r.FetchCount, r.LastUserAgent)
		f.OwnerRole = r.Role
		out = append(out, f)
	}
	return out, nil
}

func (s *CalendarStore) GetOwnedFeed(ctx context.Context, id, userID string) (*CalendarFeed, error) {
	r, err := s.q(ctx).GetCalendarFeedOwned(ctx, db.GetCalendarFeedOwnedParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	f := feedFromRow(r.ID, r.UserID, "", r.Name, r.Filter, r.DetailLevel, r.CreatedAt, r.UpdatedAt, r.LastFetchedAt, r.FetchCount, r.LastUserAgent)
	return &f, nil
}

func (s *CalendarStore) GetFeedForAuth(ctx context.Context, id string) (*CalendarFeedAuth, error) {
	r, err := s.q(ctx).GetCalendarFeedForAuth(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &CalendarFeedAuth{ID: r.ID, UserID: r.UserID, Name: r.Name, SecretHash: r.SecretHash, Filter: r.Filter, DetailLevel: r.DetailLevel}, nil
}

func (s *CalendarStore) UpdateFeed(ctx context.Context, id, userID, sessionID, name string, filter []byte, detail string) (*CalendarFeed, error) {
	var f *CalendarFeed
	err := s.withFeedAccess(ctx, userID, sessionID, func(q *db.Queries) error {
		r, err := q.UpdateCalendarFeed(ctx, db.UpdateCalendarFeedParams{ID: id, UserID: userID, Name: name, Filter: filter, DetailLevel: detail})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		row := feedFromRow(r.ID, r.UserID, "", r.Name, r.Filter, r.DetailLevel, r.CreatedAt, r.UpdatedAt, r.LastFetchedAt, r.FetchCount, r.LastUserAgent)
		f = &row
		return nil
	})
	return f, err
}

func (s *CalendarStore) RegenerateSecret(ctx context.Context, id, userID, sessionID string, secretHash []byte) (bool, error) {
	var found bool
	err := s.withFeedAccess(ctx, userID, sessionID, func(q *db.Queries) error {
		n, err := q.RegenerateCalendarFeedSecret(ctx, db.RegenerateCalendarFeedSecretParams{SecretHash: secretHash, ID: id, UserID: userID})
		found = n > 0
		return err
	})
	return found, err
}

func (s *CalendarStore) DeleteOwnedFeed(ctx context.Context, id, userID string) (bool, error) {
	n, err := s.q(ctx).DeleteCalendarFeedOwned(ctx, db.DeleteCalendarFeedOwnedParams{ID: id, UserID: userID})
	return n > 0, err
}

// DeleteAnyFeed deletes a feed if allow agrees; allow reads permissions through the transaction that locked the role.
func (s *CalendarStore) DeleteAnyFeed(ctx context.Context, id string, allow func(perms *PermissionsStore, ownerRole string) bool) (owner string, refused bool, err error) {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	row, err := q.LockCalendarFeedOwner(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if _, err := q.LockCalendarFeedOwnerRole(ctx, row.Role); err != nil {
		return "", false, err
	}
	if !allow(PermissionsStoreOn(q), row.Role) {
		return row.UserID, true, nil
	}
	n, err := q.DeleteCalendarFeedOwned(ctx, db.DeleteCalendarFeedOwnedParams{ID: id, UserID: row.UserID})
	if err != nil || n == 0 {
		return "", false, err
	}
	return row.UserID, false, tx.Commit(ctx)
}

func (s *CalendarStore) TouchFeed(ctx context.Context, id string, userAgent *string) error {
	return s.q(ctx).TouchCalendarFeed(ctx, db.TouchCalendarFeedParams{ID: id, UserAgent: userAgent})
}

func (r CalendarRange) nowAt() pgtype.Timestamp {
	if r.Now.IsZero() {
		return pgtime.From(time.Now())
	}
	return pgtime.From(r.Now)
}

func (r CalendarRange) lookback() pgtype.Timestamp {
	return pgtime.From(r.From.Add(-100 * 24 * time.Hour))
}

func (s *CalendarStore) PatchRunGroups(ctx context.Context, r CalendarRange) ([]db.CalendarPatchRunGroupsRow, error) {
	return s.q(ctx).CalendarPatchRunGroups(ctx, db.CalendarPatchRunGroupsParams{MaxRows: r.MaxRows, LookbackAt: r.lookback(),
		FromAt: pgtime.From(r.From), ToAt: pgtime.From(r.To), NowAt: r.nowAt(), PolicyIds: r.PolicyIDs, GroupIds: r.GroupIDs})
}

func (s *CalendarStore) ApprovalDeadlineGroups(ctx context.Context, r CalendarRange) ([]db.CalendarApprovalDeadlineGroupsRow, error) {
	return s.q(ctx).CalendarApprovalDeadlineGroups(ctx, db.CalendarApprovalDeadlineGroupsParams{MaxRows: r.MaxRows,
		FromAt: pgtime.From(r.From), ToAt: pgtime.From(r.To), NowAt: r.nowAt(), PolicyIds: r.PolicyIDs, GroupIds: r.GroupIDs})
}

func (s *CalendarStore) RebootGroups(ctx context.Context, r CalendarRange) ([]db.CalendarRebootGroupsRow, error) {
	return s.q(ctx).CalendarRebootGroups(ctx, db.CalendarRebootGroupsParams{MaxRows: r.MaxRows, LookbackAt: r.lookback(),
		FromAt: pgtime.From(r.From), ToAt: pgtime.From(r.To), NowAt: r.nowAt(), PolicyIds: r.PolicyIDs, GroupIds: r.GroupIDs})
}

func (s *CalendarStore) RolloutRings(ctx context.Context, r CalendarRange) ([]db.CalendarRolloutRingsRow, error) {
	return s.q(ctx).CalendarRolloutRings(ctx, db.CalendarRolloutRingsParams{MaxRows: r.MaxRows,
		FromAt: pgtime.From(r.From), ToAt: pgtime.From(r.To), NowAt: r.nowAt(), PolicyIds: r.PolicyIDs, GroupIds: r.GroupIDs})
}

func (s *CalendarStore) ScheduledReports(ctx context.Context, r CalendarRange) ([]db.CalendarScheduledReportsRow, error) {
	return s.q(ctx).CalendarScheduledReports(ctx, db.CalendarScheduledReportsParams{MaxRows: r.MaxRows,
		FromAt: pgtime.From(r.From), ToAt: pgtime.From(r.To)})
}

func (s *CalendarStore) JobHistoryGroups(ctx context.Context, r CalendarRange) ([]db.CalendarJobHistoryGroupsRow, error) {
	return s.q(ctx).CalendarJobHistoryGroups(ctx, db.CalendarJobHistoryGroupsParams{MaxRows: r.MaxRows,
		FromAt: pgtime.From(r.From), ToAt: pgtime.From(r.To), NowAt: r.nowAt(), GroupIds: r.GroupIDs})
}

func (s *CalendarStore) Alerts(ctx context.Context, r CalendarRange) ([]db.CalendarAlertsRow, error) {
	return s.q(ctx).CalendarAlerts(ctx, db.CalendarAlertsParams{MaxRows: r.MaxRows, FromAt: pgtime.From(r.From), ToAt: pgtime.From(r.To), NowAt: r.nowAt()})
}

func (s *CalendarStore) ScheduleLayers(ctx context.Context) ([]db.ListPolicyScheduleLayersRow, error) {
	return s.q(ctx).ListPolicyScheduleLayers(ctx, nil)
}

func (s *CalendarStore) DefaultPolicySettings(ctx context.Context) (*db.GetDefaultPolicySettingsRow, error) {
	row, err := s.q(ctx).GetDefaultPolicySettings(ctx)
	return nilIfNoRows(&row, err)
}

func (s *CalendarStore) HostGroupMemberships(ctx context.Context) (map[string][]string, error) {
	rows, err := s.q(ctx).CalendarHostGroupMemberships(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]string, len(rows))
	for _, r := range rows {
		out[r.HostID] = append(out[r.HostID], r.HostGroupID)
	}
	return out, nil
}

func (s *CalendarStore) HostNames(ctx context.Context, ids []string) (map[string]string, error) {
	out := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.q(ctx).CalendarHostNames(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.ID] = r.Name
	}
	return out, nil
}

func (s *CalendarStore) CountFeedsForRole(ctx context.Context, role string) (feeds, users int32, err error) {
	r, err := s.q(ctx).CountCalendarFeedsForRole(ctx, role)
	return r.Feeds, r.Users, err
}

func (s *CalendarStore) CountFeedsForUser(ctx context.Context, userID string) (int32, error) {
	return s.q(ctx).CountCalendarFeedsForUser(ctx, userID)
}
