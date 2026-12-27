package msp_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type actors struct {
	r        *rig
	w        *world
	shared   *owner
	unmapped *owner
	host     string
	me, mate string
	meID     string
	staff    string
}

// newActors gives the first client two users who may patch and reboot, and frees its second host of open runs.
func newActors(t *testing.T) *actors {
	t.Helper()
	r := newRig(t, rigOptions{modules: allModules})
	w, shared, unmapped := seedAll(r)
	r.exec(`INSERT INTO role_permissions (id, role, can_view_dashboard, can_view_hosts, can_view_packages, can_manage_patching, can_reboot_hosts, can_manage_hosts, can_manage_users, created_at, updated_at)
		VALUES ('patcher', 'patcher', true, true, true, true, true, true, true, NOW(), NOW())`)
	x := &actors{r: r, w: w, shared: shared, unmapped: unmapped, host: r.alpha.hosts[1]}
	x.meID = r.user("me", "patcher", r.alpha.clientID)
	r.user("mate", "patcher", r.alpha.clientID)
	r.exec(`UPDATE msp_client_users SET may_act = true WHERE role = 'patcher'`)
	r.user("boss", "superadmin", "")
	x.me, x.mate, x.staff = r.login("me"), r.login("mate"), r.login("boss")
	r.exec(`UPDATE patch_runs SET status = 'completed' WHERE host_id = $1`, x.host)
	r.exec(`UPDATE hosts SET agent_permissions = '{"allow_reboot": true}', license_refused_platform = NULL WHERE id = $1`, x.host)
	return x
}

func (x *actors) secondPerson(on bool) {
	x.r.exec(`UPDATE policies SET settings = jsonb_set(settings, '{approval}', jsonb_build_object('approver_must_differ', $1::boolean))`, on)
}

func (x *actors) value(sql string, args ...any) string {
	x.r.t.Helper()
	var s string
	if err := x.r.d.RawQueryRow(x.r.t.Context(), "SELECT COALESCE(("+sql+")::text, '')", args...).Scan(&s); err != nil {
		x.r.t.Fatalf("%s: %v", sql, err)
	}
	return s
}

func (x *actors) post(token, path, body string) (int, map[string]any, string) {
	x.r.t.Helper()
	rec := x.r.do(token, http.MethodPost, "/api/v1"+path, body)
	if token != x.staff {
		if l := leaks(rec.Body.String(), []string{x.r.beta.mark, x.shared.mark, x.unmapped.mark, staff, private}); l != "" {
			x.r.t.Errorf("%s answered %d with %s", path, rec.Code, l)
		}
	}
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out, strings.TrimSpace(rec.Body.String())
}

func (x *actors) trigger(token, host, more string) string {
	x.r.t.Helper()
	code, out, body := x.post(token, "/patching/trigger", `{"host_id":"`+host+`","patch_type":"patch_package","package_name":"alphamark-pkg"`+more+`}`)
	id, _ := out["patch_run_id"].(string)
	if code != http.StatusOK || id == "" {
		x.r.t.Fatalf("trigger: %d %s", code, body)
	}
	return id
}

type attempt struct{ name, path, body string }

func attempts(host, run string) []attempt {
	return []attempt{
		{"trigger", "/patching/trigger", `{"host_id":"` + host + `","patch_type":"patch_package","package_name":"alphamark-pkg"}`},
		{"dry run", "/patching/trigger", `{"host_id":"` + host + `","patch_type":"patch_package","package_name":"alphamark-pkg","dry_run":true}`},
		{"patch all", "/patching/trigger", `{"host_id":"` + host + `","patch_type":"patch_all"}`},
		{"approve", "/patching/runs/" + run + "/approve", `{}`},
		{"decline", "/patching/runs/" + run + "/decline", `{"reason":"no"}`},
		{"retry", "/patching/runs/" + run + "/retry", `{}`},
		{"stop", "/patching/runs/" + run + "/stop", `{}`},
		{"reboot", "/hosts/" + host + "/reboot", `{}`},
	}
}

func (x *actors) unchanged(what string, do func()) {
	x.r.t.Helper()
	before := tableHashes(x.r.t.(*testing.T), x.r)
	do()
	for table, h := range tableHashes(x.r.t.(*testing.T), x.r) {
		if h != before[table] && table != "user_sessions" {
			x.r.t.Errorf("%s changed table %s", what, table)
		}
	}
}

func TestActionsOnWhatIsNotTheClientsLookLikeMadeUpOnes(t *testing.T) {
	x := newActors(t)
	made := attempts(uuid.NewString(), uuid.NewString())
	x.unchanged("an action on another client's host or run", func() {
		for name, o := range map[string]*owner{"other client": x.r.beta, "shared": x.shared, "unmapped": x.unmapped} {
			for _, run := range o.runs {
				for i, a := range attempts(o.hosts[0], run) {
					code, _, body := x.post(x.me, a.path, a.body)
					wantCode, _, want := x.post(x.me, made[i].path, made[i].body)
					if code != http.StatusNotFound || code != wantCode || body != want {
						t.Errorf("%s, %s: %d %s, a made-up one: %d %s", name, a.name, code, body, wantCode, want)
					}
				}
			}
		}
	})
}

func TestActionsNeedThePermissionAndTheTick(t *testing.T) {
	x := newActors(t)
	run := x.trigger(x.me, x.host, "")
	for name, sql := range map[string]string{
		"without the tick":           `UPDATE msp_client_users SET may_act = false WHERE user_id = $1`,
		"without the permissions":    `UPDATE role_permissions SET can_manage_patching = ($1::text IS NULL), can_reboot_hosts = false WHERE role = 'patcher'`,
		"with hosts permission only": `UPDATE role_permissions SET can_manage_patching = ($1::text IS NULL), can_reboot_hosts = false, can_manage_hosts = true WHERE role = 'patcher'`,
	} {
		x.r.exec(sql, x.meID)
		x.unchanged(name, func() {
			for _, a := range attempts(x.host, run) {
				if code, _, body := x.post(x.me, a.path, a.body); code != http.StatusForbidden || !strings.Contains(body, "Insufficient permissions") {
					t.Errorf("%s, %s: %d %s", name, a.name, code, body)
				}
			}
		})
		x.r.exec(`UPDATE msp_client_users SET may_act = true WHERE user_id = $1`, x.meID)
		x.r.exec(`UPDATE role_permissions SET can_manage_patching = true, can_reboot_hosts = true WHERE role = 'patcher'`)
	}
	for token, want := range map[string]bool{x.me: true, x.r.alpha.token: false} {
		var perms map[string]bool
		if err := json.Unmarshal(x.r.do(token, http.MethodGet, "/api/v1/permissions/user-permissions", "").Body.Bytes(), &perms); err != nil {
			t.Fatal(err)
		}
		if perms["can_manage_patching"] != want || perms["can_reboot_hosts"] != want || perms["can_manage_users"] || perms["can_manage_hosts"] {
			t.Errorf("permissions shown: %v, want the actions %v", perms, want)
		}
	}
	if code, _, body := x.post(x.me, "/patching/trigger", `{"host_id":"`+x.r.alpha.hosts[0]+`","patch_type":"patch_all","reboot_policy":"always"}`); code == http.StatusForbidden {
		t.Errorf("with both permissions: %d %s", code, body)
	}
}

func TestAClientPatchesAndRebootsItsOwnHost(t *testing.T) {
	x := newActors(t)
	x.secondPerson(false)

	dry := x.trigger(x.me, x.host, `,"dry_run":true`)
	x.r.exec(`UPDATE patch_runs SET status = 'validated', shell_output = E'The following packages will be REMOVED:\n  oldpkg\n0 upgraded, 0 newly installed, 1 to remove and 0 not upgraded.\nsecretoutput' WHERE id = $1`, dry)
	seen := x.r.do(x.mate, http.MethodGet, "/api/v1/patching/runs/"+dry, "").Body.String()
	if !strings.Contains(seen, `"packages_removed":["oldpkg"]`) || strings.Contains(seen, "secretoutput") || !strings.Contains(seen, `"can_approve":true`) {
		t.Errorf("the run as the client sees it: %s", seen)
	}
	code, out, body := x.post(x.mate, "/patching/runs/"+dry+"/approve", `{}`)
	run, _ := out["patch_run_id"].(string)
	if code != http.StatusOK || run == "" {
		t.Fatalf("approve: %d %s", code, body)
	}
	if got := x.value(`SELECT concat_ws(' ', t.username, a.username, r.policy_snapshot->>'client_id' = $2) FROM patch_runs r JOIN users t ON t.id = r.triggered_by_user_id JOIN users a ON a.id = r.approved_by_user_id WHERE r.id = $1`, run, x.r.alpha.clientID); got != "me mate t" {
		t.Errorf("requester, approver, client: %s", got)
	}
	if list := x.r.do(x.staff, http.MethodGet, "/api/v1/patching/runs/"+run, "").Body.String(); !strings.Contains(list, `"triggered_by_username":"me"`) || !strings.Contains(list, `"approved_by_username":"mate"`) {
		t.Errorf("staff see %s", list)
	}
	if code, _, body := x.post(x.mate, "/patching/runs/"+dry+"/stop", `{}`); code != http.StatusConflict || x.value(`SELECT status FROM patch_runs WHERE id = $1`, dry) != "approved" {
		t.Errorf("stop an approved request: %d %s", code, body)
	}
	if code, _, body := x.post(x.mate, "/patching/runs/"+run+"/stop", `{}`); code != http.StatusOK || x.value(`SELECT status FROM patch_runs WHERE id = $1`, run) != "cancelled" {
		t.Errorf("stop: %d %s", code, body)
	}
	x.r.exec(`UPDATE patch_runs SET status = 'failed' WHERE id = $1`, run)
	code, out, body = x.post(x.me, "/patching/runs/"+run+"/retry", `{}`)
	again, _ := out["patch_run_id"].(string)
	if code != http.StatusOK || again == "" {
		t.Fatalf("retry: %d %s", code, body)
	}
	x.r.exec(`UPDATE patch_runs SET status = 'pending_approval' WHERE id = $1`, again)
	if code, _, body := x.post(x.me, "/patching/runs/"+again+"/decline", `{"reason":"not today"}`); code != http.StatusOK || x.value(`SELECT status FROM patch_runs WHERE id = $1`, again) != "declined" {
		t.Errorf("decline: %d %s", code, body)
	}
	if code, out, body := x.post(x.me, "/hosts/"+x.host+"/reboot", `{"scheduled_at":"`+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)+`"}`); code != http.StatusBadRequest || out["code"] != "schedule_not_available" {
		t.Errorf("a planned reboot: %d %s", code, body)
	}
	if code, _, body := x.post(x.me, "/hosts/"+x.host+"/reboot", `{"reason":"updates"}`); code != http.StatusAccepted || x.value(`SELECT u.username FROM host_reboots b JOIN users u ON u.id = b.requested_by_user_id WHERE b.host_id = $1`, x.host) != "me" {
		t.Errorf("reboot: %d %s", code, body)
	}
	if got := x.value(`SELECT string_agg(u.username || ':' || (details::jsonb->>'action'), ' ' ORDER BY a.created_at, a.id) FROM audit_logs a JOIN users u ON u.id = a.user_id WHERE a.event = 'msp_client_action' AND details::jsonb->>'host_id' = $1 AND details::jsonb->>'client_id' = $2`, x.host, x.r.alpha.clientID); len(strings.Fields(got)) != 6 ||
		!strings.Contains(got, "me:patch") || !strings.Contains(got, "mate:approve") || !strings.Contains(got, "mate:stop") || !strings.Contains(got, "me:retry") || !strings.Contains(got, "me:decline") || !strings.Contains(got, "me:reboot") {
		t.Errorf("audit: %s", got)
	}
}

func (x *actors) runs(token string) map[string]map[string]any {
	x.r.t.Helper()
	out := map[string]map[string]any{}
	var list struct{ Runs []map[string]any }
	var board struct {
		Recent []map[string]any `json:"recent_runs"`
		Active []map[string]any `json:"active_runs"`
	}
	for path, to := range map[string]any{"/runs?limit=200": &list, "/dashboard": &board} {
		if rec := x.r.do(token, http.MethodGet, "/api/v1/patching"+path, ""); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), to) != nil {
			x.r.t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	for _, run := range append(append(list.Runs, board.Recent...), board.Active...) {
		id := run["id"].(string)
		if seen := out[id]; seen != nil && seen["own"] != run["own"] {
			x.r.t.Errorf("run %s: own is %v and %v", id, seen["own"], run["own"])
		}
		if out[id] == nil {
			out[id] = run
		}
	}
	for id, run := range out {
		var one map[string]any
		if err := json.Unmarshal(x.r.do(token, http.MethodGet, "/api/v1/patching/runs/"+id, "").Body.Bytes(), &one); err != nil {
			x.r.t.Fatal(err)
		}
		if one["own"] != run["own"] {
			x.r.t.Errorf("run %s: own is %v in the list and %v on its page", id, run["own"], one["own"])
		}
	}
	return out
}

func TestARunIsTheClientsOwnByWhoAskedForIt(t *testing.T) {
	x := newActors(t)
	mine := x.trigger(x.me, x.host, "")
	x.r.exec(`UPDATE patch_runs SET triggered_by_user_id = $2, requested_by_user_id_snapshot = $2, policy_snapshot = policy_snapshot - 'client_id' WHERE id = $1`, x.r.alpha.runs[0], x.meID)
	asStaff := x.r.alpha.runs[0]
	check := func(when string) {
		t.Helper()
		for id, run := range x.runs(x.mate) {
			if run["own"] != (id == mine) {
				t.Errorf("%s, run %s: own is %v", when, id, run["own"])
			}
		}
		if a, _ := x.runs(x.mate)[mine]["approval"].(map[string]any); a["reason"] != "staff_approval_required" || a["second_person_required"] != true {
			t.Errorf("%s: approval %v", when, a)
		}
		if code, out, body := x.post(x.mate, "/patching/runs/"+mine+"/approve", `{}`); code != http.StatusForbidden || out["code"] != "staff_approval_required" {
			t.Errorf("%s, approve: %d %s", when, code, body)
		}
		if code, out, body := x.post(x.mate, "/patching/runs/"+asStaff+"/retry", `{}`); code != http.StatusForbidden || out["code"] != "not_your_run" {
			t.Errorf("%s, a run they asked for as staff: %d %s", when, code, body)
		}
	}
	check("requester there")
	x.r.exec(`UPDATE msp_client_users SET client_id = $2 WHERE user_id = $1`, x.meID, x.r.beta.clientID)
	check("requester moved to another client")
	x.r.exec(`DELETE FROM users WHERE id = $1`, x.meID)
	check("requester deleted")
	for id, run := range x.runs(x.staff) {
		if _, told := run["own"]; told {
			t.Errorf("staff are told whose run %s is", id)
		}
	}

	x.secondPerson(false)
	x.r.exec(`UPDATE patch_runs SET approval_required_by_policy = false WHERE id = $1`, mine)
	code, out, body := x.post(x.mate, "/patching/runs/"+mine+"/approve", `{}`)
	next, _ := out["patch_run_id"].(string)
	if code != http.StatusOK || next == "" {
		t.Fatalf("approve after the requester left: %d %s", code, body)
	}
	if got, err := x.r.hook.RunRefusal(t.Context(), x.r.d.RawQueryRow, next); err != nil || got != "" {
		t.Errorf("the run its approver answers for: %q %v", got, err)
	}
	x.r.exec(`UPDATE msp_client_users SET may_act = false`)
	if got, err := x.r.hook.RunRefusal(t.Context(), x.r.d.RawQueryRow, next); err != nil || got == "" {
		t.Errorf("the approver may no longer act: %q %v", got, err)
	}
}

func TestARunThatStaffApprovedStaysTheClients(t *testing.T) {
	x := newActors(t)
	x.r.exec(`UPDATE role_permissions SET can_reboot_hosts = false WHERE role = 'patcher'`)
	asked := x.trigger(x.me, x.host, "")
	code, out, body := x.post(x.staff, "/patching/runs/"+asked+"/approve", `{"reboot_policy":"always"}`)
	run, _ := out["patch_run_id"].(string)
	if code != http.StatusOK || run == "" {
		t.Fatalf("approve: %d %s", code, body)
	}
	if own := x.runs(x.me)[run]["own"]; own != true {
		t.Errorf("own is %v after a staff approval", own)
	}
	if got, err := x.r.hook.RunRefusal(t.Context(), x.r.d.RawQueryRow, run); err != nil || got != "" {
		t.Errorf("staff chose the reboot, but: %q %v", got, err)
	}
	x.r.exec(`UPDATE msp_client_users SET may_act = false`)
	if got, err := x.r.hook.RunRefusal(t.Context(), x.r.d.RawQueryRow, run); err != nil || got == "" {
		t.Errorf("the requester may no longer act: %q %v", got, err)
	}
}

func TestALicenceRefusalTellsAClientNothingAboutTheLicence(t *testing.T) {
	x := newActors(t)
	x.r.exec(`UPDATE hosts SET read_only_at = NOW() WHERE id = $1`, x.host)
	for _, a := range []attempt{attempts(x.host, "")[0], attempts(x.host, "")[7]} {
		if code, out, body := x.post(x.me, a.path, a.body); code != http.StatusPaymentRequired || out["code"] != "host_not_available" || len(out) != 2 || strings.Contains(body, "limit") {
			t.Errorf("%s on a read-only host: %d %s", a.name, code, body)
		}
		if code, out, body := x.post(x.staff, a.path, a.body); code != http.StatusPaymentRequired || out["code"] != "host_read_only" {
			t.Errorf("staff, %s on a read-only host: %d %s", a.name, code, body)
		}
	}
	x.r.exec(`UPDATE hosts SET read_only_at = NULL WHERE id = $1`, x.host)
	x.r.exec(`UPDATE hosts SET license_refused_platform = $2 WHERE id = $1`, x.host, private)
	if code, out, body := x.post(x.me, "/patching/trigger", `{"host_id":"`+x.host+`","patch_type":"patch_all"}`); code != http.StatusPaymentRequired || out["code"] != "host_not_available" || len(out) != 2 {
		t.Errorf("%d %s", code, body)
	}
}

func TestTheSecondPersonIsStaffAndStaffRunsAreReadOnly(t *testing.T) {
	x := newActors(t)
	run := x.trigger(x.me, x.host, "")
	if got := x.value(`SELECT status FROM patch_runs WHERE id = $1`, run); got != "pending_approval" {
		t.Fatalf("the policy asks for a second person, the run is %s", got)
	}
	for name, tc := range map[string]struct{ token, code string }{"requester": {x.me, "approver_is_requester"}, "colleague": {x.mate, "staff_approval_required"}} {
		if code, out, body := x.post(tc.token, "/patching/runs/"+run+"/approve", `{}`); code != http.StatusForbidden || out["code"] != tc.code {
			t.Errorf("%s: %d %s, want %s", name, code, body, tc.code)
		}
		if seen := x.r.do(tc.token, http.MethodGet, "/api/v1/patching/runs/"+run, "").Body.String(); !strings.Contains(seen, `"reason":"`+tc.code+`"`) || !strings.Contains(seen, `"can_approve":false`) {
			t.Errorf("%s sees %s", name, seen)
		}
	}
	if code, _, body := x.post(x.staff, "/patching/runs/"+run+"/approve", `{}`); code != http.StatusOK {
		t.Errorf("staff: %d %s", code, body)
	}

	x.secondPerson(false)
	x.r.exec(`UPDATE patch_runs SET status = 'completed' WHERE host_id = $1`, x.host)
	theirs := x.trigger(x.staff, x.host, "")
	for _, status := range []string{"pending_approval", "running", "failed", "validated"} {
		x.r.exec(`UPDATE patch_runs SET status = $2 WHERE id = $1`, theirs, status)
		x.unchanged("an action on a staff run", func() {
			for _, a := range attempts(x.host, theirs)[3:7] {
				if code, out, body := x.post(x.me, a.path, a.body); code != http.StatusForbidden || out["code"] != "not_your_run" {
					t.Errorf("%s a %s staff run: %d %s", a.name, status, code, body)
				}
			}
		})
	}
	x.r.exec(`UPDATE patch_runs SET status = 'pending_approval', triggered_by_user_id = NULL, requested_by_user_id_snapshot = NULL WHERE id = $1`, theirs)
	if seen := x.r.do(x.me, http.MethodGet, "/api/v1/patching/runs/"+theirs, "").Body.String(); !strings.Contains(seen, `"reason":"not_your_run"`) || !strings.Contains(seen, `"can_approve":false`) {
		t.Errorf("a run nobody of the client asked for: %s", seen)
	}
	if code, out, body := x.post(x.me, "/patching/runs/"+theirs+"/approve", `{}`); code != http.StatusForbidden || out["code"] != "not_your_run" {
		t.Errorf("a policy's run: %d %s", code, body)
	}
}

func TestAClientsRequestHasTheLimitsOfOtherRequests(t *testing.T) {
	x := newActors(t)
	deep := `,"later":` + strings.Repeat("[", 100) + strings.Repeat("]", 100) + "}"
	x.unchanged("a request over the limits", func() {
		for name, host := range map[string]string{"own": x.host, "foreign": x.r.beta.hosts[0]} {
			for _, body := range []string{`{"host_id":"` + host + `","patch_type":"patch_all"` + deep, `{"patch_type":"patch_all","later":"` + strings.Repeat("x", 6<<20) + `","host_id":"` + host + `"}`} {
				if code, _, answer := x.post(x.me, "/patching/trigger", body); code != http.StatusRequestEntityTooLarge && !strings.Contains(answer, "request_too_large") {
					t.Errorf("%s: %d %s", name, code, answer)
				}
			}
			if code, _, answer := x.post(x.me, "/patching/trigger", `{"host_id":"`+host+`","patch_type":"patch_all"`+deep); code != http.StatusRequestEntityTooLarge || !strings.Contains(answer, "100 levels") {
				t.Errorf("%s, too deep: %d %s", name, code, answer)
			}
		}
	})
}

func TestAColleagueWhoMayNotRebootIsNotOfferedARunThatReboots(t *testing.T) {
	x := newActors(t)
	x.secondPerson(false)
	run := x.trigger(x.me, x.host, "")
	x.r.exec(`UPDATE patch_runs SET status = 'pending_approval' WHERE id = $1`, run)
	x.r.exec(`INSERT INTO role_permissions (id, role, can_view_dashboard, can_view_hosts, can_view_packages, can_manage_patching, created_at, updated_at) VALUES ('noreboot', 'noreboot', true, true, true, true, NOW(), NOW())`)
	x.r.exec(`UPDATE msp_client_users SET role = 'noreboot' WHERE user_id = (SELECT id FROM users WHERE username = 'mate')`)
	for policy, reason := range map[string]any{"never": nil, "if_required": "reboot_permission_required", "always": "reboot_permission_required"} {
		x.r.exec(`UPDATE patch_runs SET reboot_policy = $2 WHERE id = $1`, run, policy)
		var one struct{ Approval map[string]any }
		if err := json.Unmarshal(x.r.do(x.mate, http.MethodGet, "/api/v1/patching/runs/"+run, "").Body.Bytes(), &one); err != nil {
			t.Fatal(err)
		}
		listed, _ := x.runs(x.mate)[run]["approval"].(map[string]any)
		for where, a := range map[string]map[string]any{"page": one.Approval, "list": listed} {
			if a["can_approve"] != (reason == nil) || a["reason"] != reason {
				t.Errorf("%s, %s: %v", where, policy, a)
			}
		}
		if a, _ := x.runs(x.me)[run]["approval"].(map[string]any); a["can_approve"] != true {
			t.Errorf("%s, who may reboot: %v", policy, a)
		}
	}
}
