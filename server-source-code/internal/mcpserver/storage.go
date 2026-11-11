package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/jackc/pgx/v5"
	"github.com/ory/fosite"
)

// storage is scoped to a single HTTP request and its resolved tenant database.
// Token exchanges use one outer transaction, including PKCE validation.
type storage struct {
	db            *database.DB
	tx            pgx.Tx
	config        Config
	resource      string
	revoked       bool
	requestClient string
}

func (s *storage) row(ctx context.Context, q string, args ...any) pgx.Row {
	if s.tx != nil {
		return s.tx.QueryRow(ctx, q, args...)
	}
	return s.db.RawQueryRow(ctx, q, args...)
}
func (s *storage) exec(ctx context.Context, q string, args ...any) (int64, error) {
	if s.tx != nil {
		tag, err := s.tx.Exec(ctx, q, args...)
		return tag.RowsAffected(), err
	}
	return s.db.Exec(ctx, q, args...)
}
func (s *storage) GetClient(ctx context.Context, id string) (fosite.Client, error) {
	c, err := s.registration(ctx, id)
	if err != nil {
		return nil, err
	}
	return (Config{Clients: []Client{c}}).client(id, s.resource)
}
func (s *storage) registration(ctx context.Context, id string) (Client, error) {
	for _, c := range s.config.Clients {
		if c.ID == id {
			return c, nil
		}
	}
	var c Client
	var raw []byte
	query := `SELECT id,name,redirect_uris FROM mcp_oauth_clients WHERE id=$1 AND enabled`
	if s.tx != nil {
		query += " FOR SHARE"
	}
	err := s.row(ctx, query, id).Scan(&c.ID, &c.Name, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, fosite.ErrNotFound
	}
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(raw, &c.RedirectURIs)
	return c, err
}
func (s *storage) ClientAssertionJWTValid(context.Context, string) error {
	return fosite.ErrRequestUnauthorized
}
func (s *storage) SetClientAssertionJWT(context.Context, string, time.Time) error {
	return fosite.ErrRequestUnauthorized
}
func (s *storage) put(ctx context.Context, kind, signature string, r fosite.Requester) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	expires := time.Now().Add(5 * time.Minute)
	switch kind {
	case "access":
		expires = r.GetSession().GetExpiresAt(fosite.AccessToken)
	case "refresh":
		expires = r.GetSession().GetExpiresAt(fosite.RefreshToken)
	}
	_, err = s.exec(ctx, `INSERT INTO mcp_oauth_sessions(kind,signature,grant_id,request,expires_at) VALUES($1,$2,$3,$4,$5)`, kind, signature, r.GetID(), b, expires)
	return err
}
func (s *storage) get(ctx context.Context, kind, signature string) (fosite.Requester, error) {
	var b []byte
	var active bool
	q := `SELECT s.request,s.active FROM mcp_oauth_sessions s JOIN mcp_oauth_grants g ON g.id=s.grant_id WHERE s.kind=$1 AND s.signature=$2 AND s.expires_at>now() AND g.expires_at>now() AND g.revoked_at IS NULL AND g.resource=$3`
	if s.tx != nil {
		q += " FOR UPDATE OF s,g"
	}
	err := s.row(ctx, q, kind, signature, s.resource).Scan(&b, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fosite.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r := fosite.NewRequest()
	r.Session = &fosite.DefaultSession{}
	if err = json.Unmarshal(b, r); err != nil {
		return nil, err
	}
	// A token presented under another client cannot trigger replay revocation.
	if s.requestClient != "" && r.Client.GetID() != s.requestClient {
		return nil, fosite.ErrNotFound
	}
	// Do not let a persisted client bypass current registration policy.
	client, err := s.GetClient(ctx, r.Client.GetID())
	if err != nil {
		return nil, err
	}
	r.Client = client
	if !active {
		if kind == "code" {
			return r, fosite.ErrInvalidatedAuthorizeCode
		}
		if kind == "refresh" {
			return r, fosite.ErrInactiveToken
		}
		return nil, fosite.ErrNotFound
	}
	return r, nil
}
func (s *storage) remove(ctx context.Context, kind, signature string) error {
	_, err := s.exec(ctx, `DELETE FROM mcp_oauth_sessions WHERE kind=$1 AND signature=$2`, kind, signature)
	return err
}
func (s *storage) CreateAuthorizeCodeSession(c context.Context, k string, r fosite.Requester) error {
	return s.put(c, "code", k, r)
}
func (s *storage) GetAuthorizeCodeSession(c context.Context, k string, _ fosite.Session) (fosite.Requester, error) {
	return s.get(c, "code", k)
}
func (s *storage) InvalidateAuthorizeCodeSession(c context.Context, k string) error {
	n, err := s.exec(c, `UPDATE mcp_oauth_sessions SET active=false WHERE kind='code' AND signature=$1 AND active`, k)
	if err != nil {
		return err
	}
	if n != 1 {
		return fosite.ErrInvalidatedAuthorizeCode
	}
	return nil
}
func (s *storage) CreateAccessTokenSession(c context.Context, k string, r fosite.Requester) error {
	return s.put(c, "access", k, r)
}
func (s *storage) GetAccessTokenSession(c context.Context, k string, _ fosite.Session) (fosite.Requester, error) {
	return s.get(c, "access", k)
}
func (s *storage) DeleteAccessTokenSession(c context.Context, k string) error {
	return s.remove(c, "access", k)
}
func (s *storage) CreatePKCERequestSession(c context.Context, k string, r fosite.Requester) error {
	return s.put(c, "pkce", k, r)
}
func (s *storage) GetPKCERequestSession(c context.Context, k string, _ fosite.Session) (fosite.Requester, error) {
	return s.get(c, "pkce", k)
}
func (s *storage) DeletePKCERequestSession(c context.Context, k string) error {
	return s.remove(c, "pkce", k)
}

// Keep consumed refresh signatures until the grant expires, so replay revokes
// the entire connection. The outer token transaction serializes redemption.
func (s *storage) CreateRefreshTokenSession(c context.Context, k, _ string, r fosite.Requester) error {
	return s.put(c, "refresh", k, r)
}
func (s *storage) GetRefreshTokenSession(c context.Context, k string, _ fosite.Session) (fosite.Requester, error) {
	return s.get(c, "refresh", k)
}
func (s *storage) DeleteRefreshTokenSession(c context.Context, k string) error {
	_, err := s.exec(c, `UPDATE mcp_oauth_sessions SET active=false WHERE kind='refresh' AND signature=$1`, k)
	return err
}
func (s *storage) RotateRefreshToken(c context.Context, id, k string) error {
	n, err := s.exec(c, `UPDATE mcp_oauth_sessions SET active=false WHERE kind='refresh' AND signature=$1 AND grant_id=$2 AND active`, k, id)
	if err != nil {
		return err
	}
	if n != 1 {
		return fosite.ErrInactiveToken
	}
	return nil
}
func (s *storage) RevokeRefreshToken(c context.Context, id string) error {
	return s.RevokeAccessToken(c, id)
}
func (s *storage) RevokeAccessToken(c context.Context, id string) error {
	_, err := s.exec(c, `UPDATE mcp_oauth_grants SET revoked_at=now() WHERE id=$1`, id)
	s.revoked = err == nil
	return err
}
