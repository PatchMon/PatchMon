package mcpserver

import (
	"encoding/json"
	"html/template"
	"net/http"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
)

var connectionsPage = template.Must(template.New("connections").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Connected applications</title><body><main><h1>Connected applications</h1><p>Revoking access immediately prevents further MCP requests. Browser sessions are managed separately in your profile.</p>{{range .Connections}}<section><h2>{{.Client}}</h2><p>Client ID: {{.ClientID}}</p><p>Connection expires {{.Expires}}</p><p>Permissions: {{range .Scopes}}{{.}} {{end}}</p><p>Last used: {{if .LastUsed}}{{.LastUsed}}{{else}}Not yet used{{end}}</p><form method="post" action="/oauth/connections"><input type="hidden" name="grant" value="{{.ID}}"><button>Revoke access</button></form></section>{{else}}<p>No active application connections.</p>{{end}}{{if .Manage}}<p><a href="/oauth/clients">Manage MCP clients</a> · <a href="/oauth/activity">MCP activity</a></p>{{end}}<p><a href="/">Return to PatchMon</a></p></main></body></html>`))

func (s *Server) Connections(w http.ResponseWriter, r *http.Request) {
	securityHeaders(w)
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	if userID == "" {
		fail(w, 401, "unauthorized")
		return
	}
	st := s.storage(r)
	if r.Method == http.MethodPost {
		if r.Header.Get("Origin") != s.issuer(r.Context()) {
			fail(w, 403, "invalid_origin")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := r.ParseForm(); err != nil {
			fail(w, 400, "invalid_request")
			return
		}
		n, err := st.exec(r.Context(), `UPDATE mcp_oauth_grants SET revoked_at=now() WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL`, r.PostForm.Get("grant"), userID)
		if err != nil {
			fail(w, 500, "server_error")
			return
		}
		if n > 0 {
			s.log.Info("MCP access revoked", "user_id", userID, "grant_id", r.PostForm.Get("grant"), "resource", st.resource)
		}
		http.Redirect(w, r, "/oauth/connections", http.StatusSeeOther)
		return
	}
	rows, err := st.db.Raw(r.Context(), `SELECT id,client_id,expires_at,scopes,last_used_at FROM mcp_oauth_grants WHERE user_id=$1 AND revoked_at IS NULL AND expires_at>now() ORDER BY created_at DESC LIMIT 100`, userID)
	if err != nil {
		fail(w, 500, "server_error")
		return
	}
	defer rows.Close()
	type connection struct {
		ID, Client, ClientID string
		Expires              time.Time
		Scopes               []string
		LastUsed             *time.Time
	}
	list := []connection{}
	for rows.Next() {
		var c connection
		var raw []byte
		if err := rows.Scan(&c.ID, &c.Client, &c.Expires, &raw, &c.LastUsed); err != nil {
			fail(w, 500, "server_error")
			return
		}
		c.ClientID = c.Client
		if err := json.Unmarshal(raw, &c.Scopes); err != nil {
			fail(w, 500, "server_error")
			return
		}
		if registered, err := st.registration(r.Context(), c.Client); err == nil {
			c.Client = registered.Name
		}

		list = append(list, c)
	}
	if rows.Err() != nil {
		fail(w, 500, "server_error")
		return
	}
	_ = connectionsPage.Execute(w, map[string]any{"Connections": list, "Manage": s.canManage(r.Context())})
}
