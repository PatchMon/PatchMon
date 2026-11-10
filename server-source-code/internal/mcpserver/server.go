package mcpserver

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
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
	config Config
	db     database.DBProvider
	log    *slog.Logger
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
	cfg := &fosite.Config{GlobalSecret: s.config.Secret, AccessTokenLifespan: time.Hour, AuthorizeCodeLifespan: 5 * time.Minute, EnforcePKCE: true, EnablePKCEPlainChallengeMethod: false, ScopeStrategy: fosite.ExactScopeStrategy, TokenURL: strings.TrimSuffix(st.resource, Endpoint) + "/oauth/token", RefreshTokenScopes: []string{"offline_access"}}
	return compose.Compose(cfg, st, compose.NewOAuth2HMACStrategy(cfg), compose.OAuth2AuthorizeExplicitFactory, compose.OAuth2PKCEFactory, compose.OAuth2TokenIntrospectionFactory, compose.OAuth2TokenRevocationFactory)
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
	writeJSON(w, 200, map[string]any{"issuer": issuer, "authorization_response_iss_parameter_supported": true, "authorization_endpoint": issuer + "/oauth/authorize", "token_endpoint": issuer + "/oauth/token", "revocation_endpoint": issuer + "/oauth/revoke", "response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code"}, "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"}, "scopes_supported": scopes})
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
	if r.PostForm.Get("grant_type") != "authorization_code" || !validResource(r.PostForm, st.resource) {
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
	response, err := p.NewAccessResponse(r.Context(), ar)
	if err != nil {
		p.WriteAccessError(r.Context(), w, ar, err)
		return
	}
	// Before exchange the grant includes the code-redemption window. Once an
	// access token exists, show and enforce its actual expiry in grant management.
	if _, err = st.exec(r.Context(), `UPDATE mcp_oauth_grants SET expires_at=$1 WHERE id=$2`, ar.GetSession().GetExpiresAt(fosite.AccessToken), ar.GetID()); err != nil {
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
