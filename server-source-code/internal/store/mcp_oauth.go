package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// MCPOAuthStore provides MCP OAuth client, grant, session, consent and activity access via sqlc.
type MCPOAuthStore struct {
	db database.DBProvider
}

// NewMCPOAuthStore creates a new MCP OAuth store.
func NewMCPOAuthStore(db database.DBProvider) *MCPOAuthStore {
	return &MCPOAuthStore{db: db}
}

// MCPOAuthQueries runs MCP OAuth queries on the pool or, inside MCPOAuthTx, with row locks.
type MCPOAuthQueries struct {
	q    *db.Queries
	inTx bool
}

// MCPOAuthTx is an open MCP OAuth transaction.
type MCPOAuthTx struct {
	MCPOAuthQueries
	tx pgx.Tx
}

// MCPClient is a registered MCP OAuth client.
type MCPClient struct {
	ID           string
	Name         string
	RedirectURIs []string
	Enabled      bool
}

// MCPGrant is an MCP OAuth grant to create.
type MCPGrant struct {
	ID        string
	UserID    string
	ClientID  string
	Resource  string
	Scopes    []byte
	ExpiresAt time.Time
}

// MCPUserGrant is an active MCP OAuth grant owned by a user.
type MCPUserGrant struct {
	ID         string
	ClientID   string
	Scopes     []byte
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastUsedAt *time.Time
}

// MCPActivity is one recorded MCP tool authorisation decision.
type MCPActivity struct {
	UserID    string
	ClientID  string
	Tool      string
	Allowed   bool
	CreatedAt time.Time
}

// Conn returns queries on the context database's pool.
func (s *MCPOAuthStore) Conn(ctx context.Context) MCPOAuthQueries {
	return MCPOAuthQueries{q: s.db.DB(ctx).Queries}
}

// Begin opens a transaction on the context database.
func (s *MCPOAuthStore) Begin(ctx context.Context) (*MCPOAuthTx, error) {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return nil, err
	}
	return &MCPOAuthTx{MCPOAuthQueries: MCPOAuthQueries{q: d.Queries.WithTx(tx), inTx: true}, tx: tx}, nil
}

// Commit commits the transaction.
func (t *MCPOAuthTx) Commit(ctx context.Context) error { return t.tx.Commit(ctx) }

// Rollback rolls the transaction back.
func (t *MCPOAuthTx) Rollback(ctx context.Context) error { return t.tx.Rollback(ctx) }

func tstz(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func tstzPtr(t pgtype.Timestamptz) *time.Time {
	if t.Valid {
		return &t.Time
	}
	return nil
}

// User returns a user by ID.
func (m MCPOAuthQueries) User(ctx context.Context, id string) (db.User, error) {
	return m.q.GetUserByID(ctx, id)
}

// RolePermissions returns a role's permissions.
func (m MCPOAuthQueries) RolePermissions(ctx context.Context, role string) (db.RolePermission, error) {
	return m.q.GetRolePermissions(ctx, role)
}

// Client returns an enabled registered client, share-locked inside a transaction.
func (m MCPOAuthQueries) Client(ctx context.Context, id string) (MCPClient, error) {
	c := MCPClient{Enabled: true}
	var raw []byte
	var err error
	if m.inTx {
		var row db.GetMCPOAuthClientForShareRow
		row, err = m.q.GetMCPOAuthClientForShare(ctx, id)
		c.ID, c.Name, raw = row.ID, row.Name, row.RedirectUris
	} else {
		var row db.GetMCPOAuthClientRow
		row, err = m.q.GetMCPOAuthClient(ctx, id)
		c.ID, c.Name, raw = row.ID, row.Name, row.RedirectUris
	}
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(raw, &c.RedirectURIs)
	return c, err
}

// MCPClientRecord is a registered client regardless of state, with its metadata cache expiry.
type MCPClientRecord struct {
	MCPClient
	Source            string
	MetadataExpiresAt *time.Time
}

// ClientRecord returns a client whether enabled or not.
func (m MCPOAuthQueries) ClientRecord(ctx context.Context, id string) (MCPClientRecord, error) {
	r, err := m.q.GetMCPOAuthClientRecord(ctx, id)
	if err != nil {
		return MCPClientRecord{}, err
	}
	c := MCPClientRecord{MCPClient: MCPClient{ID: r.ID, Name: r.Name, Enabled: r.Enabled}, Source: r.Source, MetadataExpiresAt: tstzPtr(r.MetadataExpiresAt)}
	err = json.Unmarshal(r.RedirectUris, &c.RedirectURIs)
	return c, err
}

// UpsertMetadataClient caches a client from its metadata document and returns whether it is enabled.
// It returns pgx.ErrNoRows when the ID belongs to a client registered in PatchMon.
func (m MCPOAuthQueries) UpsertMetadataClient(ctx context.Context, id, name string, redirectURIs []string, expires time.Time) (bool, error) {
	raw, err := json.Marshal(redirectURIs)
	if err != nil {
		return false, err
	}
	return m.q.UpsertMCPOAuthMetadataClient(ctx, db.UpsertMCPOAuthMetadataClientParams{ID: id, Name: name, RedirectUris: raw, MetadataExpiresAt: tstz(expires)})
}

// Clients lists registered clients by name.
func (m MCPOAuthQueries) Clients(ctx context.Context) ([]MCPClient, error) {
	rows, err := m.q.ListMCPOAuthClients(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]MCPClient, 0, len(rows))
	for _, r := range rows {
		c := MCPClient{ID: r.ID, Name: r.Name, Enabled: r.Enabled}
		if err := json.Unmarshal(r.RedirectUris, &c.RedirectURIs); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// CreateClient registers a client and reports whether it was new.
func (m MCPOAuthQueries) CreateClient(ctx context.Context, id, name string, redirectURIs []string) (bool, error) {
	raw, err := json.Marshal(redirectURIs)
	if err != nil {
		return false, err
	}
	n, err := m.q.InsertMCPOAuthClient(ctx, db.InsertMCPOAuthClientParams{ID: id, Name: name, RedirectUris: raw})
	return n == 1, err
}

// SetClientEnabled enables or disables a registered client and returns the rows changed.
func (m MCPOAuthQueries) SetClientEnabled(ctx context.Context, id string, enabled bool) (int64, error) {
	return m.q.SetMCPOAuthClientEnabled(ctx, db.SetMCPOAuthClientEnabledParams{ID: id, Enabled: enabled})
}

// RevokeClientGrants revokes every grant issued to a client.
func (m MCPOAuthQueries) RevokeClientGrants(ctx context.Context, clientID string) error {
	return m.q.RevokeMCPOAuthGrantsForClient(ctx, clientID)
}

// PutSession stores a fosite request under a token signature.
func (m MCPOAuthQueries) PutSession(ctx context.Context, kind, signature, grantID string, request []byte, expires time.Time) error {
	return m.q.InsertMCPOAuthSession(ctx, db.InsertMCPOAuthSessionParams{Kind: kind, Signature: signature, GrantID: grantID, Request: request, ExpiresAt: tstz(expires)})
}

// Session returns a live session for a live grant on resource, row-locked inside a transaction.
func (m MCPOAuthQueries) Session(ctx context.Context, kind, signature, resource string) ([]byte, bool, error) {
	if m.inTx {
		r, err := m.q.GetMCPOAuthSessionForUpdate(ctx, db.GetMCPOAuthSessionForUpdateParams{Kind: kind, Signature: signature, Resource: resource})
		return r.Request, r.Active, err
	}
	r, err := m.q.GetMCPOAuthSession(ctx, db.GetMCPOAuthSessionParams{Kind: kind, Signature: signature, Resource: resource})
	return r.Request, r.Active, err
}

// DeleteSession deletes a session.
func (m MCPOAuthQueries) DeleteSession(ctx context.Context, kind, signature string) error {
	return m.q.DeleteMCPOAuthSession(ctx, db.DeleteMCPOAuthSessionParams{Kind: kind, Signature: signature})
}

// InvalidateCode deactivates an active authorization code and returns the rows changed.
func (m MCPOAuthQueries) InvalidateCode(ctx context.Context, signature string) (int64, error) {
	return m.q.InvalidateMCPOAuthCode(ctx, signature)
}

// DeactivateRefresh deactivates a refresh token session.
func (m MCPOAuthQueries) DeactivateRefresh(ctx context.Context, signature string) error {
	return m.q.DeactivateMCPOAuthRefresh(ctx, signature)
}

// RotateRefresh deactivates an active refresh token of a grant and returns the rows changed.
func (m MCPOAuthQueries) RotateRefresh(ctx context.Context, grantID, signature string) (int64, error) {
	return m.q.RotateMCPOAuthRefresh(ctx, db.RotateMCPOAuthRefreshParams{Signature: signature, GrantID: grantID})
}

// DeactivateGrantAccess deactivates every access token of a grant.
func (m MCPOAuthQueries) DeactivateGrantAccess(ctx context.Context, grantID string) error {
	return m.q.DeactivateMCPOAuthGrantAccess(ctx, grantID)
}

// GrantOwner returns the user and client of a grant.
func (m MCPOAuthQueries) GrantOwner(ctx context.Context, id string) (string, string, error) {
	r, err := m.q.GetMCPOAuthGrantOwner(ctx, id)
	return r.UserID, r.ClientID, err
}

// CreateGrant stores a new grant.
func (m MCPOAuthQueries) CreateGrant(ctx context.Context, g MCPGrant) error {
	return m.q.InsertMCPOAuthGrant(ctx, db.InsertMCPOAuthGrantParams{ID: g.ID, UserID: g.UserID, ClientID: g.ClientID, Resource: g.Resource, Scopes: g.Scopes, ExpiresAt: tstz(g.ExpiresAt)})
}

// RevokeGrant revokes a grant.
func (m MCPOAuthQueries) RevokeGrant(ctx context.Context, id string) error {
	return m.q.RevokeMCPOAuthGrant(ctx, id)
}

// RevokeUserGrant revokes a user's unrevoked grant and returns the rows changed.
func (m MCPOAuthQueries) RevokeUserGrant(ctx context.Context, id, userID string) (int64, error) {
	return m.q.RevokeMCPOAuthUserGrant(ctx, db.RevokeMCPOAuthUserGrantParams{ID: id, UserID: userID})
}

// GrantExpiry returns a grant's expiry.
func (m MCPOAuthQueries) GrantExpiry(ctx context.Context, id string) (time.Time, error) {
	t, err := m.q.GetMCPOAuthGrantExpiry(ctx, id)
	return t.Time, err
}

// SetAccessGrantExpiry sets the expiry of a grant without offline access.
func (m MCPOAuthQueries) SetAccessGrantExpiry(ctx context.Context, id string, expires time.Time) error {
	return m.q.SetMCPOAuthGrantAccessExpiry(ctx, db.SetMCPOAuthGrantAccessExpiryParams{ExpiresAt: tstz(expires), ID: id})
}

// TouchGrant records that a grant was used.
func (m MCPOAuthQueries) TouchGrant(ctx context.Context, id string) error {
	return m.q.TouchMCPOAuthGrant(ctx, id)
}

// DeleteExpiredGrants deletes expired grants.
func (m MCPOAuthQueries) DeleteExpiredGrants(ctx context.Context) error {
	return m.q.DeleteExpiredMCPOAuthGrants(ctx)
}

// UserGrants lists a user's 100 newest active grants.
func (m MCPOAuthQueries) UserGrants(ctx context.Context, userID string) ([]MCPUserGrant, error) {
	rows, err := m.q.ListMCPOAuthUserGrants(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]MCPUserGrant, 0, len(rows))
	for _, r := range rows {
		out = append(out, MCPUserGrant{ID: r.ID, ClientID: r.ClientID, Scopes: r.Scopes, CreatedAt: r.CreatedAt.Time, ExpiresAt: r.ExpiresAt.Time, LastUsedAt: tstzPtr(r.LastUsedAt)})
	}
	return out, nil
}

// CreateConsent stores a pending consent intent.
func (m MCPOAuthQueries) CreateConsent(ctx context.Context, id, userID, sessionID, requestQuery string, expires time.Time) error {
	return m.q.InsertMCPOAuthConsent(ctx, db.InsertMCPOAuthConsentParams{ID: id, UserID: userID, SessionID: sessionID, RequestQuery: requestQuery, ExpiresAt: tstz(expires)})
}

// ConsumeConsent deletes a live consent intent bound to the user and session and returns its request query.
func (m MCPOAuthQueries) ConsumeConsent(ctx context.Context, id, userID, sessionID string) (string, error) {
	return m.q.ConsumeMCPOAuthConsent(ctx, db.ConsumeMCPOAuthConsentParams{ID: id, UserID: userID, SessionID: sessionID})
}

// DeleteExpiredConsents deletes expired consent intents.
func (m MCPOAuthQueries) DeleteExpiredConsents(ctx context.Context) error {
	return m.q.DeleteExpiredMCPOAuthConsents(ctx)
}

// RecordActivity records a tool authorisation decision.
func (m MCPOAuthQueries) RecordActivity(ctx context.Context, userID, clientID, tool string, allowed bool) error {
	return m.q.InsertMCPOAuthActivity(ctx, db.InsertMCPOAuthActivityParams{UserID: userID, ClientID: clientID, Tool: tool, Allowed: allowed})
}

// PurgeActivity deletes activity older than 30 days.
func (m MCPOAuthQueries) PurgeActivity(ctx context.Context) error {
	return m.q.DeleteOldMCPOAuthActivity(ctx)
}

// Activity lists the 200 newest decisions of the last 30 days.
func (m MCPOAuthQueries) Activity(ctx context.Context) ([]MCPActivity, error) {
	rows, err := m.q.ListMCPOAuthActivity(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]MCPActivity, 0, len(rows))
	for _, r := range rows {
		out = append(out, MCPActivity{UserID: r.UserID, ClientID: r.ClientID, Tool: r.Tool, Allowed: r.Allowed, CreatedAt: r.CreatedAt.Time})
	}
	return out, nil
}
