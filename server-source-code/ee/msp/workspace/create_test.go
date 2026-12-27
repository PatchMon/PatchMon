package workspace

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

func (r *rig) urlOf(id string) string {
	r.t.Helper()
	row, err := r.d.Queries.GetWorkspace(context.Background(), id)
	if err != nil {
		r.t.Fatal(err)
	}
	enc, err := util.NewEncryption()
	if err != nil {
		r.t.Fatal(err)
	}
	u, err := databaseURL(r.cfg.DatabaseURL, row.DatabaseName, row.PasswordEnc, enc)
	if err != nil {
		r.t.Fatal(err)
	}
	return u
}

func TestCreatingAWorkspace(t *testing.T) {
	r := newRig(t, rigOptions{})
	ctx := context.Background()
	if a := r.want(r.as("boss", http.MethodGet, "", nil), http.StatusOK, ""); a.CanManage {
		t.Error("an admin cannot manage")
	}
	if a := r.want(r.as("root", http.MethodGet, "", nil), http.StatusOK, ""); a.Server.State != "ready" || a.Server.Room < 1 || !a.CanManage || len(a.List) != 0 {
		t.Fatalf("before: %+v", a)
	}
	made := r.create("Acme Ltd", acmeHost)
	if made.Workspace.State != creating || made.Workspace.Creation == nil || len(made.Password) != passwordLength {
		t.Fatalf("first answer: %+v", made)
	}
	w := r.settled(made.Workspace.ID)
	if w.State != active || !w.Served || w.Creation != nil || w.LastError != nil || w.ActiveAt == nil || w.Hosts == nil || *w.Hosts != 0 || w.Connections == nil || w.SizeBytes == nil ||
		w.Administrator.SignedIn == nil || *w.Administrator.SignedIn {
		t.Fatalf("active: %+v", w)
	}

	own, err := pgx.Connect(ctx, r.urlOf(w.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = own.Close(ctx) }()
	var got string
	if err := own.QueryRow(ctx, `SELECT concat_ws(' ', server_url, signup_enabled, metrics_enabled, update_available,
		(SELECT concat_ws(' ', role, password_change_required, tfa_enrolment_required, is_active) FROM users WHERE username = 'ana'), (SELECT COUNT(*) FROM users), (SELECT COUNT(*) FROM install_state)) FROM settings`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "https://" + acmeHost + " f f f superadmin t t t 1 1"; got != want {
		t.Errorf("new database: %s, want %s", got, want)
	}
	var plain bool
	if err := own.QueryRow(ctx, `SELECT NOT (rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls) FROM pg_roles WHERE rolname = current_user`).Scan(&plain); err != nil || !plain {
		t.Errorf("the workspace's database user has extra rights: %v", err)
	}

	renewed := r.want(r.as("root", http.MethodPost, "/"+w.ID+"/first-password", nil), http.StatusOK, "").Password
	if _, rec := r.login(acmeHost, "ana", made.Password); rec.Code == http.StatusOK || renewed == made.Password {
		t.Error("the old first password still works")
	}
	var told int
	if err := own.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE event = 'msp_workspace_first_password_renewed'`).Scan(&told); err != nil || told != 1 {
		t.Errorf("%d entries in the workspace's own audit log, %v", told, err)
	}
	if _, rec := r.login(acmeHost, "ana", renewed); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "token") {
		t.Errorf("the administrator signs in: %d %s", rec.Code, rec.Body)
	}
	if _, rec := r.login(mainHost, "ana", renewed); rec.Code == http.StatusOK {
		t.Error("the administrator exists on main")
	}
	if _, rec := r.login(acmeHost, "root", testPassword); rec.Code == http.StatusOK {
		t.Error("main's staff have a way into the workspace")
	}
	if n := r.count(`SELECT COUNT(*) FROM msp_workspaces w WHERE w::text LIKE '%' || $1 || '%' OR w.admin_password_hash IS NOT NULL OR w::text LIKE '%' || $2 || '%'`, made.Password, renewed); n != 0 {
		t.Error("the first password is stored")
	}
	if n := r.count(`SELECT COUNT(*) FROM audit_logs WHERE event IN ('msp_workspace_requested', 'msp_workspace_created') AND success AND user_id = (SELECT id FROM users WHERE username = 'root')`); n != 2 {
		t.Errorf("%d audit entries", n)
	}

	other, _ := r.active("Beta Ltd", "beta.example.test")
	for name, db := range map[string]string{"another workspace's database": other.ID} {
		row, err := r.d.Queries.GetWorkspace(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := pgx.ParseConfig(r.urlOf(w.ID))
		if err != nil {
			t.Fatal(err)
		}
		cfg.Database = row.DatabaseName
		if c, err := pgx.ConnectConfig(ctx, cfg); err == nil {
			_ = c.Close(ctx)
			t.Errorf("a workspace's user can open %s", name)
		}
	}
	list := r.want(r.as("root", http.MethodGet, "", nil), http.StatusOK, "")
	if len(list.List) != 2 || !list.List[0].Served || !list.List[1].Served {
		t.Errorf("list: %+v", list.List)
	}
}

// One creation is stopped before and after every step, as a crash would, and continued each time.
func TestACreationContinuesAfterEveryStop(t *testing.T) {
	r := newRig(t, rigOptions{})
	type stop struct {
		step  string
		after bool
	}
	var stops []stop
	for _, step := range allSteps {
		stops = append(stops, stop{step, false})
		if step != stepOpen {
			stops = append(stops, stop{step, true})
		}
	}
	next := stops[0]
	crash := errors.New("the process ended")
	hook := func(after bool) func(string) error {
		return func(step string) error {
			if next == (stop{step, after}) {
				return crash
			}
			return nil
		}
	}
	r.api.svc.before, r.api.svc.after = hook(false), hook(true)
	id, password := "", ""
	for i, s := range stops {
		next = s
		if i == 0 {
			a := r.create("Acme Ltd", acmeHost)
			id, password = a.Workspace.ID, a.Password
		} else {
			a := r.want(r.as("root", http.MethodPost, "/"+id+"/continue", nil), http.StatusAccepted, "")
			if a.Password == "" || a.Password == password {
				t.Errorf("%+v: no new first password", s)
			}
			password = a.Password
		}
		w := r.settled(id)
		if w.State != creating || w.Creation == nil || w.Creation.Error == nil || w.Served || slices.Contains(w.Creation.Done, s.step) {
			t.Fatalf("stopped at %+v: %+v %+v", s, w, w.Creation)
		}
		if rec := r.send(acmeHost, "", http.MethodGet, "/api/v1/settings/login-settings", nil); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("stopped at %+v: the address answers %d", s, rec.Code)
		}
		databases, roles := r.onServer(id)
		if wantRole, wantDatabase := s != stops[0], i >= 3; (roles == 1) != wantRole || (databases == 1) != wantDatabase {
			t.Errorf("stopped at %+v: %d roles and %d databases left", s, roles, databases)
		}
	}
	next = stop{}
	last := r.want(r.as("root", http.MethodPost, "/"+id+"/continue", nil), http.StatusAccepted, "")
	if w := r.settled(id); w.State != active || !w.Served {
		t.Fatalf("in the end: %+v", w)
	}
	if _, rec := r.login(acmeHost, "ana", last.Password); rec.Code != http.StatusOK {
		t.Errorf("the last first password: %d %s", rec.Code, rec.Body)
	}
	if _, rec := r.login(acmeHost, "ana", password); rec.Code == http.StatusOK {
		t.Error("the first password of an earlier try still works")
	}
	r.want(r.as("root", http.MethodPost, "/"+id+"/continue", nil), http.StatusConflict, "wrong_state")
}

func TestNoNewFirstPasswordOnceSomebodySignedIn(t *testing.T) {
	r := newRig(t, rigOptions{})
	w, password := r.active("Acme Ltd", acmeHost)
	refused := func(when string) {
		t.Helper()
		page := r.want(r.as("root", http.MethodGet, "/"+w.ID, nil), http.StatusOK, "").Workspace.Administrator.SignedIn
		rec := r.as("root", http.MethodPost, "/"+w.ID+"/first-password", nil)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "already_used") || page == nil || !*page {
			t.Errorf("%s: %d %s, the page says %v", when, rec.Code, rec.Body, page)
		}
	}
	r.inside(w.ID, `UPDATE users SET oidc_sub = 'sso', last_login = NOW()`)
	refused("single sign-on, which leaves the first password as it is")
	r.inside(w.ID, `UPDATE users SET oidc_sub = NULL, last_login = NULL`)
	if _, rec := r.login(acmeHost, "ana", password); rec.Code != http.StatusOK {
		t.Fatalf("sign in: %d %s", rec.Code, rec.Body)
	}
	refused("signed in")
	r.inside(w.ID, `UPDATE users SET last_login = NULL`)
	refused("the time of the sign-in was not stored")
	r.inside(w.ID, `UPDATE users SET last_login = NOW(), password_change_required = false`)
	r.inside(w.ID, `DELETE FROM user_sessions`)
	refused("an own password")
	r.inside(w.ID, `UPDATE users SET previous_password_hash = NULL, password_change_required = true`)
	refused("a temporary password from another administrator")
	r.inside(w.ID, `UPDATE users SET username = 'boss' WHERE username = 'ana'`)
	r.inside(w.ID, `INSERT INTO users (id, username, email, role, is_active, updated_at, password_change_required) VALUES ('new', 'ana', 'new@example.test', 'superadmin', true, NOW(), true)`)
	refused("a new user with the name of the first one")
}

func TestFirstPasswordsFollowALongerRule(t *testing.T) {
	r := newRig(t, rigOptions{})
	t.Setenv("PASSWORD_MIN_LENGTH", "24")
	r.cfg.PasswordMinLength = 24
	if n := r.api.svc.passwordLength(context.Background()); n != 24 {
		t.Errorf("length %d", n)
	}
	r.cfg.PasswordMinLength = 8
	t.Setenv("PASSWORD_MIN_LENGTH", "8")
	if n := r.api.svc.passwordLength(context.Background()); n != passwordLength {
		t.Errorf("length %d", n)
	}
}
