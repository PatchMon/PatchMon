package msp

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store/storetest"
)

const apiSecret = "api-test-secret-0123456789abcdef"

type beforeUse struct {
	d    *database.DB
	hook func()
}

func (b *beforeUse) DB(context.Context) *database.DB {
	if h := b.hook; h != nil {
		b.hook = nil
		h()
	}
	return b.d
}

type apiRig struct {
	t     *testing.T
	d     *database.DB
	h     http.Handler
	a     *api
	hook  *beforeUse
	state LoginState
	ready func()
	boss  string

	entry     *hostctx.Entry
	terminals []string
}

func newAPIRig(t *testing.T, modules ...string) *apiRig {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	x := &apiRig{t: t, d: d, state: LoginState{State: "ready"}, hook: &beforeUse{d: d}}
	perms, sessions := store.NewPermissionsStore(d), store.NewSessionsStore(d)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	users := handler.NewUsersHandler(store.NewUsersStore(d), sessions, store.NewTrustedDevicesStore(d), perms, store.NewSettingsStore(d), nil, nil, d, nil, log)
	state := func(context.Context, *database.DB) (LoginState, error) {
		if x.ready != nil {
			x.ready()
		}
		return x.state, nil
	}
	x.a = newAPI(server.ModuleDeps{DB: d, Permissions: perms, License: apiLicence(t, d, modules), Log: log, Users: users})
	x.a.clients, x.a.ensureRole, x.a.loginState = newClientStore(x.hook, store.NewUsersStore(x.hook)), state, state
	x.a.live = x
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if x.entry != nil {
				r = r.WithContext(hostctx.WithEntry(r.Context(), x.entry))
			}
			next.ServeHTTP(w, r)
		})
	})
	r.Group(func(r chi.Router) {
		r.Use(middleware.AuthWithSessionCheck(&config.Config{JWTSecret: apiSecret}, sessions, nil, log))
		x.a.routes(r)
	})
	x.h = r
	x.boss = x.user("superadmin")
	return x
}

func apiLicence(t *testing.T, d *database.DB, modules []string) *license.Service {
	t.Helper()
	return licenceFor(t, d, modules, 30*24*time.Hour, 14)
}

func licenceFor(t *testing.T, d *database.DB, modules []string, valid time.Duration, graceDays int) *license.Service {
	t.Helper()
	ctx := context.Background()
	st := store.NewLicenseStore(d)
	id, err := st.InstallIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kr, err := licfmt.NewKeyring(licfmt.Key{Kid: "off-unit", Class: licfmt.ClassOffline, PublicKey: pub})
	if err != nil {
		t.Fatal(err)
	}
	license.RegisterModule(Module, "MSP mode", "")
	license.RegisterModule("msp_clients", "Client logins", "")
	license.RegisterModule("pmvas", "CVE scanning", "")
	svc := license.NewService(st, kr, nil, license.Config{}, nil)
	if len(modules) == 0 {
		return svc
	}
	now, hosts := time.Now().UTC().Truncate(time.Second), 5000
	tok, err := licfmt.Sign("off-unit", &licfmt.Payload{
		Customer: "Example Ltd", CustomerID: "cus_00000000000000000000000001", DocID: "ldoc_00000000000000000000000001",
		LicenceID: "lic_00000000000000000000000001", InstallID: id.InstallID,
		Issued: now.Add(-time.Hour), NotBefore: now.Add(-time.Hour), Expires: now.Add(valid), TermEnd: now.Add(valid),
		GraceDays: graceDays, MaxHosts: &hosts, Mode: licfmt.ModeOffline, Modules: append([]string{"core"}, modules...), Plan: "community", OverLimit: licfmt.OverLimitWarn, V: licfmt.Version,
	}, priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Upload(ctx, "", tok); err != nil {
		t.Fatal(err)
	}
	return svc
}

func (x *apiRig) CloseLiveConnections(_ *http.Request, id string) {
	x.terminals = append(x.terminals, id)
}

func (x *apiRig) exec(sql string, args ...any) {
	x.t.Helper()
	if _, err := x.d.Exec(context.Background(), sql, args...); err != nil {
		x.t.Fatalf("%s: %v", sql, err)
	}
}

func (x *apiRig) text(sql string, args ...any) string {
	x.t.Helper()
	var s string
	if err := x.d.RawQueryRow(context.Background(), "SELECT COALESCE(("+sql+")::text, '')", args...).Scan(&s); err != nil {
		x.t.Fatalf("%s: %v", sql, err)
	}
	return s
}

func (x *apiRig) user(role string) string {
	x.t.Helper()
	id := uuid.NewString()
	x.exec(`INSERT INTO users (id, username, email, role, is_active, created_at, updated_at) VALUES ($1, 'u' || $1, $1 || '@example.com', $2, true, NOW(), NOW())`, id, role)
	return id
}

func (x *apiRig) role(name string, flags ...string) {
	x.t.Helper()
	x.exec(`INSERT INTO role_permissions (id, role, can_view_dashboard, can_view_hosts, can_view_packages, created_at, updated_at) VALUES ($1, $1, false, false, false, NOW(), NOW())`, name)
	for _, f := range flags {
		x.exec(`UPDATE role_permissions SET `+f+` = true WHERE role = $1`, name)
	}
}

func (x *apiRig) group(name string) string {
	id := uuid.NewString()
	x.exec(`INSERT INTO host_groups (id, name, created_at, updated_at) VALUES ($1, $2, NOW(), NOW())`, id, name)
	return id
}

func (x *apiRig) token(userID string) string {
	x.t.Helper()
	sid, err := storetest.LiveSession(context.Background(), x.d, userID)
	if err != nil {
		x.t.Fatal(err)
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": userID, "role": x.text(`SELECT role FROM users WHERE id = $1`, userID),
		"sessionId": sid, "typ": "access", "exp": time.Now().Add(time.Hour).Unix()}).SignedString([]byte(apiSecret))
	if err != nil {
		x.t.Fatal(err)
	}
	return tok
}

type answer struct {
	status int
	body   string
	json   map[string]any
}

func (a answer) code() string { s, _ := a.json["code"].(string); return s }

func (x *apiRig) call(token, method, path string, body any) answer {
	b, _ := json.Marshal(body)
	if s, ok := body.(string); ok {
		b = []byte(s)
	}
	req := httptest.NewRequest(method, "/msp"+path, strings.NewReader(string(b)))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	x.h.ServeHTTP(rec, req)
	out := answer{status: rec.Code, body: strings.TrimSpace(rec.Body.String())}
	_ = json.Unmarshal(rec.Body.Bytes(), &out.json)
	return out
}

func (x *apiRig) as(userID, method, path string, body any) answer {
	x.t.Helper()
	return x.call(x.token(userID), method, path, body)
}

func (x *apiRig) must(status int, method, path string, body any) answer {
	x.t.Helper()
	a := x.as(x.boss, method, path, body)
	if a.status != status {
		x.t.Fatalf("%s %s: %d %s, want %d", method, path, a.status, a.body, status)
	}
	return a
}

func (x *apiRig) newClient(name string, groups ...string) string {
	x.t.Helper()
	a := x.must(http.StatusCreated, http.MethodPost, "/clients", map[string]any{"name": name, "host_group_ids": append([]string{}, groups...)})
	return a.json["client"].(map[string]any)["id"].(string)
}

func newUserBody(name, role string) map[string]any {
	return map[string]any{"username": name, "email": name + "@client.test", "password": "Str0ng!Passw0rd", "first_name": "A", "last_name": "B", "role": role}
}

func TestManagementAPIAnswers(t *testing.T) {
	x := newAPIRig(t, Module)
	g1, g2 := x.group("Acme servers"), x.group("Beta servers")
	empty := x.must(http.StatusOK, http.MethodGet, "/clients", nil)
	if empty.body != `{"clients":[],"conflicts":[],"logins":{"state":"ready","message":""}}` {
		t.Errorf("empty: %s", empty.body)
	}
	if u := x.must(http.StatusOK, http.MethodGet, "/client-users", nil); u.body != `{"users":[]}` {
		t.Errorf("no users: %s", u.body)
	}
	acme, beta := x.newClient(" Acme ", g1), x.newClient("Beta", g2)
	x.exec(`INSERT INTO hosts (id, machine_id, friendly_name, os_type, os_version, api_id, api_key, status, last_update, created_at, updated_at)
		SELECT n, n, 'web-' || n, 'linux', '1', n, n, 'active', NOW(), NOW(), NOW() FROM unnest(ARRAY['h1', 'h2']) n`)
	x.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m1', 'h1', $1), ('m2', 'h1', $2), ('m3', 'h2', $1)`, g1, g2)
	made := x.must(http.StatusCreated, http.MethodPost, "/clients/"+acme+"/users", newUserBody("alice", "readonly"))
	alice := made.json["user"].(map[string]any)["user_id"].(string)
	if want := fmt.Sprintf(`{"user":{"user_id":%q,"client_id":%q,"client_name":"Acme","role":"readonly","may_act":false}}`, alice, acme); made.body != want {
		t.Errorf("new user: %s\nwant %s", made.body, want)
	}
	list := x.must(http.StatusOK, http.MethodGet, "/clients", nil)
	want := fmt.Sprintf(`{"clients":[{"id":%q,"name":"Acme","host_groups":[{"id":%q,"name":"Acme servers"}],"host_count":1,"conflict_count":1,"user_count":1,"act_outside_window":false,"active_30d":1,"outdated":0,"security":0},{"id":%q,"name":"Beta","host_groups":[{"id":%q,"name":"Beta servers"}],"host_count":0,"conflict_count":1,"user_count":0,"act_outside_window":false,"active_30d":0,"outdated":0,"security":0}],"conflicts":[{"host_id":"h1","friendly_name":"web-h1","clients":["Acme","Beta"]}],"logins":{"state":"ready","message":""}}`, acme, g1, beta, g2)
	if list.body != want {
		t.Errorf("list: %s\nwant %s", list.body, want)
	}
	if u := x.must(http.StatusOK, http.MethodGet, "/client-users", nil); u.body != fmt.Sprintf(`{"users":[{"user_id":%q,"client_id":%q,"client_name":"Acme","role":"readonly","may_act":false}]}`, alice, acme) {
		t.Errorf("users: %s", u.body)
	}
	if u := x.must(http.StatusOK, http.MethodPut, "/clients/"+beta, map[string]any{"name": "Beta Ltd", "host_group_ids": []string{}}); u.body != fmt.Sprintf(`{"client":{"id":%q,"name":"Beta Ltd","host_groups":[],"host_count":0,"conflict_count":0,"user_count":0,"act_outside_window":false}}`, beta) {
		t.Errorf("update: %s", u.body)
	}
	staff := x.user("user")
	old := x.token(staff)
	if u := x.must(http.StatusOK, http.MethodPut, "/client-users/"+staff, map[string]any{"client_id": beta, "role": "readonly"}); u.body != fmt.Sprintf(`{"user":{"user_id":%q,"client_id":%q,"client_name":"Beta Ltd","role":"readonly","may_act":false}}`, staff, beta) {
		t.Errorf("staff to client: %s", u.body)
	}
	if fmt.Sprint(x.terminals) != "["+staff+"]" {
		t.Errorf("terminals closed for %v after staff became client", x.terminals)
	}
	x.must(http.StatusOK, http.MethodPut, "/client-users/"+staff, map[string]any{"client_id": beta, "role": "readonly"})
	if len(x.terminals) != 1 {
		t.Errorf("terminals closed for %v", x.terminals)
	}
	if a := x.call(old, http.MethodGet, "/me", nil); a.status != http.StatusUnauthorized {
		t.Errorf("the old session still works: %d %s", a.status, a.body)
	}
	if a := x.as(staff, http.MethodGet, "/me", nil); a.status != http.StatusOK || a.body != `{"client_name":"Beta Ltd","modules":{"pmvas":false}}` {
		t.Errorf("me: %d %s", a.status, a.body)
	}
	clientToken := x.token(staff)
	if u := x.must(http.StatusOK, http.MethodDelete, "/client-users/"+staff, map[string]any{"role": "host_manager"}); u.body != `{"message":"User is now an internal user","role":"host_manager"}` {
		t.Errorf("client to staff: %s", u.body)
	}
	if fmt.Sprint(x.terminals) != "["+staff+" "+staff+"]" {
		t.Errorf("terminals closed for %v after client became staff", x.terminals)
	}
	if a := x.call(clientToken, http.MethodGet, "/me", nil); a.status != http.StatusUnauthorized {
		t.Errorf("the client session still works: %d", a.status)
	}
	if got := x.text(`SELECT role FROM users WHERE id = $1`, staff); got != "host_manager" {
		t.Errorf("staff role %s", got)
	}
	if u := x.must(http.StatusOK, http.MethodDelete, "/clients/"+beta, nil); u.body != `{"message":"Client deleted"}` {
		t.Errorf("delete: %s", u.body)
	}
	if got := x.text(`SELECT string_agg(event || ':' || n, ' ' ORDER BY event) FROM (SELECT event, COUNT(*) n FROM audit_logs WHERE event LIKE 'msp_%' AND user_id = $1 AND success AND details LIKE '%client_id%' GROUP BY event) e`, x.boss); got !=
		"msp_client_created:2 msp_client_deleted:1 msp_client_updated:1 msp_client_user_created:1 msp_client_user_made_staff:1 msp_client_user_set:2" {
		t.Errorf("audit: %s", got)
	}
}

func TestManagementAPIRefusals(t *testing.T) {
	x := newAPIRig(t, Module)
	g1, g2 := x.group("one"), x.group("two")
	acme, beta := x.newClient("Acme", g1), x.newClient("Beta", g2)
	x.must(http.StatusCreated, http.MethodPost, "/clients/"+acme+"/users", newUserBody("alice", "readonly"))
	staff, owner := x.user("user"), x.user("user")
	x.exec(`INSERT INTO auto_enrollment_tokens (id, token_name, token_key, token_secret, created_by_user_id, allowed_ip_ranges, updated_at) VALUES ('t', 't', 't', 's', $1, '{}', NOW())`, owner)
	put := func(client, role string) map[string]any { return map[string]any{"client_id": client, "role": role} }
	mapping := func(name string, groups ...string) map[string]any {
		return map[string]any{"name": name, "host_group_ids": append([]string{}, groups...)}
	}
	for name, tc := range map[string]struct {
		method, path string
		body         any
		status       int
		code         string
	}{
		"bad JSON":                     {http.MethodPost, "/clients", "{", 400, "invalid_request"},
		"blank name":                   {http.MethodPost, "/clients", mapping("  "), 400, "invalid_name"},
		"long name":                    {http.MethodPost, "/clients", mapping(strings.Repeat("x", 201)), 400, "invalid_name"},
		"control character":            {http.MethodPost, "/clients", mapping("a\x00b"), 400, "invalid_name"},
		"NUL in a host group ID":       {http.MethodPost, "/clients", mapping("New", "a\x00b"), 400, "invalid_request"},
		"NUL in an updated group ID":   {http.MethodPut, "/clients/" + beta, mapping("Beta", "a\x00b"), 400, "invalid_request"},
		"NUL in a client ID":           {http.MethodPut, "/client-users/" + staff, put("a\x00b", "readonly"), 400, "invalid_request"},
		"NUL in the path":              {http.MethodDelete, "/clients/a%00b", nil, 400, "invalid_request"},
		"NUL in the user's path":       {http.MethodPut, "/client-users/a%00b", put(beta, "readonly"), 400, "invalid_request"},
		"NUL in a username":            {http.MethodPost, "/clients/" + beta + "/users", newUserBody("bo\x00b", "readonly"), 400, "invalid_request"},
		"name taken":                   {http.MethodPost, "/clients", mapping("aCmE"), 409, "client_name_taken"},
		"group taken":                  {http.MethodPost, "/clients", mapping("New", g1), 409, "host_groups_taken"},
		"group gone":                   {http.MethodPost, "/clients", mapping("New", "nope"), 409, "host_group_gone"},
		"update without groups":        {http.MethodPut, "/clients/" + beta, map[string]any{"name": "Beta"}, 400, "invalid_request"},
		"update to a taken group":      {http.MethodPut, "/clients/" + beta, mapping("Beta", g1, g2), 409, "host_groups_taken"},
		"update to a taken name":       {http.MethodPut, "/clients/" + beta, mapping("Acme", g2), 409, "client_name_taken"},
		"update an unknown client":     {http.MethodPut, "/clients/nope", mapping("X"), 404, "client_not_found"},
		"delete with users":            {http.MethodDelete, "/clients/" + acme, nil, 409, "client_has_users"},
		"delete an unknown client":     {http.MethodDelete, "/clients/nope", nil, 404, "client_not_found"},
		"user of an unknown client":    {http.MethodPost, "/clients/nope/users", newUserBody("bob", "readonly"), 404, "client_not_found"},
		"username taken":               {http.MethodPost, "/clients/" + beta + "/users", newUserBody("alice", "readonly"), 409, "user_exists"},
		"weak password":                {http.MethodPost, "/clients/" + beta + "/users", map[string]any{"username": "bob", "email": "b@c.test", "password": "x", "role": "readonly"}, 400, "invalid_user"},
		"no role":                      {http.MethodPost, "/clients/" + beta + "/users", newUserBody("bob", " "), 400, "invalid_role"},
		"admin role":                   {http.MethodPost, "/clients/" + beta + "/users", newUserBody("bob", "admin"), 400, "invalid_role"},
		"superadmin role":              {http.MethodPut, "/client-users/" + staff, put(beta, "superadmin"), 400, "invalid_role"},
		"reserved role":                {http.MethodPut, "/client-users/" + staff, put(beta, models.RoleMSPClient), 400, "invalid_role"},
		"role that does not exist":     {http.MethodPut, "/client-users/" + staff, put(beta, "no_such_role"), 403, "role_not_allowed"},
		"unknown user":                 {http.MethodPut, "/client-users/nope", put(beta, "readonly"), 404, "user_not_found"},
		"yourself":                     {http.MethodPut, "/client-users/" + x.boss, put(beta, "readonly"), 400, "own_account"},
		"staff to an unknown client":   {http.MethodPut, "/client-users/" + staff, put("nope", "readonly"), 404, "client_not_found"},
		"owner of an API token":        {http.MethodPut, "/client-users/" + owner, put(beta, "readonly"), 409, "owns_api_tokens"},
		"staff user back to staff":     {http.MethodDelete, "/client-users/" + staff, map[string]any{"role": "user"}, 409, "not_client_user"},
		"unknown user back to staff":   {http.MethodDelete, "/client-users/nope", map[string]any{"role": "user"}, 404, "user_not_found"},
		"yourself back to staff":       {http.MethodDelete, "/client-users/" + x.boss, map[string]any{"role": "user"}, 400, "own_account"},
		"back to staff without a body": {http.MethodDelete, "/client-users/" + staff, "", 400, "invalid_request"},
	} {
		a := x.as(x.boss, tc.method, tc.path, tc.body)
		if a.status != tc.status || a.code() != tc.code || a.json["error"] == "" {
			t.Errorf("%s: %d %s, want %d %s", name, a.status, a.body, tc.status, tc.code)
		}
		if strings.Contains(a.body, "Acme") && !strings.Contains(fmt.Sprint(tc.body), "Acme") {
			t.Errorf("%s names another client: %s", name, a.body)
		}
	}
	taken := x.as(x.boss, http.MethodPut, "/clients/"+beta, mapping("Beta", g2, g1))
	if ids := fmt.Sprint(taken.json["host_group_ids"]); ids != "["+g1+"]" {
		t.Errorf("taken groups %s", taken.body)
	}
	if got := x.text(`SELECT concat_ws(' ', (SELECT COUNT(*) FROM msp_clients), (SELECT COUNT(*) FROM msp_client_groups), (SELECT COUNT(*) FROM msp_client_users), (SELECT COUNT(*) FROM users))`); got != "2 2 1 4" {
		t.Errorf("clients, groups, client users, users after refusals: %s", got)
	}
}

type write struct {
	method, path string
	body         any
}

func (x *apiRig) writes() map[string]write {
	x.t.Helper()
	c := x.newClient("c " + uuid.NewString())
	gone, other := x.newClient("gone "+uuid.NewString()), x.newClient("other "+uuid.NewString())
	name := "n" + uuid.NewString()[:8]
	x.must(http.StatusCreated, http.MethodPost, "/clients/"+c+"/users", newUserBody(name, "readonly"))
	client := x.text(`SELECT id FROM users WHERE username = $1`, name)
	return map[string]write{
		"create client":   {http.MethodPost, "/clients", map[string]any{"name": "new " + uuid.NewString(), "host_group_ids": []string{}}},
		"update client":   {http.MethodPut, "/clients/" + c, map[string]any{"name": "renamed " + uuid.NewString(), "host_group_ids": []string{}}},
		"delete client":   {http.MethodDelete, "/clients/" + gone, nil},
		"create user":     {http.MethodPost, "/clients/" + c + "/users", newUserBody("m"+uuid.NewString()[:8], "readonly")},
		"staff to client": {http.MethodPut, "/client-users/" + x.user("readonly"), map[string]any{"client_id": c, "role": "readonly"}},
		"client moved":    {http.MethodPut, "/client-users/" + client, map[string]any{"client_id": other, "role": "readonly"}},
		"client to staff": {http.MethodDelete, "/client-users/" + client, map[string]any{"role": "readonly"}},
	}
}

var keeperFlags = []string{"can_manage_users", "can_manage_hosts", "can_view_dashboard", "can_view_hosts", "can_view_packages", "can_manage_patching", "can_reboot_hosts", "can_view_users", "can_view_reports", "can_view_calendar", "can_subscribe_calendar"}

func without(flags []string, drop string) []string {
	var out []string
	for _, f := range flags {
		if f != drop {
			out = append(out, f)
		}
	}
	return out
}

func (x *apiRig) snapshot() string {
	return x.text(`SELECT md5(concat_ws('|', (SELECT string_agg(id || name, ',' ORDER BY id) FROM msp_clients), (SELECT string_agg(host_group_id || client_id, ',' ORDER BY host_group_id) FROM msp_client_groups),
		(SELECT string_agg(user_id || client_id || role, ',' ORDER BY user_id) FROM msp_client_users), (SELECT string_agg(id || role, ',' ORDER BY id) FROM users)))`)
}

func TestManagementAPIPermissions(t *testing.T) {
	x := newAPIRig(t, Module)
	x.role("keeper", keeperFlags...)
	keeper := x.user("keeper")
	for name, w := range x.writes() {
		if a := x.as(keeper, w.method, w.path, w.body); a.status != http.StatusOK && a.status != http.StatusCreated {
			t.Errorf("%s by a role with every needed permission: %d %s", name, a.status, a.body)
		}
	}
	for _, drop := range []string{"can_manage_users", "can_manage_hosts"} {
		role := "no_" + drop
		x.role(role, without(keeperFlags, drop)...)
		caller, writes := x.user(role), x.writes()
		before := x.snapshot()
		for name, w := range writes {
			if a := x.as(caller, w.method, w.path, w.body); a.status != http.StatusForbidden {
				t.Errorf("%s without %s: %d %s", name, drop, a.status, a.body)
			}
			if a := x.call("", w.method, w.path, w.body); a.status != http.StatusUnauthorized {
				t.Errorf("%s without a session: %d", name, a.status)
			}
		}
		if x.snapshot() != before {
			t.Errorf("a write without %s was carried out", drop)
		}
	}
	for _, drop := range []string{"can_view_users", "can_view_hosts"} {
		role := "no_" + drop
		x.role(role, without(keeperFlags, drop)...)
		caller, writes, before := x.user(role), x.writes(), ""
		before = x.snapshot()
		for _, name := range []string{"create client", "update client"} {
			if a := x.as(caller, writes[name].method, writes[name].path, writes[name].body); a.status != http.StatusForbidden {
				t.Errorf("%s without %s: %d %s", name, drop, a.status, a.body)
			}
		}
		if x.snapshot() != before {
			t.Errorf("a write without %s was carried out", drop)
		}
	}
	x.role("users_only", "can_view_users")
	x.role("hosts_only", "can_view_hosts")
	for role, want := range map[string][2]int{"users_only": {403, 200}, "hosts_only": {403, 403}, "keeper": {200, 200}} {
		u := x.user(role)
		if got := [2]int{x.as(u, http.MethodGet, "/clients", nil).status, x.as(u, http.MethodGet, "/client-users", nil).status}; got != want {
			t.Errorf("reads by %s: %v, want %v", role, got, want)
		}
	}
	if a := x.as(keeper, http.MethodGet, "/me", nil); a.status != http.StatusNotFound || a.code() != "not_client_user" {
		t.Errorf("me for staff: %d %s", a.status, a.body)
	}
	c := x.newClient("Clients own")
	x.must(http.StatusCreated, http.MethodPost, "/clients/"+c+"/users", newUserBody("client-user", "host_manager"))
	client, writes := x.text(`SELECT id FROM users WHERE username = 'client-user'`), x.writes()
	writes["list clients"], writes["list users"] = write{http.MethodGet, "/clients", nil}, write{http.MethodGet, "/client-users", nil}
	for name, w := range writes {
		if a := x.as(client, w.method, w.path, w.body); a.status != http.StatusForbidden {
			t.Errorf("%s by a client user: %d %s", name, a.status, a.body)
		}
	}
}

func TestCallersCannotHandOutOrTakeOverWhatTheyDoNotHold(t *testing.T) {
	x := newAPIRig(t, Module)
	x.role("keeper", keeperFlags...)
	x.role("weak", without(keeperFlags, "can_reboot_hosts")...)
	x.role("strong", "can_view_hosts", "can_manage_docker")
	keeper, weak := x.user("keeper"), x.user("weak")
	c := x.newClient("Acme")
	x.must(http.StatusCreated, http.MethodPost, "/clients/"+c+"/users", newUserBody("alice", "readonly"))
	alice := x.text(`SELECT id FROM users WHERE username = 'alice'`)
	strong, admin, peer := x.user("strong"), x.user("admin"), x.user("keeper")
	put := func(role string) map[string]any { return map[string]any{"client_id": c, "role": role} }
	before := x.snapshot()
	for name, tc := range map[string]struct {
		caller string
		w      write
		code   string
	}{
		"create with a role above the caller":        {keeper, write{http.MethodPost, "/clients/" + c + "/users", newUserBody("bob", "strong")}, "role_not_allowed"},
		"give a client a role above the caller":      {keeper, write{http.MethodPut, "/client-users/" + alice, put("strong")}, "role_not_allowed"},
		"back to staff with a role above the caller": {keeper, write{http.MethodDelete, "/client-users/" + alice, map[string]any{"role": "strong"}}, "role_not_allowed"},
		"back to staff as admin":                     {keeper, write{http.MethodDelete, "/client-users/" + alice, map[string]any{"role": "admin"}}, "role_not_allowed"},
		"convert a user above the caller":            {keeper, write{http.MethodPut, "/client-users/" + strong, put("readonly")}, "user_not_allowed"},
		"convert an admin":                           {keeper, write{http.MethodPut, "/client-users/" + admin, put("readonly")}, "user_not_allowed"},
		"convert a superadmin":                       {keeper, write{http.MethodPut, "/client-users/" + x.boss, put("readonly")}, "user_not_allowed"},
		"convert an equal":                           {keeper, write{http.MethodPut, "/client-users/" + peer, put("readonly")}, "user_not_allowed"},
		"move a client without the full set":         {weak, write{http.MethodPut, "/client-users/" + alice, put("readonly")}, "user_not_allowed"},
		"release a client without the full set":      {weak, write{http.MethodDelete, "/client-users/" + alice, map[string]any{"role": "readonly"}}, "user_not_allowed"},
	} {
		if a := x.as(tc.caller, tc.w.method, tc.w.path, tc.w.body); a.status != http.StatusForbidden || a.code() != tc.code {
			t.Errorf("%s: %d %s, want 403 %s", name, a.status, a.body, tc.code)
		}
	}
	if x.snapshot() != before {
		t.Error("a refused change was carried out")
	}
}

func TestReadsWorkWithoutTheModuleAndWritesDoNot(t *testing.T) {
	x := newAPIRig(t, Module)
	writes := x.writes()
	client := x.text(`SELECT user_id FROM msp_client_users LIMIT 1`)
	x.a.d.License = apiLicence(t, pgtest.OpenEmpty(t), nil)
	r := chi.NewRouter()
	r.Use(middleware.AuthWithSessionCheck(&config.Config{JWTSecret: apiSecret}, store.NewSessionsStore(x.d), nil, nil))
	x.a.routes(r)
	x.h = r
	x.ready = func() { t.Error("the database was asked about client logins without a licence") }
	x.role("no_hosts", without(keeperFlags, "can_manage_hosts")...)
	x.role("keeper", keeperFlags...)
	noHosts, keeper := x.user("no_hosts"), x.user("keeper")
	wayOut := map[string]write{"delete client": writes["delete client"], "client to staff": writes["client to staff"]}
	before := x.snapshot()
	for name, w := range wayOut {
		delete(writes, name)
		if a := x.as(noHosts, w.method, w.path, w.body); a.status != http.StatusForbidden {
			t.Errorf("%s without can_manage_hosts: %d %s", name, a.status, a.body)
		}
	}
	if a := x.as(keeper, http.MethodDelete, wayOut["client to staff"].path, map[string]any{"role": "admin"}); a.status != http.StatusForbidden || a.code() != "role_not_allowed" {
		t.Errorf("a role above the caller: %d %s", a.status, a.body)
	}
	if len(writes) != 5 {
		t.Fatalf("%d writes left", len(writes))
	}
	for name, w := range writes {
		if a := x.as(x.boss, w.method, w.path, w.body); a.status != http.StatusPaymentRequired || a.code() != "module_not_available" {
			t.Errorf("%s: %d %s, want 402", name, a.status, a.body)
		}
	}
	if x.snapshot() != before {
		t.Error("an unlicensed write was carried out")
	}
	a := x.must(http.StatusOK, http.MethodGet, "/clients", nil)
	if st := a.json["logins"].(map[string]any); st["state"] != "unlicensed" || st["sql"] != nil || len(a.json["clients"].([]any)) != 3 {
		t.Errorf("clients: %s", a.body)
	}
	x.must(http.StatusOK, http.MethodGet, "/client-users", nil)
	if a := x.as(client, http.MethodGet, "/me", nil); a.status != http.StatusOK {
		t.Errorf("me: %d %s", a.status, a.body)
	}
	for name, w := range wayOut {
		x.must(http.StatusOK, w.method, w.path, w.body)
		if x.snapshot() == before {
			t.Errorf("%s changed nothing", name)
		}
		before = x.snapshot()
	}
	if got := x.text(`SELECT role FROM users WHERE id = $1`, client); got != "readonly" {
		t.Errorf("the released user is %s", got)
	}
}

func TestEitherModuleLicensesClientLogins(t *testing.T) {
	for modules, want := range map[string]int{"msp": 201, "msp_clients": 201, "msp msp_clients": 201, "pmvas": 402, "": 402} {
		x := newAPIRig(t, strings.Fields(modules)...)
		a := x.as(x.boss, http.MethodPost, "/clients", map[string]any{"name": "Acme"})
		if a.status != want {
			t.Errorf("modules %q: %d %s, want %d", modules, a.status, a.body, want)
		}
		if want == 402 && a.body != `{"code":"module_not_available","error":"Client logins need an active licence that includes them.","module":"msp_clients","state":"unlicensed"}` {
			t.Errorf("modules %q: %s", modules, a.body)
		}
		state := x.must(http.StatusOK, http.MethodGet, "/clients", nil).json["logins"].(map[string]any)["state"]
		if (state == "unlicensed") != (want == 402) {
			t.Errorf("modules %q: state %v", modules, state)
		}
	}
	if ClientLoginsLicensed(context.Background(), nil) {
		t.Error("licensed without a licence service")
	}
}

func TestNoClientIsMadeWhereClientLoginsAreNotAvailable(t *testing.T) {
	x := newAPIRig(t, Module)
	create := func(ctx context.Context) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/msp/clients", strings.NewReader(`{"name":"Acme"}`)).WithContext(ctx)
		req.Header.Set("Authorization", "Bearer "+x.token(x.boss))
		rec := httptest.NewRecorder()
		x.h.ServeHTTP(rec, req)
		return rec
	}
	inContext := hostctx.WithEntry(hostctx.WithDB(t.Context(), x.d), &hostctx.Entry{Host: "a.example.com"})
	if rec := create(inContext); rec.Code != http.StatusConflict || strings.TrimSpace(rec.Body.String()) != `{"code":"logins_not_available","error":"Client logins are not available on this server."}` {
		t.Errorf("in a context: %d %s", rec.Code, rec.Body)
	}
	if n := x.text(`SELECT (SELECT COUNT(*) FROM msp_clients) + (SELECT COUNT(*) FROM msp_had_clients)`); n != "0" {
		t.Errorf("%s rows were written", n)
	}
	if rec := create(t.Context()); rec.Code != http.StatusCreated {
		t.Errorf("on its own: %d %s", rec.Code, rec.Body)
	}
}

func TestALapsedLicenceIsNamedInTheRefusal(t *testing.T) {
	for _, module := range []string{"msp", "msp_clients"} {
		t.Run(module, func(t *testing.T) {
			x := newAPIRig(t, module)
			x.a.d.License = licenceFor(t, x.d, []string{module}, 2*time.Second, 0)
			for end := time.Now().Add(20 * time.Second); x.a.d.License.Has(context.Background(), module) != license.ModuleReadOnly; time.Sleep(100 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("the licence did not lapse: %s", x.a.d.License.Has(context.Background(), module))
				}
			}
			a := x.as(x.boss, http.MethodPost, "/clients", map[string]any{"name": "Acme"})
			if want := `{"code":"module_not_available","error":"Client logins need an active licence that includes them.","module":"` + module + `","state":"read_only"}`; a.status != http.StatusPaymentRequired || a.body != want {
				t.Errorf("%d %s, want 402 %s", a.status, a.body, want)
			}
			if st := x.must(http.StatusOK, http.MethodGet, "/clients", nil).json["logins"].(map[string]any)["state"]; st != "unlicensed" {
				t.Errorf("state %v", st)
			}
		})
	}
}

func TestTheAPIClosesTerminalsThroughTheUsersHandler(t *testing.T) {
	users := handler.NewUsersHandler(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	if a := newAPI(server.ModuleDeps{Users: users}); a.live != any(users) {
		t.Errorf("terminals are closed by %p, want the server's users handler %p", a.live, users)
	}
}

func TestNobodyBecomesAClientUserBeforeLoginsAreReady(t *testing.T) {
	x := newAPIRig(t, Module)
	writes := x.writes()
	x.state = LoginState{State: "needs_admin", Message: "Ask your database administrator.", SQL: "CREATE ROLE x;"}
	before := x.snapshot()
	for _, name := range []string{"create user", "staff to client"} {
		a := x.as(x.boss, writes[name].method, writes[name].path, writes[name].body)
		if a.status != http.StatusConflict || a.body != `{"code":"logins_not_ready","error":"Ask your database administrator.","logins":{"state":"needs_admin","message":"Ask your database administrator.","sql":"CREATE ROLE x;"}}` {
			t.Errorf("%s: %d %s", name, a.status, a.body)
		}
	}
	if x.snapshot() != before {
		t.Error("a user was changed")
	}
	if a := x.as(x.boss, writes["client moved"].method, writes["client moved"].path, writes["client moved"].body); a.status != http.StatusOK {
		t.Errorf("moving an existing client user: %d %s", a.status, a.body)
	}
}

func TestACallerWhoLosesTheirRightsMeanwhileChangesNothing(t *testing.T) {
	x := newAPIRig(t, Module)
	x.role("keeper", keeperFlags...)
	for when, sql := range map[string]string{
		"demoted":                `UPDATE users SET role = 'readonly' WHERE id = $1`,
		"deactivated":            `UPDATE users SET is_active = false WHERE id = $1`,
		"signed out":             `UPDATE user_sessions SET is_revoked = true WHERE user_id = $1`,
		"role lost hosts":        `UPDATE role_permissions SET can_manage_hosts = ($1::text IS NULL) WHERE role = 'keeper'`,
		"role lost users":        `UPDATE role_permissions SET can_manage_users = ($1::text IS NULL) WHERE role = 'keeper'`,
		"role lost reboots":      `UPDATE role_permissions SET can_reboot_hosts = ($1::text IS NULL) WHERE role = 'keeper'`,
		"role lost seeing hosts": `UPDATE role_permissions SET can_view_hosts = ($1::text IS NULL) WHERE role = 'keeper'`,
		"role lost seeing users": `UPDATE role_permissions SET can_view_users = ($1::text IS NULL) WHERE role = 'keeper'`,
	} {
		for name, w := range x.writes() {
			acts := name == "client moved" || name == "client to staff"
			edits := name == "create client" || name == "update client"
			if (when == "role lost reboots" && !acts) || (strings.HasPrefix(when, "role lost seeing") && !edits) {
				continue
			}
			caller := x.user("keeper")
			tok := x.token(caller)
			change := func() { x.exec(sql, caller) }
			users := x.a.d.Users
			if strings.HasSuffix(name, " client") && name != "staff to client" {
				x.hook.hook = change
			} else {
				hooked := &beforeUse{d: x.d}
				x.a.d.Users = handler.NewUsersHandler(store.NewUsersStore(hooked), store.NewSessionsStore(x.d), store.NewTrustedDevicesStore(x.d), x.a.d.Permissions, store.NewSettingsStore(x.d), nil, nil, x.d, nil, nil)
				hooked.hook = change
				if name != "create user" {
					hooked.hook = func() { hooked.hook = change }
				}
			}
			before := x.snapshot()
			a := x.call(tok, w.method, w.path, w.body)
			x.a.d.Users = users
			x.exec(`UPDATE users SET role = 'keeper', is_active = true WHERE id = $1`, caller)
			x.exec(`UPDATE role_permissions SET can_manage_hosts = true, can_manage_users = true, can_reboot_hosts = true, can_view_hosts = true, can_view_users = true WHERE role = 'keeper'`)
			if a.status != http.StatusConflict || a.code() != "caller_changed" {
				t.Errorf("%s, caller %s: %d %s, want 409 caller_changed", name, when, a.status, a.body)
			}
			if x.snapshot() != before {
				t.Errorf("%s, caller %s: carried out", name, when)
			}
		}
	}
}

func TestAContextsUserLimitCoversClientUsers(t *testing.T) {
	x := newAPIRig(t, Module)
	c, limit := x.newClient("Acme"), 2
	x.entry = &hostctx.Entry{ID: "c1", Host: "acme.example.com", MaxUsers: &limit}
	x.must(http.StatusCreated, http.MethodPost, "/clients/"+c+"/users", newUserBody("alice", "readonly"))
	a := x.as(x.boss, http.MethodPost, "/clients/"+c+"/users", newUserBody("bob", "readonly"))
	if a.status != http.StatusForbidden || a.code() != "user_limit" || x.text(`SELECT COUNT(*) FROM users`) != "2" {
		t.Errorf("%d %s, %s users", a.status, a.body, x.text(`SELECT COUNT(*) FROM users`))
	}
}

func TestARoleThatChangesMeanwhileIsNotHandedOut(t *testing.T) {
	x := newAPIRig(t, Module)
	x.role("keeper", keeperFlags...)
	keeper, c := x.user("keeper"), x.newClient("Acme")
	for when, tc := range map[string]struct{ sql, code string }{
		"gained a permission the caller lacks": {`UPDATE role_permissions SET can_manage_docker = true WHERE role = 'picked'`, "caller_changed"},
		"deleted":                              {`DELETE FROM role_permissions WHERE role = 'picked'`, "role_gone"},
	} {
		for _, name := range []string{"create user", "staff to client", "client moved", "client to staff"} {
			x.exec(`DELETE FROM role_permissions WHERE role = 'picked'`)
			x.role("picked", "can_view_hosts")
			w := x.writes()[name]
			body := map[string]any{"client_id": c, "role": "picked"}
			if name == "create user" {
				body = newUserBody("p"+uuid.NewString()[:8], "picked")
			}
			tok := x.token(keeper)
			users, hooked := x.a.d.Users, &beforeUse{d: x.d}
			x.a.d.Users = handler.NewUsersHandler(store.NewUsersStore(hooked), store.NewSessionsStore(x.d), store.NewTrustedDevicesStore(x.d), x.a.d.Permissions, store.NewSettingsStore(x.d), nil, nil, x.d, nil, nil)
			change := func() { x.exec(tc.sql) }
			hooked.hook = change
			if name != "create user" {
				hooked.hook = func() { hooked.hook = change }
			}
			before := x.snapshot()
			a := x.call(tok, w.method, w.path, body)
			x.a.d.Users = users
			if a.status != http.StatusConflict || a.code() != tc.code {
				t.Errorf("%s, role %s: %d %s, want 409 %s", name, when, a.status, a.body, tc.code)
			}
			if x.snapshot() != before {
				t.Errorf("%s, role %s: carried out", name, when)
			}
		}
	}
}

func TestMayActIsOffUntilStaffTickIt(t *testing.T) {
	x := newAPIRig(t, Module)
	c := x.newClient("Acme")
	body := newUserBody("alice", "readonly")
	alice := x.must(http.StatusCreated, http.MethodPost, "/clients/"+c+"/users", body).json["user"].(map[string]any)["user_id"].(string)
	put := func(more map[string]any) map[string]any {
		b := map[string]any{"client_id": c, "role": "readonly"}
		for k, v := range more {
			b[k] = v
		}
		return x.must(http.StatusOK, http.MethodPut, "/client-users/"+alice, b).json["user"].(map[string]any)
	}
	for i, step := range []struct {
		send map[string]any
		want bool
	}{{nil, false}, {map[string]any{"may_act": true}, true}, {nil, true}, {map[string]any{"may_act": false}, false}} {
		if got := put(step.send)["may_act"]; got != step.want {
			t.Errorf("step %d: may_act %v, want %v", i, got, step.want)
		}
	}
	bob := newUserBody("bob", "readonly")
	bob["may_act"] = true
	if a := x.must(http.StatusCreated, http.MethodPost, "/clients/"+c+"/users", bob); a.json["user"].(map[string]any)["may_act"] != true {
		t.Errorf("created with the tick: %s", a.body)
	}
	if got := x.text(`SELECT details::jsonb->>'may_act' FROM audit_logs WHERE event = 'msp_client_user_created' AND details LIKE '%bob%'`); got != "true" {
		t.Errorf("audit: %q", got)
	}
	x.exec(`INSERT INTO users (id, username, email, role, is_active, created_at, updated_at) VALUES ('old', 'old', 'old@example.com', 'patchmon_msp_client', true, NOW(), NOW())`)
	x.exec(`INSERT INTO msp_client_users (user_id, client_id, role) VALUES ('old', $1, 'host_manager')`, c)
	if got := x.text(`SELECT may_act FROM msp_client_users WHERE user_id = 'old'`); got != "false" {
		t.Errorf("a mapping from before the update may act: %s", got)
	}
}

func TestAccountsNobodyAssigned(t *testing.T) {
	x := newAPIRig(t, Module)
	c := x.newClient("Acme")
	first, second := x.user(models.RoleMSPClient), x.user(models.RoleMSPClient)
	x.must(http.StatusCreated, http.MethodPost, "/clients/"+c+"/users", newUserBody("alice", "readonly"))
	alice := x.text(`SELECT id FROM users WHERE username = 'alice'`)
	list := x.must(http.StatusOK, http.MethodGet, "/client-users", nil)
	for _, want := range []string{fmt.Sprintf(`{"user_id":%q,"client_id":null,"client_name":null,"role":null,"may_act":false}`, first), fmt.Sprintf(`{"user_id":%q,"client_id":null,"client_name":null,"role":null,"may_act":false}`, second),
		fmt.Sprintf(`{"user_id":%q,"client_id":%q,"client_name":"Acme","role":"readonly","may_act":false}`, alice, c)} {
		if !strings.Contains(list.body, want) {
			t.Errorf("list %s\nmisses %s", list.body, want)
		}
	}
	if n := len(list.json["users"].([]any)); n != 3 {
		t.Errorf("%d users listed", n)
	}
	x.state = LoginState{State: "needs_admin", Message: "m"}
	if a := x.as(x.boss, http.MethodPut, "/client-users/"+first, map[string]any{"client_id": c, "role": "readonly"}); a.status != http.StatusConflict || a.code() != "logins_not_ready" {
		t.Errorf("assigned before logins are ready: %d %s", a.status, a.body)
	}
	x.state = LoginState{State: "ready"}
	x.must(http.StatusOK, http.MethodPut, "/client-users/"+first, map[string]any{"client_id": c, "role": "readonly"})
	if a := x.as(first, http.MethodGet, "/me", nil); a.status != http.StatusOK || !strings.Contains(a.body, "Acme") {
		t.Errorf("after assigning: %d %s", a.status, a.body)
	}
	x.must(http.StatusOK, http.MethodDelete, "/client-users/"+second, map[string]any{"role": "host_manager"})
	if got := x.text(`SELECT role FROM users WHERE id = $1`, second); got != "host_manager" {
		t.Errorf("made staff: %s", got)
	}
}

func TestAdministratorsActingAtOnceOverHTTP(t *testing.T) {
	x := newAPIRig(t, Module)
	a, b := x.newClient("A"), x.newClient("B")
	pair := func(f, g func() answer) (out [2]answer) {
		var wg sync.WaitGroup
		for i, fn := range []func() answer{f, g} {
			wg.Add(1)
			go func() { defer wg.Done(); out[i] = fn() }()
		}
		wg.Wait()
		return out
	}
	for range 10 {
		g := x.group("g" + uuid.NewString())
		t1, t2 := x.token(x.boss), x.token(x.boss)
		got := pair(func() answer {
			return x.call(t1, http.MethodPut, "/clients/"+a, map[string]any{"name": "A", "host_group_ids": []string{g}})
		}, func() answer {
			return x.call(t2, http.MethodPut, "/clients/"+b, map[string]any{"name": "B", "host_group_ids": []string{g}})
		})
		if got[0].status+got[1].status != 200+409 || (got[0].code() != "host_groups_taken" && got[1].code() != "host_groups_taken") {
			t.Fatalf("one group, two clients: %s and %s", got[0].body, got[1].body)
		}
	}
	for range 5 {
		s1, s2 := x.user("superadmin"), x.user("superadmin")
		x.exec(`UPDATE users SET is_active = (id IN ($1, $2)) WHERE role = 'superadmin'`, s1, s2)
		t1, t2 := x.token(s1), x.token(s2)
		body := map[string]any{"client_id": a, "role": "readonly"}
		got := pair(func() answer { return x.call(t1, http.MethodPut, "/client-users/"+s2, body) },
			func() answer { return x.call(t2, http.MethodPut, "/client-users/"+s1, body) })
		if left := x.text(`SELECT COUNT(*) FROM users WHERE role = 'superadmin' AND is_active`); left != "1" {
			t.Fatalf("%s superadmins left: %d %s, %d %s", left, got[0].status, got[0].body, got[1].status, got[1].body)
		}
	}
}

func TestLettingANewClientUserActNeedsWhatAClientUserCanHold(t *testing.T) {
	x := newAPIRig(t, Module)
	x.role("viewonly", "can_view_hosts")
	x.role("helper", without(without(keeperFlags, "can_manage_patching"), "can_reboot_hosts")...)
	x.role("keeper", keeperFlags...)
	path, helper, keeper := "/clients/"+x.newClient("Acme")+"/users", x.user("helper"), x.user("keeper")
	body := func(name string, mayAct bool) map[string]any {
		b := newUserBody(name, "viewonly")
		b["may_act"] = mayAct
		return b
	}
	if a := x.as(helper, http.MethodPost, path, body("one", true)); a.status != http.StatusForbidden || a.code() != "user_not_allowed" {
		t.Errorf("without the rights: %d %s", a.status, a.body)
	}
	for name, mayAct := range map[string]bool{"two": false, "three": true} {
		caller := map[bool]string{false: helper, true: keeper}[mayAct]
		if a := x.as(caller, http.MethodPost, path, body(name, mayAct)); a.status != http.StatusCreated || a.json["user"].(map[string]any)["may_act"] != mayAct {
			t.Errorf("may act %v: %d %s", mayAct, a.status, a.body)
		}
	}
	hooked := &beforeUse{d: x.d, hook: func() { x.exec(`UPDATE role_permissions SET can_reboot_hosts = false WHERE role = 'keeper'`) }}
	x.a.d.Users = handler.NewUsersHandler(store.NewUsersStore(hooked), store.NewSessionsStore(x.d), store.NewTrustedDevicesStore(x.d), x.a.d.Permissions, store.NewSettingsStore(x.d), nil, nil, x.d, nil, nil)
	if a := x.as(keeper, http.MethodPost, path, body("four", true)); a.status != http.StatusConflict || a.code() != "caller_changed" {
		t.Errorf("rights lost meanwhile: %d %s", a.status, a.body)
	}
	if n := x.text(`SELECT COUNT(*) FROM msp_client_users`); n != "2" {
		t.Errorf("%s client users, want 2", n)
	}
}

func TestTheWindowSwitchOfAClient(t *testing.T) {
	x := newAPIRig(t, Module)
	get := func(id string) string {
		return x.text(`SELECT act_outside_window::text || ' ' || (SELECT concat_ws(' ', details::jsonb->>'previous_act_outside_window', details::jsonb->>'act_outside_window') FROM audit_logs WHERE details::jsonb->>'client_id' = $1 ORDER BY created_at DESC, id LIMIT 1) FROM msp_clients WHERE id = $1`, id)
	}
	id := x.newClient("Acme")
	if got := get(id); got != "false false" {
		t.Errorf("a new client: %s", got)
	}
	for _, step := range []struct {
		set  any
		want string
	}{{true, "true false true"}, {nil, "true true true"}, {false, "false true false"}} {
		x.exec(`DELETE FROM audit_logs`)
		body := map[string]any{"name": "Acme", "host_group_ids": []string{}}
		if step.set != nil {
			body["act_outside_window"] = step.set
		}
		x.must(http.StatusOK, http.MethodPut, "/clients/"+id, body)
		if got := get(id); got != step.want {
			t.Errorf("set to %v: %s, want %s", step.set, got, step.want)
		}
	}
}

func TestTheWindowSwitchNeedsTheRightToManagePolicies(t *testing.T) {
	x := newAPIRig(t, Module)
	x.role("keeper", keeperFlags...)
	x.role("policies", append([]string{"can_manage_policies"}, keeperFlags...)...)
	keeper, policies := x.user("keeper"), x.user("policies")
	body := func(name string, on any) map[string]any {
		return map[string]any{"name": name, "host_group_ids": []string{}, "act_outside_window": on}
	}
	id := x.newClient("Acme")
	refused := func(what, method, path string, b map[string]any) {
		t.Helper()
		if a := x.as(keeper, method, path, b); a.status != http.StatusForbidden || a.code() != "policies_required" {
			t.Errorf("%s: %d %s", what, a.status, a.body)
		}
	}
	allowed := func(what, caller, method, path string, b map[string]any, on bool) {
		t.Helper()
		a := x.as(caller, method, path, b)
		if a.status >= 300 || a.json["client"].(map[string]any)["act_outside_window"] != on {
			t.Errorf("%s: %d %s", what, a.status, a.body)
		}
	}
	refused("create with it", http.MethodPost, "/clients", body("New", true))
	refused("switch on", http.MethodPut, "/clients/"+id, body("Acme", true))
	allowed("create without it", keeper, http.MethodPost, "/clients", body("New", false), false)
	allowed("switch on with the right", policies, http.MethodPut, "/clients/"+id, body("Acme", true), true)
	refused("switch off", http.MethodPut, "/clients/"+id, body("Acme", false))
	allowed("rename, switch sent unchanged", keeper, http.MethodPut, "/clients/"+id, body("Acme Ltd", true), true)
	allowed("rename, switch left out", keeper, http.MethodPut, "/clients/"+id, body("Acme", nil), true)
}
