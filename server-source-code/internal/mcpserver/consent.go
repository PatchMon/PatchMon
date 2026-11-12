package mcpserver

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/ory/fosite"
)

var consentPage = template.Must(template.New("consent").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Connect to PatchMon</title><body><main><h1>Connect to PatchMon</h1>{{if .Login}}<p>Sign in to PatchMon, then return to this page to continue connecting the application.</p><p><a href="/login" target="_blank" rel="noopener">Sign in to PatchMon</a></p><a href="">Continue</a>{{else}}<p><strong>{{.Client}}</strong> is requesting access as <strong>{{.User}}</strong>.</p><ul>{{range .Scopes}}<li>{{.}}</li>{{end}}</ul><p>Access tokens last one hour. If continued access is requested, the connection can renew for up to 30 days without another sign-in. Access remains limited by your current PatchMon permissions. Manage or revoke access from <a href="/oauth/connections" target="_blank" rel="noopener">Connected applications</a>.</p><p>Return address: <code>{{.Redirect}}</code></p><form method="post" action="/oauth/authorize"><input type="hidden" name="consent" value="{{.ID}}"><button name="decision" value="allow">Allow access</button> <button name="decision" value="deny">Cancel</button></form>{{end}}</main></body></html>`))

func securityHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	// no-referrer makes native browser form POSTs send Origin: null, breaking
	// the consent/revocation CSRF check. Send only the origin, never OAuth query data.
	w.Header().Set("Referrer-Policy", "strict-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
}

// AuthorizationEntry uses PatchMon's normal session authentication and account
// setup requirements. OAuth clients never receive the browser's session token.
func (s *Server) AuthorizationEntry(auth func(http.Handler) http.Handler) http.Handler {
	protected := auth(http.HandlerFunc(s.Authorize))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		securityHeaders(w)
		if r.Method == http.MethodGet {
			if _, err := r.Cookie("token"); err != nil && r.Header.Get("Authorization") == "" {
				_ = consentPage.Execute(w, map[string]any{"Login": true})
				return
			}
		}
		protected.ServeHTTP(w, r)
	})
}
func (s *Server) Authorize(w http.ResponseWriter, r *http.Request) {
	securityHeaders(w)
	w = &issuerResponseWriter{ResponseWriter: w, issuer: s.issuer(r.Context())}
	ctx := r.Context()
	userID, _ := ctx.Value(middleware.UserIDKey).(string)
	sessionID, _ := ctx.Value(middleware.SessionIDKey).(string)
	if userID == "" || sessionID == "" {
		fail(w, 401, "unauthorized")
		return
	}
	st := s.storage(r)
	p := s.provider(st)
	query := r.URL.Query()
	if r.Method == http.MethodPost {
		// A same-origin form plus a random, session-bound one-use intent prevents
		// consent CSRF. OAuth state remains the client's own callback protection.
		if r.Header.Get("Origin") != s.issuer(ctx) {
			fail(w, 403, "invalid_origin")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16384)
		if err := r.ParseForm(); err != nil {
			fail(w, 400, "invalid_request")
			return
		}
		var raw string
		err := st.row(ctx, `DELETE FROM mcp_oauth_consents WHERE id=$1 AND user_id=$2 AND session_id=$3 AND expires_at>now() RETURNING request_query`, r.PostForm.Get("consent"), userID, sessionID).Scan(&raw)
		if err != nil {
			fail(w, 400, "invalid_consent")
			return
		}
		query, _ = url.ParseQuery(raw)
	}
	// Reject duplicate parameters, unapproved redirect URLs, and resources before
	// presenting consent. Fosite performs protocol/client validation below.
	for _, values := range query {
		if len(values) != 1 {
			fail(w, 400, "invalid_request")
			return
		}
	}
	if !validResource(query, st.resource) || query.Get("code_challenge_method") != "S256" || len(query.Get("code_challenge")) != 43 || len(query.Get("scope")) == 0 {
		fail(w, 400, "invalid_request")
		return
	}
	client, err := st.GetClient(ctx, query.Get("client_id"))
	if err != nil {
		fail(w, 400, "invalid_client")
		return
	}
	matched := false
	for _, uri := range client.GetRedirectURIs() {
		if redirectMatches(uri, query.Get("redirect_uri")) {
			matched = true
		}
	}
	if !matched {
		fail(w, 400, "invalid_redirect_uri")
		return
	}
	input := r.Clone(ctx)
	copyURL := *r.URL
	copyURL.RawQuery = query.Encode()
	input.URL = &copyURL
	input.Method = http.MethodGet
	input.Body = http.NoBody
	input.Form = nil
	input.PostForm = nil
	ar, err := p.NewAuthorizeRequest(ctx, input)
	if err != nil {
		p.WriteAuthorizeError(ctx, w, ar, err)
		return
	}
	// Chromium applies form-action to the POST's redirect chain too. Permit the
	// already validated callback origin, otherwise Allow/Cancel succeeds on the
	// server but the browser blocks the redirect to the OAuth client.
	callback := ar.GetRedirectURI()
	w.Header().Set("Content-Security-Policy", "default-src 'none'; form-action 'self' "+callback.Scheme+"://"+callback.Host+"; frame-ancestors 'none'; base-uri 'none'")
	requested := []string(ar.GetRequestedScopes())
	u, err := authorize(ctx, s.db, userID, requested, requested...)
	if err != nil {
		fail(w, 403, "insufficient_permissions")
		return
	}
	if r.Method == http.MethodGet {
		if _, err := st.exec(ctx, `DELETE FROM mcp_oauth_consents WHERE expires_at<now()`); err != nil {
			fail(w, 500, "server_error")
			return
		}
		if _, err := st.exec(ctx, `DELETE FROM mcp_oauth_grants WHERE expires_at<now()`); err != nil {
			fail(w, 500, "server_error")
			return
		}
		id := base64.RawURLEncoding.EncodeToString(randomBytes())
		if _, err = st.exec(ctx, `INSERT INTO mcp_oauth_consents(id,user_id,session_id,request_query,expires_at) VALUES($1,$2,$3,$4,$5)`, id, userID, sessionID, query.Encode(), time.Now().Add(10*time.Minute)); err != nil {
			fail(w, 500, "server_error")
			return
		}
		name := client.GetID()
		if registration, err := st.registration(ctx, name); err == nil {
			name = registration.Name
		}

		labels := []string{}
		for _, scope := range requested {
			switch scope {
			case OfflineAccess:
				labels = append(labels, "Stay connected for up to 30 days without signing in again")
			case HostsRead:
				labels = append(labels, "Read host details and reporting status")
			case PatchingRead:
				labels = append(labels, "Preview selected updates and read patch job status")
			case PatchingWrite:
				labels = append(labels, "Install selected updates on hosts using your patching permissions (changes hosts)")
			case RepositoriesRead:
				labels = append(labels, "Read repository names and configuration status")
			case PackagesRead:
				labels = append(labels, "Read installed packages and pending updates")
			}
		}
		_ = consentPage.Execute(w, map[string]any{"Client": name, "User": u.Username, "Scopes": labels, "Redirect": query.Get("redirect_uri"), "ID": id})
		return
	}
	if r.PostForm.Get("decision") != "allow" {
		p.WriteAuthorizeError(ctx, w, ar, fosite.ErrAccessDenied)
		return
	}
	for _, scope := range requested {
		ar.GrantScope(scope)
	}
	ar.GrantAudience(st.resource)
	b, _ := json.Marshal(requested)
	tx, err := st.db.Begin(ctx)
	if err != nil {
		fail(w, 500, "server_error")
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	st.tx = tx
	if _, err := st.GetClient(ctx, client.GetID()); err != nil {
		fail(w, 400, "invalid_client")
		return
	}
	expires := time.Now().Add(time.Hour + 5*time.Minute)
	if ar.GetGrantedScopes().Has(OfflineAccess) {
		expires = time.Now().Add(30 * 24 * time.Hour)
	}
	if _, err = st.exec(ctx, `INSERT INTO mcp_oauth_grants(id,user_id,client_id,resource,scopes,expires_at) VALUES($1,$2,$3,$4,$5,$6)`, ar.GetID(), userID, client.GetID(), st.resource, b, expires); err != nil {
		fail(w, 500, "server_error")
		return
	}
	response, err := p.NewAuthorizeResponse(ctx, ar, &fosite.DefaultSession{Subject: userID, Username: u.Username})
	if err != nil {
		p.WriteAuthorizeError(ctx, w, ar, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail(w, 500, "server_error")
		return
	}
	response.AddParameter("iss", s.issuer(ctx))
	s.log.Info("MCP consent granted", "user_id", userID, "client_id", client.GetID(), "scopes", strings.Join(requested, " "), "resource", st.resource)
	p.WriteAuthorizeResponse(ctx, w, ar, response)
}
func randomBytes() []byte { b := make([]byte, 32); _, _ = rand.Read(b); return b }

// Grants lists and revokes only the signed-in user's application grants.
func (s *Server) Grants(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	if userID == "" {
		fail(w, 401, "unauthorized")
		return
	}
	st := s.storage(r)
	if r.Method == http.MethodDelete {
		if r.Header.Get("Origin") != s.issuer(r.Context()) {
			fail(w, 403, "invalid_origin")
			return
		}
		n, err := st.exec(r.Context(), `UPDATE mcp_oauth_grants SET revoked_at=now() WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL`, r.URL.Query().Get("id"), userID)
		if err != nil {
			fail(w, 500, "server_error")
			return
		}
		if n > 0 {
			s.log.Info("MCP access revoked", "user_id", userID, "grant_id", r.URL.Query().Get("id"), "resource", st.resource)
		}
		writeJSON(w, 200, map[string]bool{"revoked": true})
		return
	}
	rows, err := st.db.Raw(r.Context(), `SELECT id,client_id,scopes,created_at,expires_at FROM mcp_oauth_grants WHERE user_id=$1 AND revoked_at IS NULL AND expires_at>now() ORDER BY created_at DESC LIMIT 100`, userID)
	if err != nil {
		fail(w, 500, "server_error")
		return
	}
	defer rows.Close()
	type grant struct {
		ID        string          `json:"id"`
		ClientID  string          `json:"client_id"`
		Scopes    json.RawMessage `json:"scopes"`
		CreatedAt time.Time       `json:"created_at"`
		ExpiresAt time.Time       `json:"expires_at"`
	}
	out := []grant{}
	for rows.Next() {
		var g grant
		if err := rows.Scan(&g.ID, &g.ClientID, &g.Scopes, &g.CreatedAt, &g.ExpiresAt); err != nil {
			fail(w, 500, "server_error")
			return
		}
		out = append(out, g)
	}
	if rows.Err() != nil {
		fail(w, 500, "server_error")
		return
	}
	writeJSON(w, 200, out)
}

// Include RFC 9207 issuer identification on both successful and error callbacks.
type issuerResponseWriter struct {
	http.ResponseWriter
	issuer string
}

func (w *issuerResponseWriter) WriteHeader(status int) {
	if location := w.Header().Get("Location"); location != "" {
		if u, err := url.Parse(location); err == nil {
			q := u.Query()
			q.Set("iss", w.issuer)
			u.RawQuery = q.Encode()
			w.Header().Set("Location", u.String())
		}
	}
	w.ResponseWriter.WriteHeader(status)
}
