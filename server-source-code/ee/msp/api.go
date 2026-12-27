package msp

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const maxClientName = 200

const unlicensedMessage = "Client logins need an active licence that includes them."

const (
	auditClientCreated  = "msp_client_created"
	auditClientUpdated  = "msp_client_updated"
	auditClientDeleted  = "msp_client_deleted"
	auditUserCreated    = "msp_client_user_created"
	auditUserSet        = "msp_client_user_set"
	auditUserMovedStaff = "msp_client_user_made_staff"
)

type roleStateFunc func(context.Context, *database.DB) (LoginState, error)

type api struct {
	d          server.ModuleDeps
	clients    *clientStore
	ensureRole roleStateFunc
	loginState roleStateFunc

	live interface {
		CloseLiveConnections(r *http.Request, userID string)
	}
}

type loginsBody struct {
	State   string `json:"state"`
	Message string `json:"message"`
	SQL     string `json:"sql,omitempty"`
}

func (a *api) requireLicence(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ClientLoginsLicensed(r.Context(), a.d.License) {
			next.ServeHTTP(w, r)
			return
		}
		if a.d.License == nil {
			refuse(w, http.StatusPaymentRequired, "module_not_available", unlicensedMessage)
			return
		}
		module := "msp_clients"
		if a.d.License.Has(r.Context(), Module) == license.ModuleReadOnly {
			module = Module
		}
		refusal := a.d.License.Refuse(r.Context(), module)
		if refusal == nil {
			refusal = &license.Refusal{Body: map[string]any{"code": "module_not_available", "module": module}}
		}
		refusal.Body["error"] = unlicensedMessage
		license.WriteRefusal(w, refusal)
	})
}

func refuse(w http.ResponseWriter, status int, code, msg string) {
	handler.JSON(w, status, map[string]string{"error": msg, "code": code})
}

func (a *api) fail(w http.ResponseWriter, what string, err error) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "22021" {
		refuse(w, http.StatusBadRequest, "invalid_request", "The request contains a character that cannot be stored")
		return
	}
	if authfail.Outage(err) {
		authfail.WriteUnavailable(w, "msp: "+what, err)
		return
	}
	if a.d.Log != nil {
		a.d.Log.Error("msp: "+what+" failed", "error", err)
	}
	refuse(w, http.StatusInternalServerError, "internal", "Failed to "+what)
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if handler.DecodeJSON(r, v) != nil {
		refuse(w, http.StatusBadRequest, "invalid_request", "Invalid request body")
		return false
	}
	return true
}

func callerID(r *http.Request) string {
	id, _ := r.Context().Value(middleware.UserIDKey).(string)
	return id
}

func (a *api) me(w http.ResponseWriter, r *http.Request) {
	u, err := a.clients.User(r.Context(), callerID(r))
	if err != nil {
		a.fail(w, "load your client", err)
		return
	}
	if u == nil {
		refuse(w, http.StatusNotFound, "not_client_user", "You are not a client user")
		return
	}
	vuln := a.d.License != nil && a.d.License.Has(r.Context(), "pmvas") != license.ModuleAbsent
	handler.JSON(w, http.StatusOK, map[string]any{"client_name": u.ClientName, "modules": map[string]bool{"pmvas": vuln}})
}

func (a *api) listClients(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	clients, err := a.clients.List(ctx)
	if err != nil {
		a.fail(w, "load clients", err)
		return
	}
	conflicts, err := a.clients.Conflicts(ctx)
	if err != nil {
		a.fail(w, "load clients", err)
		return
	}
	logins := LoginState{State: "unlicensed", Message: unlicensedMessage}
	if ClientLoginsLicensed(ctx, a.d.License) {
		if logins, err = a.loginState(ctx, a.d.DB.DB(ctx)); err != nil {
			a.fail(w, "check client logins", err)
			return
		}
	}
	handler.JSON(w, http.StatusOK, map[string]any{"clients": clients, "conflicts": conflicts, "logins": loginsBody(logins)})
}

func (a *api) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := a.clients.Users(r.Context())
	if err != nil {
		a.fail(w, "load client users", err)
		return
	}
	handler.JSON(w, http.StatusOK, map[string]any{"users": users})
}

type clientBody struct {
	Name         string    `json:"name"`
	HostGroupIDs *[]string `json:"host_group_ids"`
	// ActOutsideWindow left out is off for a new client and unchanged for an existing one.
	ActOutsideWindow *bool `json:"act_outside_window"`
}

func readClient(w http.ResponseWriter, r *http.Request, groupsRequired bool) (req clientBody, groups []string, ok bool) {
	if !decode(w, r, &req) {
		return req, nil, false
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || utf8.RuneCountInString(req.Name) > maxClientName || strings.ContainsFunc(req.Name, unicode.IsControl) {
		refuse(w, http.StatusBadRequest, "invalid_name", "Enter a client name of up to 200 characters")
		return req, nil, false
	}
	if req.HostGroupIDs != nil {
		return req, *req.HostGroupIDs, true
	}
	if groupsRequired {
		refuse(w, http.StatusBadRequest, "invalid_request", "host_group_ids is required; send an empty list to remove every host group")
	}
	return req, nil, !groupsRequired
}

func mayManageClients(c store.RoleCheck) bool {
	return c.Caller != nil && c.Caller.CanManageUsers && c.Caller.CanManageHosts
}

func mayEditClients(c store.RoleCheck) bool {
	return mayManageClients(c) && c.Caller.CanViewUsers && c.Caller.CanViewHosts
}

func (a *api) createClient(w http.ResponseWriter, r *http.Request) {
	if !clientLoginsAllowed(r.Context()) {
		refuse(w, http.StatusConflict, "logins_not_available", notAvailableHere)
		return
	}
	req, groups, ok := readClient(w, r, false)
	if !ok {
		return
	}
	c, err := a.clients.Create(r.Context(), req.Name, groups, req.ActOutsideWindow, handler.CallerExpect(r, mayEditClients), handler.NewAuditEntry(r, auditClientCreated))
	if err != nil {
		a.writeError(w, "create the client", err)
		return
	}
	handler.JSON(w, http.StatusCreated, map[string]any{"client": c})
}

func (a *api) updateClient(w http.ResponseWriter, r *http.Request) {
	req, groups, ok := readClient(w, r, true)
	if !ok {
		return
	}
	c, err := a.clients.Update(r.Context(), chi.URLParam(r, "id"), req.Name, groups, req.ActOutsideWindow, handler.CallerExpect(r, mayEditClients), handler.NewAuditEntry(r, auditClientUpdated))
	if err != nil {
		a.writeError(w, "update the client", err)
		return
	}
	handler.JSON(w, http.StatusOK, map[string]any{"client": c})
}

func (a *api) deleteClient(w http.ResponseWriter, r *http.Request) {
	err := a.clients.Delete(r.Context(), chi.URLParam(r, "id"), handler.CallerExpect(r, mayManageClients), handler.NewAuditEntry(r, auditClientDeleted))
	if err != nil {
		a.writeError(w, "delete the client", err)
		return
	}
	handler.JSON(w, http.StatusOK, map[string]string{"message": "Client deleted"})
}

// clientRole returns the role a client user is to hold, which the caller must also be allowed to give a staff user.
func (a *api) clientRole(w http.ResponseWriter, r *http.Request, role string) (string, bool) {
	role = strings.TrimSpace(role)
	switch role {
	case "":
		refuse(w, http.StatusBadRequest, "invalid_role", "Role is required")
		return "", false
	case "admin", "superadmin", models.RoleMSPClient:
		refuse(w, http.StatusBadRequest, "invalid_role", "A client user cannot have the role: "+role)
		return "", false
	}
	return role, a.mayGrant(w, r, role)
}

func (a *api) mayGrant(w http.ResponseWriter, r *http.Request, role string) bool {
	if a.d.Users.MayGrantRole(r, role) {
		return true
	}
	refuse(w, http.StatusForbidden, "role_not_allowed", "You do not have permission to assign the role: "+role)
	return false
}

func (a *api) loginsReady(w http.ResponseWriter, r *http.Request) bool {
	st, err := a.ensureRole(r.Context(), a.d.DB.DB(r.Context()))
	if err != nil {
		a.fail(w, "set up client logins", err)
		return false
	}
	if st.State != "ready" {
		handler.JSON(w, http.StatusConflict, map[string]any{"error": st.Message, "code": "logins_not_ready", "logins": loginsBody(st)})
		return false
	}
	return true
}

func (a *api) createUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username  string  `json:"username" max:"255"`
		Email     string  `json:"email" max:"255"`
		Password  string  `json:"password"`
		FirstName *string `json:"first_name" max:"255"`
		LastName  *string `json:"last_name" max:"255"`
		Role      string  `json:"role" max:"255"`
		MayAct    *bool   `json:"may_act"`
	}
	if !decode(w, r, &req) {
		return
	}
	role, ok := a.clientRole(w, r, req.Role)
	if !ok {
		return
	}
	if req.MayAct != nil && *req.MayAct && !a.d.Users.MayChangeRoleOf(r, &models.User{Role: models.RoleMSPClient}) {
		refuse(w, http.StatusForbidden, "user_not_allowed", "Letting a client user patch and reboot needs every permission a client user can hold")
		return
	}
	if problem := a.d.Users.NewUserProblem(r.Context(), req.Username, &req.Email, &req.Password); problem != "" {
		refuse(w, http.StatusBadRequest, "invalid_user", problem)
		return
	}
	if !a.loginsReady(w, r) {
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), 12)
	if err != nil {
		a.fail(w, "create the user", err)
		return
	}
	hashed := string(hash)
	u := &models.User{Username: req.Username, Email: req.Email, PasswordHash: &hashed, IsActive: true, FirstName: req.FirstName, LastName: req.LastName}
	var maxUsers *int
	if entry := hostctx.EntryFromContext(r.Context()); entry != nil {
		maxUsers = entry.MaxUsers
	}
	out, err := createClientUser(r.Context(), a.d.Users.Store(), u, chi.URLParam(r, "id"), role, req.MayAct, maxUsers, handler.CallerExpect(r, mayManageClients), handler.NewAuditEntry(r, auditUserCreated))
	if err != nil {
		a.writeError(w, "create the user", err)
		return
	}
	a.notify(r, "user_created", "informational", "User Created", u, "User "+u.Username+" was created for client "+out.ClientName+" with role "+role+".",
		map[string]any{"role": role, "client_id": out.ClientID, "created_by": callerID(r)})
	handler.JSON(w, http.StatusCreated, map[string]any{"user": out})
}

func (a *api) target(w http.ResponseWriter, r *http.Request) (*models.User, bool) {
	id := chi.URLParam(r, "userId")
	if id == callerID(r) {
		refuse(w, http.StatusBadRequest, "own_account", "You cannot change your own account here")
		return nil, false
	}
	u, err := a.d.Users.Store().GetByID(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		refuse(w, http.StatusNotFound, "user_not_found", "User not found")
		return nil, false
	}
	if err != nil {
		a.fail(w, "load the user", err)
		return nil, false
	}
	return u, true
}

func (a *api) mayChange(w http.ResponseWriter, r *http.Request, u *models.User) bool {
	if a.d.Users.MayChangeRoleOf(r, u) {
		return true
	}
	msg := "Cannot change the role of a user whose role is equal to or above yours"
	if u.Role == models.RoleMSPClient {
		msg = "Changing a client user needs every permission a client user can hold"
	}
	refuse(w, http.StatusForbidden, "user_not_allowed", msg)
	return false
}

func adminAct(r *http.Request, u *models.User) store.AdminAct {
	return store.AdminAct{Expect: store.AdminEditExpect{Role: u.Role, IsActive: u.IsActive}, Caller: handler.CallerExpect(r, mayManageClients)}
}

func (a *api) setUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientID string `json:"client_id" max:"255"`
		Role     string `json:"role" max:"255"`
		MayAct   *bool  `json:"may_act"`
	}
	if !decode(w, r, &req) {
		return
	}
	u, ok := a.target(w, r)
	if !ok {
		return
	}
	role, ok := a.clientRole(w, r, req.Role)
	if !ok || !a.mayChange(w, r, u) {
		return
	}
	wasStaff := u.Role != models.RoleMSPClient
	current, err := a.clients.User(r.Context(), u.ID)
	if err != nil {
		a.fail(w, "load the user's client", err)
		return
	}
	if current == nil && !a.loginsReady(w, r) {
		return
	}
	out, err := setClientUser(r.Context(), a.d.Users.Store(), u.ID, adminAct(r, u), req.ClientID, role, req.MayAct, handler.NewAuditEntry(r, auditUserSet))
	if err != nil {
		a.writeError(w, "change the user", err)
		return
	}
	if wasStaff {
		a.live.CloseLiveConnections(r, u.ID)
		a.notify(r, "user_role_changed", "warning", "User Role Changed", u, "User "+u.Username+" changed from the internal role "+u.Role+" to a user of client "+out.ClientName+" with role "+role+".",
			map[string]any{"old_role": u.Role, "new_role": role, "client_id": out.ClientID, "changed_by": callerID(r)})
	}
	handler.JSON(w, http.StatusOK, map[string]any{"user": out})
}

func (a *api) releaseUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Role string `json:"role" max:"255"`
	}
	if !decode(w, r, &req) {
		return
	}
	u, ok := a.target(w, r)
	if !ok {
		return
	}
	if u.Role != models.RoleMSPClient {
		refuse(w, http.StatusConflict, "not_client_user", "This user is not a client user")
		return
	}
	role := strings.TrimSpace(req.Role)
	if role == "" || role == models.RoleMSPClient {
		refuse(w, http.StatusBadRequest, "invalid_role", "Choose the internal role this user will have")
		return
	}
	if !a.mayGrant(w, r, role) || !a.mayChange(w, r, u) {
		return
	}
	if err := releaseClientUser(r.Context(), a.d.Users.Store(), u.ID, adminAct(r, u), role, handler.NewAuditEntry(r, auditUserMovedStaff)); err != nil {
		a.writeError(w, "change the user", err)
		return
	}
	a.live.CloseLiveConnections(r, u.ID)
	a.notify(r, "user_role_changed", "warning", "User Role Changed", u, "User "+u.Username+" changed from a client user to the internal role "+role+".",
		map[string]any{"old_role": u.Role, "new_role": role, "changed_by": callerID(r)})
	handler.JSON(w, http.StatusOK, map[string]string{"message": "User is now an internal user", "role": role})
}

func (a *api) notify(r *http.Request, event, severity, title string, u *models.User, msg string, meta map[string]any) {
	meta["user_id"], meta["username"] = u.ID, u.Username
	a.d.Users.Notify(r, notifications.Event{Type: event, Severity: severity, Title: title, Message: msg, ReferenceType: "user", ReferenceID: u.ID, Metadata: meta})
}

func (a *api) writeError(w http.ResponseWriter, what string, err error) {
	var taken *hostGroupsTakenError
	if errors.As(err, &taken) {
		handler.JSON(w, http.StatusConflict, map[string]any{"error": "One or more of these host groups already belong to another client", "code": "host_groups_taken", "host_group_ids": taken.IDs})
		return
	}
	for _, e := range []struct {
		is        error
		status    int
		code, msg string
	}{
		{errClientGone, http.StatusNotFound, "client_not_found", "Client not found"},
		{pgx.ErrNoRows, http.StatusNotFound, "user_not_found", "User not found"},
		{errClientNameTaken, http.StatusConflict, "client_name_taken", "A client with this name already exists"},
		{errHostGroupGone, http.StatusConflict, "host_group_gone", "A selected host group no longer exists; reload and try again"},
		{errClientHasUsers, http.StatusConflict, "client_has_users", "This client still has users. Move or delete them first"},
		{store.ErrUsernameOrEmailTaken, http.StatusConflict, "user_exists", "Username or email already exists"},
		{errUserLimit, http.StatusForbidden, "user_limit", "User limit reached for this host's package"},
		{store.ErrRoleGone, http.StatusConflict, "role_gone", "The role no longer exists; choose another role and try again"},
		{store.ErrUserChanged, http.StatusConflict, "user_changed", "User was changed by someone else; reload and try again"},
		{errNeedsPolicies, http.StatusForbidden, "policies_required", "Changing whether a client may act outside the maintenance window needs the permission to manage host policies"},
		{store.ErrCallerChanged, http.StatusConflict, "caller_changed", "Your role or account status has changed since you signed in; sign in again and retry"},
		{errOwnsAPITokens, http.StatusConflict, "owns_api_tokens", "This user owns active API tokens. Delete or disable them first"},
		{store.ErrLastSuperadmin, http.StatusConflict, "last_superadmin", "The last active superadmin cannot become a client user"},
		{store.ErrLastAdmin, http.StatusConflict, "last_admin", "The last active administrator cannot become a client user"},
		{store.ErrLastWayIn, http.StatusConflict, "last_way_in", "This is the last superadmin who can sign in"},
	} {
		if errors.Is(err, e.is) {
			refuse(w, e.status, e.code, e.msg)
			return
		}
	}
	a.fail(w, what, err)
}
