package msp_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	adminLock = `SELECT pg_advisory_xact_lock(7262616101)`
	groupLock = `SELECT pg_advisory_xact_lock(hashtext('policies_write'))`
)

// accessChange is one way in which a client user loses the right to act on the host, with the lock its real writer holds.
type accessChange struct{ name, lock, do, undo string }

func (x *actors) changes() []accessChange {
	q := func(sql string) string {
		return strings.NewReplacer("{me}", "'"+x.meID+"'", "{host}", "'"+x.host+"'", "{mine}", "'"+x.r.alpha.clientID+"'", "{theirs}", "'"+x.r.beta.clientID+"'", "{group}", "'"+x.r.alpha.groupID+"'", "{their group}", "'"+x.r.beta.groupID+"'").Replace(sql)
	}
	out := []accessChange{
		{"host group taken from the client", adminLock, `DELETE FROM msp_client_groups WHERE host_group_id = {group}`, `INSERT INTO msp_client_groups (host_group_id, client_id) VALUES ({group}, {mine})`},
		{"user moved to another client", adminLock, `UPDATE msp_client_users SET client_id = {theirs} WHERE user_id = {me}`, `UPDATE msp_client_users SET client_id = {mine} WHERE user_id = {me}`},
		{"tick removed", adminLock, `UPDATE msp_client_users SET may_act = false WHERE user_id = {me}`, `UPDATE msp_client_users SET may_act = true WHERE user_id = {me}`},
		{"role loses the permissions", adminLock, `UPDATE role_permissions SET can_manage_patching = false, can_reboot_hosts = false WHERE role = 'patcher'`, `UPDATE role_permissions SET can_manage_patching = true, can_reboot_hosts = true WHERE role = 'patcher'`},
		{"user deactivated", adminLock, `UPDATE users SET is_active = false WHERE id = {me}`, `UPDATE users SET is_active = true WHERE id = {me}`},
		{"user made staff", adminLock, `WITH gone AS (DELETE FROM msp_client_users WHERE user_id = {me}) SELECT 1; UPDATE users SET role = 'patcher' WHERE id = {me}`,
			`UPDATE users SET role = 'patchmon_msp_client' WHERE id = {me}; INSERT INTO msp_client_users (user_id, client_id, role, may_act) VALUES ({me}, {mine}, 'patcher', true)`},
		{"host also in another client's group", groupLock, `INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('race', {host}, {their group})`, `DELETE FROM host_group_memberships WHERE id = 'race'`},
		{"host out of the client's group", groupLock, `DELETE FROM host_group_memberships WHERE host_id = {host} AND host_group_id = {group}`, `INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES (gen_random_uuid()::text, {host}, {group})`},
	}
	for i := range out {
		out[i].do, out[i].undo = q(out[i].do), q(out[i].undo)
	}
	return out
}

func (x *actors) each(sql string, exec func(string)) {
	for _, s := range strings.Split(sql, "; ") {
		exec(s)
	}
}

func (x *actors) waiting() bool {
	return x.value(`SELECT COUNT(*) FROM pg_locks l JOIN pg_database d ON d.oid = l.database WHERE d.datname = current_database() AND l.locktype = 'advisory' AND NOT l.granted`) != "0"
}

func TestAChangeThatIsCommittedFirstWinsOverAnAction(t *testing.T) {
	x := newActors(t)
	x.secondPerson(false)
	run := x.trigger(x.me, x.host, "")
	status := map[string]string{"approve": "pending_approval", "decline": "pending_approval", "stop": "running", "retry": "failed"}
	for _, ch := range x.changes() {
		for _, a := range attempts(x.host, run) {
			if a.name == "dry run" || a.name == "patch all" {
				continue
			}
			st := status[a.name]
			if st == "" {
				st = "completed"
			}
			x.r.exec(`UPDATE patch_runs SET status = $2 WHERE id = $1`, run, st)
			look := `SELECT concat_ws(' ', (SELECT COUNT(*) FROM patch_runs), (SELECT status FROM patch_runs WHERE id = $1), (SELECT COUNT(*) FROM host_reboots), (SELECT COUNT(*) FROM audit_logs WHERE event LIKE 'msp_client_action%' OR event LIKE 'patch_run%'))`
			before := x.value(look, run)
			ctx := context.Background()
			tx, err := x.r.d.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = tx.Rollback(ctx) })
			if _, err := tx.Exec(ctx, ch.lock); err != nil {
				t.Fatal(err)
			}
			x.each(ch.do, func(sql string) {
				if _, err := tx.Exec(ctx, sql); err != nil {
					t.Fatalf("%s: %v", ch.name, err)
				}
			})
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { done <- x.r.do(x.me, http.MethodPost, "/api/v1"+a.path, a.body) }()
			for end := time.Now().Add(10 * time.Second); !x.waiting(); time.Sleep(10 * time.Millisecond) {
				select {
				case rec := <-done:
					t.Fatalf("%s, %s: answered %d %s before the change was committed", ch.name, a.name, rec.Code, rec.Body)
				default:
				}
				if time.Now().After(end) {
					t.Fatalf("%s, %s: never waited for the change", ch.name, a.name)
				}
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			rec := <-done
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"access_changed"`) {
				t.Errorf("%s, %s: %d %s", ch.name, a.name, rec.Code, rec.Body)
			}
			if after := x.value(look, run); after != before {
				t.Errorf("%s, %s: runs, status, reboots, audit went from %s to %s", ch.name, a.name, before, after)
			}
			x.each(ch.undo, func(sql string) { x.r.exec(sql) })
			x.r.exec(`UPDATE user_sessions SET is_revoked = false`)
		}
	}
}

func TestAnActionThatComesFirstMakesTheChangeWait(t *testing.T) {
	x := newActors(t)
	x.secondPerson(false)
	ctx := context.Background()
	tx, err := x.r.d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM hosts WHERE id = $1 FOR UPDATE`, x.host); err != nil {
		t.Fatal(err)
	}
	acted, changed := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	go func() {
		acted <- x.r.do(x.me, http.MethodPost, "/api/v1/patching/trigger", `{"host_id":"`+x.host+`","patch_type":"patch_all"}`)
	}()
	for end := time.Now().Add(10 * time.Second); x.value(`SELECT COUNT(*) FROM pg_locks l JOIN pg_database d ON d.oid = l.database WHERE d.datname = current_database() AND l.locktype = 'advisory' AND l.classid = 1 AND l.objid = 2967648805 AND l.mode = 'ShareLock' AND l.granted`) == "0"; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the action never took its locks")
		}
	}
	go func() {
		changed <- x.r.do(x.staff, http.MethodPut, "/api/v1/msp/clients/"+x.r.alpha.clientID, `{"name":"alphamark-client","host_group_ids":[]}`)
	}()
	select {
	case rec := <-changed:
		t.Fatalf("the mapping changed while the action was being written: %d %s", rec.Code, rec.Body)
	case <-time.After(400 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if rec := <-acted; rec.Code != http.StatusOK {
		t.Errorf("the action: %d %s", rec.Code, rec.Body)
	}
	if rec := <-changed; rec.Code != http.StatusOK {
		t.Errorf("the change: %d %s", rec.Code, rec.Body)
	}
}

func TestAWaitingRunOrRebootOfAClientIsCheckedAgainInTheQueue(t *testing.T) {
	x := newActors(t)
	x.secondPerson(false)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	runs := queue.NewRunPatchHandler(x.r.reg, store.NewPatchRunsStore(x.r.d), nil, nil, log).WithDefaultDB(x.r.d)
	reboots := queue.NewRebootHostHandler(x.r.reg, x.r.d, nil, nil, nil, log)
	start := func(requester string) (run, reboot string) {
		t.Helper()
		x.r.exec(`UPDATE patch_runs SET status = 'completed' WHERE host_id = $1`, x.host)
		x.r.exec(`DELETE FROM host_reboots`)
		run = x.trigger(requester, x.host, "")
		reboot = uuid.NewString()
		x.r.exec(`INSERT INTO host_reboots (id, host_id, status, source, requested_by_user_id, created_at, updated_at) SELECT $1, $2, 'queued', 'manual', triggered_by_user_id, NOW(), NOW() FROM patch_runs WHERE id = $3`, reboot, x.host, run)
		return run, reboot
	}
	refusals := func(run, reboot string) [2]string {
		t.Helper()
		a, err := x.r.hook.RunRefusal(t.Context(), x.r.d.RawQueryRow, run)
		if err != nil {
			t.Fatal(err)
		}
		b, err := x.r.hook.RebootRefusal(t.Context(), x.r.d.RawQueryRow, reboot)
		if err != nil {
			t.Fatal(err)
		}
		return [2]string{a, b}
	}
	run, reboot := start(x.me)
	if got := refusals(run, reboot); got != [2]string{} {
		t.Fatalf("nothing changed, but refused: %q", got)
	}
	if got, err := msp.NewScopeHook(signedLicence(t, x.r.d, nil)).RunRefusal(t.Context(), x.r.d.RawQueryRow, run); err != nil || got == "" {
		t.Errorf("without a licence the run may start: %q %v", got, err)
	}
	for _, ch := range x.changes() {
		if ch.name == "user made staff" {
			if rec := x.r.do(x.staff, http.MethodDelete, "/api/v1/msp/client-users/"+x.meID, `{"role":"patcher"}`); rec.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", ch.name, rec.Code, rec.Body)
			}
		} else {
			x.each(ch.do, func(sql string) { x.r.exec(sql) })
		}
		got := refusals(run, reboot)
		ended := x.value(`SELECT status || ': ' || COALESCE(error_message, '') FROM host_reboots WHERE id = $1`, reboot)
		if got[0] == "" || (got[1] == "") != strings.HasPrefix(ended, "cancelled: The client user who asked for this") {
			t.Errorf("%s: refusals %q, the reboot is %s", ch.name, got, ended)
		}
		x.each(ch.undo, func(sql string) { x.r.exec(sql) })
		x.r.exec(`UPDATE host_reboots SET status = 'queued', error_message = NULL, completed_at = NULL WHERE id = $1`, reboot)
		x.r.exec(`UPDATE user_sessions SET is_revoked = false`)
	}
	staffRun, staffReboot := start(x.staff)
	x.r.exec(`DELETE FROM msp_client_groups`)
	if got := refusals(staffRun, staffReboot); got != [2]string{} {
		t.Errorf("staff refused: %q", got)
	}
	x.r.exec(`INSERT INTO msp_client_groups (host_group_id, client_id) VALUES ($1, $2)`, x.r.alpha.groupID, x.r.alpha.clientID)

	run, reboot = start(x.me)
	x.r.exec(`UPDATE msp_client_users SET may_act = false`)
	payload, err := json.Marshal(queue.RunPatchPayload{HostID: x.host, ApiID: x.r.alpha.apis[1], PatchRunID: run, PatchType: "patch_package"})
	if err != nil {
		t.Fatal(err)
	}
	if err := runs.ProcessTask(t.Context(), asynq.NewTask(queue.TypeRunPatch, payload)); err != nil {
		t.Fatal(err)
	}
	if got := x.value(`SELECT status || ': ' || error_message FROM patch_runs WHERE id = $1`, run); !strings.HasPrefix(got, "cancelled: The client user who asked for this") {
		t.Errorf("the run: %s", got)
	}
	payload, err = json.Marshal(queue.RebootHostPayload{RebootID: reboot})
	if err != nil {
		t.Fatal(err)
	}
	if err := reboots.ProcessTask(t.Context(), asynq.NewTask(queue.TypeRebootHost, payload)); err != nil {
		t.Fatal(err)
	}
	if got := x.value(`SELECT status || ': ' || error_message FROM host_reboots WHERE id = $1`, reboot); !strings.HasPrefix(got, "failed: The client user who asked for this") {
		t.Errorf("the reboot: %s", got)
	}

	x.r.exec(`UPDATE msp_client_users SET may_act = true`)
	run, reboot = start(x.mate)
	if rec := x.r.do(x.staff, http.MethodDelete, "/api/v1/auth/admin/users/"+x.value(`SELECT id FROM users WHERE username = 'mate'`), ""); rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if got := refusals(run, ""); got[0] == "" {
		t.Error("a run of a deleted client user may start")
	}
	if got := x.value(`SELECT status || ': ' || error_message FROM host_reboots WHERE id = $1`, reboot); !strings.HasPrefix(got, "cancelled: The client user who asked for this") {
		t.Errorf("the reboot of a deleted client user: %s", got)
	}
}
