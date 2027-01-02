package store

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/jackc/pgx/v5"
)

type MCPAdminStore struct {
	db database.DBProvider
}

func NewMCPAdminStore(db database.DBProvider) *MCPAdminStore {
	return &MCPAdminStore{db: db}
}

type MCPSettings struct {
	Enabled       bool
	PatchingWrite bool
}

type MCPAuditEntry struct {
	UserID   string
	ActorID  string
	ClientID string
	Event    string
	Detail   string
	IP       string
}

type MCPAuditRecord struct {
	At       time.Time
	UserID   string
	Username string
	ClientID string
	Event    string
	Detail   string
}

type MCPActivityRecord struct {
	At       time.Time
	UserID   string
	Username string
	ClientID string
	Tool     string
	Allowed  bool
}

type MCPPatchRequestRecord struct {
	At        time.Time
	UserID    string
	Username  string
	ClientID  string
	HostID    string
	HostName  string
	Packages  []string
	State     string
	RunStatus string
	RunID     string
}

type MCPAdminClient struct {
	ID           string
	Name         string
	RedirectURIs []string
	Enabled      bool
	Source       string
	CreatedAt    time.Time
}

type MCPConnection struct {
	ID         string
	ClientID   string
	Scopes     []string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastUsedAt *time.Time
}

const (
	MCPEventClientCreated             = "client_created"
	MCPEventClientDisabled            = "client_disabled"
	MCPEventClientEnabled             = "client_enabled"
	MCPEventSettingsChanged           = "settings_changed"
	MCPEventUserConnectionsRevoked    = "user_connections_revoked"
	MCPEventGrantRevoked              = "grant_revoked"
	MCPEventClientMetadataInvalid     = "client_metadata_invalid"
	MCPEventClientMetadataRejected    = "client_metadata_rejected"
	MCPEventClientMetadataUnreachable = "client_metadata_unreachable"
	MCPEventToolFailed                = "tool_failed"
)

func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func insertMCPAudit(ctx context.Context, q *db.Queries, e MCPAuditEntry) error {
	return q.InsertMCPOAuthAudit(ctx, db.InsertMCPOAuthAuditParams{UserID: optString(e.UserID), ActorID: optString(e.ActorID), ClientID: optString(e.ClientID), Event: e.Event, Detail: e.Detail, Ip: optString(e.IP)})
}

func revokeUserMCPGrantsTx(ctx context.Context, q *db.Queries, e MCPAuditEntry) (int64, error) {
	n, err := q.RevokeMCPOAuthGrantsForUser(ctx, e.UserID)
	if err != nil || n == 0 {
		return n, err
	}
	e.Event = MCPEventUserConnectionsRevoked
	return n, insertMCPAudit(ctx, q, e)
}

func (s *MCPAdminStore) inTx(ctx context.Context, fn func(q *db.Queries) error) error {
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

func (s *MCPAdminStore) Settings(ctx context.Context) (MCPSettings, error) {
	r, err := s.db.DB(ctx).Queries.GetMCPSettings(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return MCPSettings{}, nil
	}
	return MCPSettings{Enabled: r.Enabled, PatchingWrite: r.PatchingWriteEnabled}, err
}

func (s *MCPAdminStore) SaveSettings(ctx context.Context, set MCPSettings, actorID, ip string) (MCPSettings, error) {
	var out MCPSettings
	err := s.inTx(ctx, func(q *db.Queries) error {
		before, err := q.GetMCPSettings(ctx)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		r, err := q.UpsertMCPSettings(ctx, db.UpsertMCPSettingsParams{Enabled: set.Enabled, PatchingWriteEnabled: set.PatchingWrite, UpdatedBy: optString(actorID)})
		if err != nil {
			return err
		}
		out = MCPSettings{Enabled: r.Enabled, PatchingWrite: r.PatchingWriteEnabled}
		if before.Enabled == r.Enabled && before.PatchingWriteEnabled == r.PatchingWriteEnabled {
			return nil
		}
		detail := "enabled=" + boolString(r.Enabled) + " patching_write_enabled=" + boolString(r.PatchingWriteEnabled)
		return insertMCPAudit(ctx, q, MCPAuditEntry{ActorID: actorID, Event: MCPEventSettingsChanged, Detail: detail, IP: ip})
	})
	return out, err
}

func boolString(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func (s *MCPAdminStore) Audit(ctx context.Context, e MCPAuditEntry) error {
	return insertMCPAudit(ctx, s.db.DB(ctx).Queries, e)
}

func (s *MCPAdminStore) AuditLog(ctx context.Context) ([]MCPAuditRecord, error) {
	rows, err := s.db.DB(ctx).Queries.ListMCPOAuthAudit(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]MCPAuditRecord, 0, len(rows))
	for _, r := range rows {
		rec := MCPAuditRecord{At: r.CreatedAt.Time, Username: r.Username, Event: r.Event, Detail: r.Detail}
		if r.UserID != nil {
			rec.UserID = *r.UserID
		}
		if r.ClientID != nil {
			rec.ClientID = *r.ClientID
		}
		out = append(out, rec)
	}
	return out, nil
}

func (s *MCPAdminStore) Activity(ctx context.Context) ([]MCPActivityRecord, error) {
	rows, err := s.db.DB(ctx).Queries.ListMCPOAuthActivityNamed(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]MCPActivityRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, MCPActivityRecord{At: r.CreatedAt.Time, UserID: r.UserID, Username: r.Username, ClientID: r.ClientID, Tool: r.Tool, Allowed: r.Allowed})
	}
	return out, nil
}

func (s *MCPAdminStore) PatchRequests(ctx context.Context) ([]MCPPatchRequestRecord, error) {
	rows, err := s.db.DB(ctx).Queries.ListMCPPatchRequestsNamed(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]MCPPatchRequestRecord, 0, len(rows))
	for _, r := range rows {
		rec := MCPPatchRequestRecord{At: r.CreatedAt.Time, UserID: r.UserID, Username: r.Username, ClientID: r.ClientID, HostID: r.HostID, HostName: r.HostName, Packages: []string{}, State: r.State, RunStatus: r.RunStatus, RunID: r.RunID}
		if err := json.Unmarshal(r.PackageNames, &rec.Packages); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, nil
}

func adminClient(id, name string, raw []byte, enabled bool, source string, created time.Time) (MCPAdminClient, error) {
	c := MCPAdminClient{ID: id, Name: name, Enabled: enabled, Source: source, CreatedAt: created, RedirectURIs: []string{}}
	return c, json.Unmarshal(raw, &c.RedirectURIs)
}

func (s *MCPAdminStore) Clients(ctx context.Context) ([]MCPAdminClient, error) {
	rows, err := s.db.DB(ctx).Queries.ListMCPAdminClients(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]MCPAdminClient, 0, len(rows))
	for _, r := range rows {
		c, err := adminClient(r.ID, r.Name, r.RedirectUris, r.Enabled, r.Source, r.CreatedAt.Time)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func (s *MCPAdminStore) Client(ctx context.Context, id string) (MCPAdminClient, error) {
	r, err := s.db.DB(ctx).Queries.GetMCPAdminClient(ctx, id)
	if err != nil {
		return MCPAdminClient{}, err
	}
	return adminClient(r.ID, r.Name, r.RedirectUris, r.Enabled, r.Source, r.CreatedAt.Time)
}

func (s *MCPAdminStore) CreateClient(ctx context.Context, c MCPAdminClient, actorID, ip string) (bool, error) {
	raw, err := json.Marshal(c.RedirectURIs)
	if err != nil {
		return false, err
	}
	created := false
	err = s.inTx(ctx, func(q *db.Queries) error {
		n, err := q.InsertMCPAdminClient(ctx, db.InsertMCPAdminClientParams{ID: c.ID, Name: c.Name, RedirectUris: raw})
		if err != nil || n != 1 {
			return err
		}
		created = true
		return insertMCPAudit(ctx, q, MCPAuditEntry{ActorID: actorID, ClientID: c.ID, Event: MCPEventClientCreated, Detail: c.Name, IP: ip})
	})
	return created && err == nil, err
}

func (s *MCPAdminStore) SetClientEnabled(ctx context.Context, id string, enabled bool, actorID, ip string) (found bool, revoked int64, err error) {
	err = s.inTx(ctx, func(q *db.Queries) error {
		n, err := q.SetMCPAdminClientEnabled(ctx, db.SetMCPAdminClientEnabledParams{ID: id, Enabled: enabled})
		if err != nil || n != 1 {
			return err
		}
		found = true
		event := MCPEventClientEnabled
		detail := ""
		if !enabled {
			event = MCPEventClientDisabled
			if revoked, err = q.RevokeMCPOAuthClientGrants(ctx, id); err != nil {
				return err
			}
			detail = "revoked=" + strconv.FormatInt(revoked, 10)
		}
		return insertMCPAudit(ctx, q, MCPAuditEntry{ActorID: actorID, ClientID: id, Event: event, Detail: detail, IP: ip})
	})
	if err != nil {
		return false, 0, err
	}
	return found, revoked, nil
}

func (s *MCPAdminStore) UserConnections(ctx context.Context, userID string) ([]MCPConnection, error) {
	rows, err := s.db.DB(ctx).Queries.ListMCPUserConnections(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]MCPConnection, 0, len(rows))
	for _, r := range rows {
		c := MCPConnection{ID: r.ID, ClientID: r.ClientID, Scopes: []string{}, CreatedAt: r.CreatedAt.Time, ExpiresAt: r.ExpiresAt.Time, LastUsedAt: tstzPtr(r.LastUsedAt)}
		if err := json.Unmarshal(r.Scopes, &c.Scopes); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func (s *MCPAdminStore) RevokeConnection(ctx context.Context, id, userID, actorID, ip string) (bool, error) {
	revoked := false
	err := s.inTx(ctx, func(q *db.Queries) error {
		n, err := q.RevokeMCPOAuthGrantForUser(ctx, db.RevokeMCPOAuthGrantForUserParams{ID: id, UserID: userID})
		if err != nil || n != 1 {
			return err
		}
		revoked = true
		return insertMCPAudit(ctx, q, MCPAuditEntry{UserID: userID, ActorID: actorID, Event: MCPEventGrantRevoked, Detail: "grant=" + id, IP: ip})
	})
	return revoked && err == nil, err
}

const maxDailyClientAudits = 20

// AuditClientOncePerDay writes one row per event and client a day, and maxDailyClientAudits rows per event a day.
func (s *MCPAdminStore) AuditClientOncePerDay(ctx context.Context, e MCPAuditEntry) (bool, error) {
	written := false
	err := s.inTx(ctx, func(q *db.Queries) error {
		if err := q.LockMCPOAuthAuditKey(ctx, e.Event); err != nil {
			return err
		}
		recent, err := q.CountRecentMCPOAuthAudit(ctx, db.CountRecentMCPOAuthAuditParams{Event: e.Event, ClientID: e.ClientID})
		if err != nil || recent.ForClient > 0 || recent.Total >= maxDailyClientAudits {
			return err
		}
		written = true
		return insertMCPAudit(ctx, q, e)
	})
	return written && err == nil, err
}

func (s *MCPAdminStore) RevokeClientGrants(ctx context.Context, e MCPAuditEntry) (int64, error) {
	var n int64
	err := s.inTx(ctx, func(q *db.Queries) error {
		var err error
		if n, err = q.RevokeMCPOAuthClientGrants(ctx, e.ClientID); err != nil || n == 0 {
			return err
		}
		e.Detail = strings.TrimSpace(e.Detail + " revoked=" + strconv.FormatInt(n, 10))
		return insertMCPAudit(ctx, q, e)
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

func (s *MCPAdminStore) RevokeUserGrants(ctx context.Context, e MCPAuditEntry) (int64, error) {
	var n int64
	err := s.inTx(ctx, func(q *db.Queries) error {
		var err error
		n, err = revokeUserMCPGrantsTx(ctx, q, e)
		return err
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}
