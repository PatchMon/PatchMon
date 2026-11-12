package mcpserver

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/ory/fosite"
	"github.com/ory/fosite/compose"
)

const Endpoint = "/mcp"

// Server adds MCP and delegated authorization to the existing PatchMon process.
type Server struct {
	patching PatchExecutor
	config   Config
	db       database.DBProvider
	log      *slog.Logger
}

func New(c Config, db database.DBProvider, log *slog.Logger) (*Server, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	if log == nil {
		log = slog.Default()
	}
	return &Server{config: c, db: db, log: log}, nil
}
func (s *Server) issuer(ctx context.Context) string {
	if entry := hostctx.EntryFromContext(ctx); entry != nil {
		return "https://" + entry.Host
	}
	return s.config.Issuer
}
func (s *Server) storage(r *http.Request) *storage {
	return &storage{db: s.db.DB(r.Context()), config: s.config, resource: s.issuer(r.Context()) + Endpoint}
}
func (s *Server) provider(st *storage) fosite.OAuth2Provider {
	cfg := &fosite.Config{GlobalSecret: s.config.Secret, AccessTokenLifespan: time.Hour, RefreshTokenLifespan: 30 * 24 * time.Hour, AuthorizeCodeLifespan: 5 * time.Minute, EnforcePKCE: true, EnablePKCEPlainChallengeMethod: false, ScopeStrategy: fosite.ExactScopeStrategy, TokenURL: strings.TrimSuffix(st.resource, Endpoint) + "/oauth/token", RefreshTokenScopes: []string{"offline_access"}}
	return compose.Compose(cfg, st, compose.NewOAuth2HMACStrategy(cfg), compose.OAuth2AuthorizeExplicitFactory, compose.OAuth2PKCEFactory, compose.OAuth2RefreshTokenGrantFactory, compose.OAuth2TokenIntrospectionFactory, compose.OAuth2TokenRevocationFactory)
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
func (s *Server) Metadata(w http.ResponseWriter, r *http.Request) {
	issuer := s.issuer(r.Context())
	writeJSON(w, 200, map[string]any{"issuer": issuer, "authorization_response_iss_parameter_supported": true, "authorization_endpoint": issuer + "/oauth/authorize", "token_endpoint": issuer + "/oauth/token", "revocation_endpoint": issuer + "/oauth/revoke", "response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"}, "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"}, "scopes_supported": scopes})
}
func (s *Server) ResourceMetadata(w http.ResponseWriter, r *http.Request) {
	issuer := s.issuer(r.Context())
	writeJSON(w, 200, map[string]any{"resource": issuer + Endpoint, "authorization_servers": []string{issuer}, "scopes_supported": scopes, "bearer_methods_supported": []string{"header"}})
}
func (s *Server) challenge(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+s.issuer(r.Context())+`/.well-known/oauth-protected-resource/mcp"`)
	fail(w, 401, "invalid_token")
}
func validResource(form url.Values, resource string) bool {
	return len(form["resource"]) == 1 && form.Get("resource") == resource
}
func (s *Server) Token(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	if err := r.ParseForm(); err != nil {
		fail(w, 400, "invalid_request")
		return
	}
	for _, values := range r.PostForm {
		if len(values) != 1 {
			fail(w, 400, "invalid_request")
			return
		}
	}
	if len(r.URL.Query()) != 0 {
		fail(w, 400, "invalid_request")
		return
	}
	st := s.storage(r)
	p := s.provider(st)
	st.requestClient = r.PostForm.Get("client_id")
	// Registered clients are public: only the advertised "none" authentication
	// method is supported. Resolve the client before any replay side effects.
	if st.requestClient == "" || r.Header.Get("Authorization") != "" {
		fail(w, 400, "invalid_client")
		return
	}
	grantType := r.PostForm.Get("grant_type")
	resourceOK := validResource(r.PostForm, st.resource)
	// RFC 8707 allows refresh to omit resource and inherit the original audience.
	// Storage still requires the exact resolved tenant resource on every lookup.
	if grantType == "refresh_token" && len(r.PostForm["resource"]) == 0 {
		resourceOK = true
	}
	if (grantType != "authorization_code" && grantType != "refresh_token") || !resourceOK {
		fail(w, 400, "invalid_request")
		return
	}
	tx, err := st.db.Begin(r.Context())
	if err != nil {
		fail(w, 500, "server_error")
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	st.tx = tx
	ar, err := p.NewAccessRequest(r.Context(), r, &fosite.DefaultSession{})
	if err != nil {
		// Reusing an authorization code invalidates its existing grant. Commit only
		// that explicit revocation; roll back failed PKCE attempts and other errors.
		if st.revoked {
			if err := tx.Commit(r.Context()); err != nil {
				fail(w, 500, "server_error")
				return
			}
		}
		p.WriteAccessError(r.Context(), w, ar, err)
		return
	}
	if _, err = authorizeQueries(r.Context(), st.db.Queries.WithTx(tx), ar.GetSession().GetSubject(), ar.GetRequestedScopes(), ar.GetRequestedScopes()...); err != nil {
		p.WriteAccessError(r.Context(), w, ar, fosite.ErrAccessDenied)
		return
	}
	// Keep a fixed 30-day grant lifetime, even when the library rotates tokens.
	// Reject scope changes rather than silently ignoring a refresh scope request.
	if grantType == "refresh_token" && r.PostForm.Get("scope") != "" && !sameScopes(strings.Fields(r.PostForm.Get("scope")), ar.GetGrantedScopes()) {
		p.WriteAccessError(r.Context(), w, ar, fosite.ErrInvalidScope)
		return
	}
	if ar.GetGrantedScopes().Has(OfflineAccess) {
		var expires time.Time
		if err := st.row(r.Context(), `SELECT expires_at FROM mcp_oauth_grants WHERE id=$1`, ar.GetID()).Scan(&expires); err != nil {
			fail(w, 500, "server_error")
			return
		}
		ar.GetSession().SetExpiresAt(fosite.RefreshToken, expires)
		if ar.GetSession().GetExpiresAt(fosite.AccessToken).After(expires) {
			ar.GetSession().SetExpiresAt(fosite.AccessToken, expires)
		}
	}
	response, err := p.NewAccessResponse(r.Context(), ar)
	if err != nil {
		p.WriteAccessError(r.Context(), w, ar, err)
		return
	}
	response.SetExpiresIn(time.Until(ar.GetSession().GetExpiresAt(fosite.AccessToken)))
	// Before exchange the grant includes the code-redemption window. Once an
	// access token exists, show and enforce its actual expiry in grant management.
	if _, err = st.exec(r.Context(), `UPDATE mcp_oauth_grants SET expires_at=$1 WHERE id=$2 AND NOT (scopes ? 'offline_access')`, ar.GetSession().GetExpiresAt(fosite.AccessToken), ar.GetID()); err != nil {
		fail(w, 500, "server_error")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		fail(w, 500, "server_error")
		return
	}
	s.log.Info("MCP token issued", "user_id", ar.GetSession().GetSubject(), "client_id", ar.GetClient().GetID(), "resource", st.resource)
	p.WriteAccessResponse(r.Context(), w, ar, response)
}
func (s *Server) Revoke(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	st := s.storage(r)
	p := s.provider(st)
	err := p.NewRevocationRequest(r.Context(), r)
	p.WriteRevocationResponse(r.Context(), w, err)
}

// Scope values are sets; ordering and repeated whitespace carry no meaning.
func sameScopes(a, b []string) bool {
	a = slices.Clone(a)
	b = slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
}
