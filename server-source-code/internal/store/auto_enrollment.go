package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
)

type AutoEnrollmentStore struct {
	db database.DBProvider
}

func NewAutoEnrollmentStore(db database.DBProvider) *AutoEnrollmentStore {
	return &AutoEnrollmentStore{db: db}
}

func (s *AutoEnrollmentStore) List(ctx context.Context) ([]db.ListAutoEnrollmentTokensRow, error) {
	d := s.db.DB(ctx)
	return d.Queries.ListAutoEnrollmentTokens(ctx)
}

func (s *AutoEnrollmentStore) GetByID(ctx context.Context, id string) (db.GetAutoEnrollmentTokenByIDRow, error) {
	d := s.db.DB(ctx)
	return d.Queries.GetAutoEnrollmentTokenByID(ctx, id)
}

func (s *AutoEnrollmentStore) GetRaw(ctx context.Context, id string) (db.AutoEnrollmentToken, error) {
	d := s.db.DB(ctx)
	return d.Queries.GetAutoEnrollmentTokenRaw(ctx, id)
}

func (s *AutoEnrollmentStore) GetByKey(ctx context.Context, tokenKey string) (db.AutoEnrollmentToken, error) {
	d := s.db.DB(ctx)
	return d.Queries.GetAutoEnrollmentTokenByKey(ctx, tokenKey)
}

func (s *AutoEnrollmentStore) UpdateLastUsedAt(ctx context.Context, id string) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateAutoEnrollmentTokenLastUsedAt(ctx, id)
}

// DailyLimitReached is a cheap early answer; HostsStore.CreateWithGroups is what enforces the limit.
func (s *AutoEnrollmentStore) DailyLimitReached(ctx context.Context, id string) (bool, error) {
	d := s.db.DB(ctx)
	return d.Queries.AutoEnrollmentDailyLimitReached(ctx, id)
}

func (s *AutoEnrollmentStore) Create(ctx context.Context, arg db.CreateAutoEnrollmentTokenParams, checks ...func(q *db.Queries) error) error {
	return EnrolmentTokens.Write(ctx, s.db.DB(ctx), arg.ID, func(q *db.Queries) error {
		for _, check := range checks {
			if err := q.LockPolicyWrites(ctx); err != nil {
				return err
			}
			if err := check(q); err != nil {
				return err
			}
		}
		return tokenOwnerError(q.CreateAutoEnrollmentToken(ctx, arg))
	})
}

// TokenEditCheck refuses an edit by returning an error. It runs in the edit's transaction, under the policy lock.
type TokenEditCheck func(q *db.Queries, before, after db.AutoEnrollmentToken) error

// Edit applies change to the locked token and saves it, unless change returns an error. change must not use another connection:
// that could exhaust the pool while others wait for the row.
func (s *AutoEnrollmentStore) Edit(ctx context.Context, id string, change func(t *db.AutoEnrollmentToken) error, checks ...TokenEditCheck) error {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := EnrolmentTokens.lock(ctx, tx); err != nil {
		return err
	}
	q := d.Queries.WithTx(tx)
	if len(checks) > 0 {
		if err := q.LockPolicyWrites(ctx); err != nil {
			return err
		}
	}
	// The owner is locked before the token, as deleting or converting the owner does.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = (SELECT created_by_user_id FROM auto_enrollment_tokens WHERE id = $1) FOR SHARE`, id); err != nil {
		return err
	}
	t, err := q.GetAutoEnrollmentTokenForUpdate(ctx, id)
	if err != nil {
		return err
	}
	before := t
	if err := change(&t); err != nil {
		return err
	}
	for _, check := range checks {
		if err := check(q, before, t); err != nil {
			return err
		}
	}
	if err := EnrolmentTokens.guarded(ctx, tx, id, func() error {
		return tokenOwnerError(q.UpdateAutoEnrollmentToken(ctx, db.UpdateAutoEnrollmentTokenParams{
			TokenName:          t.TokenName,
			IsActive:           t.IsActive,
			MaxHostsPerDay:     t.MaxHostsPerDay,
			AllowedIpRanges:    t.AllowedIpRanges,
			ExpiresAt:          t.ExpiresAt,
			DefaultHostGroupID: t.DefaultHostGroupID,
			Scopes:             t.Scopes,
			UpdatedAt:          pgtime.Now(),
			ID:                 id,

			AllowedHostGroupIds: t.AllowedHostGroupIds,
		}))
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ErrTokenOwner means an active token would belong to a client user.
var ErrTokenOwner = errors.New("a client user cannot own an active API token")

func tokenOwnerError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == "auto_enrollment_tokens_msp_client" {
		return ErrTokenOwner
	}
	return err
}

func (s *AutoEnrollmentStore) Delete(ctx context.Context, id string) error {
	d := s.db.DB(ctx)
	return d.Queries.DeleteAutoEnrollmentToken(ctx, id)
}

// TokenListItem is the JSON response shape for listing tokens, matching the Node.js Prisma response.
type TokenListItem struct {
	ID                 string          `json:"id"`
	TokenName          string          `json:"token_name"`
	TokenKey           string          `json:"token_key"`
	IsActive           bool            `json:"is_active"`
	AllowedIPRanges    []string        `json:"allowed_ip_ranges"`
	MaxHostsPerDay     int32           `json:"max_hosts_per_day"`
	HostsCreatedToday  int32           `json:"hosts_created_today"`
	LastUsedAt         *time.Time      `json:"last_used_at"`
	ExpiresAt          *time.Time      `json:"expires_at"`
	CreatedAt          time.Time       `json:"created_at"`
	DefaultHostGroupID *string         `json:"default_host_group_id"`
	Metadata           json.RawMessage `json:"metadata"`
	Scopes             json.RawMessage `json:"scopes"`
	HostGroups         *HostGroupBrief `json:"host_groups"`
	Users              *UserBrief      `json:"users"`
	// AllowedHostGroupIDs is empty for a credential that reaches every host. It keeps the IDs of deleted groups.
	AllowedHostGroupIDs []string `json:"allowed_host_group_ids"`
	AllHosts            bool     `json:"all_hosts"`
}

type HostGroupBrief struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

type UserBrief struct {
	ID        string  `json:"id"`
	Username  string  `json:"username"`
	FirstName *string `json:"first_name"`
	LastName  *string `json:"last_name"`
}

func RowToTokenListItem(r db.ListAutoEnrollmentTokensRow) TokenListItem {
	item := TokenListItem{
		ID:                 r.ID,
		TokenName:          r.TokenName,
		TokenKey:           r.TokenKey,
		IsActive:           r.IsActive,
		AllowedIPRanges:    r.AllowedIpRanges,
		MaxHostsPerDay:     r.MaxHostsPerDay,
		HostsCreatedToday:  r.HostsCreatedToday,
		LastUsedAt:         pgTimePtr(r.LastUsedAt),
		ExpiresAt:          listedExpiry(r.ExpiresAt),
		CreatedAt:          pgTime(r.CreatedAt),
		DefaultHostGroupID: r.DefaultHostGroupID,
		Metadata:           nullableJSON(r.Metadata),
		Scopes:             nullableJSON(r.Scopes),
	}
	item.AllowedHostGroupIDs = append([]string{}, r.AllowedHostGroupIds...)
	item.AllHosts = len(r.AllowedHostGroupIds) == 0 && TokenIntegrationType(r.Metadata) == IntegrationTypeAPI
	if item.AllowedIPRanges == nil {
		item.AllowedIPRanges = []string{}
	}
	if r.HgID != nil {
		item.HostGroups = &HostGroupBrief{
			ID:    *r.HgID,
			Name:  r.HgName,
			Color: deref(r.HgColor),
		}
	}
	if r.UID != nil {
		item.Users = &UserBrief{
			ID:        *r.UID,
			Username:  r.UUsername,
			FirstName: nilIfEmpty(r.UFirstName),
			LastName:  nilIfEmpty(r.ULastName),
		}
	}
	return item
}

func IDRowToTokenListItem(r db.GetAutoEnrollmentTokenByIDRow) TokenListItem {
	item := TokenListItem{
		ID:                 r.ID,
		TokenName:          r.TokenName,
		TokenKey:           r.TokenKey,
		IsActive:           r.IsActive,
		AllowedIPRanges:    r.AllowedIpRanges,
		MaxHostsPerDay:     r.MaxHostsPerDay,
		HostsCreatedToday:  r.HostsCreatedToday,
		LastUsedAt:         pgTimePtr(r.LastUsedAt),
		ExpiresAt:          listedExpiry(r.ExpiresAt),
		CreatedAt:          pgTime(r.CreatedAt),
		DefaultHostGroupID: r.DefaultHostGroupID,
		Metadata:           nullableJSON(r.Metadata),
		Scopes:             nullableJSON(r.Scopes),
	}
	item.AllowedHostGroupIDs = append([]string{}, r.AllowedHostGroupIds...)
	item.AllHosts = len(r.AllowedHostGroupIds) == 0 && TokenIntegrationType(r.Metadata) == IntegrationTypeAPI
	if item.AllowedIPRanges == nil {
		item.AllowedIPRanges = []string{}
	}
	if r.HgID != nil {
		item.HostGroups = &HostGroupBrief{
			ID:    *r.HgID,
			Name:  deref(r.HgName),
			Color: deref(r.HgColor),
		}
	}
	if r.UID != nil {
		item.Users = &UserBrief{
			ID:        *r.UID,
			Username:  deref(r.UUsername),
			FirstName: r.UFirstName,
			LastName:  r.ULastName,
		}
	}
	return item
}

// listedExpiry keeps the year within what JSON can carry, so that one stored token cannot empty an answer about many.
func listedExpiry(ts pgtype.Timestamp) *time.Time {
	t := pgTimePtr(ts)
	if t == nil {
		return nil
	}
	if last := time.Date(9999, 12, 31, 23, 59, 59, 999e6, time.UTC); t.After(last) {
		return &last
	}
	if t.Year() < 1 {
		return &time.Time{}
	}
	return t
}

func nullableJSON(b []byte) json.RawMessage {
	if len(b) == 0 {
		return json.RawMessage("null")
	}
	return json.RawMessage(b)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
