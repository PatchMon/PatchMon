package mcpserver

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/ory/fosite"
)

const consentStyle = `:root{color-scheme:light dark;--bg:#0f172a;--card:#fff;--text:#0f172a;--muted:#475569;--border:#e2e8f0;--code:#f1f5f9;--primary:#2563eb;--primary-hover:#1d4ed8;--warn-bg:#fffbeb;--warn-text:#92400e}@media (prefers-color-scheme:dark){:root{--card:#1e293b;--text:#f8fafc;--muted:#cbd5e1;--border:#334155;--code:#0f172a;--warn-bg:#451a03;--warn-text:#fde68a}}*{box-sizing:border-box}body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:16px;background:var(--bg);color:var(--text);font:15px/1.5 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}main{width:100%;max-width:520px;background:var(--card);border:1px solid var(--border);border-radius:12px;padding:32px;box-shadow:0 10px 30px rgba(0,0,0,.35)}h1{margin:0 0 16px;font-size:22px}p,li{color:var(--muted)}strong{color:var(--text)}ul{padding-left:20px}code{display:block;padding:8px 10px;border-radius:6px;background:var(--code);color:var(--text);word-break:break-all;font-size:13px}li{margin:8px 0}li code{margin-top:6px}a{color:inherit}[role=alert]{padding:12px;border-radius:8px;background:var(--warn-bg);color:var(--warn-text)}[role=alert] strong{color:inherit}form{display:flex;flex-wrap:wrap;gap:12px;margin-top:24px}button{flex:1 1 auto;min-height:44px;padding:10px 16px;border-radius:8px;border:1px solid var(--border);background:transparent;color:var(--text);font:inherit;font-weight:600;cursor:pointer}button[value=allow]{background:var(--primary);border-color:var(--primary);color:#fff}button[value=allow]:hover{background:var(--primary-hover)}`

var consentStyleHash = func() string {
	sum := sha256.Sum256([]byte(consentStyle))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}()

var consentPage = template.Must(template.New("consent").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Connect to PatchMon</title><style>` + consentStyle + `</style><body><main><h1>Connect to PatchMon</h1><p><strong>{{.Client}}</strong> is requesting access to the PatchMon instance <strong>{{.Instance}}</strong> as <strong>{{.User}}</strong>.</p>{{if .MetadataURL}}<p>Client identity document:</p><p><code>{{.MetadataURL}}</code></p>{{end}}<ul>{{range .Scopes}}<li>{{.}}</li>{{end}}</ul>{{if .Dropped}}<p>Not included, because your role or this instance's settings do not allow it:</p><ul>{{range .Dropped}}<li>{{.}}</li>{{end}}</ul>{{end}}<p>Access tokens last one hour. If continued access is requested, the connection can renew for up to 30 days without another sign-in. Access remains limited by your current PatchMon permissions. You can revoke access at any time from Connected applications in your PatchMon profile.</p><p>Return address:</p><p><code>{{.Redirect}}</code></p>{{if .Loopback}}<p role="alert"><strong>Warning:</strong> this address is on your own device, so any program running on this computer could receive the access. Only continue if you started this connection yourself from an application on this computer.</p>{{end}}<form method="post" action="/oauth/authorize"><input type="hidden" name="consent" value="{{.ID}}"><button name="decision" value="deny">Cancel</button><button name="decision" value="allow">Allow access</button></form></main></body></html>`))

func consentCSP(formAction string) string {
	return "default-src 'none'; style-src " + consentStyleHash + "; form-action " + formAction + "; frame-ancestors 'none'; base-uri 'none'"
}

func securityHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	// no-referrer makes form POSTs send Origin: null and breaks the CSRF origin check.
	w.Header().Set("Referrer-Policy", "strict-origin")
	w.Header().Set("Content-Security-Policy", consentCSP("'self'"))
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
}

const maxAuthorizeQuery = 4096 - len("/oauth/authorize?")

func loginLocation(r *http.Request) string {
	return "/login?return_to=" + url.QueryEscape("/oauth/authorize?"+r.URL.RawQuery)
}

type signedOutWriter struct {
	http.ResponseWriter
	signedOut func(http.ResponseWriter)
	reached   bool
	answered  bool
}

func (w *signedOutWriter) WriteHeader(status int) {
	if !w.reached && status == http.StatusUnauthorized {
		w.answered = true
		w.signedOut(w.ResponseWriter)
		return
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *signedOutWriter) Write(b []byte) (int, error) {
	if w.answered {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

func (s *Server) AuthorizationEntry(auth func(http.Handler) http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		securityHeaders(w)
		get := r.Method == http.MethodGet
		if !get && !wantsHTML(r) {
			auth(http.HandlerFunc(s.Authorize)).ServeHTTP(w, r)
			return
		}
		signedOut := func(w http.ResponseWriter) { writeProblem(w, r, problemSignedOut) }
		if get {
			if len(r.URL.RawQuery) > maxAuthorizeQuery {
				writeProblem(w, r, problemRequest)
				return
			}
			signedOut = func(w http.ResponseWriter) {
				w.Header().Del("Content-Type")
				w.Header().Del("X-Content-Type-Options")
				w.Header().Set("Location", loginLocation(r))
				w.WriteHeader(http.StatusFound)
			}
			if _, err := r.Cookie("token"); err != nil && r.Header.Get("Authorization") == "" {
				w.Header().Set("Location", loginLocation(r))
				w.WriteHeader(http.StatusFound)
				return
			}
		}
		sw := &signedOutWriter{ResponseWriter: w, signedOut: signedOut}
		auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sw.reached = true
			s.Authorize(w, r)
		})).ServeHTTP(sw, r)
	})
}

func scopeLabel(scope string) string {
	switch scope {
	case OfflineAccess:
		return "Stay connected for up to 30 days without signing in again"
	case HostsRead:
		return "Read host details and reporting status"
	case PatchingRead:
		return "Preview selected updates, and read all patch runs, who requested and approved them, and the rules for patching each host"
	case PatchingWrite:
		return "Install selected updates on hosts using your patching permissions (changes hosts)"
	case RepositoriesRead:
		return "Read repository names and configuration status"
	case PackagesRead:
		return "Read installed packages and pending updates"
	}
	return scope
}

func scopeLabels(list []string) []string {
	out := []string{}
	for _, scope := range list {
		out = append(out, scopeLabel(scope))
	}
	return out
}

func hasResourceScope(list []string) bool {
	for _, scope := range list {
		if scope != OfflineAccess {
			return true
		}
	}
	return false
}

func (s *Server) Authorize(w http.ResponseWriter, r *http.Request) {
	securityHeaders(w)
	w = &issuerResponseWriter{ResponseWriter: w, issuer: s.issuer(r.Context())}
	ctx := r.Context()
	userID, _ := ctx.Value(middleware.UserIDKey).(string)
	sessionID, _ := ctx.Value(middleware.SessionIDKey).(string)
	if userID == "" || sessionID == "" {
		writeProblem(w, r, problemSignedOut)
		return
	}
	st := s.fetchingStorage(r)
	p := s.provider(st)
	query := r.URL.Query()
	if r.Method == http.MethodPost {
		if r.Header.Get("Origin") != s.issuer(ctx) {
			writeProblem(w, r, problemOrigin)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16384)
		if err := r.ParseForm(); err != nil {
			writeProblem(w, r, problemRequest)
			return
		}
		raw, err := st.q(ctx).ConsumeConsent(ctx, r.PostForm.Get("consent"), userID, sessionID)
		if err != nil {
			writeProblem(w, r, problemConsent)
			return
		}
		query, _ = url.ParseQuery(raw)
	}
	for _, values := range query {
		if len(values) != 1 {
			writeProblem(w, r, problemRequest)
			return
		}
	}
	if query.Has("request") {
		writeProblem(w, r, problemRequest.as("request_not_supported", "The request parameter is not supported."))
		return
	}
	if query.Has("request_uri") {
		writeProblem(w, r, problemRequest.as("request_uri_not_supported", "The request_uri parameter is not supported."))
		return
	}
	if !validResource(query, st.resource) || query.Get("code_challenge_method") != "S256" || len(query.Get("code_challenge")) != 43 || len(query.Get("scope")) == 0 {
		writeProblem(w, r, problemRequest)
		return
	}
	u, perms, err := userPermissions(ctx, st.q(ctx), userID)
	if err != nil {
		refuse(w, r, err, problemPermissions)
		return
	}
	client, err := st.GetClient(ctx, query.Get("client_id"))
	if err != nil {
		s.refuseClient(w, r, query.Get("client_id"), perms.CanManageSettings, err)
		return
	}
	matched := false
	for _, uri := range client.GetRedirectURIs() {
		if redirectMatches(uri, query.Get("redirect_uri")) {
			matched = true
		}
	}
	if !matched {
		writeProblem(w, r, problemRedirect)
		return
	}
	st.redirect = query.Get("redirect_uri")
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
	// Chromium applies form-action to the POST's redirect, so allow the validated callback origin.
	callback := ar.GetRedirectURI()
	w.Header().Set("Content-Security-Policy", consentCSP("'self' "+callback.Scheme+"://"+callback.Host))
	settings, err := s.contextSettings(ctx)
	if err != nil {
		writeProblem(w, r, problemServer)
		return
	}
	allowed, dropped := grantableScopes(perms, settings, ar.GetRequestedScopes())
	if !hasResourceScope(allowed) {
		p.WriteAuthorizeError(ctx, w, ar, fosite.ErrAccessDenied.WithHint("Your PatchMon role does not allow any of the requested access."))
		return
	}
	if r.Method == http.MethodGet {
		s.purge(ctx)
		id := base64.RawURLEncoding.EncodeToString(randomBytes())
		if err = st.q(ctx).CreateConsent(ctx, id, userID, sessionID, query.Encode(), time.Now().Add(10*time.Minute)); err != nil {
			writeProblem(w, r, problemServer)
			return
		}
		name := client.GetID()
		if registration, err := st.registration(ctx, name); err == nil {
			name = registration.Name
		}
		metadataURL := ""
		if isMetadataClientID(client.GetID()) {
			metadataURL = client.GetID()
		}
		instance := s.issuer(ctx)
		if iu, err := url.Parse(instance); err == nil {
			instance = iu.Host
		}
		_ = consentPage.Execute(w, map[string]any{"Client": name, "MetadataURL": metadataURL, "Instance": instance, "User": u.Username, "Scopes": scopeLabels(allowed), "Dropped": scopeLabels(dropped), "Redirect": query.Get("redirect_uri"), "Loopback": isLoopbackRedirect(query.Get("redirect_uri")), "ID": id})
		return
	}
	if r.PostForm.Get("decision") != "allow" {
		p.WriteAuthorizeError(ctx, w, ar, fosite.ErrAccessDenied)
		return
	}
	tx, err := st.begin(ctx)
	if err != nil {
		writeProblem(w, r, problemServer)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := tx.LockConsentSubject(ctx, userID, sessionID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeProblem(w, r, problemPermissions)
			return
		}
		writeProblem(w, r, problemServer)
		return
	}
	if _, perms, err = userPermissions(ctx, tx.MCPOAuthQueries, userID); err != nil {
		refuse(w, r, err, problemPermissions)
		return
	}
	current, err := tx.Settings(ctx)
	if err != nil {
		writeProblem(w, r, problemServer)
		return
	}
	if !current.Enabled {
		writeProblem(w, r, problemSwitchedOff)
		return
	}
	settings = ContextSettings{Enabled: current.Enabled, PatchingWrite: current.PatchingWrite}
	allowed, _ = grantableScopes(perms, settings, allowed)
	if !hasResourceScope(allowed) {
		p.WriteAuthorizeError(ctx, w, ar, fosite.ErrAccessDenied.WithHint("Your PatchMon role does not allow any of the requested access."))
		return
	}
	ar.SetRequestedScopes(allowed)
	for _, scope := range allowed {
		ar.GrantScope(scope)
	}
	ar.GrantAudience(st.resource)
	b, _ := json.Marshal(allowed)
	if _, err := st.GetClient(ctx, client.GetID()); err != nil {
		s.refuseClient(w, r, query.Get("client_id"), perms.CanManageSettings, err)
		return
	}
	expires := time.Now().Add(time.Hour + 5*time.Minute)
	if ar.GetGrantedScopes().Has(OfflineAccess) {
		expires = time.Now().Add(30 * 24 * time.Hour)
	}
	if err = tx.CreateGrant(ctx, store.MCPGrant{ID: ar.GetID(), UserID: userID, ClientID: client.GetID(), Resource: st.resource, Scopes: b, ExpiresAt: expires}); err != nil {
		writeProblem(w, r, problemServer)
		return
	}
	response, err := p.NewAuthorizeResponse(ctx, ar, &fosite.DefaultSession{Subject: userID, Username: u.Username})
	if err != nil {
		p.WriteAuthorizeError(ctx, w, ar, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		writeProblem(w, r, problemServer)
		return
	}
	response.AddParameter("iss", s.issuer(ctx))
	s.audit(ctx, userID, client.GetID(), "grant_created", "grant "+ar.GetID()+"; scopes "+strings.Join(allowed, " "))
	s.log.Info("MCP consent granted", "user_id", userID, "client_id", client.GetID(), "scopes", strings.Join(allowed, " "), "dropped_scopes", strings.Join(dropped, " "), "resource", st.resource)
	p.WriteAuthorizeResponse(ctx, w, ar, response)
}
func randomBytes() []byte { b := make([]byte, 32); _, _ = rand.Read(b); return b }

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
