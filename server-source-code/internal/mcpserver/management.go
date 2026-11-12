package mcpserver

import (
	"context"
	"encoding/json"
	"html/template"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
)

func (s *Server) canManage(ctx context.Context) bool {
	id, _ := ctx.Value(middleware.UserIDKey).(string)
	u, err := authorize(ctx, s.db, id, nil)
	if err != nil {
		return false
	}
	p, err := s.db.DB(ctx).Queries.GetRolePermissions(ctx, u.Role)
	return err == nil && p.CanManageSettings
}

var clientIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
var clientsPage = template.Must(template.New("clients").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>MCP clients</title><main><h1>MCP clients</h1><p>Registered clients can request access. Each user must still consent, and their current role limits every tool call.</p>{{if .Error}}<p role="alert">{{.Error}}</p>{{end}}<h2>Register a client</h2><form method="post"><input type="hidden" name="action" value="create"><p><label>Client ID <input name="id" required maxlength="100"></label></p><p><label>Display name <input name="name" required maxlength="100"></label></p><p><label>Callback URLs (one per line) <textarea name="redirects" required></textarea></label></p><button>Register client</button></form><h2>Registered clients</h2>{{range .Clients}}<section><h3>{{.Name}}</h3><p>ID: <code>{{.ID}}</code> · {{.Source}}</p><ul>{{range .Redirects}}<li><code>{{.}}</code></li>{{end}}</ul>{{if .Managed}}<p>Enabled: {{.Enabled}}</p><form method="post"><input type="hidden" name="id" value="{{.ID}}"><button name="action" value="disable">Disable and revoke connections</button><button name="action" value="enable">Enable for new connections</button></form>{{end}}</section>{{else}}<p>No clients registered.</p>{{end}}<p>To change callbacks, disable the old client and register a new ID. Environment clients are managed in server configuration.</p><a href="/oauth/activity">MCP activity</a> · <a href="/oauth/connections">My connections</a> · <a href="/">PatchMon</a></main></html>`))

type managedClient struct {
	ID, Name, Source string
	Redirects        []string
	Enabled, Managed bool
}

func (s *Server) Clients(w http.ResponseWriter, r *http.Request) {
	securityHeaders(w)
	if !s.canManage(r.Context()) {
		fail(w, 403, "insufficient_permissions")
		return
	}
	st := s.storage(r)
	if r.Method == http.MethodPost {
		if r.Header.Get("Origin") != s.issuer(r.Context()) {
			fail(w, 403, "invalid_origin")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16384)
		if err := r.ParseForm(); err != nil {
			fail(w, 400, "invalid_request")
			return
		}
		id := r.PostForm.Get("id")
		for _, c := range s.config.Clients {
			if c.ID == id {
				fail(w, 400, "environment_client_is_read_only")
				return
			}
		}
		switch r.PostForm.Get("action") {
		case "create":
			name := strings.TrimSpace(r.PostForm.Get("name"))
			uris := strings.Fields(r.PostForm.Get("redirects"))
			if !clientIDPattern.MatchString(id) || name == "" || len(name) > 100 || len(uris) < 1 || len(uris) > 10 {
				fail(w, 400, "invalid_client")
				return
			}
			for _, uri := range uris {
				if !validURL(uri, true) {
					fail(w, 400, "invalid_redirect_uri")
					return
				}
			}
			raw, _ := json.Marshal(uris)
			n, err := st.exec(r.Context(), `INSERT INTO mcp_oauth_clients(id,name,redirect_uris) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, id, name, raw)
			if err != nil {
				fail(w, 500, "server_error")
				return
			}
			if n != 1 {
				fail(w, 409, "client_already_exists")
				return
			}
		case "disable", "enable":
			tx, err := st.db.Begin(r.Context())
			if err != nil {
				fail(w, 500, "server_error")
				return
			}
			defer func() { _ = tx.Rollback(r.Context()) }()
			st.tx = tx
			enabled := r.PostForm.Get("action") == "enable"
			n, err := st.exec(r.Context(), `UPDATE mcp_oauth_clients SET enabled=$2 WHERE id=$1`, id, enabled)
			if err != nil {
				fail(w, 500, "server_error")
				return
			}
			if n != 1 {
				fail(w, 404, "client_not_found")
				return
			}
			if !enabled {
				if _, err := st.exec(r.Context(), `UPDATE mcp_oauth_grants SET revoked_at=COALESCE(revoked_at,now()) WHERE client_id=$1`, id); err != nil {
					fail(w, 500, "server_error")
					return
				}
			}
			if err := tx.Commit(r.Context()); err != nil {
				fail(w, 500, "server_error")
				return
			}
		default:
			fail(w, 400, "invalid_action")
			return
		}
		user, _ := r.Context().Value(middleware.UserIDKey).(string)
		s.log.Info("MCP client registration changed", "user_id", user, "client_id", id, "action", r.PostForm.Get("action"))
		http.Redirect(w, r, "/oauth/clients", http.StatusSeeOther)
		return
	}
	list := []managedClient{}
	for _, c := range s.config.Clients {
		list = append(list, managedClient{c.ID, c.Name, "Environment", c.RedirectURIs, true, false})
	}
	rows, err := st.db.Raw(r.Context(), `SELECT id,name,redirect_uris,enabled FROM mcp_oauth_clients ORDER BY name,id LIMIT 500`)
	if err != nil {
		fail(w, 500, "server_error")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var c managedClient
		var raw []byte
		if err := rows.Scan(&c.ID, &c.Name, &raw, &c.Enabled); err != nil {
			fail(w, 500, "server_error")
			return
		}
		if err := json.Unmarshal(raw, &c.Redirects); err != nil {
			fail(w, 500, "server_error")
			return
		}
		c.Source = "This tenant"
		c.Managed = true
		list = append(list, c)
	}
	if rows.Err() != nil {
		fail(w, 500, "server_error")
		return
	}
	_ = clientsPage.Execute(w, map[string]any{"Clients": list})
}

var activityPage = template.Must(template.New("activity").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>MCP activity</title><main><h1>MCP activity</h1><p>Latest 200 tool authorization decisions; retained for 30 days. Allowed means the permission check passed, not that inventory retrieval succeeded. Tool arguments and results are not recorded in this authorization log. Selected-update previews and submission outcomes are recorded separately below.</p><table><thead><tr><th>Time (UTC)</th><th>User ID</th><th>Client</th><th>Tool</th><th>Allowed</th></tr></thead><tbody>{{range .Events}}<tr><td>{{.At}}</td><td>{{.User}}</td><td>{{.Client}}</td><td>{{.Tool}}</td><td>{{.Allowed}}</td></tr>{{else}}<tr><td>No activity.</td></tr>{{end}}</tbody></table><h2>Selected-update requests</h2><p>Latest 200 previews and submissions. Submission state describes dispatch; run status describes agent execution. A submitting request may have an uncertain outcome and must not be resubmitted as a fresh preview.</p><table><thead><tr><th>Time (UTC)</th><th>User ID</th><th>Client</th><th>Host ID</th><th>Packages</th><th>Submission</th><th>Run status</th><th>Run ID</th></tr></thead><tbody>{{range .Patches}}<tr><td>{{.At}}</td><td>{{.User}}</td><td>{{.Client}}</td><td>{{.Host}}</td><td>{{.Packages}}</td><td>{{.State}}</td><td>{{.RunStatus}}</td><td>{{.RunID}}</td></tr>{{else}}<tr><td>No selected-update requests.</td></tr>{{end}}</tbody></table><a href="/oauth/clients">Manage clients</a> · <a href="/">PatchMon</a></main></html>`))

func (s *Server) Activity(w http.ResponseWriter, r *http.Request) {
	securityHeaders(w)
	if !s.canManage(r.Context()) {
		fail(w, 403, "insufficient_permissions")
		return
	}
	rows, err := s.db.DB(r.Context()).Raw(r.Context(), `SELECT user_id,client_id,tool,allowed,created_at FROM mcp_oauth_activity WHERE created_at>now()-interval '30 days' ORDER BY id DESC LIMIT 200`)
	if err != nil {
		fail(w, 500, "server_error")
		return
	}
	defer rows.Close()
	type event struct {
		User, Client, Tool string
		Allowed            bool
		At                 time.Time
	}
	list := []event{}
	for rows.Next() {
		var e event
		if err := rows.Scan(&e.User, &e.Client, &e.Tool, &e.Allowed, &e.At); err != nil {
			fail(w, 500, "server_error")
			return
		}
		list = append(list, e)
	}
	if rows.Err() != nil {
		fail(w, 500, "server_error")
		return
	}
	patches, err := s.db.DB(r.Context()).Raw(r.Context(), `SELECT p.created_at,p.user_id,p.client_id,p.host_id,p.package_names::text,p.state,COALESCE(r.status,'not created'),p.run_id FROM mcp_patch_requests p LEFT JOIN patch_runs r ON r.id=p.run_id ORDER BY p.created_at DESC LIMIT 200`)
	if err != nil {
		fail(w, 500, "server_error")
		return
	}
	defer patches.Close()
	type patchEvent struct {
		At                                                    time.Time
		User, Client, Host, Packages, State, RunStatus, RunID string
	}
	patchList := []patchEvent{}
	for patches.Next() {
		var e patchEvent
		if err := patches.Scan(&e.At, &e.User, &e.Client, &e.Host, &e.Packages, &e.State, &e.RunStatus, &e.RunID); err != nil {
			fail(w, 500, "server_error")
			return
		}
		patchList = append(patchList, e)
	}
	if patches.Err() != nil {
		fail(w, 500, "server_error")
		return
	}
	_ = activityPage.Execute(w, map[string]any{"Events": list, "Patches": patchList})
}
