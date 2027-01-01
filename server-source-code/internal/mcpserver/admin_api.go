package mcpserver

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

const (
	SourceEnvironment      = "environment"
	SourceDatabase         = "database"
	SourceMetadataDocument = "metadata_document"
)

var clientIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

type apiConnection struct {
	ID         string     `json:"id"`
	ClientID   string     `json:"client_id"`
	ClientName string     `json:"client_name"`
	Scopes     []string   `json:"scopes"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

type apiClient struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	RedirectURIs []string   `json:"redirect_uris"`
	Enabled      bool       `json:"enabled"`
	Source       string     `json:"source"`
	CreatedAt    *time.Time `json:"created_at"`
}

type apiSettings struct {
	Enabled              bool `json:"enabled"`
	PatchingWriteEnabled bool `json:"patching_write_enabled"`
	Licensed             bool `json:"licensed"`
}

type TargetGuard func(r *http.Request, targetUserID string) int

func (s *Server) APIRoutes(r chi.Router, manageSettings, manageUsers func(http.Handler) http.Handler, guard TargetGuard) {
	r.Use(s.RequireContext)
	r.Get("/status", s.Status)
	r.Get("/connections", s.MyConnections)
	r.Delete("/connections/{id}", s.RevokeMyConnection)
	r.Group(func(r chi.Router) {
		r.Use(manageSettings)
		r.Get("/settings", s.GetSettings)
		r.Put("/settings", s.PutSettings)
		r.Get("/clients", s.ListClients)
		r.Post("/clients", s.CreateClient)
		r.Patch("/clients/{id}", s.PatchClient)
		r.Get("/activity", s.GetActivity)
	})
	r.Group(func(r chi.Router) {
		r.Use(manageUsers)
		r.With(guardTarget(guard)).Get("/users/{userId}/connections", s.UserConnections)
		r.With(guardTarget(guard)).Delete("/users/{userId}/connections", s.RevokeUserConnections)
		r.With(guardTarget(guard)).Delete("/users/{userId}/connections/{id}", s.RevokeUserConnection)
	})
	r.HandleFunc("/*", NotFound)
}

func guardTarget(guard TargetGuard) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch guard(r, chi.URLParam(r, "userId")) {
			case 0:
				next.ServeHTTP(w, r)
			case http.StatusNotFound:
				fail(w, http.StatusNotFound, "User not found")
			case http.StatusServiceUnavailable:
				w.Header().Set("Retry-After", authfail.RetryAfterSeconds)
				fail(w, http.StatusServiceUnavailable, authfail.Message)
			default:
				fail(w, http.StatusForbidden, "Cannot manage connections of a user whose role is above yours")
			}
		})
	}
}

func (s *Server) admin() *store.MCPAdminStore { return store.NewMCPAdminStore(s.db) }

func actorID(r *http.Request) string {
	id, _ := r.Context().Value(middleware.UserIDKey).(string)
	return id
}

func requestIP(r *http.Request) string {
	ip, _ := r.Context().Value(requestIPKey{}).(string)
	return ip
}

func pathParam(r *http.Request, name string) (string, bool) {
	v := chi.URLParam(r, name)
	if r.URL.RawPath == "" {
		return v, v != ""
	}
	u, err := url.PathUnescape(v)
	return u, err == nil && u != ""
}

const maxAdminBody = 64 << 10

func decodeBody(r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, maxAdminBody)
	d := jsonlimit.NewDecoder(r)
	d.DisallowUnknownFields()
	return d.Decode(v)
}

func (s *Server) envClient(ctx context.Context, id string) (Client, bool) {
	for _, c := range s.configFor(ctx).Clients {
		if c.ID == id {
			return c, true
		}
	}
	return Client{}, false
}

func (s *Server) clientNames(r *http.Request) (map[string]string, error) {
	names := map[string]string{}
	clients, err := s.admin().Clients(r.Context())
	if err != nil {
		return nil, err
	}
	for _, c := range clients {
		names[c.ID] = c.Name
	}
	for _, c := range s.configFor(r.Context()).Clients {
		names[c.ID] = c.Name
	}
	return names, nil
}

func clientName(names map[string]string, id string) string {
	if n, ok := names[id]; ok {
		return n
	}
	return id
}

func (s *Server) Status(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"configured": true, "licensed": s.licensed(r.Context()), "enabled": false, "patching_write_enabled": false, "mcp_url": s.issuer(r.Context()) + Endpoint}
	set, err := s.contextSettings(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, "Failed to load MCP settings")
		return
	}
	out["enabled"] = set.Enabled
	out["patching_write_enabled"] = set.PatchingWrite
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) writeConnections(w http.ResponseWriter, r *http.Request, userID string) {
	grants, err := s.admin().UserConnections(r.Context(), userID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "Failed to load connections")
		return
	}
	names, err := s.clientNames(r)
	if err != nil {
		fail(w, http.StatusInternalServerError, "Failed to load connections")
		return
	}
	out := make([]apiConnection, 0, len(grants))
	for _, g := range grants {
		out = append(out, apiConnection{ID: g.ID, ClientID: g.ClientID, ClientName: clientName(names, g.ClientID), Scopes: g.Scopes, CreatedAt: g.CreatedAt, ExpiresAt: g.ExpiresAt, LastUsedAt: g.LastUsedAt})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) revokeConnection(w http.ResponseWriter, r *http.Request, userID string) {
	id, ok := pathParam(r, "id")
	if !ok {
		fail(w, http.StatusNotFound, "Connection not found")
		return
	}
	revoked, err := s.admin().RevokeConnection(r.Context(), id, userID, actorID(r), requestIP(r))
	if err != nil {
		fail(w, http.StatusInternalServerError, "Failed to revoke connection")
		return
	}
	if !revoked {
		fail(w, http.StatusNotFound, "Connection not found")
		return
	}
	s.log.Info("MCP access revoked", "user_id", userID, "actor_id", actorID(r), "grant_id", id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) MyConnections(w http.ResponseWriter, r *http.Request) {
	s.writeConnections(w, r, actorID(r))
}

func (s *Server) RevokeMyConnection(w http.ResponseWriter, r *http.Request) {
	s.revokeConnection(w, r, actorID(r))
}

func (s *Server) UserConnections(w http.ResponseWriter, r *http.Request) {
	s.writeConnections(w, r, chi.URLParam(r, "userId"))
}

func (s *Server) RevokeUserConnection(w http.ResponseWriter, r *http.Request) {
	s.revokeConnection(w, r, chi.URLParam(r, "userId"))
}

func (s *Server) RevokeUserConnections(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "userId")
	n, err := s.admin().RevokeUserGrants(r.Context(), store.MCPAuditEntry{UserID: userID, ActorID: actorID(r), Detail: "admin", IP: requestIP(r)})
	if err != nil {
		fail(w, http.StatusInternalServerError, "Failed to revoke connections")
		return
	}
	if n > 0 {
		s.log.Info("MCP access revoked for user", "user_id", userID, "actor_id", actorID(r), "revoked", n)
	}
	writeJSON(w, http.StatusOK, map[string]int64{"revoked": n})
}

func (s *Server) settingsResponse(r *http.Request, set store.MCPSettings) apiSettings {
	return apiSettings{Enabled: set.Enabled, PatchingWriteEnabled: set.PatchingWrite, Licensed: s.licensed(r.Context())}
}

func (s *Server) GetSettings(w http.ResponseWriter, r *http.Request) {
	set, err := s.admin().Settings(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, "Failed to load MCP settings")
		return
	}
	writeJSON(w, http.StatusOK, s.settingsResponse(r, set))
}

func (s *Server) PutSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled              *bool `json:"enabled"`
		PatchingWriteEnabled *bool `json:"patching_write_enabled"`
	}
	if err := decodeBody(r, &req); err != nil || req.Enabled == nil || req.PatchingWriteEnabled == nil {
		fail(w, http.StatusBadRequest, "enabled and patching_write_enabled are required")
		return
	}
	set, err := s.admin().SaveSettings(r.Context(), store.MCPSettings{Enabled: *req.Enabled, PatchingWrite: *req.PatchingWriteEnabled}, actorID(r), requestIP(r))
	if err != nil {
		fail(w, http.StatusInternalServerError, "Failed to save MCP settings")
		return
	}
	s.log.Info("MCP settings changed", "actor_id", actorID(r), "enabled", set.Enabled, "patching_write_enabled", set.PatchingWrite)
	writeJSON(w, http.StatusOK, s.settingsResponse(r, set))
}

func toAPIClient(c store.MCPAdminClient) apiClient {
	created := c.CreatedAt
	return apiClient{ID: c.ID, Name: c.Name, RedirectURIs: c.RedirectURIs, Enabled: c.Enabled, Source: c.Source, CreatedAt: &created}
}

func (s *Server) ListClients(w http.ResponseWriter, r *http.Request) {
	clients, err := s.admin().Clients(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, "Failed to load clients")
		return
	}
	configured := s.configFor(r.Context()).Clients
	out := make([]apiClient, 0, len(clients)+len(configured))
	for _, c := range configured {
		out = append(out, apiClient{ID: c.ID, Name: c.Name, RedirectURIs: c.RedirectURIs, Enabled: true, Source: SourceEnvironment})
	}
	for _, c := range clients {
		if _, env := s.envClient(r.Context(), c.ID); env {
			continue
		}
		out = append(out, toAPIClient(c))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) CreateClient(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID           string   `json:"id"`
		Name         string   `json:"name"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	if err := decodeBody(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	req.ID = strings.TrimSpace(req.ID)
	req.Name = strings.TrimSpace(req.Name)
	if !clientIDPattern.MatchString(req.ID) {
		fail(w, http.StatusBadRequest, "Client ID must be 1 to 100 letters, digits, dots, dashes or underscores")
		return
	}
	if req.Name == "" || len(req.Name) > 100 {
		fail(w, http.StatusBadRequest, "Name must be 1 to 100 characters")
		return
	}
	if len(req.RedirectURIs) < 1 || len(req.RedirectURIs) > 10 {
		fail(w, http.StatusBadRequest, "Provide between 1 and 10 callback URLs")
		return
	}
	for _, uri := range req.RedirectURIs {
		if !validURL(uri, true) {
			fail(w, http.StatusBadRequest, "Callback URLs must be HTTPS, or HTTP on a loopback address, with no credentials or fragment")
			return
		}
	}
	if _, env := s.envClient(r.Context(), req.ID); env {
		fail(w, http.StatusConflict, "A client with this ID already exists")
		return
	}
	added, release, ok := s.reserveClientEvent(r.Context())
	defer release()
	if !ok {
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusTooManyRequests, "Too many clients are being added at once. This one was not added. Try again in a few seconds")
		return
	}
	saving, saved := savingContext(r.Context())
	defer saved()
	created, err := s.admin().CreateClient(saving, store.MCPAdminClient{ID: req.ID, Name: req.Name, RedirectURIs: req.RedirectURIs}, actorID(r), requestIP(r))
	if err != nil {
		fail(w, http.StatusInternalServerError, "Failed to register client")
		return
	}
	if !created {
		fail(w, http.StatusConflict, "A client with this ID already exists")
		return
	}
	added(Client{ID: req.ID, Name: req.Name}, SourceDatabase)
	c, err := s.admin().Client(r.Context(), req.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "Failed to register client")
		return
	}
	s.log.Info("MCP client registered", "actor_id", actorID(r), "client_id", req.ID)
	writeJSON(w, http.StatusCreated, toAPIClient(c))
}

func (s *Server) PatchClient(w http.ResponseWriter, r *http.Request) {
	id, ok := pathParam(r, "id")
	if !ok {
		fail(w, http.StatusNotFound, "Client not found")
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decodeBody(r, &req); err != nil || req.Enabled == nil {
		fail(w, http.StatusBadRequest, "enabled is required")
		return
	}
	if _, env := s.envClient(r.Context(), id); env {
		fail(w, http.StatusBadRequest, "Environment clients are managed in server configuration")
		return
	}
	found, revoked, err := s.admin().SetClientEnabled(r.Context(), id, *req.Enabled, actorID(r), requestIP(r))
	if err != nil {
		fail(w, http.StatusInternalServerError, "Failed to update client")
		return
	}
	if !found {
		fail(w, http.StatusNotFound, "Client not found")
		return
	}
	c, err := s.admin().Client(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusNotFound, "Client not found")
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "Failed to update client")
		return
	}
	s.log.Info("MCP client changed", "actor_id", actorID(r), "client_id", id, "enabled", *req.Enabled, "revoked", revoked)
	writeJSON(w, http.StatusOK, toAPIClient(c))
}

func (s *Server) GetActivity(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	names, err := s.clientNames(r)
	if err != nil {
		fail(w, http.StatusInternalServerError, "Failed to load activity")
		return
	}
	events, err := s.admin().Activity(ctx)
	if err != nil {
		fail(w, http.StatusInternalServerError, "Failed to load activity")
		return
	}
	patches, err := s.admin().PatchRequests(ctx)
	if err != nil {
		fail(w, http.StatusInternalServerError, "Failed to load activity")
		return
	}
	audit, err := s.admin().AuditLog(ctx)
	if err != nil {
		fail(w, http.StatusInternalServerError, "Failed to load activity")
		return
	}
	type event struct {
		At         time.Time `json:"at"`
		UserID     string    `json:"user_id"`
		Username   string    `json:"username"`
		ClientID   string    `json:"client_id"`
		ClientName string    `json:"client_name"`
		Tool       string    `json:"tool"`
		Allowed    bool      `json:"allowed"`
	}
	type patchRequest struct {
		At         time.Time `json:"at"`
		UserID     string    `json:"user_id"`
		Username   string    `json:"username"`
		ClientID   string    `json:"client_id"`
		ClientName string    `json:"client_name"`
		HostID     string    `json:"host_id"`
		HostName   string    `json:"host_name"`
		Packages   []string  `json:"packages"`
		State      string    `json:"state"`
		RunStatus  string    `json:"run_status"`
		RunID      string    `json:"run_id"`
	}
	type auditEvent struct {
		At       time.Time `json:"at"`
		UserID   string    `json:"user_id"`
		Username string    `json:"username"`
		ClientID string    `json:"client_id"`
		Event    string    `json:"event"`
		Detail   string    `json:"detail"`
	}
	ev := make([]event, 0, len(events))
	for _, e := range events {
		ev = append(ev, event{e.At, e.UserID, e.Username, e.ClientID, clientName(names, e.ClientID), e.Tool, e.Allowed})
	}
	pr := make([]patchRequest, 0, len(patches))
	for _, p := range patches {
		pr = append(pr, patchRequest{p.At, p.UserID, p.Username, p.ClientID, clientName(names, p.ClientID), p.HostID, p.HostName, p.Packages, p.State, p.RunStatus, p.RunID})
	}
	au := make([]auditEvent, 0, len(audit))
	for _, a := range audit {
		au = append(au, auditEvent{a.At, a.UserID, a.Username, a.ClientID, a.Event, a.Detail})
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": ev, "patch_requests": pr, "audit": au})
}
