package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/oidc"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func seedClientUser(t *testing.T, d *database.DB) *models.User {
	t.Helper()
	ctx := context.Background()
	u := &models.User{ID: uuid.NewString(), Username: "cu" + uuid.NewString()[:12], Email: uuid.NewString()[:12] + "@client.test", Role: models.RoleMSPClient, IsActive: true}
	client := uuid.NewString()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO msp_clients (id, name) VALUES ($1, $1)`, []any{client}},
		{`INSERT INTO users (id, username, email, role, is_active, password_hash, tfa_enabled, oidc_sub, oidc_provider, created_at, updated_at) VALUES ($1, $2, $3, $4, true, 'x', true, $1, 'https://idp.example', NOW(), NOW())`, []any{u.ID, u.Username, u.Email, u.Role}},
		{`INSERT INTO msp_client_users (user_id, client_id, role) VALUES ($1, $2, 'readonly')`, []any{u.ID, client}},
	} {
		if _, err := d.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	return u
}

func seedRole(t *testing.T, d *database.DB, role string, flags ...string) {
	t.Helper()
	ctx := context.Background()
	if _, err := d.Exec(ctx, `INSERT INTO role_permissions (id, role, can_view_dashboard, can_view_hosts, can_view_packages, created_at, updated_at) VALUES ($1, $1, false, false, false, NOW(), NOW())`, role); err != nil {
		t.Fatal(err)
	}
	for _, f := range flags {
		if _, err := d.Exec(ctx, `UPDATE role_permissions SET `+f+` = true WHERE role = $1`, role); err != nil {
			t.Fatal(err)
		}
	}
}

var clientUserKeepers = []string{"can_manage_users", "can_view_dashboard", "can_view_hosts", "can_view_packages", "can_manage_patching", "can_reboot_hosts", "can_manage_hosts"}

func TestActingOnAClientUserNeedsEverythingAClientUserCanHold(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	h, users := newAdminEditHandler(d, d, d)
	h.db = d
	seedRole(t, d, "keeper", clientUserKeepers...)
	callers := map[string]bool{"keeper": true, "superadmin": true}
	for i, missing := range clientUserKeepers {
		role := "without_" + missing
		seedRole(t, d, role, append(append([]string{}, clientUserKeepers[:i]...), clientUserKeepers[i+1:]...)...)
		callers[role] = false
	}
	for role, allowed := range callers {
		caller := seedEditUser(t, users, role)
		for action, call := range map[string]struct {
			fn     http.HandlerFunc
			method string
			body   string
		}{
			"password reset": {h.ResetPassword, http.MethodPost, `{"newPassword":"Takeov3r!Passw0rd"}`},
			"edit":           {h.Update, http.MethodPut, `{"first_name":"New"}`},
			"SSO unlink":     {h.UnlinkOidc, http.MethodPost, ``},
			"token list":     {h.CreatedTokens, http.MethodGet, ``},
			"deletion":       {h.Delete, http.MethodDelete, ``},
		} {
			target := seedClientUser(t, d)
			got := callAdmin(t, d, call.fn, call.method, caller, target.ID, call.body)
			want := http.StatusForbidden
			if allowed {
				want = http.StatusOK
			}
			if got.code != want {
				t.Errorf("%s by %s: %d %v, want %d", action, role, got.code, got.body, want)
			}
		}
		if got := h.canResetTfaOf(context.Background(), caller, &models.User{ID: "other", Role: models.RoleMSPClient}); got != allowed {
			t.Errorf("2FA reset by %s allowed: %v", role, got)
		}
		if got := feedOwnerCovered(context.Background(), h.permissions, role, models.RoleMSPClient); got != allowed {
			t.Errorf("calendar feeds covered for %s: %v", role, got)
		}
	}
}

func TestTheLockedCheckOnClientUsersMatchesTheFirstOne(t *testing.T) {
	full := store.ClientUserCeiling()
	full.CanManageUsers = true
	check := func(p *models.RolePermission) (covers, outranks bool) {
		c := store.RoleCheck{Caller: p, TargetRole: models.RoleMSPClient}
		return callerStillCovers(c), callerStillOutranks(c)
	}
	if c, o := check(full); !c || !o {
		t.Fatalf("full: %v %v", c, o)
	}
	v := reflect.ValueOf(full).Elem()
	n := 0
	for i := range v.NumField() {
		if v.Field(i).Kind() != reflect.Bool || !v.Field(i).Bool() {
			continue
		}
		n++
		v.Field(i).SetBool(false)
		if c, o := check(full); c || o {
			t.Errorf("without %s: covers %v outranks %v", v.Type().Field(i).Name, c, o)
		}
		v.Field(i).SetBool(true)
	}
	if n != len(clientUserKeepers) {
		t.Errorf("checked %d permissions, want %d", n, len(clientUserKeepers))
	}
}

func TestAPasswordResetIsRefusedWhenTheCallerLosesAPermissionMeanwhile(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	seedRole(t, d, "keeper", clientUserKeepers...)
	target := seedClientUser(t, d)
	hooked := &hookProvider{d: d, at: 2, hook: func() {
		if _, err := d.Exec(context.Background(), `UPDATE role_permissions SET can_reboot_hosts = false WHERE role = 'keeper'`); err != nil {
			t.Error(err)
		}
	}}
	h, users := newAdminEditHandler(d, hooked, d)
	caller := seedEditUser(t, users, "keeper")
	got := callAdmin(t, d, h.ResetPassword, http.MethodPost, caller, target.ID, `{"newPassword":"Takeov3r!Passw0rd"}`)
	if got.code != http.StatusConflict {
		t.Fatalf("%d %v, want 409", got.code, got.body)
	}
	if u, err := users.GetByID(context.Background(), target.ID); err != nil || *u.PasswordHash != "x" {
		t.Fatalf("the password was changed: %v", err)
	}
}

func TestTheUsersPageCannotMoveAnyoneToOrFromTheReservedRole(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	h, users := newAdminEditHandler(d, d, d)
	h.db = d
	super, staff, client := seedEditUser(t, users, "superadmin"), seedEditUser(t, users, "user"), seedClientUser(t, d)
	for name, tc := range map[string]struct {
		id, body string
		want     int
	}{
		"client user to a staff role":    {client.ID, `{"role":"admin"}`, http.StatusConflict},
		"client user, same role, rename": {client.ID, `{"role":"patchmon_msp_client","first_name":"New"}`, http.StatusOK},
		"client user switched off":       {client.ID, `{"is_active":false}`, http.StatusOK},
		"staff to the reserved role":     {staff.ID, `{"role":" patchmon_msp_client "}`, http.StatusForbidden},
	} {
		if got := callAdmin(t, d, h.Update, http.MethodPut, super, tc.id, tc.body); got.code != tc.want {
			t.Errorf("%s: %d %v, want %d", name, got.code, got.body, tc.want)
		}
	}
	body := `{"username":"made-up","email":"made-up@example.com","password":"Str0ng!Passw0rd","role":"patchmon_msp_client"}`
	if got := callAdmin(t, d, h.Create, http.MethodPost, super, "", body); got.code != http.StatusForbidden {
		t.Errorf("new user in the reserved role: %d %v", got.code, got.body)
	}
	for id, want := range map[string]string{client.ID: models.RoleMSPClient, staff.ID: "user"} {
		if u, err := users.GetByID(context.Background(), id); err != nil || u.Role != want {
			t.Errorf("stored role %v %v, want %s", u, err, want)
		}
	}
}

func TestTheReservedRoleIsNeitherEditableNorADefault(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	perms := store.NewPermissionsStore(d)
	ph := NewPermissionsHandler(perms)
	for method, fn := range map[string]http.HandlerFunc{http.MethodPut: ph.UpdateRole, http.MethodDelete: ph.DeleteRole} {
		rec := httptest.NewRecorder()
		fn(rec, roleCallerRequest(t, d, method, models.RoleMSPClient, "superadmin", allPermsJSON))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", method, rec.Code, rec.Body)
		}
	}
	settings := &models.Settings{DefaultUserRole: "user"}
	after := *settings
	after.DefaultUserRole = models.RoleMSPClient
	if got, refused := ungrantableRoleChange(context.Background(), perms, &config.Config{DefaultUserRole: "user"}, "superadmin", settings, &after); !refused || got != models.RoleMSPClient {
		t.Errorf("a superadmin may make it the default role: %q", got)
	}
	after = *settings
	reserved := models.RoleMSPClient
	after.OidcDefaultRole = &reserved
	if got, refused := ungrantableRoleChange(context.Background(), perms, &config.Config{DefaultUserRole: "user"}, "superadmin", settings, &after); !refused || got != models.RoleMSPClient {
		t.Errorf("a superadmin may make it the SSO default role: %q", got)
	}
}

func TestSSOSignInWithRoleSyncKeepsAClientUserAClientUser(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	users := store.NewUsersStore(d)
	seedEditUser(t, users, "superadmin")
	h := &OidcHandler{cfg: &config.Config{}, users: users, entries: map[string]*oidcContextEntry{"": {
		resolved:        &config.ResolvedOidcConfig{IssuerURL: "https://idp.example", DefaultRole: "user", SyncRoles: true, SuperadminGroup: "supers", AdminGroup: "admins"},
		configuredValid: true, expiresAt: time.Now().Add(time.Hour),
	}}}
	r := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/callback", nil)
	client := seedClientUser(t, d)
	for _, groups := range [][]string{{"supers"}, {"admins"}, nil} {
		u, err := users.GetByID(ctx, client.ID)
		if err != nil {
			t.Fatal(err)
		}
		if fail := h.finishOidcSignIn(r, u, &oidc.UserInfo{Email: u.Email, Groups: groups}); fail != "" || u.Role != models.RoleMSPClient {
			t.Errorf("groups %v: sign-in %q with role %q", groups, fail, u.Role)
		}
		if stored, err := users.GetByID(ctx, client.ID); err != nil || stored.Role != models.RoleMSPClient {
			t.Errorf("groups %v: stored %v %v", groups, stored, err)
		}
	}
	staff := seedEditUser(t, users, "user")
	if fail := h.finishOidcSignIn(r, staff, &oidc.UserInfo{Email: staff.Email, Groups: []string{"admins"}}); fail != "" || staff.Role != "admin" {
		t.Errorf("role sync no longer works for staff: %q %q", fail, staff.Role)
	}
}

func TestAClientUserWithoutTheMSPModuleReachesNothing(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	client := seedClientUser(t, d)
	perms := store.NewPermissionsStore(d)
	v := reflect.TypeOf(models.RolePermission{})
	n := 0
	for i := range v.NumField() {
		if v.Field(i).Type.Kind() != reflect.Bool {
			continue
		}
		n++
		perm := v.Field(i).Tag.Get("db")
		rec := httptest.NewRecorder()
		ctx := context.WithValue(context.Background(), middleware.UserIDKey, client.ID)
		ctx = context.WithValue(ctx, middleware.UserRoleKey, client.Role)
		middleware.RequirePermission(perm, perms)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Errorf("%s let a client user through", perm) })).
			ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "Access denied") {
			t.Errorf("%s: %d %s", perm, rec.Code, rec.Body)
		}
	}
	if n < 27 {
		t.Errorf("checked %d permissions", n)
	}
}

func TestCloseLiveConnectionsClosesOnlyThatUsersTerminals(t *testing.T) {
	conns := NewTerminalConns()
	h := (&UsersHandler{}).WithTerminalConns(conns)
	closed := make(chan string, 2)
	for _, id := range []string{"a", "b"} {
		conns.add(context.Background(), id, "s", func(string) { closed <- id })
	}
	h.CloseLiveConnections(httptest.NewRequest(http.MethodPut, "/", nil), "a")
	select {
	case id := <-closed:
		if id != "a" {
			t.Errorf("closed the terminal of %s", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the terminal stayed open")
	}
	if n := conns.CloseUser(context.Background(), "b", "test"); n != 1 {
		t.Errorf("%d terminals left for the other user, want 1", n)
	}
}

type clientsHook struct{ clientscope.Hook }

func (clientsHook) HasClients(ctx context.Context, query clientscope.QueryRow) (has bool, err error) {
	return has, query(ctx, clientscope.HasClientsSQL).Scan(&has)
}

func (clientsHook) BelongsToClient(ctx context.Context, query clientscope.QueryRow, userID string) (belongs bool, err error) {
	return belongs, query(ctx, `SELECT EXISTS (SELECT 1 FROM msp_client_users WHERE user_id = $1)`, userID).Scan(&belongs)
}

func TestSSOAccountsNobodyAssigned(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	before := clientscope.Installed()
	clientscope.Install(clientsHook{})
	t.Cleanup(func() { clientscope.Install(before) })
	h, users := newAdminEditHandler(d, d, d)
	h.db = d
	super := seedEditUser(t, users, "superadmin")
	defaultRole := "user"
	sso := func(sync bool) *OidcHandler {
		return &OidcHandler{cfg: &config.Config{}, users: users, entries: map[string]*oidcContextEntry{"": {
			resolved:        &config.ResolvedOidcConfig{IssuerURL: "https://idp.example", AutoCreateUsers: true, DefaultRole: defaultRole, SyncRoles: sync, AdminGroup: "admins"},
			configuredValid: true, expiresAt: time.Now().Add(time.Hour),
		}}}
	}
	r := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/callback", nil)
	signIn := func(sync bool, sub string, groups ...string) *models.User {
		t.Helper()
		o, info := sso(sync), &oidc.UserInfo{Issuer: "https://idp.example", Sub: sub, Email: sub + "@client.test", EmailVerified: true, PreferredUsername: sub, Groups: groups}
		u, fail := o.resolveOidcUser(ctx, info)
		if u == nil {
			t.Fatalf("%s: %s", sub, fail)
		}
		if fail := o.finishOidcSignIn(r, u, info); fail != "" {
			t.Fatalf("%s: %s", sub, fail)
		}
		stored, err := users.GetByID(ctx, u.ID)
		if err != nil || stored.Role != u.Role {
			t.Fatalf("%s: session role %s, stored %+v %v", sub, u.Role, stored, err)
		}
		return stored
	}
	want := func(what string, u *models.User, role string) {
		t.Helper()
		if u.Role != role {
			t.Errorf("%s: role %s, want %s", what, u.Role, role)
		}
	}
	want("no clients yet", signIn(false, "early"), "user")

	client := seedClientUser(t, d)
	if _, err := d.Exec(ctx, `UPDATE users SET email = $1 || '@client.test' WHERE id = $1`, client.ID); err != nil {
		t.Fatal(err)
	}
	for _, sync := range []bool{false, true} {
		want("client user in an admin group", signIn(sync, client.ID, "admins"), models.RoleMSPClient)
	}
	if got := callAdmin(t, d, h.Delete, http.MethodDelete, super, client.ID, ""); got.code != http.StatusOK {
		t.Fatalf("delete: %d %v", got.code, got.body)
	}
	want("the same person after their account was deleted", signIn(false, client.ID), models.RoleMSPClient)
	want("again, with role sync and no group", signIn(true, client.ID), models.RoleMSPClient)
	want("again, in an admin group without role sync", signIn(false, client.ID, "admins"), models.RoleMSPClient)
	want("again, in an admin group with role sync", signIn(true, client.ID, "admins"), "admin")

	want("a new account in an admin group, without role sync", signIn(false, "grouped", "admins"), "admin")
	want("a new account in an admin group, with role sync", signIn(true, "grouped2", "admins"), "admin")
	want("a new account in an unknown group", signIn(true, "other", "sales"), models.RoleMSPClient)
	want("a staff account from before, without role sync", signIn(false, "early"), "user")

	defaultRole = "superadmin"
	for _, sync := range []bool{false, true, true} {
		want(fmt.Sprintf("the default role is superadmin, role sync %v", sync), signIn(sync, "bydefault"), models.RoleMSPClient)
	}
}

func TestTokensOfClientUsersAnswer409(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	client := seedClientUser(t, d)
	h := NewAutoEnrollmentHandler(store.NewAutoEnrollmentStore(d), store.NewHostGroupsStore(d), store.NewHostsStore(d), store.NewSettingsStore(d), nil, nil, &config.Config{})
	call := func(fn http.HandlerFunc, method, id, body string) *httptest.ResponseRecorder {
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("tokenId", id)
		ctx := context.WithValue(context.WithValue(context.Background(), chi.RouteCtxKey, rctx), middleware.UserIDKey, client.ID)
		rec := httptest.NewRecorder()
		fn(rec, httptest.NewRequest(method, "/auto-enrollment/tokens", strings.NewReader(body)).WithContext(ctx))
		return rec
	}
	if rec := call(h.Create, http.MethodPost, "", `{"token_name":"t"}`); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "client user") {
		t.Errorf("create: %d %s", rec.Code, rec.Body)
	}
	if _, err := d.Exec(context.Background(), `INSERT INTO auto_enrollment_tokens (id, token_name, token_key, token_secret, created_by_user_id, is_active, allowed_ip_ranges, updated_at) VALUES ('off', 't', 'k', 's', $1, false, '{}', NOW())`, client.ID); err != nil {
		t.Fatal(err)
	}
	if rec := call(h.Update, http.MethodPatch, "off", `{"is_active":true}`); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "client user") {
		t.Errorf("switch on: %d %s", rec.Code, rec.Body)
	}
	if rec := call(h.Update, http.MethodPatch, "off", `{"token_name":"renamed"}`); rec.Code != http.StatusOK {
		t.Errorf("rename: %d %s", rec.Code, rec.Body)
	}
}
