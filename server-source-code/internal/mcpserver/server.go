package mcpserver

import (
	"context"
	"encoding/json"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/ory/fosite"
	"github.com/ory/fosite/compose"
)

const Endpoint = "/mcp"

const maxCredentialLength = 512

type Server struct {
	patching  PatchExecutor
	events    EventRaiser
	sources   sources
	slots     callSlots
	config    Config
	db        database.DBProvider
	log       *slog.Logger
	gate      gateState
	cimd      *cimdDialer
	purges    purgeThrottle
	cimdCache cimdCache
}

func New(c Config, db database.DBProvider, log *slog.Logger) (*Server, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	if log == nil {
		log = slog.Default()
	}
	return &Server{config: c, db: db, log: log, slots: callSlots{wait: slotWait, limits: slotLimits}, cimd: &cimdDialer{}}, nil
}
func (s *Server) issuer(ctx context.Context) string {
	if entry := hostctx.EntryFromContext(ctx); entry != nil {
		return "https://" + entry.Host
	}
	return s.config.Issuer
}

// configFor leaves the apps in MCP_CLIENTS to whoever runs the server: a workspace registers its own.
func (s *Server) configFor(ctx context.Context) Config {
	c := s.config
	if hostctx.KindOf(ctx) == hostctx.KindWorkspace {
		c.Clients = nil
	}
	return c
}
func (s *Server) storage(r *http.Request) *storage {
	return &storage{db: s.db.DB(r.Context()), config: s.configFor(r.Context()), resource: s.issuer(r.Context()) + Endpoint, log: s.log}
}
func (s *Server) fetchingStorage(r *http.Request) *storage {
	st := s.storage(r)
	st.fetch = s.cachedClientMetadata
	st.added = func(ctx context.Context, c Client) {
		actor, _ := ctx.Value(middleware.UserIDKey).(string)
		s.clientAdded(ctx, c, SourceMetadataDocument, actor)
	}
	return st
}
func (s *Server) provider(st *storage) fosite.OAuth2Provider {
	cfg := &fosite.Config{GlobalSecret: s.config.Secret, AccessTokenLifespan: time.Hour, RefreshTokenLifespan: 30 * 24 * time.Hour, AuthorizeCodeLifespan: 5 * time.Minute, EnforcePKCE: true, EnablePKCEPlainChallengeMethod: false, ScopeStrategy: fosite.ExactScopeStrategy, TokenURL: strings.TrimSuffix(st.resource, Endpoint) + "/oauth/token", RefreshTokenScopes: []string{OfflineAccess}}
	p := compose.Compose(cfg, st, compose.NewOAuth2HMACStrategy(cfg), compose.OAuth2AuthorizeExplicitFactory, compose.OAuth2PKCEFactory, compose.OAuth2RefreshTokenGrantFactory, compose.OAuth2TokenIntrospectionFactory, compose.OAuth2TokenRevocationFactory)
	cfg.ClientAuthenticationStrategy = refuseClientAssertions(p.(*fosite.Fosite).DefaultClientAuthenticationStrategy)
	return p
}

// Clients are public: assertions are refused before fosite parses them.
func refuseClientAssertions(next fosite.ClientAuthenticationStrategy) fosite.ClientAuthenticationStrategy {
	return func(ctx context.Context, r *http.Request, form url.Values) (fosite.Client, error) {
		if hasClientAssertion(r, form) {
			return nil, fosite.ErrInvalidClient.WithHint("Only public clients are supported; client assertions are not accepted.")
		}
		return next(ctx, r, form)
	}
}
func hasClientAssertion(r *http.Request, form url.Values) bool {
	query := r.URL.Query()
	for _, key := range []string{"client_assertion", "client_assertion_type"} {
		if form.Has(key) || query.Has(key) {
			return true
		}
	}
	return false
}
func formEncoded(r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mediaType == "application/x-www-form-urlencoded"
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
func unavailable(w http.ResponseWriter, err error) {
	w.Header().Set("Cache-Control", "no-store")
	authfail.WriteUnavailable(w, "mcp", err)
}
func (s *Server) Metadata(w http.ResponseWriter, r *http.Request) {
	issuer := s.issuer(r.Context())
	writeJSON(w, 200, map[string]any{"issuer": issuer, "authorization_response_iss_parameter_supported": true, "authorization_endpoint": issuer + "/oauth/authorize", "token_endpoint": issuer + "/oauth/token", "revocation_endpoint": issuer + "/oauth/revoke", "response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"}, "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"}, "scopes_supported": scopes, "client_id_metadata_document_supported": len(s.config.CIMDTrustedPrefixes) > 0})
}
func (s *Server) ResourceMetadata(w http.ResponseWriter, r *http.Request) {
	issuer := s.issuer(r.Context())
	writeJSON(w, 200, map[string]any{"resource": issuer + Endpoint, "authorization_servers": []string{issuer}, "scopes_supported": readScopes, "bearer_methods_supported": []string{"header"}})
}
func (s *Server) resourceMetadataURL(ctx context.Context) string {
	return s.issuer(ctx) + "/.well-known/oauth-protected-resource/mcp"
}
func (s *Server) challenge(w http.ResponseWriter, r *http.Request, presented bool) {
	value := `Bearer `
	if presented {
		value += `error="invalid_token", `
	}
	w.Header().Set("WWW-Authenticate", value+`scope="`+strings.Join(readScopes, " ")+`", resource_metadata="`+s.resourceMetadataURL(r.Context())+`"`)
	fail(w, 401, "invalid_token")
}
func (s *Server) insufficientScope(w http.ResponseWriter, r *http.Request, required []string) {
	w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope", scope="`+strings.Join(required, " ")+`", resource_metadata="`+s.resourceMetadataURL(r.Context())+`", error_description="Additional permission required for this tool"`)
	fail(w, 403, "insufficient_scope")
}
func canonicalResource(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") || u.Host == "" {
		return "", false
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + strings.TrimSuffix(u.EscapedPath(), "/"), true
}
func resourceMatches(raw, resource string) bool {
	got, ok := canonicalResource(raw)
	want, wantOK := canonicalResource(resource)
	return ok && wantOK && got == want
}
func validResource(form url.Values, resource string) bool {
	return len(form["resource"]) == 1 && resourceMatches(form.Get("resource"), resource)
}
func credentialTooLong(form url.Values) bool {
	for _, key := range []string{"code", "refresh_token", "token", "code_verifier"} {
		for _, v := range form[key] {
			if len(v) > maxCredentialLength {
				return true
			}
		}
	}
	return false
}
func (s *Server) Token(w http.ResponseWriter, r *http.Request) {
	if !formEncoded(r) {
		failOAuth(w, 400, "invalid_request", "The request is incomplete or not valid.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	if err := r.ParseForm(); err != nil {
		failOAuth(w, 400, "invalid_request", "The request is incomplete or not valid.")
		return
	}
	for _, values := range r.PostForm {
		if len(values) != 1 {
			failOAuth(w, 400, "invalid_request", "The request is incomplete or not valid.")
			return
		}
	}
	if len(r.URL.Query()) != 0 || credentialTooLong(r.PostForm) {
		failOAuth(w, 400, "invalid_request", "The request is incomplete or not valid.")
		return
	}
	if hasClientAssertion(r, r.PostForm) {
		failOAuth(w, 400, "invalid_client", "Only public clients are supported. Client assertions are not accepted.")
		return
	}
	st := s.storage(r)
	p := s.provider(st)
	st.requestClient = r.PostForm.Get("client_id")
	if st.requestClient == "" || r.Header.Get("Authorization") != "" {
		failOAuth(w, 400, "invalid_client", "Send client_id in the form body, without an Authorization header.")
		return
	}
	grantType := r.PostForm.Get("grant_type")
	resourceOK := validResource(r.PostForm, st.resource)
	if grantType == "refresh_token" && len(r.PostForm["resource"]) == 0 {
		resourceOK = true
	}
	if (grantType != "authorization_code" && grantType != "refresh_token") || !resourceOK {
		failOAuth(w, 400, "invalid_request", "The request is incomplete or not valid.")
		return
	}
	tx, err := st.begin(r.Context())
	if err != nil {
		failOAuth(w, 500, "server_error", problemServer.Description)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	ar, err := p.NewAccessRequest(r.Context(), r, &fosite.DefaultSession{})
	if err != nil {
		if st.revoked {
			if err := tx.Commit(r.Context()); err != nil {
				failOAuth(w, 500, "server_error", problemServer.Description)
				return
			}
			s.auditGrant(r.Context(), st.revokedGrant, "grant_replay_revoked", grantType+" reuse")
		}
		p.WriteAccessError(r.Context(), w, ar, err)
		return
	}
	granted := []string(ar.GetGrantedScopes())
	if _, err = authorizeQueries(r.Context(), tx.MCPOAuthQueries, ar.GetSession().GetSubject(), granted, granted...); err != nil {
		p.WriteAccessError(r.Context(), w, ar, fosite.ErrAccessDenied)
		return
	}
	if grantType == "refresh_token" && r.PostForm.Get("scope") != "" && !sameScopes(strings.Fields(r.PostForm.Get("scope")), ar.GetGrantedScopes()) {
		p.WriteAccessError(r.Context(), w, ar, fosite.ErrInvalidScope)
		return
	}
	if ar.GetGrantedScopes().Has(OfflineAccess) {
		expires, err := tx.GrantExpiry(r.Context(), ar.GetID())
		if err != nil {
			failOAuth(w, 500, "server_error", problemServer.Description)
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
	if err = tx.SetAccessGrantExpiry(r.Context(), ar.GetID(), ar.GetSession().GetExpiresAt(fosite.AccessToken)); err != nil {
		failOAuth(w, 500, "server_error", problemServer.Description)
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		failOAuth(w, 500, "server_error", problemServer.Description)
		return
	}
	userID, clientID := ar.GetSession().GetSubject(), ar.GetClient().GetID()
	if grantType == "refresh_token" {
		s.audit(r.Context(), userID, clientID, "grant_refreshed", "grant "+ar.GetID())
	}
	s.log.Info("MCP token issued", "user_id", userID, "client_id", clientID, "grant_type", grantType, "resource", st.resource)
	p.WriteAccessResponse(r.Context(), w, ar, response)
}
func (s *Server) Revoke(w http.ResponseWriter, r *http.Request) {
	if !formEncoded(r) {
		failOAuth(w, 400, "invalid_request", "The request is incomplete or not valid.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	if err := r.ParseForm(); err != nil || credentialTooLong(r.PostForm) {
		failOAuth(w, 400, "invalid_request", "The request is incomplete or not valid.")
		return
	}
	if hasClientAssertion(r, r.PostForm) {
		failOAuth(w, 400, "invalid_client", "Only public clients are supported. Client assertions are not accepted.")
		return
	}
	st := s.storage(r)
	p := s.provider(st)
	err := p.NewRevocationRequest(r.Context(), r)
	if err == nil && st.revoked {
		s.auditGrant(r.Context(), st.revokedGrant, "grant_revoked", "revocation endpoint")
	}
	p.WriteRevocationResponse(r.Context(), w, err)
}
func (s *Server) auditGrant(ctx context.Context, grantID, event, detail string) {
	userID, clientID, err := store.NewMCPOAuthStore(s.db).Conn(ctx).GrantOwner(ctx, grantID)
	if err != nil {
		s.log.Warn("MCP grant owner lookup failed", "grant_id", grantID, "event", event, "error", err)
		return
	}
	s.audit(ctx, userID, clientID, event, detail+"; grant "+grantID)
}

func sameScopes(a, b []string) bool {
	a = slices.Clone(a)
	b = slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
}
