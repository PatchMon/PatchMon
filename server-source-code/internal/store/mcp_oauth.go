package store

import (
	"context"
	"encoding/json"
	"errors"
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

// UpsertMetadataClient caches a client from its metadata document and returns whether it is enabled, and whether this call added it.
// It returns pgx.ErrNoRows when the ID belongs to a client registered in PatchMon.
func (m MCPOAuthQueries) UpsertMetadataClient(ctx context.Context, id, name string, redirectURIs []string, expires time.Time) (enabled, added bool, err error) {
	raw, err := json.Marshal(redirectURIs)
	if err != nil {
		return false, false, err
	}
	r, err := m.q.UpsertMCPOAuthMetadataClient(ctx, db.UpsertMCPOAuthMetadataClientParams{ID: id, Name: name, RedirectUris: raw, MetadataExpiresAt: tstz(expires)})
	return r.Enabled, r.Added, err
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

// GrantExpiry returns a grant's expiry.
func (m MCPOAuthQueries) GrantExpiry(ctx context.Context, id string) (time.Time, error) {
	t, err := m.q.GetMCPOAuthGrantExpiry(ctx, id)
	return t.Time, err
}

// SetAccessGrantExpiry sets the expiry of a grant without offline access.
func (m MCPOAuthQueries) SetAccessGrantExpiry(ctx context.Context, id string, expires time.Time) error {
	return m.q.SetMCPOAuthGrantAccessExpiry(ctx, db.SetMCPOAuthGrantAccessExpiryParams{ExpiresAt: tstz(expires), ID: id})
}

// TouchGrant records that a grant was used, and reports false for one that is revoked, expired or gone.
func (m MCPOAuthQueries) TouchGrant(ctx context.Context, id string) (bool, error) {
	n, err := m.q.TouchMCPOAuthGrant(ctx, id)
	return n > 0, err
}

// DeleteExpiredGrants deletes expired grants.
func (m MCPOAuthQueries) DeleteExpiredGrants(ctx context.Context) error {
	return m.q.DeleteExpiredMCPOAuthGrants(ctx)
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

// Purge deletes activity and finished patch requests older than 30 days, and expired consents and grants.
func (m MCPOAuthQueries) Purge(ctx context.Context) error {
	if err := m.q.DeleteOldMCPOAuthActivity(ctx); err != nil {
		return err
	}
	if err := m.q.DeleteOldMCPPatchRequests(ctx); err != nil {
		return err
	}
	if err := m.q.DeleteExpiredMCPOAuthConsents(ctx); err != nil {
		return err
	}
	return m.q.DeleteExpiredMCPOAuthGrants(ctx)
}

// Settings returns the context's MCP settings, share-locked inside a transaction.
func (m MCPOAuthQueries) Settings(ctx context.Context) (MCPSettings, error) {
	if !m.inTx {
		r, err := m.q.GetMCPSettings(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			return MCPSettings{}, nil
		}
		return MCPSettings{Enabled: r.Enabled, PatchingWrite: r.PatchingWriteEnabled}, err
	}
	r, err := m.q.GetMCPSettingsForShare(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return MCPSettings{}, nil
	}
	return MCPSettings{Enabled: r.Enabled, PatchingWrite: r.PatchingWriteEnabled}, err
}

// LockConsentSubject share-locks the user and browser session, returning pgx.ErrNoRows
// unless the user can sign in and the session is live.
func (m MCPOAuthQueries) LockConsentSubject(ctx context.Context, userID, sessionID string) error {
	if !m.inTx {
		return errors.New("LockConsentSubject requires a transaction")
	}
	if _, err := m.q.LockMCPConsentUser(ctx, userID); err != nil {
		return err
	}
	_, err := m.q.LockMCPConsentSession(ctx, db.LockMCPConsentSessionParams{ID: sessionID, UserID: userID})
	return err
}
