package workspace

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
)

const betaHost = "beta.example.test"

const addHosts = `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, last_update, api_id, api_key, status, expected_platform)
	SELECT gen_random_uuid(), 'h', 'linux', '1', NOW(), NOW(), gen_random_uuid(), gen_random_uuid(), 'active', CASE WHEN n <= $2::int THEN 'darwin' END FROM generate_series(1, $1::int) n`

// inside runs sql in the workspace's own database, whether it is served or not.
func (r *rig) inside(id, sql string, args ...any) {
	r.t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, r.urlOf(id))
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	if _, err := c.Exec(ctx, sql, args...); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
}

func (r *rig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.d.Exec(context.Background(), sql, args...); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
}

func TestTheHostsOfAllWorkspacesCount(t *testing.T) {
	r := newRig(t, rigOptions{})
	acme, _ := r.active("Acme Ltd", acmeHost)
	beta, _ := r.active("Beta Ltd", betaHost)
	r.exec(addHosts, 100, 0)
	r.inside(acme.ID, addHosts, 10, 3)
	r.inside(beta.ID, addHosts, 1, 1)

	now := time.Now()
	restarted := func() *counter {
		c := newCounter(r.api.svc)
		c.now = func() time.Time { return now }
		return c
	}
	c := restarted()
	hosts := func(what, own string, want, macs int) {
		t.Helper()
		u, err := c.elsewhere(context.Background(), own, true)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if u.TotalHosts != want || u.ActiveHosts30d != want || u.Limits["pmvas"] != macs {
			t.Errorf("%s: %+v, want %d hosts and %d Macs", what, u, want, macs)
		}
	}
	if w := r.want(r.as("root", http.MethodGet, "/"+acme.ID, nil), http.StatusOK, "").Workspace; w.Counts != nil {
		t.Errorf("a page view counted: %+v", w.Counts)
	}
	hosts("for main", "", 11, 4)
	hosts("for acme", acme.ID, 101, 1)
	counts := func(what, id string, want *countsBody) {
		t.Helper()
		got := r.want(r.as("root", http.MethodGet, "/"+id, nil), http.StatusOK, "").Workspace.Counts
		if want == nil || got == nil {
			if got != want {
				t.Errorf("%s: %+v, want %+v", what, got, want)
			}
			return
		}
		at := got.CountedAt
		if got.CountedAt = nil; *got != *want || at == nil {
			t.Errorf("%s: %+v at %v, want %+v", what, got, at, want)
		}
	}
	counts("on the page", acme.ID, &countsBody{Total: 10, Active30d: 10})
	hosts("for beta", beta.ID, 110, 3)

	r.inside(beta.ID, addHosts, 1, 0)
	hosts("counted a moment ago", "", 11, 4)
	now = now.Add(countFresh)
	if u, err := c.elsewhere(context.Background(), "", false); err != nil || u.TotalHosts != 11 {
		t.Errorf("for a page: %+v %v", u, err)
	}
	hosts("a minute later", "", 12, 4)

	r.want(r.as("root", http.MethodPost, "/"+beta.ID+"/suspend", nil), http.StatusOK, "")
	r.inside(beta.ID, addHosts, 1, 0)
	now = now.Add(countFresh)
	hosts("a suspended one", "", 13, 4)

	password := ""
	if err := r.d.RawQueryRow(context.Background(), `SELECT password_enc FROM msp_workspaces WHERE id = $1`, beta.ID).Scan(&password); err != nil {
		t.Fatal(err)
	}
	r.inside(beta.ID, addHosts, 1, 0)
	r.exec(`UPDATE msp_workspaces SET password_enc = 'unreadable' WHERE id = $1`, beta.ID)
	now = now.Add(countFresh)
	hosts("one that cannot be read", "", 13, 4)
	counts("on the page, one that cannot be read", beta.ID, &countsBody{Total: 3, Active30d: 3})
	c = restarted()
	hosts("after a restart", "", 13, 4)
	r.exec(`UPDATE msp_workspaces SET password_enc = $2 WHERE id = $1`, beta.ID, password)
	hosts("not asked again at once", "", 13, 4)
	now = now.Add(countRetry)
	hosts("asked again later", "", 14, 4)

	r.api.svc.before = func(string) error { return context.Canceled }
	r.want(r.as("root", http.MethodDelete, "/"+beta.ID, map[string]string{"confirm": "Beta Ltd"}), http.StatusInternalServerError, "internal")
	r.api.svc.before = nil
	now = now.Add(countRetry)
	hosts("a deletion that stopped", "", 14, 4)
	r.want(r.as("root", http.MethodDelete, "/"+beta.ID, map[string]string{"confirm": "Beta Ltd"}), http.StatusOK, "")
	hosts("a deleted one", "", 10, 3)
	counts("on the page, a deleted one", beta.ID, nil)

	ended, end := context.WithCancel(context.Background())
	end()
	if u, err := c.elsewhere(ended, acme.ID, true); err == nil {
		t.Errorf("a number without reading: %+v", u)
	}
}

func TestOneSlowWorkspaceDoesNotHoldUpTheOthers(t *testing.T) {
	r := newRig(t, rigOptions{})
	acme, _ := r.active("Acme Ltd", acmeHost)
	r.inside(acme.ID, addHosts, 2, 0)
	c := newCounter(r.api.svc)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	row, err := r.d.Queries.GetWorkspace(context.Background(), acme.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.recount(ctx, row); err == nil || !c.failedLately(acme.ID) {
		t.Errorf("counted after its time: %v", err)
	}
	if u, err := c.elsewhere(context.Background(), "", true); err != nil || u.TotalHosts != 0 {
		t.Errorf("asked again at once: %+v %v", u, err)
	}
	delete(c.failed, acme.ID)
	if u, err := c.elsewhere(context.Background(), "", true); err != nil || u.TotalHosts != 2 {
		t.Errorf("%+v %v", u, err)
	}
}

// ana is the workspace's administrator with a password of her own.
func (r *rig) ana(id, host, password string) string {
	r.t.Helper()
	r.inside(id, `UPDATE users SET password_change_required = false, tfa_enrolment_required = false`)
	token, rec := r.login(host, "ana", password)
	if token == "" {
		r.t.Fatalf("sign in: %d %s", rec.Code, rec.Body)
	}
	return token
}

func TestAWorkspaceLearnsOnlyWhoProvidesItsLicence(t *testing.T) {
	r := newRig(t, rigOptions{})
	w, password := r.active("Acme Ltd", acmeHost)
	token := r.ana(w.ID, acmeHost, password)
	r.exec(addHosts, 6871, 0)
	r.hold([]string{"core", "msp", "pmvas"}, "community", time.Hour)
	r.exec(`UPDATE license_state SET licence_key_hint = $1, support_tier = 'priority', last_refresh_error = 'refused by the service'`, licenceKeyEnd)
	r.lic.EvictHost("")
	installID, term := "", ""
	if err := r.d.RawQueryRow(context.Background(), `SELECT install_id::text FROM install_identity`).Scan(&installID); err != nil {
		t.Fatal(err)
	}
	main := hostctx.WithDB(hostctx.WithMain(context.Background(), r.ws), r.d)
	st, err := r.lic.Status(main)
	if err != nil {
		t.Fatal(err)
	}
	if term = st.Licence.TermEnd.Format("2006-01-02"); st.Seats["active_hosts_30d"] != 6871 || st.Licence.KeyHint != licenceKeyEnd {
		t.Fatalf("main: %+v", st)
	}
	const supportTier = `"support_tier":"priority"`
	mains := []string{installID, licenceIDs, licenceKeyEnd, supportTier, "refused by", mainHost, "community", st.Licence.Kid}
	// Not inside a longer word: random IDs hold any four digits.
	numbers := regexp.MustCompile(fmt.Sprintf(`(^|[^\w-])(%d|%d|6871)($|[^\w-])`, licenceMacs, licenceHosts))
	get := func(host, token, path string) string {
		t.Helper()
		rec := r.send(host, token, http.MethodGet, path, nil)
		return fmt.Sprintf("%d %s", rec.Code, strings.TrimSpace(rec.Body.String()))
	}
	if got := get(acmeHost, token, "/api/v1/license/status"); got != `200 {"provided_by":"`+licensee+`"}` {
		t.Errorf("licence page: %s", got)
	}
	if got := get(acmeHost, token, "/api/v1/license/support"); got != `200 {"support_tier":null}` {
		t.Errorf("support: %s", got)
	}
	entitlements := get(acmeHost, token, "/api/v1/license/entitlements")
	if !strings.Contains(entitlements, `"modules":{"core":"active","pmvas":"active"}`) || strings.Contains(entitlements, licensee) || strings.Contains(entitlements, term) {
		t.Errorf("entitlements: %s", entitlements)
	}
	pages := 0
	err = chi.Walk(r.h.(chi.Routes), func(method, path string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if method != http.MethodGet || strings.ContainsAny(path, "{*") || strings.HasSuffix(path, "/ws") || strings.HasSuffix(path, "/stream") {
			return nil
		}
		pages++
		answer := get(acmeHost, token, path)
		for _, v := range mains {
			if strings.Contains(answer, v) {
				t.Errorf("%s shows %q: %.300s", path, v, answer)
			}
		}
		if n := numbers.FindString(answer); n != "" {
			t.Errorf("%s shows %s: %.300s", path, n, answer)
		}
		return nil
	})
	if err != nil || pages < 100 {
		t.Errorf("%d pages, %v", pages, err)
	}
	boss := r.tokens["root"]
	found := get(mainHost, boss, "/api/v1/license/status") + get(mainHost, boss, "/api/v1/license/entitlements")
	for _, v := range []string{installID, term, licenceIDs, licenceKeyEnd, supportTier} {
		if !strings.Contains(found, v) || len(numbers.FindAllString(found, -1)) < 2 {
			t.Errorf("main does not show %q, so this test would not see it in a workspace", v)
		}
	}

	for _, path := range []string{"activate", "upload", "refresh", "release", "trial", "trial/verify", "trial/cancel", "claim", "claim/inspect"} {
		body := map[string]any{"licence_key": "PMK1-ABCD-EFGH-JKMN-PQRS-TVWX-YZ01-2345-6789", "licence": "x", "email": "a@example.test", "code": "123456", "local_only": true}
		if path == "release" {
			body = map[string]any{"local_only": true}
		}
		r.want(r.send(acmeHost, token, http.MethodPost, "/api/v1/license/"+path, body), http.StatusForbidden, "license_managed")
	}
	r.want(r.send(acmeHost, token, http.MethodGet, "/api/v1/license/request-file", nil), http.StatusForbidden, "license_managed")
	if r.lic.Has(main, "msp") != license.ModuleActive {
		t.Error("main lost its licence")
	}
}

func TestStaffAreToldThatThereAreWorkspaces(t *testing.T) {
	r := newRig(t, rigOptions{})
	told := func(what, user string, want bool) {
		t.Helper()
		r.as(user, http.MethodGet, "", nil)
		body := r.send(mainHost, r.tokens[user], http.MethodGet, "/api/v1/license/entitlements", nil).Body.String()
		if strings.Contains(body, `"own_workspaces":true`) != (user == "root") {
			t.Errorf("%s: own_workspaces in %s", what, body)
		}
		if strings.Contains(body, `"has_workspaces":true`) != want || strings.Contains(body, "has_workspaces") != want {
			t.Errorf("%s: %s", what, body)
		}
	}
	told("before the first one", "root", false)
	w, password := r.active("Acme Ltd", acmeHost)
	told("with one", "root", true)
	r.exec(`UPDATE role_permissions SET can_view_users = (role <> 'readonly')`)
	told("without the permission", "reader", false)
	token := r.ana(w.ID, acmeHost, password)
	if body := r.send(acmeHost, token, http.MethodGet, "/api/v1/license/entitlements", nil).Body.String(); strings.Contains(body, "_workspaces") || !strings.Contains(body, "modules") {
		t.Errorf("in the workspace: %s", body)
	}
	r.want(r.as("root", http.MethodPost, "/"+w.ID+"/suspend", nil), http.StatusOK, "")
	r.want(r.as("root", http.MethodDelete, "/"+w.ID, map[string]string{"confirm": "Acme Ltd"}), http.StatusOK, "")
	r.want(r.as("root", http.MethodPost, "/"+w.ID+"/release", nil), http.StatusOK, "")
	told("after the last one was deleted", "root", true)
}
