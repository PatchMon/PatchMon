package msp_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type body = map[string]any

// jobWorld is a world whose hosts can be patched, with no runs and a default policy that asks for nothing.
type jobWorld struct {
	*apiWorld
	host, foreign string
	staff         string
}

func newJobWorld(t *testing.T) *jobWorld {
	w := &jobWorld{apiWorld: newAPIWorld(t)}
	w.host, w.foreign = w.alpha.hosts[0], w.beta.hosts[0]
	w.exec(`UPDATE hosts SET license_refused_platform = NULL, package_manager = 'apt'`)
	w.exec(`DELETE FROM host_reboots`)
	w.exec(`DELETE FROM patch_runs`)
	w.policy(`{"version": 1}`)
	w.staff = w.login(staff + "-admin")
	return w
}

func (w *jobWorld) policy(settings string) {
	w.t.Helper()
	w.exec(`UPDATE policies SET settings = $1::jsonb WHERE is_default`, settings)
}

const needsSecond = `{"version": 1, "approval": {"approver_must_differ": true}}`

func (w *jobWorld) count(sql string, args ...any) string {
	w.t.Helper()
	return w.text(`SELECT COUNT(*)::text FROM `+sql, args...)
}

func (w *jobWorld) endRuns() {
	w.t.Helper()
	w.exec(`DELETE FROM patch_runs`)
}

func (c *apiCredential) keyed(key, path string, b any) *httptest.ResponseRecorder {
	c.r.t.Helper()
	raw, _ := json.Marshal(b)
	req := httptest.NewRequest(http.MethodPost, "http://a.example.com"+apiBase+path, strings.NewReader(string(raw)))
	req.Header.Set("Authorization", c.auth)
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	rec := httptest.NewRecorder()
	c.r.h.ServeHTTP(rec, req)
	return rec
}

// post sends a job and wants its answer to have code and to contain wants.
func (c *apiCredential) post(path string, b any, code int, wants ...string) body {
	c.r.t.Helper()
	rec := c.do(http.MethodPost, path, b)
	var out body
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != code || slices.ContainsFunc(wants, func(s string) bool { return !strings.Contains(rec.Body.String(), s) }) {
		c.r.t.Errorf("POST %s %v: %d %s, want %d with %v", path, b, rec.Code, rec.Body, code, wants)
	}
	return out
}

func (w *jobWorld) web(token, path, b string) (int, body, string) {
	w.t.Helper()
	rec := w.do(token, http.MethodPost, "/api/v1"+path, b)
	var out body
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out, rec.Body.String()
}

func text(v any) string { s, _ := v.(string); return s }

// stored is a run as the database and the queue hold it, without what differs between any two runs.
func (w *jobWorld) stored(run string) string {
	w.t.Helper()
	row := w.text(`SELECT (to_jsonb(r) - ARRAY['id', 'job_id', 'created_at', 'updated_at', 'scheduled_at', 'api_credential_id', 'api_credential_name', 'batch_id'])::text
		|| COALESCE(round(extract(epoch FROM r.scheduled_at - r.created_at) / 60)::text, 'no time') FROM patch_runs r WHERE id = $1`, run)
	info, err := w.queue.GetTaskInfo(queue.QueuePatching, "patch-run-"+run)
	if err != nil {
		return row + " not queued"
	}
	var p body
	_ = json.Unmarshal(info.Payload, &p)
	delete(p, "patch_run_id")
	delete(p, "patchRunId")
	delete(p, "PatchRunID")
	payload, _ := json.Marshal(p)
	return row + " " + info.Type + " " + info.State.String() + " " + strings.ReplaceAll(string(payload), run, "RUN")
}

func TestAnAPIRunIsTheRunOfAPerson(t *testing.T) {
	w := newJobWorld(t)
	c := w.credential("runner", w.staffID, map[string][]string{"patching": {"run", "dry_run"}, "reboot": {"run"}})
	fixed := `{"version": 1, "schedule": {"patch_delay_type": "delayed", "delay_minutes": 90}}`
	for _, tc := range []struct {
		name, policy, web, path string
		api                     body
	}{
		{"all", "", `"patch_type":"patch_all"`, "run", body{"updates": "all"}},
		{"packages", "", `"patch_type":"patch_package","package_names":["alphamark-pkg","common-pkg"]`, "run", body{"updates": "packages", "package_names": []string{"alphamark-pkg", "common-pkg"}}},
		{"security", "", `"patch_type":"patch_package","package_names":["alphamark-pkg"]`, "run", body{"updates": "security"}},
		{"policy start", fixed, `"patch_type":"patch_all"`, "run", body{"updates": "all", "start": "policy"}},
		{"now", fixed, `"patch_type":"patch_all","schedule_override":"immediate"`, "run", body{"updates": "all", "start": "now"}},
		{"reboot", "", `"patch_type":"patch_all","reboot_policy":"if_required"`, "run", body{"updates": "all", "reboot_policy": "if_required"}},
		{"second person", needsSecond, `"patch_type":"patch_all"`, "run", body{"updates": "all"}},
		{"dry run", fixed, `"patch_type":"patch_package","package_names":["alphamark-pkg"],"dry_run":true`, "dry_run", body{"updates": "packages", "package_names": []string{"alphamark-pkg"}}},
	} {
		w.policy(`{"version": 1}`)
		if tc.policy != "" {
			w.policy(tc.policy)
		}
		code, out, raw := w.web(w.staff, "/patching/trigger", `{"host_id":"`+w.host+`",`+tc.web+`}`)
		if code != http.StatusOK {
			t.Fatalf("%s by hand: %d %s", tc.name, code, raw)
		}
		byHand := w.stored(text(out["patch_run_id"]))
		if strings.Contains(byHand, "not queued") != (tc.policy == needsSecond) || tc.policy != needsSecond && !strings.Contains(byHand, `"patch_type"`) {
			t.Errorf("%s by hand: %s", tc.name, byHand)
		}
		w.endRuns()
		got := c.post("/hosts/"+w.host+"/patching/"+tc.path, tc.api, http.StatusAccepted)
		run := text(got["run_id"])
		if api := w.stored(run); api != byHand {
			t.Errorf("%s: by hand\n%s\nwith the API\n%s", tc.name, byHand, api)
		}
		if who := w.text(`SELECT concat_ws(' ', triggered_by_user_id, requested_by_user_id_snapshot, api_credential_id, api_credential_name) FROM patch_runs WHERE id = $1`, run); who != w.staffID+" "+w.staffID+" "+c.id+" runner" {
			t.Errorf("%s: the run belongs to %s", tc.name, who)
		}
		if got["status"] != w.text(`SELECT status FROM patch_runs WHERE id = $1`, run) || (got["run_at"] == nil) != (got["pending_approval"] == true) {
			t.Errorf("%s: answer %v", tc.name, got)
		}
		w.endRuns()
	}
}

func TestADryRunNeverInstalls(t *testing.T) {
	w := newJobWorld(t)
	c := w.credential("dry", w.staffID, map[string][]string{"patching": {"dry_run"}})
	path := "/hosts/" + w.host + "/patching/dry_run"
	pkgs := body{"updates": "packages", "package_names": []string{"alphamark-pkg"}}
	with := func(more body) body { b := maps.Clone(pkgs); maps.Copy(b, more); return b }
	for _, b := range []any{with(nil), body{"updates": "security"}, with(body{"dry_run": false}), with(body{"DryRun": false}), with(body{"start": "now"}), with(body{"reboot_policy": "always"}),
		with(body{"dry_run_id": uuid.NewString()}), with(body{"wait_for_approval": true}), body{"updates": "all"}, body{}, nil, []string{"x"}, "x"} {
		c.do(http.MethodPost, path, b)
		w.exec(`UPDATE patch_runs SET status = 'cancelled' WHERE status = 'pending_validation'`)
	}
	if n := w.count(`patch_runs WHERE NOT dry_run OR reboot_policy <> 'never'`); n != "0" || w.count(`patch_runs`) != "2" {
		t.Errorf("%s runs that install, %s runs", n, w.count(`patch_runs`))
	}
	c.post("/hosts/"+w.host+"/patching/run", pkgs, http.StatusForbidden, "permission to run patching")
	c.post("/patching/runs", body{"updates": "all", "host_ids": []string{w.host}}, http.StatusForbidden)
	w.policy(needsSecond)
	if out := c.post(path, pkgs, http.StatusAccepted, `"status":"pending_validation"`); out["pending_approval"] != false {
		t.Errorf("a dry run waits for approval: %v", out)
	}
}

func TestAnAPIRunGetsTheChecksOfAPerson(t *testing.T) {
	w := newJobWorld(t)
	c := w.credential("checked", w.staffID, map[string][]string{"patching": {"run"}})
	path, all := "/hosts/"+w.host+"/patching/run", body{"updates": "all"}

	w.policy(`{"version": 1, "schedule": {"patch_delay_type": "delayed"}}`)
	c.post(path, all, http.StatusConflict, `"code":"manual_start_unset"`, "sets a delay")
	c.post(path, body{"updates": "all", "start": "now"}, http.StatusAccepted, `"status":"queued"`, `"warnings":[]`)
	c.post(path, all, http.StatusConflict, `"code":"manual_start_unset"`)
	w.policy(`{"version": 1}`)
	c.post(path, all, http.StatusConflict, `"code":"active_run"`)
	w.endRuns()

	w.policy(`{"version": 1, "actions": [{"phase": "pre", "kind": "guest_snapshot", "on_failure": "block"}]}`)
	refused := c.do(http.MethodPost, path, all)
	if refused.Code != http.StatusConflict || !strings.Contains(refused.Body.String(), `"code":"snapshot_not_ready"`) || strings.Contains(refused.Body.String(), "alphamark") {
		t.Errorf("no snapshot: %d %s", refused.Code, refused.Body)
	}
	w.policy(`{"version": 1, "actions": [{"phase": "pre", "kind": "guest_snapshot", "on_failure": "continue"}]}`)
	c.post(path, all, http.StatusAccepted, `"warnings":[{"code":"snapshot_not_ready","message":"The host will be patched without the snapshot`)
	w.endRuns()
	w.policy(`{"version": 1}`)

	for set, code := range map[string]int{`read_only_at = NOW()`: 402, `license_refused_platform = 'linux'`: 402, `package_manager = 'pacman'`: 400} {
		w.exec(`UPDATE hosts SET `+set+` WHERE id = $1`, w.host)
		c.post(path, body{"updates": "packages", "package_names": []string{"alphamark-pkg"}}, code)
		w.exec(`UPDATE hosts SET read_only_at = NULL, license_refused_platform = NULL, package_manager = 'apt' WHERE id = $1`, w.host)
	}
	for _, b := range []body{{}, {"updates": "some"}, {"updates": "packages"}, {"updates": "all", "package_names": []string{"x"}}, {"updates": "all", "start": "later"}, {"updates": "all", "reboot_policy": "maybe"},
		{"updates": "all", "waits_for_approval": true}, {"updates": "all", "dry_run": true}, {"updates": "packages", "package_names": []string{"a; reboot"}}, {"updates": "all", "dry_run_id": uuid.NewString()}} {
		c.post(path, b, http.StatusBadRequest)
	}
	w.exec(`UPDATE host_packages SET is_security_update = false WHERE host_id = $1`, w.host)
	c.post(path, body{"updates": "security"}, http.StatusConflict, `"code":"nothing_to_install"`)
	c.post("/hosts/"+uuid.NewString()+"/patching/run", all, http.StatusNotFound)
	if n := w.count(`patch_runs`); n != "0" {
		t.Errorf("%s runs after refusals", n)
	}
}

func TestFourEyesOnAnAPIRun(t *testing.T) {
	w := newJobWorld(t)
	w.policy(needsSecond)
	w.user("second", "superadmin", "")
	second := w.login("second")
	c := w.credential("asks", w.staffID, map[string][]string{"patching": {"run"}})
	path := "/hosts/" + w.host + "/patching/run"
	run := text(c.post(path, body{"updates": "all", "start": "now"}, http.StatusAccepted, `"pending_approval":true`, `"status":"pending_approval"`, `"run_at":null`, "second person")["run_id"])
	if code, out, raw := w.web(w.staff, "/patching/runs/"+run+"/approve", `{}`); code != http.StatusForbidden || out["code"] != "approver_is_requester" {
		t.Errorf("the owner approves: %d %s", code, raw)
	}
	code, out, raw := w.web(second, "/patching/runs/"+run+"/approve", `{}`)
	if code != http.StatusOK {
		t.Fatalf("a second person approves: %d %s", code, raw)
	}
	started := text(out["patch_run_id"])
	if who := w.text(`SELECT concat_ws(' ', status, triggered_by_user_id, api_credential_id, api_credential_name) FROM patch_runs WHERE id = $1`, started); who != "queued "+w.staffID+" "+c.id+" asks" {
		t.Errorf("the approved run: %s", who)
	}
	for _, sub := range []string{"approve", "decline", "delete"} {
		if rec := c.do(http.MethodPost, "/patching/runs/"+run+"/"+sub, body{"reason": "x"}); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d %s", sub, rec.Code, rec.Body)
		}
	}
	w.endRuns()

	w.policy(`{"version": 1}`)
	w.exec(`UPDATE users SET is_active = false WHERE username = 'second'`)
	if _, out, raw := w.web(w.staff, "/patching/trigger", `{"host_id":"`+w.host+`","patch_type":"patch_all","pending_approval":true}`); out["self_approved"] != true {
		t.Errorf("the only approver by hand: %s", raw)
	}
	w.endRuns()
	c.post(path, body{"updates": "all", "wait_for_approval": true}, http.StatusAccepted, `"pending_approval":true`)
	if n := w.count(`patch_runs WHERE status = 'pending_approval' AND approved_by_user_id IS NULL`); n != "1" {
		t.Errorf("%s runs wait, want 1", n)
	}
	if n := w.count(`audit_logs WHERE event = 'patch_run_approved' AND details::jsonb ->> 'self_approved' = 'true'`); n != "1" {
		t.Errorf("%s runs approved themselves, want only the one by hand", n)
	}
}

func TestARetryBelongsToTheOwnerAndNeedsItsOwnApproval(t *testing.T) {
	w := newJobWorld(t)
	w.policy(needsSecond)
	w.user("second", "superadmin", "")
	second := w.login("second")
	c := w.credential("retries", w.staffID, map[string][]string{"patching": {"run"}})
	ask := func(token string) string {
		t.Helper()
		code, out, raw := w.web(token, "/patching/trigger", `{"host_id":"`+w.host+`","patch_type":"patch_all"}`)
		if code != http.StatusOK || out["pending_approval"] != true {
			t.Fatalf("trigger: %d %s", code, raw)
		}
		return text(out["patch_run_id"])
	}
	theirs := ask(second)
	c.post("/patching/runs/"+theirs+"/retry", nil, http.StatusConflict, "not_retryable")
	_, out, _ := w.web(w.staff, "/patching/runs/"+theirs+"/approve", `{}`)
	failed := text(out["patch_run_id"])
	w.exec(`UPDATE patch_runs SET status = 'failed' WHERE id = $1`, failed)

	again := text(c.post("/patching/runs/"+failed+"/retry", body{"start": "now"}, http.StatusAccepted, `"pending_approval":true`, `"retry_of":"`+failed+`"`)["run_id"])
	if who := w.text(`SELECT concat_ws(' ', status, triggered_by_user_id, requested_by_user_id_snapshot, api_credential_id) FROM patch_runs WHERE id = $1`, again); who != "pending_approval "+w.staffID+" "+w.staffID+" "+c.id {
		t.Errorf("the retry: %s", who)
	}
	c.post("/patching/runs/"+failed+"/retry", nil, http.StatusConflict, "already_retried", `"run_id":"`+again+`"`)
	if code, _, raw := w.web(w.staff, "/patching/runs/"+again+"/approve", `{}`); code != http.StatusForbidden {
		t.Errorf("the owner approves the retry: %d %s", code, raw)
	}
	_, out, raw := w.web(second, "/patching/runs/"+again+"/approve", `{}`)
	third := text(out["patch_run_id"])
	if third == "" {
		t.Fatalf("the person who asked for the first run approves the retry: %s", raw)
	}

	w.exec(`UPDATE patch_runs SET status = 'failed' WHERE id = $1`, third)
	_, out, raw = w.web(second, "/patching/runs/"+third+"/retry", `{}`)
	byHand := text(out["patch_run_id"])
	if byHand == "" {
		t.Fatalf("a retry by hand of an API run: %s", raw)
	}
	if n := w.count(`patch_runs WHERE id = $1 AND api_credential_id IS NULL AND triggered_by_user_id <> $2 AND status = 'pending_approval'`, byHand, w.staffID); n != "1" {
		t.Error("a retry by hand of an API run is not the person's own run")
	}

	w.exec(`UPDATE patch_runs SET status = 'failed', retried_as_run_id = NULL, reboot_policy = 'always' WHERE id = $1`, third)
	c.post("/patching/runs/"+third+"/retry", nil, http.StatusForbidden, "reboot_permission_required")
	w.exec(`UPDATE patch_runs SET reboot_policy = 'never', dry_run = true WHERE id = $1`, third)
	c.post("/patching/runs/"+third+"/retry", nil, http.StatusBadRequest)
	w.exec(`UPDATE patch_runs SET dry_run = false, policy_snapshot = '{"source":"policy"}' WHERE id = $1`, third)
	c.post("/patching/runs/"+third+"/retry", nil, http.StatusConflict, "policy_run")
}

func TestWaitingRunsOfAnOwnerWhoLosesAccess(t *testing.T) {
	for change, sql := range map[string]string{"disabled": `UPDATE users SET is_active = false WHERE id = $1`, "demoted": `UPDATE users SET role = 'readonly' WHERE id = $1`, "deleted": `DELETE FROM users WHERE id = $1`} {
		w := newJobWorld(t)
		w.policy(`{"version": 1, "schedule": {"patch_delay_type": "delayed", "delay_minutes": 60}}`)
		ownerID := w.user("leaver", "admin", "")
		token, c := w.login("leaver"), w.credential("of leaver", ownerID, map[string][]string{"patching": {"run"}})
		code, out, raw := w.web(token, "/patching/trigger", `{"host_id":"`+w.host+`","patch_type":"patch_all"}`)
		if code != http.StatusOK {
			t.Fatalf("by hand: %d %s", code, raw)
		}
		byHand := text(out["patch_run_id"])
		api := text(c.post("/hosts/"+w.host+"/patching/run", body{"updates": "all"}, http.StatusAccepted, `"status":"scheduled"`)["run_id"])
		w.exec(sql, ownerID)
		c.post("/hosts/"+w.host+"/patching/run", body{"updates": "all"}, http.StatusForbidden)
		if a, b := w.stored(api), w.stored(byHand); a != b || !strings.Contains(a, `"status": "scheduled"`) || !strings.Contains(a, `"requested_by_user_id_snapshot": "`+ownerID) || strings.Contains(a, "not queued") {
			t.Errorf("%s: with the API\n%s\nby hand\n%s", change, a, b)
		}
	}
}

func TestALimitedCredentialStartsJobsOnlyOnItsHosts(t *testing.T) {
	w := newJobWorld(t)
	every := map[string][]string{"patching": {"run", "stop", "dry_run"}, "reboot": {"run"}}
	c, all := w.credential("limited", w.staffID, every, w.alpha.groupID), w.credential("unlimited", w.staffID, every)
	code, out, raw := w.web(w.staff, "/patching/trigger", `{"host_id":"`+w.foreign+`","patch_type":"patch_all"}`)
	if code != http.StatusOK {
		t.Fatalf("trigger: %d %s", code, raw)
	}
	run := text(out["patch_run_id"])
	_, out, raw = w.web(w.staff, "/hosts/"+w.beta.hosts[1]+"/reboot", `{"delay_seconds":600}`)
	reboot, _ := out["reboot"].(body)
	if reboot == nil {
		t.Fatalf("reboot: %s", raw)
	}
	unknown := uuid.NewString()
	for _, path := range []string{"/patching/runs/%s/retry", "/patching/runs/%s/stop", "/reboots/%s/cancel", "/hosts/%s/patching/run", "/hosts/%s/patching/dry_run", "/hosts/%s/reboot"} {
		id := w.foreign
		if strings.Contains(path, "runs/") {
			id = run
		} else if strings.Contains(path, "reboots/") {
			id = text(reboot["id"])
		}
		var b any
		if strings.Contains(path, "_run") || strings.HasSuffix(path, "patching/run") {
			b = body{"updates": "security"}
		}
		outside, none := c.do(http.MethodPost, fmt.Sprintf(path, id), b), c.do(http.MethodPost, fmt.Sprintf(path, unknown), b)
		if outside.Code != http.StatusNotFound || none.Code != http.StatusNotFound || outside.Body.String() != none.Body.String() {
			t.Errorf("%s: outside %d %s, unknown %d %s", path, outside.Code, outside.Body, none.Code, none.Body)
		}
	}
	batches := w.count(`patch_batches`)
	bulk := func(c *apiCredential, ids ...string) *httptest.ResponseRecorder {
		return c.do(http.MethodPost, "/patching/runs", body{"updates": "all", "host_ids": ids})
	}
	outside := bulk(c, w.host, w.foreign)
	for who, rec := range map[string]*httptest.ResponseRecorder{"limited": bulk(c, w.host, unknown), "unlimited": bulk(all, w.host, unknown), "HOST_IDS": c.do(http.MethodPost, "/patching/runs", body{"updates": "all", "HOST_IDS": []string{w.foreign}})} {
		if rec.Code != http.StatusNotFound || rec.Body.String() != outside.Body.String() || outside.Code != http.StatusNotFound {
			t.Errorf("%s: unknown %d %s, outside %d %s", who, rec.Code, rec.Body, outside.Code, outside.Body)
		}
	}
	if w.count(`patch_runs`) != "1" || w.count(`patch_batches`) != batches || w.count(`host_reboots WHERE status <> 'queued'`) != "0" {
		t.Error("a refused request did something")
	}

	hosts := w.alpha.hosts
	got := c.post("/patching/runs", body{"updates": "all", "host_ids": []string{hosts[0], hosts[1], hosts[0]}, "max_concurrent": 2, "stagger_seconds": 120}, http.StatusAccepted, `"max_concurrent":2`, `"stagger_seconds":120`, `"skipped":[]`)
	if n := w.text(`SELECT string_agg(status, ' ' ORDER BY created_at) FROM patch_runs WHERE batch_id = $1 AND api_credential_id = $2 AND triggered_by_user_id = $3`, got["batch_id"], c.id, w.staffID); n != "queued scheduled" {
		t.Errorf("the batch: %s, %v", n, got)
	}
	c.post("/patching/runs", body{"updates": "all", "host_ids": hosts[:1]}, http.StatusAccepted, `"runs":[]`, `"code":"active_run"`, `"host_id":"`+hosts[0]+`"`)
	many := make([]string, 501)
	for i := range many {
		many[i] = uuid.NewString()
	}
	for _, b := range []body{{"updates": "all"}, {"updates": "all", "host_ids": []string{}}, {"host_ids": hosts}, {"updates": "all", "host_ids": hosts, "max_concurrent": 51}, {"updates": "all", "host_ids": hosts, "stagger_seconds": -1},
		{"updates": "all", "host_ids": hosts, "host_id": hosts[0]}, {"updates": "all", "host_ids": hosts, "batch_id": got["batch_id"]}} {
		c.post("/patching/runs", b, http.StatusBadRequest)
	}
	if rec := bulk(all, many...); rec.Code != http.StatusNotFound {
		t.Errorf("501 unknown hosts: %d %s", rec.Code, rec.Body)
	}
	w.endRuns()
	w.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) SELECT gen_random_uuid()::text, 'many', 'ubuntu', '1', NOW(), gen_random_uuid()::text, gen_random_uuid()::text FROM generate_series(1, 501)`)
	rows := strings.Split(w.text(`SELECT string_agg(id, ',') FROM hosts WHERE friendly_name = 'many'`), ",")
	if rec := bulk(all, rows...); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "limited to 500") || w.count(`patch_runs`) != "0" {
		t.Errorf("501 hosts: %d %s", rec.Code, rec.Body)
	}
}

func TestTheHostGroupLimitIsCheckedWhereAJobIsWritten(t *testing.T) {
	w := newJobWorld(t)
	c, ctx := w.credential("limited", w.staffID, map[string][]string{"patching": {"run"}}, w.alpha.groupID), context.Background()
	tx, err := w.d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{`SELECT pg_advisory_xact_lock(hashtext('policies_write'))`, `DELETE FROM host_group_memberships WHERE host_group_id = '` + w.alpha.groupID + `' AND host_id = '` + w.alpha.hosts[1] + `'`} {
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan string, 1)
	go func() {
		done <- c.do(http.MethodPost, "/patching/runs", body{"updates": "all", "host_ids": w.alpha.hosts}).Body.String()
	}()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && w.count(`pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) == "0"; time.Sleep(10 * time.Millisecond) {
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	answer := <-done
	if w.count(`patch_runs WHERE host_id = $1`, w.alpha.hosts[1]) != "0" || w.count(`patch_runs WHERE host_id = $1`, w.alpha.hosts[0]) != "1" || !strings.Contains(answer, `"skipped":[{"error":"Host not found","host_id":"`+w.alpha.hosts[1]+`"}]`) {
		t.Errorf("a host that left the group: %s", answer)
	}

	outside := apiscope.WithGroups(ctx, []string{w.beta.groupID})
	if _, err := store.NewPatchRunsStore(w.d).CreateRun(outside, "", w.host, "j", "patch_all", nil, nil, nil, true, nil, nil, nil, nil, nil); !errors.Is(err, store.ErrOutsideHostGroups) {
		t.Errorf("a run outside: %v", err)
	}
	reboots := store.NewHostRebootsStore(w.d)
	if _, err := reboots.Create(outside, store.NewHostReboot{HostID: w.host, Source: store.RebootSourceManual}); !errors.Is(err, store.ErrOutsideHostGroups) {
		t.Errorf("a reboot outside: %v", err)
	}
	if _, err := reboots.Create(apiscope.WithGroups(ctx, []string{w.alpha.groupID}), store.NewHostReboot{HostID: w.host, Source: store.RebootSourceManual}); err != nil {
		t.Errorf("a reboot inside: %v", err)
	}
}

func TestAnIdempotencyKeyStartsOneRun(t *testing.T) {
	w := newJobWorld(t)
	w.policy(`{"version": 1, "schedule": {"patch_delay_type": "delayed", "delay_minutes": 60}}`)
	scopes := map[string][]string{"patching": {"run", "stop"}, "reboot": {"run"}}
	c, other := w.credential("once", w.staffID, scopes), w.credential("other", w.staffID, scopes)
	path, all := "/hosts/"+w.host+"/patching/run", body{"updates": "all"}
	runs := func(want string) {
		t.Helper()
		if n := w.count(`patch_runs`); n != want {
			t.Errorf("%s runs, want %s", n, want)
		}
	}
	first := c.keyed("k", path, all)
	again := c.keyed("k", path, all)
	if first.Code != http.StatusAccepted || again.Code != first.Code || again.Body.String() != first.Body.String() || again.Header().Get("Idempotent-Replayed") != "true" || again.Header().Get("Content-Type") != first.Header().Get("Content-Type") {
		t.Errorf("first %d %s\nagain %d %s", first.Code, first.Body, again.Code, again.Body)
	}
	runs("1")
	for name, rec := range map[string]*httptest.ResponseRecorder{"another body": c.keyed("k", path, body{"updates": "all", "start": "now"}), "another host": c.keyed("k", "/hosts/"+w.alpha.hosts[1]+"/patching/run", all)} {
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "idempotency_key_reused") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	runs("1")
	if rec := other.keyed("k", path, all); rec.Code != http.StatusAccepted {
		t.Errorf("another credential: %d %s", rec.Code, rec.Body)
	}
	if rec := c.keyed("k", "/patching/runs", body{"updates": "all", "host_ids": []string{w.host}}); rec.Code != http.StatusAccepted {
		t.Errorf("another route: %d %s", rec.Code, rec.Body)
	}
	runs("3")

	answers, wg := make([]string, 8), sync.WaitGroup{}
	for i := range answers {
		wg.Go(func() { answers[i] = c.keyed("parallel", path, all).Body.String() })
	}
	wg.Wait()
	runs("4")
	if len(slices.Compact(answers)) != 1 || !strings.Contains(answers[0], "run_id") {
		t.Errorf("parallel requests: %v", answers)
	}

	for _, key := range []string{" ", strings.Repeat("x", 201)} {
		if rec := c.keyed(key, path, all); rec.Code != http.StatusBadRequest {
			t.Errorf("a key of %d characters: %d %s", len(key), rec.Code, rec.Body)
		}
	}
	if rec := c.keyed(strings.Repeat("x", 200), path, body{}); rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "idempotency") {
		t.Errorf("200 characters: %d %s", rec.Code, rec.Body)
	}
	runs("4")
	if n := w.count(`audit_logs WHERE event = 'api_credential_write' AND details::jsonb ->> 'idempotent_replay' = 'true' AND details::jsonb -> 'run_ids' ->> 0 = $1`, text(decoded(first)["run_id"])); n != "1" {
		t.Errorf("%s audit entries of the repeated request name the run", n)
	}

	w.redis.FastForward(24*time.Hour + time.Minute)
	if rec := c.keyed("k", path, all); rec.Code != http.StatusAccepted || rec.Header().Get("Idempotent-Replayed") != "" {
		t.Errorf("after a day: %d %s", rec.Code, rec.Body)
	}
	runs("5")

	w.exec(`UPDATE auto_enrollment_tokens SET allowed_host_group_ids = $2 WHERE id = $1`, c.id, []string{w.beta.groupID})
	for _, rec := range []*httptest.ResponseRecorder{c.keyed("k", path, all), c.keyed("k", "/patching/runs", body{"updates": "all", "host_ids": []string{w.host}})} {
		if rec.Code != http.StatusNotFound {
			t.Errorf("a kept answer for a host that is outside now: %d %s", rec.Code, rec.Body)
		}
	}
	w.exec(`UPDATE auto_enrollment_tokens SET allowed_host_group_ids = NULL WHERE id = $1`, c.id)

	w.exec(`ALTER TABLE patch_runs RENAME TO patch_runs_away`)
	if rec := c.keyed("outage", path, all); rec.Code != http.StatusInternalServerError {
		t.Errorf("without the table: %d %s", rec.Code, rec.Body)
	}
	w.exec(`ALTER TABLE patch_runs_away RENAME TO patch_runs`)
	if rec := c.keyed("outage", path, all); rec.Code != http.StatusAccepted {
		t.Errorf("after an outage: %d %s", rec.Code, rec.Body)
	}
	if err := w.redis.Set("api-idempotency-size:"+c.id, fmt.Sprint(32<<20)); err != nil {
		t.Fatal(err)
	}
	if rec := c.keyed("too much", path, all); rec.Code != http.StatusTooManyRequests {
		t.Errorf("with too many kept answers: %d %s", rec.Code, rec.Body)
	}
	if rec := c.keyed("outage", path, all); rec.Header().Get("Idempotent-Replayed") != "true" {
		t.Errorf("a kept answer with too many kept answers: %d %s", rec.Code, rec.Body)
	}
	runs("6")
	w.redis.Close()
	if rec := c.keyed("k", path, all); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("without Redis: %d %s", rec.Code, rec.Body)
	}
	runs("6")
}

func decoded(rec *httptest.ResponseRecorder) (out body) {
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

func TestEveryJobHasAnAuditEntryWithItsRuns(t *testing.T) {
	w := newJobWorld(t)
	c := w.credential("audited", w.staffID, map[string][]string{"patching": {"run", "stop"}, "reboot": {"run"}}, w.alpha.groupID)
	entry := func() body {
		t.Helper()
		var out body
		_ = json.Unmarshal([]byte(w.text(`SELECT (details::jsonb || jsonb_build_object('success', success, 'user', user_id))::text FROM audit_logs WHERE event = 'api_credential_write' ORDER BY created_at DESC LIMIT 1`)), &out)
		return out
	}
	want := func(name string, fields body) {
		t.Helper()
		got := entry()
		for k, v := range fields {
			if fmt.Sprint(got[k]) != fmt.Sprint(v) {
				t.Errorf("%s: %s is %v, want %v in %v", name, k, got[k], v, got)
			}
		}
	}
	run := text(c.post("/hosts/"+w.host+"/patching/run", body{"updates": "all"}, 202)["run_id"])
	want("run", body{"run_ids": []string{run}, "host_id": w.host, "scope": "patching:run", "credential_id": c.id, "credential_name": "audited", "success": true, "user": w.staffID})
	c.post("/hosts/"+w.host+"/patching/run", body{"updates": "all"}, 409)
	want("refused", body{"host_id": w.host, "status": 409, "success": false})
	c.post("/patching/runs/"+run+"/stop", nil, 200)
	want("stop", body{"run_id": run, "scope": "patching:stop", "success": true})
	if got := w.text(`SELECT error_message FROM patch_runs WHERE id = $1`, run); got != `Stopped by API credential "audited"` {
		t.Errorf("the stopped run says %q", got)
	}
	again := text(c.post("/patching/runs/"+run+"/retry", nil, 202)["run_id"])
	want("retry", body{"run_id": run, "run_ids": []string{again}})
	c.post("/patching/runs", body{"updates": "all", "host_ids": []string{w.host, w.foreign}}, 404)
	want("bulk outside", body{"status": 404, "success": false})
	out := c.post("/patching/runs", body{"updates": "all", "host_ids": w.alpha.hosts}, 202)
	want("bulk", body{"batch_id": out["batch_id"], "hosts_skipped": 1, "run_ids": []any{out["runs"].([]any)[0].(body)["run_id"]}})
	w.endRuns()
	reboot := c.post("/hosts/"+w.host+"/reboot", body{"delay_seconds": 60}, 202)["reboot_id"]
	want("reboot", body{"reboot_id": reboot, "scope": "reboot:run"})
	c.post(fmt.Sprint("/reboots/", reboot, "/cancel"), nil, 200)
	want("cancel", body{"reboot_id": reboot})
}

func TestAPassedDryRunIsUsedOnce(t *testing.T) {
	w := newJobWorld(t)
	c := w.credential("dry", w.staffID, map[string][]string{"patching": {"run", "dry_run"}})
	path := "/hosts/" + w.host + "/patching/"
	dry := func() string {
		t.Helper()
		return text(c.post(path+"dry_run", body{"updates": "packages", "package_names": []string{"alphamark-pkg", "common-pkg"}}, 202)["run_id"])
	}
	id := dry()
	c.post(path+"run", body{"dry_run_id": id}, 409, "dry_run_not_usable")
	w.exec(`UPDATE patch_runs SET status = 'validated' WHERE id = $1`, id)
	c.post(path+"run", body{"dry_run_id": id, "updates": "all"}, 400)
	c.post("/hosts/"+w.alpha.hosts[1]+"/patching/run", body{"dry_run_id": id}, 404, "Dry run not found")
	c.post(path+"run", body{"dry_run_id": uuid.NewString()}, 404, "Dry run not found")
	codes, wg := make([]int, 4), sync.WaitGroup{}
	for i := range codes {
		wg.Go(func() { codes[i] = c.do(http.MethodPost, path+"run", body{"dry_run_id": id}).Code })
	}
	wg.Wait()
	slices.Sort(codes)
	if !slices.Equal(codes, []int{202, 409, 409, 409}) {
		t.Errorf("one dry run used four times: %v", codes)
	}
	if got := w.text(`SELECT concat_ws(' ', r.package_names::text, r.status, r.dry_run::text, d.status, d.approved_by_user_id) FROM patch_runs r JOIN patch_runs d ON d.id = r.validation_run_id WHERE d.id = $1`, id); got != `["alphamark-pkg", "common-pkg"] queued false approved` {
		t.Errorf("the run from a dry run: %s", got)
	}
	w.endRuns()

	w.policy(needsSecond)
	id = dry()
	w.exec(`UPDATE patch_runs SET status = 'validated' WHERE id = $1`, id)
	c.post(path+"run", body{"dry_run_id": id, "start": "now"}, 202, `"pending_approval":true`)
	w.endRuns()
	id = dry()
	w.exec(`UPDATE patch_runs SET status = 'validated' WHERE id = $1`, id)
	w.policy(`{"version": 1}`)
	w.redis.Del("asynq:{patching}:pending")
	if err := w.redis.Set("asynq:{patching}:pending", "no list"); err != nil {
		t.Fatal(err)
	}
	c.post(path+"run", body{"dry_run_id": id}, 500)
	w.redis.Del("asynq:{patching}:pending")
	if got := w.text(`SELECT concat_ws(' ', d.status, r.status) FROM patch_runs r JOIN patch_runs d ON d.id = r.validation_run_id WHERE d.id = $1`, id); got != "validated cancelled" {
		t.Errorf("a run that could not be queued: %s", got)
	}
	run := text(c.post(path+"run", body{"dry_run_id": id}, 202)["run_id"])
	reader := w.credential("reader", w.staffID, map[string][]string{"patching": {"get"}})
	if _, out, raw := reader.get("/patching/runs/" + id); out["used_by_run_id"] != run || out["used_without_approval"] != true {
		t.Errorf("the used dry run: %s", raw)
	}
	for _, page := range []string{"/patching/runs/" + id, "/patching/runs?host_id=" + w.host} {
		if raw := w.do(w.staff, http.MethodGet, "/api/v1"+page, "").Body.String(); !strings.Contains(raw, `"used_by_run_id":"`+run+`"`) || !strings.Contains(raw, `"used_without_approval":true`) {
			t.Errorf("%s: %s", page, raw)
		}
	}
	w.endRuns()
	id = dry()
	w.exec(`UPDATE patch_runs SET status = 'validated' WHERE id = $1`, id)
	if code, _, raw := w.web(w.staff, "/patching/runs/"+id+"/approve", `{}`); code != http.StatusOK {
		t.Fatalf("approve: %d %s", code, raw)
	}
	w.exec(`UPDATE patch_runs SET approved_by_user_id = NULL WHERE id = $1`, id)
	if raw := w.do(w.staff, http.MethodGet, "/api/v1/patching/runs/"+id, "").Body.String(); !strings.Contains(raw, `"used_without_approval":false`) {
		t.Errorf("a dry run whose approver was deleted: %s", raw)
	}
	w.endRuns()
	id = dry()
	w.exec(`UPDATE patch_runs SET status = 'validated', policy_snapshot = '{"source":"policy"}' WHERE id = $1`, id)
	c.post(path+"run", body{"dry_run_id": id}, 409, "dry_run_not_usable")
}

func TestRebootsWithACredential(t *testing.T) {
	w := newJobWorld(t)
	w.insert("role_permissions", body{"id": uuid.NewString(), "role": "patcher", "updated_at": time.Now().UTC(), "can_view_hosts": true, "can_manage_patching": true, "can_reboot_hosts": false})
	both := map[string][]string{"patching": {"run"}, "reboot": {"run"}}
	c, patcher := w.credential("reboots", w.staffID, both), w.credential("patcher", w.user("patcher", "patcher", ""), both)
	patchOnly := w.credential("patch only", w.staffID, map[string][]string{"patching": {"run"}})
	run, reboot := "/hosts/"+w.host+"/patching/run", "/hosts/"+w.host+"/reboot"
	for _, policy := range []string{"if_required", "always"} {
		b := body{"updates": "all", "reboot_policy": policy}
		patchOnly.post(run, b, 403, "reboot_permission_required")
		patcher.post(run, b, 403, "reboot_permission_required")
		b["host_ids"] = []string{w.host}
		patchOnly.post("/patching/runs", b, 403, "reboot_permission_required")
		patcher.post("/patching/runs", b, 403, "reboot_permission_required")
	}
	patcher.post(reboot, nil, 403, "Reboot Hosts")
	patchOnly.post(reboot, nil, 403, "access to reboot")
	patcher.post(run, body{"updates": "all", "reboot_policy": "never"}, 202)
	c.post(reboot, nil, 409, `"code":"active_run"`)
	w.endRuns()

	for name, b := range map[string]body{"past": {"scheduled_at": "2020-01-01T00:00:00Z"}, "far": {"scheduled_at": time.Now().Add(40 * 24 * time.Hour).Format(time.RFC3339)}, "delay": {"delay_seconds": 3601}, "field": {"delay": 5}} {
		if rec := c.do(http.MethodPost, reboot, b); rec.Code != 400 {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	at := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second).Format(time.RFC3339)
	id := text(c.post(reboot, body{"scheduled_at": at, "reason": "kernel"}, 202, at, `"status":"queued"`)["reboot_id"])
	if who := w.text(`SELECT concat_ws(' ', requested_by_user_id, api_credential_id, api_credential_name, reason, source) FROM host_reboots WHERE id = $1`, id); who != w.staffID+" "+c.id+" reboots kernel manual" {
		t.Errorf("the reboot: %s", who)
	}
	if rec := w.do(w.staff, http.MethodGet, "/api/v1/hosts/"+w.host+"/reboots", ""); !strings.Contains(rec.Body.String(), `"api_credential_name":"reboots"`) {
		t.Errorf("the host's page: %s", rec.Body)
	}
	c.post(reboot, nil, 409, `"code":"active_reboot"`)
	c.post("/reboots/"+id+"/cancel", nil, 200, `"status":"cancelled"`, `"cancel_requested":false`)
	c.post("/reboots/"+id+"/cancel", nil, 409)
	c.post("/reboots/"+uuid.NewString()+"/cancel", nil, 404)

	w.exec(`UPDATE hosts SET read_only_at = NOW() WHERE id = $1`, w.host)
	c.post(reboot, nil, 402)
	w.exec(`UPDATE hosts SET read_only_at = NULL, agent_permissions = '{"allow_reboot": false}' WHERE id = $1`, w.host)
	c.post(reboot, nil, 422, `"code":"reboot_not_permitted"`)
	w.exec(`UPDATE hosts SET agent_permissions = '{"allow_reboot": true}' WHERE id = $1`, w.host)

	after := text(c.post(run, body{"updates": "all", "reboot_policy": "always"}, 202)["run_id"])
	if _, err := store.NewHostRebootsStore(w.d).Create(context.Background(), store.NewHostReboot{HostID: w.host, Source: store.RebootSourcePatchRun, PatchRunID: &after}); err != nil {
		t.Fatal(err)
	}
	if n := w.count(`host_reboots WHERE patch_run_id = $1 AND api_credential_id = $2 AND api_credential_name = 'reboots'`, after, c.id); n != "1" {
		t.Error("the reboot after a run does not name the run's credential")
	}
	if rec := w.do(w.staff, http.MethodGet, "/api/v1/patching/runs/"+after, ""); !strings.Contains(rec.Body.String(), `"api_credential_name":"reboots"`) {
		t.Errorf("the run's page: %s", rec.Body)
	}
}

func TestJobScopesShowNothingElse(t *testing.T) {
	w := newJobWorld(t)
	c := w.credential("blind", w.staffID, map[string][]string{"patching": {"run", "stop", "dry_run"}, "reboot": {"run"}})
	var spec body
	if err := json.Unmarshal(w.do("", http.MethodGet, "/api/v1/openapi.json", "").Body.Bytes(), &spec); err != nil {
		t.Fatal(err)
	}
	dry := text(c.post("/hosts/"+w.host+"/patching/dry_run", body{"updates": "security"}, 202)["run_id"])
	w.exec(`UPDATE patch_runs SET status = 'failed', shell_output = $2, error_message = $2, dry_run = false WHERE id = $1`, dry, private)
	try := func(pattern, id string, b any) body {
		t.Helper()
		path := pattern
		for _, p := range []string{"{hostId}", "{runId}", "{rebootId}"} {
			path = strings.ReplaceAll(path, p, id)
		}
		rec := c.do(http.MethodPost, path, b)
		if rec.Code >= 300 {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
		for _, secret := range append([]string{private, "alphamark", "@example.com", "connected", "agent_signal", "job_id"}, w.alpha.apis...) {
			if strings.Contains(rec.Body.String(), secret) {
				t.Errorf("%s shows %q: %s", path, secret, rec.Body)
			}
		}
		op := spec["paths"].(body)["/api"+pattern].(body)["post"].(body)
		schema := op["responses"].(body)[fmt.Sprint(rec.Code)].(body)["content"].(body)["application/json"].(body)["schema"].(body)
		got, documented := map[string]bool{}, map[string]bool{}
		out := decoded(rec)
		fieldsOf(out, "", got)
		documentedFields(spec, schema, "", documented)
		for f := range got {
			if !documented[f] {
				t.Errorf("%s answers with %s, which is not documented", pattern, f)
			}
		}
		for f := range documented {
			if strings.Count(f, ".") == 1 && !got[f] {
				t.Errorf("%s documents %s, which is not in the answer", pattern, f)
			}
		}
		for _, p := range op["parameters"].([]any) {
			if p.(body)["name"] == "Idempotency-Key" {
				return out
			}
		}
		t.Errorf("%s does not document Idempotency-Key", pattern)
		return out
	}
	again := text(try("/patching/runs/{runId}/retry", dry, nil)["run_id"])
	try("/patching/runs/{runId}/stop", again, nil)
	w.policy(`{"version": 1, "actions": [{"phase": "pre", "kind": "guest_snapshot", "on_failure": "continue"}]}`)
	run := text(try("/hosts/{hostId}/patching/run", w.host, body{"updates": "all"})["run_id"])
	try("/patching/runs", "", body{"updates": "all", "host_ids": w.alpha.hosts})
	try("/patching/runs/{runId}/stop", run, nil)
	w.endRuns()
	try("/hosts/{hostId}/patching/dry_run", w.host, body{"updates": "security"})
	w.endRuns()
	id := text(try("/hosts/{hostId}/reboot", w.host, nil)["reboot_id"])
	try("/reboots/{rebootId}/cancel", id, nil)
	for _, path := range []string{"/patching/runs", "/patching/runs/" + run, "/reboots", "/hosts"} {
		if code, _, raw := c.get(path); code != http.StatusForbidden {
			t.Errorf("%s: %d %s", path, code, raw)
		}
	}
}

func TestTheTimingSourceKeepsToTheGroupsOfACredential(t *testing.T) {
	w := newJobWorld(t)
	other, pol := uuid.NewString(), uuid.NewString()
	w.insert("host_groups", body{"id": other, "name": "SecretGroup", "updated_at": time.Now().UTC()})
	w.insert("host_group_memberships", body{"id": uuid.NewString(), "host_id": w.host, "host_group_id": other})
	w.insert("policies", body{"id": pol, "name": "timed", "priority": -100, "settings": `{"version": 1, "schedule": {"patch_delay_type": "delayed", "delay_minutes": 5}}`})
	w.insert("policy_assignments", body{"id": uuid.NewString(), "policy_id": pol, "target_type": "group", "target_id": other})
	read := map[string][]string{"patching": {"get"}}
	c, all := w.credential("limited", w.staffID, read, w.alpha.groupID), w.credential("all", w.staffID, read)
	for _, path := range []string{"preview", "preflight"} {
		path = "/hosts/" + w.host + "/patching/" + path
		if code, _, raw := c.get(path); code != http.StatusOK || strings.Contains(raw, "Secret") || strings.Contains(raw, other) || !strings.Contains(raw, "timed") {
			t.Errorf("%s: %d %s", path, code, raw)
		}
		if _, _, raw := all.get(path); !strings.Contains(raw, other) {
			t.Errorf("%s without a limit: %s", path, raw)
		}
	}
}

// groupPolicy makes a host group whose policy has settings.
func (w *jobWorld) groupPolicy(name, settings string, priority int) string {
	w.t.Helper()
	group, pol := uuid.NewString(), uuid.NewString()
	w.insert("host_groups", body{"id": group, "name": name, "updated_at": time.Now().UTC()})
	w.insert("policies", body{"id": pol, "name": name, "priority": priority, "settings": settings})
	w.insert("policy_assignments", body{"id": uuid.NewString(), "policy_id": pol, "target_type": "group", "target_id": group})
	return group
}

func TestACredentialChangesPoliciesOfHostsOnlyWithinItsScopes(t *testing.T) {
	w := newJobWorld(t)
	strict, free := w.groupPolicy("strict", needsSecond, -50), w.groupPolicy("free", `{"version": 1}`, -40)
	schedule := `{"version": 1, "schedule": {"trigger": "recurring", "recurrence": "daily", "window_start": "02:00", "window_minutes": 120, "timezone": "UTC", "approval": "auto", "scope": "all"}, "reboot": {"reboot_policy": "%s"}}`
	patches, reboots := w.groupPolicy("patches", fmt.Sprintf(schedule, "never"), -60), w.groupPolicy("reboots", fmt.Sprintf(schedule, "always"), -70)
	every := func(more map[string][]string) map[string][]string {
		out := map[string][]string{"host": {"edit", "create"}, "host_group": {"manage"}}
		maps.Copy(out, more)
		return out
	}
	plain := w.credential("plain", w.staffID, every(nil))
	patch := w.credential("patch", w.staffID, every(map[string][]string{"patching": {"run"}}))
	all := w.credential("all", w.staffID, every(map[string][]string{"patching": {"run"}, "reboot": {"run"}}))
	limited := w.credential("limited", w.staffID, every(map[string][]string{"patching": {"run"}, "reboot": {"run"}}), strict, free)
	in := func(groups ...string) {
		t.Helper()
		w.exec(`DELETE FROM host_group_memberships WHERE host_id = $1`, w.host)
		for _, g := range groups {
			w.insert("host_group_memberships", body{"id": uuid.NewString(), "host_id": w.host, "host_group_id": g})
		}
	}
	edit := func(c *apiCredential, from []string, to []string, code int, says string) {
		t.Helper()
		in(from...)
		before := w.groupsOf(w.host)
		rec := c.do(http.MethodPatch, "/hosts/"+w.host, body{"host_group_ids": to})
		if rec.Code != code || !strings.Contains(rec.Body.String(), says) || (w.groupsOf(w.host) == before) != (code == http.StatusForbidden) {
			t.Errorf("from %v to %v: %d %s, want %d %s", from, to, rec.Code, rec.Body, code, says)
		}
	}
	const approvals = "approval_rules_permission_required"
	for _, c := range []*apiCredential{plain, patch, all} {
		edit(c, []string{strict}, []string{}, 403, approvals)
		edit(c, []string{strict}, []string{free}, 403, approvals)
		edit(c, []string{free}, []string{strict}, 200, "")
	}
	edit(limited, []string{strict}, []string{free}, 403, "An API key cannot remove the second approver")
	edit(plain, nil, []string{patches}, 403, "patching_permission_required")
	edit(patch, nil, []string{patches}, 200, "")
	edit(patch, nil, []string{reboots}, 403, "needs the scope reboot:run")
	w.insert("role_permissions", body{"id": uuid.NewString(), "role": "hostsonly", "updated_at": time.Now().UTC(), "can_view_hosts": true, "can_manage_hosts": true})
	weak := w.credential("weak", w.user("hostsonly", "hostsonly", ""), every(map[string][]string{"patching": {"run"}, "reboot": {"run"}}))
	edit(weak, nil, []string{patches}, 403, `\"Manage Patching\" permission`)
	edit(all, nil, []string{reboots}, 200, "")
	edit(plain, []string{patches}, []string{free}, 200, "")
	form := func(name, more string, priority int) string {
		return w.groupPolicy(name, `{"version": 1, "schedule": {"trigger": "recurring", "window_start": "02:00", "window_minutes": 120, "timezone": "UTC", "scope": "all", `+more+`}}`, priority)
	}
	first, auto := form("approve first", `"recurrence": "daily", "approval": "approve_first"`, -55), form("no approval", `"recurrence": "daily", "approval": "auto"`, -56)
	monthly, twin := form("monthly", `"recurrence": "monthly", "monthday": 1, "approval": "auto"`, -57), form("twin", `"recurrence": "daily", "approval": "auto"`, -58)
	for _, move := range [][2]string{{first, auto}, {monthly, auto}, {auto, monthly}} {
		edit(plain, move[:1], move[1:], 403, "needs the scope patching:run")
		edit(patch, move[:1], move[1:], 200, "")
	}
	edit(plain, []string{auto}, []string{twin}, 200, "")

	create := func(c *apiCredential, group string, code int) {
		t.Helper()
		before := w.count(`hosts`)
		if c.post("/hosts", body{"friendly_name": "made", "host_group_ids": []string{group}}, code); code == 403 && w.count(`hosts`) != before {
			t.Error("a refused create made a host")
		}
	}
	create(plain, patches, 403)
	create(plain, free, 201)
	create(patch, patches, 201)
	create(patch, reboots, 403)
	create(all, reboots, 201)

	in(strict)
	if rec := all.do(http.MethodDelete, "/host_groups/"+strict, nil); rec.Code != 403 || !strings.Contains(rec.Body.String(), approvals) || strings.Contains(rec.Body.String(), w.host) {
		t.Errorf("delete the strict group: %d %s", rec.Code, rec.Body)
	}
	w.policy(fmt.Sprintf(schedule, "always"))
	manual := w.groupPolicy("manual", `{"version": 1, "schedule": {"trigger": "manual"}}`, -80)
	in(manual)
	if rec := patch.do(http.MethodDelete, "/host_groups/"+manual, nil); rec.Code != 403 || !strings.Contains(rec.Body.String(), "reboot_permission_required") {
		t.Errorf("delete a group whose hosts then patch and reboot by themselves: %d %s", rec.Code, rec.Body)
	}
	w.policy(`{"version": 1}`)
	made := all.post("/host_groups", body{"name": "made"}, 201)["host_group"].(body)["id"]
	if rec := all.do(http.MethodPatch, fmt.Sprint("/host_groups/", made), body{"name": "renamed"}); rec.Code != 200 {
		t.Errorf("edit a group: %d %s", rec.Code, rec.Body)
	}
	if rec := all.do(http.MethodDelete, fmt.Sprint("/host_groups/", made), nil); rec.Code != 200 {
		t.Errorf("delete an empty group: %d %s", rec.Code, rec.Body)
	}

	in(strict)
	if rec := w.do(w.staff, http.MethodPut, "/api/v1/hosts/bulk/groups", `{"hostIds":["`+w.host+`"],"groupIds":["`+free+`"]}`); rec.Code != 200 {
		t.Errorf("by hand: %d %s", rec.Code, rec.Body)
	}
}

func TestWaitingJobsOfADisabledCredentialDoNotStart(t *testing.T) {
	w := newJobWorld(t)
	quiet := slog.New(slog.DiscardHandler)
	runs := queue.NewRunPatchHandler(w.reg, store.NewPatchRunsStore(w.d), nil, nil, quiet).WithDefaultDB(w.d)
	reboots := queue.NewRebootHostHandler(w.reg, w.d, nil, nil, nil, quiet)
	work := func(kind, id string) error {
		t.Helper()
		if kind == "run" {
			payload, _ := json.Marshal(queue.RunPatchPayload{HostID: w.host, ApiID: w.alpha.apis[0], PatchRunID: id, PatchType: "patch_all"})
			return runs.ProcessTask(t.Context(), asynq.NewTask(queue.TypeRunPatch, payload))
		}
		payload, _ := json.Marshal(queue.RebootHostPayload{HostID: w.host, ApiID: w.alpha.apis[0], RebootID: id})
		return reboots.ProcessTask(t.Context(), asynq.NewTask(queue.TypeRebootHost, payload))
	}
	table := map[string]string{"run": "patch_runs", "reboot": "host_reboots"}
	state := func(kind, id string) string {
		return w.text(`SELECT concat_ws(' ', status, error_message) FROM `+table[kind]+` WHERE id = $1`, id)
	}
	disable := `UPDATE auto_enrollment_tokens SET is_active = false WHERE id = $1`
	ownerID := w.user("owner", "jobowner", "")
	w.insert("role_permissions", body{"id": uuid.NewString(), "role": "jobowner", "updated_at": time.Now().UTC()})
	w.insert("role_permissions", body{"id": uuid.NewString(), "role": "patchonly", "updated_at": time.Now().UTC(), "can_manage_patching": true})
	w.insert("role_permissions", body{"id": uuid.NewString(), "role": "rebootonly", "updated_at": time.Now().UTC(), "can_reboot_hosts": true})
	client := uuid.NewString()
	w.insert("msp_clients", body{"id": client, "name": "client"})
	w.exec(`ALTER TABLE msp_client_users DISABLE TRIGGER USER`)
	ofOwner := func(sql string) string {
		return `WITH c AS (SELECT created_by_user_id AS id FROM auto_enrollment_tokens WHERE id = $1) ` + sql
	}
	for _, tc := range []struct{ name, change, run, reason string }{
		{"disabled", disable, "", "was disabled, so"},
		{"deleted", `DELETE FROM auto_enrollment_tokens WHERE id = $1`, "", "was deleted, so"},
		{"scheduled", disable, `UPDATE patch_runs SET status = 'scheduled', scheduled_at = NOW() WHERE id = $1`, "was disabled, so"},
		{"making a snapshot", disable, `UPDATE patch_runs SET status = 'running', phase = 'pre' WHERE id = $1`, "was disabled, so"},
		{"unchanged", "", "", ""},
		{"expired", `UPDATE auto_enrollment_tokens SET expires_at = (NOW() AT TIME ZONE 'UTC') - INTERVAL '1 minute' WHERE id = $1`, "", "has expired, so"},
		{"not expired yet", `UPDATE auto_enrollment_tokens SET expires_at = (NOW() AT TIME ZONE 'UTC') + INTERVAL '5 minutes' WHERE id = $1`, "", ""},
		{"owner disabled", ofOwner(`UPDATE users SET is_active = false FROM c WHERE users.id = c.id`), "", "has an owner whose account is disabled"},
		{"no owner", `UPDATE auto_enrollment_tokens SET created_by_user_id = NULL WHERE id = $1`, "", "has no owner any more"},
		{"owner demoted", ofOwner(`UPDATE users SET role = 'jobowner' FROM c WHERE users.id = c.id`), "", "has an owner whose role no longer has the permission "},
		{"owner is a client user", ofOwner(`INSERT INTO msp_client_users (user_id, client_id, role) SELECT c.id, '` + client + `', 'readonly' FROM c`), "", "has an owner who is a client user"},
		{"no scope", `UPDATE auto_enrollment_tokens SET scopes = '{"patching": ["get", "stop", "dry_run"], "reboot": ["get"]}' WHERE id = $1`, "", "no longer has the scope "},
		{"other groups", `UPDATE auto_enrollment_tokens SET allowed_host_group_ids = '{` + w.beta.groupID + `}' WHERE id = $1`, "", "is limited to host groups that this host is not in"},
		{"its groups", `UPDATE auto_enrollment_tokens SET allowed_host_group_ids = '{` + w.alpha.groupID + `}' WHERE id = $1`, "", ""},
		{"no reboot scope", `UPDATE auto_enrollment_tokens SET scopes = '{"patching": ["run"]}' WHERE id = $1`, `UPDATE patch_runs SET reboot_policy = 'always' WHERE id = $1`, "no longer has the scope reboot:run"},
		{"no reboot permission", ofOwner(`UPDATE users SET role = 'patchonly' FROM c WHERE users.id = c.id`), `UPDATE patch_runs SET reboot_policy = 'if_required' WHERE id = $1`, "has an owner whose role no longer has the permission Reboot Hosts"},
		{"a dry run without its scope", "", `UPDATE patch_runs SET dry_run = true, status = 'pending_validation' WHERE id = $1`, "no longer has the scope patching:dry_run"},
		{"approved", disable, `UPDATE patch_runs SET approved_by_user_id = '` + w.staffID + `' WHERE id = $1`, ""},
		{"by hand", disable, `UPDATE patch_runs SET api_credential_id = NULL WHERE id = $1`, ""},
	} {
		for _, kind := range []string{"run", "reboot"} {
			if kind == "reboot" && tc.run != "" {
				continue
			}
			w.endRuns()
			w.exec(`DELETE FROM host_reboots`)
			w.exec(`DELETE FROM msp_client_users WHERE user_id = $1`, ownerID)
			w.exec(`UPDATE users SET role = 'superadmin', is_active = true WHERE id = $1`, ownerID)
			w.redis.FlushAll()
			c := w.credential("closing", ownerID, map[string][]string{"patching": {"run"}, "reboot": {"run"}})
			var id string
			if kind == "run" {
				id = text(c.post("/hosts/"+w.host+"/patching/run", body{"updates": "all"}, 202)["run_id"])
			} else {
				id = text(c.post("/hosts/"+w.host+"/reboot", nil, 202)["reboot_id"])
			}
			if tc.run != "" {
				w.exec(tc.run, id)
			}
			if tc.change != "" {
				w.exec(tc.change, c.id)
			}
			err := work(kind, id)
			got, audited := state(kind, id), w.count(`audit_logs WHERE event = 'api_credential_job_cancelled' AND details::jsonb ->> 'credential_id' = $1 AND details::jsonb::text LIKE '%' || $2 || '%'`, c.id, id)
			if tc.reason != "" && (err != nil || !strings.HasPrefix(got, `cancelled The API key "closing" `+tc.reason) || audited != "1") {
				t.Errorf("%s %s: %s, %s audit entries, %v", tc.name, kind, got, audited, err)
			}
			if tc.reason == "" && (strings.Contains(got, "API key") || strings.HasPrefix(got, "cancelled") || audited != "0") {
				t.Errorf("%s %s: %s, %s audit entries, %v", tc.name, kind, got, audited, err)
			}
			if tc.name == "disabled" && kind == "run" {
				if raw := w.do(w.staff, http.MethodGet, "/api/v1/patching/runs/"+id, "").Body.String(); !strings.Contains(raw, "was disabled, so this run did not start") {
					t.Errorf("the run's page: %s", raw)
				}
			}
		}
	}

	w.endRuns()
	w.exec(`DELETE FROM host_reboots`)
	c := w.credential("after", w.staffID, map[string][]string{"patching": {"run"}, "reboot": {"run"}})
	run := text(c.post("/hosts/"+w.host+"/patching/run", body{"updates": "all", "reboot_policy": "always"}, 202)["run_id"])
	w.exec(`UPDATE patch_runs SET status = 'completed' WHERE id = $1`, run)
	after, err := store.NewHostRebootsStore(w.d).Create(t.Context(), store.NewHostReboot{HostID: w.host, Source: store.RebootSourcePatchRun, PatchRunID: &run})
	if err != nil {
		t.Fatal(err)
	}
	w.exec(disable, c.id)
	if _ = work("reboot", after.ID); strings.HasPrefix(state("reboot", after.ID), "cancelled") {
		t.Errorf("the reboot after a run: %s", state("reboot", after.ID))
	}

	w.endRuns()
	w.exec(`DELETE FROM host_reboots`)
	c = w.credential("outage", w.staffID, map[string][]string{"patching": {"run"}, "reboot": {"run"}})
	reboot := text(c.post("/hosts/"+w.alpha.hosts[1]+"/reboot", nil, 202)["reboot_id"])
	run = text(c.post("/hosts/"+w.host+"/patching/run", body{"updates": "all"}, 202)["run_id"])
	w.exec(`ALTER TABLE auto_enrollment_tokens RENAME TO tokens_away`)
	for kind, id := range map[string]string{"run": run, "reboot": reboot} {
		if err := work(kind, id); err == nil || state(kind, id) != "queued" {
			t.Errorf("%s without a lookup: %v, %s", kind, err, state(kind, id))
		}
	}
	w.exec(`ALTER TABLE tokens_away RENAME TO auto_enrollment_tokens`)
}

func TestAScriptCanFindWhatItStarted(t *testing.T) {
	w := newJobWorld(t)
	scopes := map[string][]string{"patching": {"run", "get"}}
	c, other := w.credential("mine", w.staffID, scopes), w.credential("other", w.staffID, scopes)
	batch := text(c.post("/patching/runs", body{"updates": "all", "host_ids": w.alpha.hosts}, 202)["batch_id"])
	other.post("/hosts/"+w.foreign+"/patching/run", body{"updates": "all"}, 202)
	for query, want := range map[string]float64{"": 3, "?batch_id=" + batch: 2, "?batch_id=" + uuid.NewString(): 0, "?started_by_this_credential=true": 2, "?started_by_this_credential=false": 1,
		"?started_by_this_credential=true&batch_id=" + batch: 2} {
		if code, out, raw := c.get("/patching/runs" + query); code != 200 || total(out) != want {
			t.Errorf("%s: %d %s, want %v", query, code, raw, want)
		}
	}
	if code, _, raw := c.get("/patching/runs?started_by_this_credential=yes"); code != http.StatusBadRequest {
		t.Errorf("yes: %d %s", code, raw)
	}
	for _, sort := range []string{"", "&sort_by=status", "&sort_by=status&sort_dir=asc", "&sort_by=started_at", "&sort_by=started_at&sort_dir=asc", "&sort_by=completed_at", "&sort_by=completed_at&sort_dir=asc", "&sort_dir=asc"} {
		if raw := w.do(w.staff, http.MethodGet, "/api/v1/patching/runs?limit=50"+sort, "").Body.String(); strings.Count(raw, `"api_credential_name":"mine"`) != 2 {
			t.Errorf("the list of runs%s: %s", sort, raw)
		}
	}
	for page, n := range map[string]int{"runs/active": 2, "dashboard": 4} {
		if raw := w.do(w.staff, http.MethodGet, "/api/v1/patching/"+page, "").Body.String(); strings.Count(raw, `"api_credential_name":"mine"`) != n {
			t.Errorf("%s: %s", page, raw)
		}
	}
	w.endRuns()
	w.exec(`CREATE FUNCTION refuse_run() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.host_id = '` + w.alpha.hosts[1] + `' THEN RAISE 'refused'; END IF; RETURN NEW; END $$`)
	w.exec(`CREATE TRIGGER refuse_run BEFORE INSERT ON patch_runs FOR EACH ROW EXECUTE FUNCTION refuse_run()`)
	c.post("/patching/runs", body{"updates": "all", "host_ids": w.alpha.hosts}, 202, `"skipped":[{"code":"server_error","error":"`)
}

func TestAGroupChangeThatAltersSettingsNamesTheCredential(t *testing.T) {
	w := newJobWorld(t)
	silent := w.groupPolicy("silent", `{"version":1,"reporting":{"host_down_alerts":false}}`, -50)
	c := w.credential("edit", w.staffID, map[string][]string{"host": {"edit"}})
	if rec := c.do(http.MethodPatch, "/hosts/"+w.host, body{"host_group_ids": []string{silent}}); rec.Code != http.StatusOK {
		t.Fatalf("edit: %d %s", rec.Code, rec.Body)
	}
	if n := w.count(`audit_logs WHERE event = 'host_settings_changed_by_groups' AND details::jsonb ->> 'credential_id' = $1 AND details::jsonb ->> 'credential_name' = 'edit'`, c.id); n != "1" {
		t.Errorf("%s audit entries name the credential", n)
	}
}
