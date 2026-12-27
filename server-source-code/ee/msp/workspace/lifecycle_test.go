package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
)

const loginPage = "/api/v1/settings/login-settings"

func TestSuspendResumeDeleteRelease(t *testing.T) {
	r := newRig(t, rigOptions{})
	w, password := r.active("Acme Ltd", acmeHost)
	do := func(method, path string, body any) answer {
		t.Helper()
		return r.want(r.as("root", method, "/"+w.ID+path, body), http.StatusOK, "")
	}
	refused := func(status int, code, method, path string, body any) {
		t.Helper()
		r.want(r.as("root", method, "/"+w.ID+path, body), status, code)
	}
	answers := func(status int) {
		t.Helper()
		if rec := r.send(acmeHost, "", http.MethodGet, loginPage, nil); rec.Code != status {
			t.Errorf("the address answers %d, want %d", rec.Code, status)
		}
	}
	confirm := map[string]string{"confirm": "Acme Ltd"}

	refused(http.StatusConflict, "wrong_state", http.MethodDelete, "", confirm)
	refused(http.StatusConflict, "wrong_state", http.MethodPost, "/release", nil)
	refused(http.StatusConflict, "wrong_state", http.MethodPost, "/continue", nil)
	answers(http.StatusOK)

	for range 2 {
		if a := do(http.MethodPost, "/suspend", nil).Workspace; a.State != suspended || a.Served || a.SuspendedAt == nil {
			t.Errorf("suspended: %+v", a)
		}
		answers(http.StatusServiceUnavailable)
	}
	refused(http.StatusConflict, "wrong_state", http.MethodPost, "/first-password", nil)
	if a := do(http.MethodPost, "/resume", nil).Workspace; a.State != active || !a.Served || a.SuspendedAt != nil {
		t.Errorf("resumed: %+v", a)
	}
	if _, rec := r.login(acmeHost, "ana", password); rec.Code != http.StatusOK {
		t.Errorf("after resuming: %d", rec.Code)
	}

	do(http.MethodPost, "/suspend", nil)
	for _, wrong := range []any{map[string]string{}, map[string]string{"confirm": "acme ltd"}, map[string]string{"confirm": acmeHost}} {
		refused(http.StatusBadRequest, "not_confirmed", http.MethodDelete, "", wrong)
	}
	if databases, roles := r.onServer(w.ID); databases != 1 || roles != 1 {
		t.Fatalf("an unconfirmed deletion dropped something: %d %d", databases, roles)
	}
	crash := errors.New("the process ended")
	for name, set := range map[string]func(func(string) error){"before": func(f func(string) error) { r.api.svc.before = f }, "after": func(f func(string) error) { r.api.svc.after = f }} {
		set(func(string) error { return crash })
		refused(http.StatusInternalServerError, "internal", http.MethodDelete, "", confirm)
		set(nil)
		if a := do(http.MethodGet, "", nil).Workspace; a.State != deleting || a.Served || a.LastError == nil {
			t.Errorf("stopped %s dropping: %+v", name, a)
		}
		refused(http.StatusConflict, "wrong_state", http.MethodPost, "/resume", nil)
		answers(http.StatusServiceUnavailable)
	}
	if a := do(http.MethodDelete, "", confirm).Workspace; a.State != deleted || a.DeletedAt == nil || a.LastError != nil {
		t.Errorf("deleted: %+v", a)
	}
	if databases, roles := r.onServer(w.ID); databases != 0 || roles != 0 {
		t.Errorf("left on the database server: %d databases, %d roles", databases, roles)
	}
	if n := r.count(`SELECT COUNT(*) FROM msp_workspaces WHERE password_enc IS NOT NULL OR admin_password_hash IS NOT NULL`); n != 0 {
		t.Error("a deleted workspace keeps its passwords")
	}
	answers(http.StatusServiceUnavailable)
	r.want(r.as("root", http.MethodPost, "/address-checks", map[string]string{"address": acmeHost}), http.StatusConflict, "address_in_use")
	if a := do(http.MethodPost, "/release", nil).Workspace; a.State != released {
		t.Errorf("released: %+v", a)
	}
	if e, err := r.ws.JobEntry(acmeHost); e != nil || !errors.Is(err, engine.ErrWorkspaceNotServed) {
		t.Errorf("a job of the deleted workspace: %v %v", e, err)
	}
	for _, sql := range []string{`DELETE FROM msp_workspaces`, `UPDATE msp_workspaces SET address = 'other.example.test'`, `UPDATE msp_workspaces SET id = 'x'`} {
		if _, err := r.d.Exec(context.Background(), sql); err == nil {
			t.Errorf("possible: %s", sql)
		}
	}
	again, _ := r.active("Acme Ltd", acmeHost)
	if again.ID == w.ID {
		t.Error("the new workspace is the old one")
	}
	if old := do(http.MethodGet, "", nil).Workspace; old.State != released || old.Served || old.Hosts != nil || old.Administrator.SignedIn != nil {
		t.Errorf("the old row shows the new workspace: %+v", old)
	}
	old, err := r.d.Queries.GetWorkspace(context.Background(), w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.api.svc.openDatabase(context.Background(), old); !errors.Is(err, engine.ErrWorkspaceNotServed) {
		t.Errorf("the old row opens the new workspace's database: %v", err)
	}
	want := "msp_workspace_requested,msp_workspace_created,msp_workspace_suspended,msp_workspace_resumed,msp_workspace_suspended,msp_workspace_deletion_confirmed,msp_workspace_deletion_confirmed,msp_workspace_deletion_confirmed,msp_workspace_deleted,msp_workspace_address_released,msp_workspace_requested,msp_workspace_created"
	var got string
	if err := r.d.RawQueryRow(context.Background(), `SELECT string_agg(event, ',' ORDER BY created_at, id) FROM audit_logs WHERE event LIKE 'msp_workspace%' AND details LIKE '%Acme Ltd%'`).Scan(&got); err != nil || strings.Count(got, ",") != strings.Count(want, ",") {
		t.Errorf("audit entries %s, %v", got, err)
	}
}

func TestDeletingACreationThatStopped(t *testing.T) {
	r := newRig(t, rigOptions{})
	crash := errors.New("the process ended")
	for _, step := range []string{stepRole, stepDatabase, stepMigrations, stepOpen} {
		r.api.svc.before = func(s string) error {
			if s == step {
				return crash
			}
			return nil
		}
		a := r.create("Acme Ltd", acmeHost)
		if w := r.settled(a.Workspace.ID); w.State != creating {
			t.Fatalf("before %s: %+v", step, w)
		}
		r.api.svc.before = nil
		if w := r.want(r.as("root", http.MethodDelete, "/"+a.Workspace.ID, map[string]string{"confirm": "Acme Ltd"}), http.StatusOK, "").Workspace; w.State != released {
			t.Errorf("before %s: %+v", step, w)
		}
		if databases, roles := r.onServer(a.Workspace.ID); databases != 0 || roles != 0 {
			t.Errorf("before %s: %d databases and %d roles left", step, databases, roles)
		}
	}
}

func TestAChangeThatIsNotInForce(t *testing.T) {
	r := newRig(t, rigOptions{})
	w, _ := r.active("Acme Ltd", acmeHost)
	r.src.fails.Store(true)
	r.want(r.as("root", http.MethodPost, "/"+w.ID+"/suspend", nil), http.StatusServiceUnavailable, "reload_failed")
	if a := r.want(r.as("root", http.MethodGet, "/"+w.ID, nil), http.StatusOK, "").Workspace; a.State != suspended || !a.Served {
		t.Errorf("stored but not in force: %+v", a)
	}
	r.want(r.as("root", http.MethodDelete, "/"+w.ID, map[string]string{"confirm": "Acme Ltd"}), http.StatusServiceUnavailable, "reload_failed")
	if databases, _ := r.onServer(w.ID); databases != 1 {
		t.Error("the database of a workspace that still answers was dropped")
	}
	a := r.want(r.as("root", http.MethodPost, "", createBody("Beta Ltd", "beta.example.test", r.checked("beta.example.test"))), http.StatusAccepted, "")
	if b := r.settled(a.Workspace.ID); b.State != creating || b.Creation.Error == nil || len(b.Creation.Done) != 0 {
		t.Errorf("a creation without a reload goes on: %+v", b)
	}
	r.src.fails.Store(false)
	r.want(r.as("root", http.MethodDelete, "/"+w.ID, map[string]string{"confirm": "Acme Ltd"}), http.StatusOK, "")
	if rec := r.send(acmeHost, "", http.MethodGet, loginPage, nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("deleted: %d", rec.Code)
	}
}

func TestOneCreationAtATime(t *testing.T) {
	r := newRig(t, rigOptions{})
	wait := make(chan struct{})
	r.api.svc.before = func(step string) error {
		if step == stepRole {
			<-wait
		}
		return nil
	}
	first := r.create("Acme Ltd", acmeHost)
	if w := r.want(r.as("root", http.MethodGet, "/"+first.Workspace.ID, nil), http.StatusOK, "").Workspace; w.Creation == nil || !w.Creation.Running {
		t.Errorf("running: %+v", w)
	}
	check := r.checked("beta.example.test")
	r.want(r.as("root", http.MethodPost, "", createBody("Beta Ltd", "beta.example.test", check)), http.StatusConflict, "busy")
	r.want(r.as("root", http.MethodPost, "/"+first.Workspace.ID+"/continue", nil), http.StatusConflict, "busy")
	r.want(r.as("root", http.MethodDelete, "/"+first.Workspace.ID, map[string]string{"confirm": "Acme Ltd"}), http.StatusConflict, "busy")
	close(wait)
	r.settled(first.Workspace.ID)
	r.want(r.as("root", http.MethodPost, "", createBody("acme ltd ", "beta.example.test", check)), http.StatusConflict, "name_in_use")
	b := r.want(r.as("root", http.MethodPost, "", createBody("Beta Ltd", "beta.example.test", check)), http.StatusAccepted, "")
	r.settled(b.Workspace.ID)
}

func TestWhoMayDoWhat(t *testing.T) {
	r := newRig(t, rigOptions{})
	w, _ := r.active("Acme Ltd", acmeHost)
	routes := []struct{ method, path string }{
		{http.MethodPost, "/address-checks"}, {http.MethodGet, "/address-checks/x"}, {http.MethodPost, ""}, {http.MethodPost, "/" + w.ID + "/continue"}, {http.MethodPost, "/" + w.ID + "/first-password"},
		{http.MethodPost, "/" + w.ID + "/suspend"}, {http.MethodPost, "/" + w.ID + "/resume"}, {http.MethodDelete, "/" + w.ID}, {http.MethodPost, "/" + w.ID + "/release"},
	}
	for _, rt := range routes {
		r.want(r.as("boss", rt.method, rt.path, map[string]string{"confirm": "Acme Ltd"}), http.StatusForbidden, "not_superadmin")
		if rec := r.send(mainHost, "", rt.method, "/api/v1/msp/workspaces"+rt.path, nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s signed out: %d", rt.method, rt.path, rec.Code)
		}
	}
	for _, path := range []string{"", "/" + w.ID} {
		if rec := r.as("reader", http.MethodGet, path, nil); rec.Code != http.StatusForbidden {
			t.Errorf("a reader sees %q: %d", path, rec.Code)
		}
	}
	if _, err := r.d.Exec(context.Background(), `UPDATE users SET role = 'admin' WHERE username = 'root'`); err != nil {
		t.Fatal(err)
	}
	r.want(r.as("root", http.MethodPost, "/"+w.ID+"/suspend", nil), http.StatusForbidden, "not_superadmin")

	own, err := pgx.Connect(context.Background(), r.urlOf(w.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = own.Close(context.Background()) }()
	if _, err := own.Exec(context.Background(), `UPDATE users SET password_change_required = false, tfa_enrolment_required = false, password_hash = $1`, *mustHash(r)); err != nil {
		t.Fatal(err)
	}
	inside, rec := r.login(acmeHost, "ana", testPassword)
	if inside == "" {
		t.Fatalf("sign in to the workspace: %d %s", rec.Code, rec.Body)
	}
	for _, rt := range append(routes, struct{ method, path string }{http.MethodGet, ""}, struct{ method, path string }{http.MethodGet, "/" + w.ID}) {
		if rec := r.send(acmeHost, inside, rt.method, "/api/v1/msp/workspaces"+rt.path, map[string]string{}); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s inside a workspace: %d %s", rt.method, rt.path, rec.Code, rec.Body)
		}
	}
}

func mustHash(r *rig) *string {
	r.t.Helper()
	var h string
	if err := r.d.RawQueryRow(context.Background(), `SELECT password_hash FROM users WHERE username = 'root'`).Scan(&h); err != nil {
		r.t.Fatal(err)
	}
	return &h
}

func TestWithoutALicence(t *testing.T) {
	r := newRig(t, rigOptions{unlicensed: true})
	if a := r.want(r.as("root", http.MethodGet, "", nil), http.StatusOK, ""); a.Server.State != "unlicensed" {
		t.Errorf("state %+v", a.Server)
	}
	for _, path := range []string{"", "/x/continue", "/x/resume"} {
		r.want(r.as("root", http.MethodPost, path, map[string]string{}), http.StatusPaymentRequired, "module_not_available")
	}
	r.want(r.as("root", http.MethodPost, "/x/suspend", nil), http.StatusNotFound, "workspace_not_found")
}

func TestTheSettingIsGoneButThereAreWorkspaces(t *testing.T) {
	r := newRig(t, rigOptions{})
	ctx := context.Background()
	w, password := r.active("Acme Ltd", acmeHost)
	ana, root := r.ana(w.ID, acmeHost, password), r.tokens["root"]
	cfg := *r.cfg
	cfg.MSPWorkspacesEnabled = false
	restart := func() {
		t.Helper()
		var said bytes.Buffer
		ws, err := engine.StartWorkspaces(ctx, &cfg, engine.Main{DB: r.d}, NewSource(r.d, &cfg), slog.New(slog.NewTextHandler(&said, nil)))
		if err != nil || ws == nil || hostctx.ProcessMode() != hostctx.ModeWorkspaces || !strings.Contains(said.String(), engine.WorkspacesStayOn) {
			t.Fatalf("started: %v %v %q", ws != nil, err, said.String())
		}
		mr := miniredis.RunT(t)
		rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = rdb.Close() })
		r.ws = ws
		r.h = server.NewRouter(ctx, &cfg, r.d, rdb, nil, nil, nil, nil, ws.Pools(), nil, nil, slog.New(slog.DiscardHandler), nil, r.lic)
		r.api = built
	}
	const me = "/api/v1/auth/profile"
	restart()
	if out := r.send(acmeHost, ana, http.MethodGet, me, nil); out.Code != http.StatusOK || !strings.Contains(out.Body.String(), `"ana"`) {
		t.Errorf("the workspace: %d %s", out.Code, out.Body)
	}
	if out := r.send(acmeHost, root, http.MethodGet, me, nil); out.Code != http.StatusUnauthorized {
		t.Errorf("main's sign-in at the workspace's address: %d %s", out.Code, out.Body)
	}
	closed := func(state string) {
		t.Helper()
		restart()
		for _, token := range []string{ana, root, ""} {
			if out := r.send(acmeHost, token, http.MethodGet, me, nil); out.Code != http.StatusServiceUnavailable {
				t.Errorf("%s, its address: %d %s", state, out.Code, out.Body)
			}
		}
		if out := r.send(mainHost, root, http.MethodGet, me, nil); out.Code != http.StatusOK {
			t.Errorf("%s, main: %d %s", state, out.Code, out.Body)
		}
	}
	r.want(r.as("root", http.MethodPost, "/"+w.ID+"/suspend", nil), http.StatusOK, "")
	closed("suspended")
	r.want(r.as("root", http.MethodDelete, "/"+w.ID, map[string]string{"confirm": "Acme Ltd"}), http.StatusOK, "")
	closed("deleted")
}

func TestAddressesThatCannotBeUsed(t *testing.T) {
	r := newRig(t, rigOptions{})
	if _, err := r.d.Exec(context.Background(), `UPDATE settings SET server_url = 'https://main.example.test:8443'`); err != nil {
		t.Fatal(err)
	}
	for address, code := range map[string]string{
		"": "invalid_address", "acme": "invalid_address", "localhost": "invalid_address", "192.168.1.10": "invalid_address", "https://acme.example.test": "invalid_address",
		"acme.example.test:8443": "invalid_address", "acme.example.test.": "invalid_address", "acme_1.example.test": "invalid_address", "*.example.test": "invalid_address", "acme.example.test/x": "invalid_address",
		mainHost: "address_is_main", "Main.example.test": "address_is_main",
	} {
		status := http.StatusBadRequest
		if code == "address_is_main" {
			status = http.StatusConflict
		}
		r.want(r.as("root", http.MethodPost, "/address-checks", map[string]string{"address": address}), status, code)
		r.want(r.as("root", http.MethodPost, "", createBody("Acme Ltd", address, "")), status, code)
	}
	task, err := queue.NewReportNowTask("api-1", "ACME.example.test:443")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.queue.Enqueue(task); err != nil {
		t.Fatal(err)
	}
	r.want(r.as("root", http.MethodPost, "/address-checks", map[string]string{"address": acmeHost}), http.StatusConflict, "address_has_jobs")

	check := r.checked("beta.example.test")
	r.want(r.as("root", http.MethodPost, "", createBody("Gamma Ltd", "gamma.example.test", check)), http.StatusConflict, "check_missing")
	r.want(r.as("root", http.MethodPost, "", createBody("Beta Ltd", "beta.example.test", "")), http.StatusConflict, "check_missing")
	body := createBody("Beta Ltd", "beta.example.test", check)
	body["administrator"] = map[string]string{"first_name": "Ana", "last_name": "Ruiz", "username": "a@b", "email": "ana@example.test"}
	r.want(r.as("root", http.MethodPost, "", body), http.StatusBadRequest, "invalid_administrator")
	body["administrator"] = map[string]string{"username": "ana", "email": "ana@example.test"}
	r.want(r.as("root", http.MethodPost, "", body), http.StatusBadRequest, "invalid_administrator")
	r.want(r.as("root", http.MethodPost, "", createBody(" ", "beta.example.test", check)), http.StatusBadRequest, "invalid_name")
	r.api.svc.before = func(string) error { return errors.New("stop") }
	a := r.want(r.as("root", http.MethodPost, "", createBody("Beta Ltd", "beta.example.test", check)), http.StatusAccepted, "")
	r.settled(a.Workspace.ID)
	if _, ok := r.api.checks.get(check); ok {
		t.Error("a check can be used twice")
	}
	r.want(r.as("root", http.MethodPost, "/address-checks", map[string]string{"address": "beta.example.test"}), http.StatusConflict, "address_in_use")
}

func TestOnePasswordThatCannotBeReadClosesOneWorkspace(t *testing.T) {
	r := newRig(t, rigOptions{})
	a, _ := r.active("Acme Ltd", acmeHost)
	b, _ := r.active("Beta Ltd", "beta.example.test")
	if _, err := r.d.Exec(context.Background(), `UPDATE msp_workspaces SET password_enc = 'unreadable' WHERE id = $1`, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.ws.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	for host, status := range map[string]int{acmeHost: http.StatusServiceUnavailable, "beta.example.test": http.StatusOK, mainHost: http.StatusOK} {
		if rec := r.send(host, "", http.MethodGet, loginPage, nil); rec.Code != status {
			t.Errorf("%s answers %d", host, rec.Code)
		}
	}
	if w := r.want(r.as("root", http.MethodGet, "/"+a.ID, nil), http.StatusOK, "").Workspace; w.State != active || w.Served {
		t.Errorf("not served: %+v", w)
	}
	_ = b
}

// Main's database user is often not a superuser. These are the least rights that are enough, and none at all.
func TestWithoutASuperuser(t *testing.T) {
	r := newRig(t, rigOptions{})
	ctx := context.Background()
	as := func(attributes string) *database.DB {
		t.Helper()
		name := "msp_ws_test_" + randomHex(6)
		if _, err := r.d.Exec(ctx, `CREATE ROLE `+name+` LOGIN PASSWORD 'x' `+attributes); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := r.d.Exec(ctx, `DROP OWNED BY `+name); err != nil {
				t.Error(err)
			}
			if _, err := r.d.Exec(ctx, `DROP ROLE `+name); err != nil {
				t.Error(err)
			}
		})
		u, err := url.Parse(r.cfg.DatabaseURL)
		if err != nil {
			t.Fatal(err)
		}
		u.User = url.UserPassword(name, "x")
		d, err := database.NewFromURL(ctx, u.String(), 2, 0, r.cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return d
	}
	if f, err := (cluster{as("")}).facts(ctx); err != nil || f.mayCreate || f.pooled {
		t.Errorf("no rights: %+v %v", f, err)
	}
	c := cluster{as("CREATEDB CREATEROLE")}
	if f, err := c.facts(ctx); err != nil || !f.mayCreate {
		t.Errorf("enough rights: %+v %v", f, err)
	}
	name, password := newDatabaseName(), randomHex(24)
	t.Cleanup(func() { _ = cluster{r.d}.drop(ctx, name) })
	for range 2 {
		if err := c.createRole(ctx, name, password); err != nil {
			t.Fatal(err)
		}
		if err := c.createDatabase(ctx, name); err != nil {
			t.Fatal(err)
		}
	}
	u, err := url.Parse(r.cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	u.User, u.Path = url.UserPassword(name, password), "/"+name
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE EXTENSION pg_trgm; CREATE TABLE t (id int)`); err != nil {
		t.Errorf("the owner of the new database: %v", err)
	}
	for range 2 {
		if err := c.drop(ctx, name); err != nil {
			t.Fatal(err)
		}
	}
	pool.Close()
}

func TestTheDatabaseUserOfAWorkspaceReadsNothingOfMain(t *testing.T) {
	r := newRig(t, rigOptions{})
	ctx := context.Background()
	w, _ := r.active("Acme Ltd", acmeHost)
	cfg, err := pgx.ParseConfig(r.urlOf(w.ID))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database, err = mainDatabase(ctx, r); err != nil {
		t.Fatal(err)
	}
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return
	}
	defer func() { _ = c.Close(ctx) }()
	rows, err := c.Query(ctx, `SELECT c.oid::regclass::text FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = 'public'
		AND c.relkind IN ('r', 'p', 'v', 'm', 'f') AND has_any_column_privilege(c.oid, 'SELECT, INSERT, UPDATE, REFERENCES')`)
	if err != nil {
		t.Fatal(err)
	}
	if open, err := pgx.CollectRows(rows, pgx.RowTo[string]); err != nil || len(open) != 0 {
		t.Errorf("open to a workspace's database user: %v %v", open, err)
	}
	if _, err := c.Exec(ctx, `CREATE TABLE public.x (id int)`); err == nil {
		t.Error("it can create tables in main's database")
	}
}

func mainDatabase(ctx context.Context, r *rig) (name string, err error) {
	err = r.d.RawQueryRow(ctx, `SELECT current_database()`).Scan(&name)
	return name, err
}

func TestOnlyOurOwnNamesReachAStatement(t *testing.T) {
	r := newRig(t, rigOptions{off: true})
	c := cluster{r.d}
	for _, name := range []string{"", "patchmon_db", "patchmon_ws_", "patchmon_ws_0123456789abcdeg", `patchmon_ws_0123456789abcdef"; DROP DATABASE x; --`, "patchmon_ws_0123456789abcdef\n"} {
		if c.createRole(context.Background(), name, "x") == nil || c.createDatabase(context.Background(), name) == nil || c.drop(context.Background(), name) == nil {
			t.Errorf("%q was used", name)
		}
	}
}

func TestAServerKilledInsideAMigration(t *testing.T) {
	r := newRig(t, rigOptions{})
	ctx := context.Background()
	r.api.svc.after = func(step string) error {
		if step == stepMigrations {
			return errors.New("the process ended")
		}
		return nil
	}
	id := r.create("Acme Ltd", acmeHost).Workspace.ID
	r.settled(id)
	r.api.svc.after = nil
	own, err := pgx.Connect(ctx, r.urlOf(id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := own.Exec(ctx, `UPDATE schema_migrations SET dirty = true`); err != nil {
		t.Fatal(err)
	}
	_ = own.Close(ctx)
	r.want(r.as("root", http.MethodPost, "/"+id+"/continue", nil), http.StatusAccepted, "")
	if w := r.settled(id); w.State != creating || w.Creation.Error == nil || !strings.Contains(*w.Creation.Error, "Delete the workspace and create it again") {
		t.Fatalf("continued: %+v %+v", w, w.Creation)
	}
	r.want(r.as("root", http.MethodDelete, "/"+id, map[string]string{"confirm": "Acme Ltd"}), http.StatusOK, "")
	r.active("Acme Ltd", acmeHost)
}

func TestACreationWhoseLastStepIsNotInForce(t *testing.T) {
	r := newRig(t, rigOptions{})
	r.api.svc.before = func(step string) error {
		r.src.fails.Store(step == stepOpen)
		return nil
	}
	id := r.create("Acme Ltd", acmeHost).Workspace.ID
	if w := r.settled(id); w.State != active || w.Served || w.LastError == nil {
		t.Fatalf("stored but not in force: %+v", w)
	}
	if rec := r.send(acmeHost, "", http.MethodGet, loginPage, nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("the address answers %d", rec.Code)
	}
	r.src.fails.Store(false)
	if w := r.want(r.as("root", http.MethodPost, "/"+id+"/resume", nil), http.StatusOK, "").Workspace; w.State != active || !w.Served || w.LastError != nil {
		t.Errorf("in force: %+v", w)
	}
}

func TestAnAddressInCORSOriginIsExplainedOnThePage(t *testing.T) {
	r := newRig(t, rigOptions{})
	w, _ := r.active("Acme Ltd", acmeHost)
	if w.Problem != nil {
		t.Errorf("a problem without a cause: %+v", w)
	}
	restarted, err := engine.NewWorkspaces(context.Background(), r.src, r.cfg, engine.Main{DB: r.d, Origins: "https://" + mainHost + ", https://" + acmeHost}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	r.api.d.Workspaces, r.api.svc.ws = restarted, restarted
	for _, state := range []string{active, suspended} {
		if _, err := r.d.Exec(context.Background(), `UPDATE msp_workspaces SET state = $1`, state); err != nil {
			t.Fatal(err)
		}
		got := r.want(r.as("root", http.MethodGet, "/"+w.ID, nil), http.StatusOK, "").Workspace
		if got.Served || got.Problem == nil || *got.Problem != addressListed || got.LastError == nil || !strings.Contains(*got.LastError, "Remove it there and restart") {
			t.Errorf("%s: %+v", state, got)
		}
	}
}

func TestTheServerShowsItsConnections(t *testing.T) {
	r := newRig(t, rigOptions{})
	state := func() serverBody {
		t.Helper()
		return r.want(r.as("root", http.MethodGet, "", nil), http.StatusOK, "").Server
	}
	before := state()
	if c := before.Connections; c == nil || c.Needed != r.cfg.DBConnectionLimit+5 || c.Allowed < 50 {
		t.Fatalf("without a workspace: %+v", before)
	}
	w, _ := r.active("Acme Ltd", acmeHost)
	if after := state(); after.State != "ready" || after.Connections.Needed != before.Connections.Needed+r.cfg.HostPoolMaxConns || after.Room != before.Room-1 {
		t.Errorf("with one workspace: %+v, before %+v", after, before)
	}
	r.cfg.HostPoolMaxConns = before.Connections.Allowed
	if tight := state(); tight.State != "full" || tight.Room != 0 || !strings.Contains(tight.Message, "but PostgreSQL allows") || !strings.Contains(tight.Message, "Raise max_connections") || tight.Connections.Needed <= tight.Connections.Allowed {
		t.Errorf("too many: %+v", tight)
	}
	if one := r.want(r.as("root", http.MethodGet, "/"+w.ID, nil), http.StatusOK, "").Workspace; !one.Served {
		t.Errorf("the workspace goes on: %+v", one)
	}
}

func TestAWorkspaceDuringItsUpgradeOnThePage(t *testing.T) {
	r := newRig(t, rigOptions{})
	w, _ := r.active("Acme Ltd", acmeHost)
	var waits atomic.Bool
	waits.Store(true)
	r.ws.Pools().WithOpener(func(ctx context.Context, e *hostctx.Entry) (*database.DB, error) {
		if waits.Load() {
			return nil, fmt.Errorf("open: %w", hostctx.ErrUpgrading)
		}
		return database.NewFromURL(ctx, e.DatabaseURL, 2, 0, r.cfg)
	})
	r.ws.Pools().Evict(acmeHost)
	page := func() workspaceBody {
		t.Helper()
		return r.want(r.as("root", http.MethodGet, "/"+w.ID, nil), http.StatusOK, "").Workspace
	}
	if got := page(); got.State != active || got.Served || got.Problem == nil || *got.Problem != "upgrading" || got.LastError == nil || !strings.Contains(*got.LastError, "being upgraded") {
		t.Errorf("during the upgrade: %+v", got)
	}
	r.want(r.as("root", http.MethodPost, "/"+w.ID+"/first-password", nil), http.StatusServiceUnavailable, "upgrading")
	if rec := r.send(acmeHost, "", http.MethodGet, loginPage, nil); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"upgrading"`) {
		t.Errorf("the address: %d %s", rec.Code, rec.Body)
	}
	c := newCounter(r.api.svc)
	row, err := r.d.Queries.GetWorkspace(context.Background(), w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.read(context.Background(), row); !errors.Is(err, hostctx.ErrUpgrading) {
		t.Errorf("counted in a half upgraded database: %v", err)
	}
	waits.Store(false)
	if got := page(); !got.Served || got.Problem != nil || got.LastError != nil {
		t.Errorf("after the upgrade: %+v", got)
	}
}

func TestADeletionWhoseLastStepIsNotInForceIsRepeated(t *testing.T) {
	r := newRig(t, rigOptions{})
	w, _ := r.active("Acme Ltd", acmeHost)
	confirm := map[string]string{"confirm": "Acme Ltd"}
	r.want(r.as("root", http.MethodPost, "/"+w.ID+"/suspend", nil), http.StatusOK, "")
	r.api.svc.after = func(string) error { r.src.fails.Store(true); return nil }
	r.want(r.as("root", http.MethodDelete, "/"+w.ID, confirm), http.StatusServiceUnavailable, "reload_failed")
	r.src.fails.Store(false)
	if a := r.want(r.as("root", http.MethodDelete, "/"+w.ID, confirm), http.StatusOK, "").Workspace; a.State != deleted {
		t.Errorf("repeated: %+v", a)
	}
	if n := r.count(`SELECT COUNT(*) FROM audit_logs WHERE event = 'msp_workspace_deleted'`); n != 1 {
		t.Errorf("%d audit entries", n)
	}
}

func TestADeletionOfOneThatWasNeverOpenIsRepeated(t *testing.T) {
	r := newRig(t, rigOptions{})
	r.api.svc.before = func(string) error { return errors.New("the process ended") }
	id := r.create("Acme Ltd", acmeHost).Workspace.ID
	r.settled(id)
	r.api.svc.before, r.api.svc.after = nil, func(string) error { r.src.fails.Store(true); return nil }
	confirm := map[string]string{"confirm": "Acme Ltd"}
	r.want(r.as("root", http.MethodDelete, "/"+id, confirm), http.StatusServiceUnavailable, "reload_failed")
	r.src.fails.Store(false)
	if a := r.want(r.as("root", http.MethodDelete, "/"+id, confirm), http.StatusOK, "").Workspace; a.State != released {
		t.Errorf("repeated: %+v", a)
	}
	if e, err := r.ws.JobEntry(acmeHost); e != nil || !errors.Is(err, engine.ErrWorkspaceNotServed) {
		t.Errorf("a job for it: %v %v", e, err)
	}
	if rec := r.send(acmeHost, "", http.MethodGet, loginPage, nil); rec.Code == http.StatusServiceUnavailable {
		t.Errorf("the address is still closed: %d", rec.Code)
	}
}
