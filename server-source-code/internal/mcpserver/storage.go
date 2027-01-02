package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/ory/fosite"
)

type storage struct {
	db            *database.DB
	tx            *store.MCPOAuthTx
	config        Config
	resource      string
	revoked       bool
	revokedGrant  string
	requestClient string
	redirect      string
	fetch         func(context.Context, string) (Client, time.Duration, error)
	reserve       func(context.Context) (added func(c Client, source string), release func(), ok bool)
	log           *slog.Logger
}

func (s *storage) q(ctx context.Context) store.MCPOAuthQueries {
	if s.tx != nil {
		return s.tx.MCPOAuthQueries
	}
	return store.NewMCPOAuthStore(s.db).Conn(ctx)
}
func (s *storage) begin(ctx context.Context) (*store.MCPOAuthTx, error) {
	tx, err := store.NewMCPOAuthStore(s.db).Begin(ctx)
	if err != nil {
		return nil, err
	}
	s.tx = tx
	return tx, nil
}
func (s *storage) GetClient(ctx context.Context, id string) (fosite.Client, error) {
	c, err := s.registration(ctx, id)
	if err != nil {
		return nil, err
	}
	if s.redirect != "" && !slices.Contains(c.RedirectURIs, s.redirect) {
		for _, uri := range c.RedirectURIs {
			if redirectMatches(uri, s.redirect) {
				c.RedirectURIs = append(slices.Clone(c.RedirectURIs), s.redirect)
				break
			}
		}
	}
	return (Config{Clients: []Client{c}}).client(id, s.resource)
}
func (s *storage) registration(ctx context.Context, id string) (Client, error) {
	for _, c := range s.config.Clients {
		if c.ID == id {
			return c, nil
		}
	}
	if isMetadataClientID(id) {
		if !s.config.trustsMetadataURL(id) {
			return Client{}, clientError{clientUntrusted}
		}
		if s.tx == nil && s.fetch != nil {
			return s.metadataClient(ctx, id)
		}
	}
	r, err := s.q(ctx).Client(ctx, id)
	if err != nil {
		return Client{}, s.missing(ctx, id, err)
	}
	return Client{ID: r.ID, Name: r.Name, RedirectURIs: r.RedirectURIs}, nil
}

// missing tells a disabled client from an unknown one, for the sign-in page only.
func (s *storage) missing(ctx context.Context, id string, err error) error {
	if s.fetch == nil || !errors.Is(err, pgx.ErrNoRows) {
		return lookupError(err)
	}
	rec, err := s.q(ctx).ClientRecord(ctx, id)
	if err != nil {
		return lookupError(err)
	}
	if !rec.Enabled {
		return clientError{clientDisabled}
	}
	return clientError{clientUnknown}
}
func lookupError(err error) error {
	if authfail.Outage(err) {
		return unavailableError{err}
	}
	return fosite.ErrNotFound
}
func (s *storage) metadataClient(ctx context.Context, id string) (Client, error) {
	rec, err := s.q(ctx).ClientRecord(ctx, id)
	cached := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Client{}, lookupError(err)
	}
	if cached {
		if !rec.Enabled {
			return Client{}, clientError{clientDisabled}
		}
		if rec.Source != "metadata_document" || (rec.MetadataExpiresAt != nil && time.Now().Before(*rec.MetadataExpiresAt)) {
			return Client{ID: rec.ID, Name: rec.Name, RedirectURIs: rec.RedirectURIs}, nil
		}
	}
	c, ttl, err := s.fetch(ctx, id)
	if err != nil {
		s.log.Warn("MCP client metadata fetch failed", "client_id", id, "transient", isTransient(err), "error", err.Error())
		refusal := metadataRefusal(err)
		if refusal == clientUnreachable {
			s.auditMetadata(ctx, store.MCPEventClientMetadataUnreachable, id, publicFailure(err))
		}
		if cached && isTransient(err) && (rec.MetadataExpiresAt == nil || time.Now().Before(rec.MetadataExpiresAt.Add(cimdMaxStale))) {
			return Client{ID: rec.ID, Name: rec.Name, RedirectURIs: rec.RedirectURIs}, nil
		}
		if cached && isInvalid(err) {
			s.invalidateMetadataClient(ctx, id, err)
		}
		if isRejected(err) || (isInvalid(err) && !cached) {
			s.auditMetadata(ctx, store.MCPEventClientMetadataRejected, id, err.Error())
		}
		return Client{}, clientError{refusal}
	}
	announce, saving := func(Client, string) {}, ctx
	if !cached && s.reserve != nil {
		added, release, ok := s.reserve(ctx)
		defer release()
		if !ok {
			// Another request may have stored the client meanwhile. A known client needs no place.
			if _, err := s.q(ctx).ClientRecord(ctx, id); errors.Is(err, pgx.ErrNoRows) {
				return Client{}, clientError{clientBusy}
			} else if err != nil {
				return Client{}, lookupError(err)
			}
		}
		var saved context.CancelFunc
		saving, saved = savingContext(ctx)
		defer saved()
		announce = added
	}
	enabled, added, err := s.q(ctx).UpsertMetadataClient(saving, id, c.Name, c.RedirectURIs, time.Now().Add(ttl))
	if errors.Is(err, pgx.ErrNoRows) {
		r, err := s.q(ctx).Client(ctx, id)
		if err != nil {
			return Client{}, s.missing(ctx, id, err)
		}
		return Client{ID: r.ID, Name: r.Name, RedirectURIs: r.RedirectURIs}, nil
	}
	if err != nil {
		return Client{}, lookupError(err)
	}
	if added {
		announce(c, SourceMetadataDocument)
	}
	if !enabled {
		return Client{}, clientError{clientDisabled}
	}
	return c, nil
}
func (s *storage) invalidateMetadataClient(ctx context.Context, id string, cause error) {
	ip, _ := ctx.Value(requestIPKey{}).(string)
	actor, _ := ctx.Value(middleware.UserIDKey).(string)
	e := store.MCPAuditEntry{ActorID: actor, ClientID: id, Event: store.MCPEventClientMetadataInvalid, Detail: cause.Error(), IP: ip}
	n, err := store.NewMCPAdminStore(s.db).RevokeClientGrants(ctx, e)
	if err != nil {
		s.log.Error("MCP grant revocation for an invalid client metadata document failed", "client_id", id, "error", err)
		return
	}
	if n == 0 {
		s.auditMetadata(ctx, e.Event, id, e.Detail)
		return
	}
	s.log.Warn("MCP client metadata document became invalid; grants revoked", "client_id", id, "revoked", n)
}
func metadataRefusal(err error) clientRefusal {
	switch {
	case errors.Is(err, errFetchBudget):
		return clientBusy
	case isRejected(err), isInvalid(err):
		return clientRejected
	}
	return clientUnreachable
}
func (s *storage) auditMetadata(ctx context.Context, event, id, detail string) {
	ip, _ := ctx.Value(requestIPKey{}).(string)
	actor, _ := ctx.Value(middleware.UserIDKey).(string)
	e := store.MCPAuditEntry{ActorID: actor, ClientID: id, Event: event, Detail: detail, IP: ip}
	if _, err := store.NewMCPAdminStore(s.db).AuditClientOncePerDay(ctx, e); err != nil {
		s.log.Error("MCP audit write failed", "event", e.Event, "client_id", id, "error", err)
	}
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
	return s.q(ctx).PutSession(ctx, kind, signature, r.GetID(), b, expires)
}
func (s *storage) get(ctx context.Context, kind, signature string) (fosite.Requester, error) {
	b, active, err := s.q(ctx).Session(ctx, kind, signature, s.resource)
	if err != nil && !authfail.Outage(err) {
		return nil, fosite.ErrNotFound
	}
	if err != nil {
		return nil, unavailableError{err}
	}
	r := fosite.NewRequest()
	r.Session = &fosite.DefaultSession{}
	if err = json.Unmarshal(b, r); err != nil {
		return nil, err
	}
	if s.requestClient != "" && r.Client.GetID() != s.requestClient {
		return nil, fosite.ErrNotFound
	}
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
	return s.q(ctx).DeleteSession(ctx, kind, signature)
}
func (s *storage) CreateAuthorizeCodeSession(c context.Context, k string, r fosite.Requester) error {
	return s.put(c, "code", k, r)
}
func (s *storage) GetAuthorizeCodeSession(c context.Context, k string, _ fosite.Session) (fosite.Requester, error) {
	return s.get(c, "code", k)
}
func (s *storage) InvalidateAuthorizeCodeSession(c context.Context, k string) error {
	n, err := s.q(c).InvalidateCode(c, k)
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

// Consumed refresh signatures are kept until the grant expires so a replay revokes the grant.
func (s *storage) CreateRefreshTokenSession(c context.Context, k, _ string, r fosite.Requester) error {
	return s.put(c, "refresh", k, r)
}
func (s *storage) GetRefreshTokenSession(c context.Context, k string, _ fosite.Session) (fosite.Requester, error) {
	return s.get(c, "refresh", k)
}
func (s *storage) DeleteRefreshTokenSession(c context.Context, k string) error {
	return s.q(c).DeactivateRefresh(c, k)
}
func (s *storage) RotateRefreshToken(c context.Context, id, k string) error {
	n, err := s.q(c).RotateRefresh(c, id, k)
	if err != nil {
		return err
	}
	if n != 1 {
		return fosite.ErrInactiveToken
	}
	return s.q(c).DeactivateGrantAccess(c, id)
}
func (s *storage) RevokeRefreshToken(c context.Context, id string) error {
	return s.RevokeAccessToken(c, id)
}
func (s *storage) RevokeAccessToken(c context.Context, id string) error {
	err := s.q(c).RevokeGrant(c, id)
	if err == nil {
		s.revoked, s.revokedGrant = true, id
	}
	return err
}
