package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

const snapshotSettings = `{"version":1,"actions":[{"phase":"pre","kind":"guest_snapshot"}]}`

// snapLab is an hvLab whose node allows snapshots and is connected.
type snapLab struct {
	*hvLab
	node, db01 hvHost
}

func newSnapLab(t *testing.T, d *database.DB) *snapLab {
	t.Helper()
	l := &snapLab{hvLab: newHVLab(t, d)}
	l.h.WithGuestJobs(store.NewGuestSnapshotsStore(&hostctx.DBResolver{}), nil)
	r := l.router.(chi.Router)
	r.Post("/hosts/guest-jobs/{jobId}/result", l.h.JobResult)
	r.Post("/hosts/{hostId}/hypervisor-link/verify", l.h.VerifyLink)
	r.Post("/hosts/{hostId}/hypervisor-link/confirm", l.h.ConfirmLink)
	r.Post("/hosts/{hostId}/guests/verify-all", l.h.VerifyAll)
	r.Get("/hosts/{hostId}/guest-snapshots", l.h.ListSnapshots)
	r.Delete("/guest-snapshots/{snapshotId}", l.h.DeleteSnapshot)
	l.node, l.db01 = l.host("pve1"), l.host("db-01")
	l.registry.Register(l.node.apiID, true, "", hypervisor.CapabilityGuestJobs)
	l.registry.Register(l.db01.apiID, true, "", hypervisor.CapabilityGuestProof)
	l.report(l.db01, hvUUID, hvMACVM)
	l.allowed()
	return l
}

func (l *snapLab) allowed() {
	l.t.Helper()
	if code, out := l.call(http.MethodPost, "/hosts/guests", hvFixture(l.t, "inventory_snapshots_allowed.json"), &l.node); code != http.StatusOK {
		l.t.Fatalf("inventory: %d %v", code, out)
	}
}

func (l *snapLab) exec(sql string, args ...any) {
	l.t.Helper()
	if _, err := l.d.Exec(context.Background(), sql, args...); err != nil {
		l.t.Fatalf("%s: %v", sql, err)
	}
}

func (l *snapLab) verified(h hvHost) {
	l.exec(`UPDATE host_hypervisor_links SET trust = 'verified', verified_by = 'proof', verified_at = NOW() WHERE host_id = $1`, h.id)
}

func (l *snapLab) reason(h hvHost) hypervisor.Reason {
	l.t.Helper()
	m, err := hypervisor.Readiness(context.Background(), l.d.Queries, scopedAgents{reg: l.registry}, l.now, []string{h.id})
	if err != nil {
		l.t.Fatal(err)
	}
	return m[h.id]
}

func TestReadinessReasons(t *testing.T) {
	l := newSnapLab(t, pgtest.OpenEmpty(t))
	ready := func(name string, want string, change, undo func()) {
		t.Helper()
		change()
		if got := l.reason(l.db01); got.Code != want {
			t.Errorf("%s: %q, want %q", name, got.Code, want)
		}
		undo()
	}
	none := func() {}
	ready("before verification", hypervisor.LinkNotVerified, none, func() { l.verified(l.db01) })
	ready("verified", "", none, none)
	sql := func(q string, args ...any) func() { return func() { l.exec(q, args...) } }
	guest := `UPDATE hypervisor_guests SET snapshot = jsonb_set(snapshot, '{storage,0,used_percent}', $1::jsonb) WHERE external_id = '104'`
	for _, tc := range []struct {
		want         string
		change, undo func()
	}{
		{hypervisor.LinkChanged, sql(`UPDATE host_hypervisor_links SET problem = 'changed'`), sql(`UPDATE host_hypervisor_links SET problem = NULL`)},
		{hypervisor.LinkChanged, sql(`UPDATE host_hypervisor_links SET pinned_uuid = 'x'`), sql(`UPDATE host_hypervisor_links SET pinned_uuid = $1`, hvUUID)},
		{hypervisor.GuestGone, sql(`UPDATE hypervisor_guests SET gone_at = NOW()`), sql(`UPDATE hypervisor_guests SET gone_at = NULL`)},
		{hypervisor.NodeOffline, func() { l.registry.Unregister(l.node.apiID) }, func() { l.registry.Register(l.node.apiID, true, "") }},
		{hypervisor.NodeAgentTooOld, none, func() { l.registry.Register(l.node.apiID, true, "", hypervisor.CapabilityGuestJobs) }},
		{hypervisor.InventoryStale, sql(`UPDATE hypervisors SET reported_at = reported_at - INTERVAL '2 hours'`), sql(`UPDATE hypervisors SET reported_at = reported_at + INTERVAL '2 hours'`)},
		{hypervisor.SnapshotsNotAllowed, sql(`UPDATE hypervisors SET snapshots_allowed = false`), sql(`UPDATE hypervisors SET snapshots_allowed = true`)},
		{hypervisor.SnapshotsNotSupported, sql(`UPDATE hypervisors SET capabilities = '{"snapshot":false}'`), sql(`UPDATE hypervisors SET capabilities = '{"snapshot":true,"delete":true}'`)},
		{hypervisor.HostAgentTooOld, func() { l.registry.Register(l.db01.apiID, true, "") }, func() { l.registry.Register(l.db01.apiID, true, "", hypervisor.CapabilityGuestProof) }},
		{hypervisor.StorageTooFull, sql(guest, "85"), sql(guest, "84.9")},
		{hypervisor.StorageUnsupported, sql(`UPDATE hypervisor_guests SET snapshot = snapshot || '{"supported":false,"reason":"storage_unsupported"}' WHERE external_id = '104'`),
			sql(`UPDATE hypervisor_guests SET snapshot = snapshot || '{"supported":true}' WHERE external_id = '104'`)},
		{hypervisor.LinkAmbiguous, sql(`UPDATE host_hypervisor_links SET guest_id = NULL, problem = 'ambiguous'`), none},
		{hypervisor.NotLinked, sql(`UPDATE host_hypervisor_links SET problem = NULL, pinned_cluster_key = NULL`), none},
	} {
		ready(tc.want, tc.want, tc.change, tc.undo)
	}
}

func TestVerifiedGuestRefusesEverythingElse(t *testing.T) {
	l := newSnapLab(t, pgtest.OpenEmpty(t))
	ctx, q := context.Background(), l.d.Queries
	refused := func(name string) {
		t.Helper()
		if _, err := hypervisor.VerifiedGuest(ctx, q, l.db01.id); !errors.Is(err, hypervisor.ErrNotVerified) {
			t.Errorf("%s: %v", name, err)
		}
	}
	refused("a link that is only shown")
	l.verified(l.db01)
	if g, err := hypervisor.VerifiedGuest(ctx, q, l.db01.id); err != nil || g.Identity().ExternalID != "104" || g.NodeID() != l.node.id {
		t.Fatalf("verified guest: %+v %v", g, err)
	}
	for name, c := range map[string][2]string{
		"problem":        {`UPDATE host_hypervisor_links SET problem = 'changed'`, `UPDATE host_hypervisor_links SET problem = NULL`},
		"other uuid":     {`UPDATE hypervisor_guests SET hardware_uuid = 'x' WHERE external_id = '104'`, `UPDATE hypervisor_guests SET hardware_uuid = '` + hvUUID + `' WHERE external_id = '104'`},
		"other uid":      {`UPDATE hypervisor_guests SET platform_uid = 'x' WHERE external_id = '104'`, `UPDATE hypervisor_guests SET platform_uid = 'k2v9x0q7m4c8b1z6t3ha' WHERE external_id = '104'`},
		"gone":           {`UPDATE hypervisor_guests SET gone_at = NOW()`, `UPDATE hypervisor_guests SET gone_at = NULL`},
		"unlinked":       {`UPDATE host_hypervisor_links SET unlinked = true`, `UPDATE host_hypervisor_links SET unlinked = false`},
		"not allowed":    {`UPDATE hypervisors SET snapshots_allowed = false`, `UPDATE hypervisors SET snapshots_allowed = true`},
		"no verified by": {`UPDATE host_hypervisor_links SET verified_by = NULL`, `UPDATE host_hypervisor_links SET verified_by = 'proof'`},
	} {
		l.exec(c[0])
		refused(name)
		l.exec(c[1])
	}
	if _, err := hypervisor.VerifiedGuest(ctx, q, l.db01.id); err != nil {
		t.Fatal(err)
	}
}

func (l *snapLab) result(node hvHost, jobID string, body map[string]any) (int, map[string]any) {
	b, _ := json.Marshal(body)
	return l.call(http.MethodPost, "/hosts/guest-jobs/"+jobID+"/result", b, &node)
}

func (l *snapLab) send(jobID, op string) string {
	l.t.Helper()
	if ok, err := store.NewGuestSnapshotsStore(l.d).Claim(context.Background(), jobID, op, l.now); err != nil || !ok {
		l.t.Fatalf("claim: %v %v", ok, err)
	}
	job, err := l.d.Queries.GetGuestJob(context.Background(), jobID)
	if err != nil {
		l.t.Fatal(err)
	}
	if strings.Contains(string(job.Request), *job.Proof) {
		l.t.Error("the node is sent the proof itself")
	}
	return *job.Proof
}

func TestVerifyAndConfirm(t *testing.T) {
	l := newSnapLab(t, pgtest.OpenEmpty(t))
	other := l.host("pve2")
	link := "/hosts/" + l.db01.id + "/hypervisor-link"
	if got := l.link(l.db01); got["can_verify"] != true || got["can_confirm"] != true || got["trust"] != "linked" {
		t.Fatalf("link = %v", got)
	}
	job := l.want(http.StatusAccepted, http.MethodPost, link+"/verify", "")["job_id"].(string)
	if again := l.want(http.StatusAccepted, http.MethodPost, link+"/verify", "")["job_id"]; again != job {
		t.Error("a second request started a second proof")
	}
	if code, _ := l.result(l.node, job, map[string]any{"status": "succeeded"}); code != http.StatusConflict {
		t.Errorf("a result before the job was sent: %d", code)
	}
	l.send(job, store.GuestJobReadProof)
	if code, out := l.result(other, job, map[string]any{"status": "started"}); code != http.StatusConflict || out["code"] != hypervisor.JobNotActive {
		t.Errorf("another node's answer: %d %v", code, out)
	}
	if code, _ := l.result(l.node, job, map[string]any{"status": "started"}); code != http.StatusOK {
		t.Errorf("started: %d", code)
	}
	if code, _ := l.result(l.node, job, map[string]any{"status": "succeeded", "result": map[string]any{"proof": "wrong"}}); code != http.StatusOK {
		t.Errorf("wrong proof: %d", code)
	}
	if got := l.link(l.db01); got["trust"] != "linked" || got["problem_code"] != hypervisor.ProofFailed {
		t.Errorf("after a wrong proof: %v", got)
	}
	l.now = l.now.Add(time.Second)
	job = l.want(http.StatusAccepted, http.MethodPost, link+"/verify", "")["job_id"].(string)
	proof := l.send(job, store.GuestJobReadProof)
	answer := map[string]any{"status": "succeeded", "result": map[string]any{"proof": proof}}
	if code, _ := l.result(l.node, job, answer); code != http.StatusOK {
		t.Errorf("proof: %d", code)
	}
	if got := l.link(l.db01); got["trust"] != "verified" || got["verified_by"] != "proof" || got["problem_code"] != nil {
		t.Errorf("after the proof: %v", got)
	}
	if code, _ := l.result(l.node, job, answer); code != http.StatusConflict {
		t.Errorf("the same proof again: %d", code)
	}
	var left int
	if err := l.d.RawQueryRow(context.Background(), `SELECT count(*) FROM guest_jobs WHERE proof IS NOT NULL`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d proofs kept (%v)", left, err)
	}

	l.exec(`UPDATE host_hypervisor_links SET trust = 'linked', verified_by = NULL`)
	guest := l.link(l.db01)["guest"].(map[string]any)["id"].(string)
	l.want(http.StatusBadRequest, http.MethodPost, link+"/confirm", `{"guest_id":"`+guest+`","external_id":"105"}`)
	if got := l.want(http.StatusOK, http.MethodPost, link+"/confirm", `{"guest_id":"`+guest+`","external_id":"104"}`); got["trust"] != "verified" || got["verified_by"] != "person" {
		t.Errorf("confirmed = %v", got)
	}
	plain := l.host("plain")
	free := l.want(http.StatusOK, http.MethodGet, "/hypervisor-guests?search=131", "")["guests"].([]any)[0].(map[string]any)["id"].(string)
	l.want(http.StatusOK, http.MethodPut, "/hosts/"+plain.id+"/hypervisor-link", `{"guest_id":"`+free+`"}`)
	if got := l.link(plain); got["can_confirm"] != false {
		t.Error("a link nothing agrees with can be confirmed")
	}
	l.want(http.StatusConflict, http.MethodPost, "/hosts/"+plain.id+"/hypervisor-link/confirm", `{"guest_id":"`+free+`","external_id":"131"}`)
	if n := l.audits(store.AuditHypervisorLinkVerified, l.db01.id); n != 2 {
		t.Errorf("%d verifications audited", n)
	}
}

func TestSnapshotEndpointsOtherContextIsNotFound(t *testing.T) {
	theirs, mine := newSnapLab(t, pgtest.OpenEmpty(t)), newSnapLab(t, pgtest.OpenEmpty(t))
	theirs.verified(theirs.db01)
	g, err := hypervisor.VerifiedGuest(context.Background(), theirs.d.Queries, theirs.db01.id)
	if err != nil {
		t.Fatal(err)
	}
	run := uuid.NewString()
	theirs.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, updated_at) VALUES ($1, $2, $1, 'patch_all', 'completed', NOW())`, run, theirs.db01.id)
	snap, job, ok, err := store.StartSnapshot(context.Background(), theirs.d.Queries, theirs.now, g, run, theirs.now.Add(time.Hour), time.Time{})
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	mine.want(http.StatusNotFound, http.MethodDelete, "/guest-snapshots/"+snap, "")
	mine.want(http.StatusNotFound, http.MethodGet, "/hosts/"+theirs.db01.id+"/guest-snapshots", "")
	for _, p := range []string{"/hypervisor-link/verify", "/hypervisor-link/confirm", "/guests/verify-all"} {
		mine.want(http.StatusNotFound, http.MethodPost, "/hosts/"+theirs.db01.id+p, `{"guest_id":"a","external_id":"b"}`)
	}
	if code, out := mine.result(mine.node, job, map[string]any{"status": "started"}); code != http.StatusConflict || out["code"] != hypervisor.JobNotActive {
		t.Errorf("a job of another context: %d %v", code, out)
	}

	theirs.want(http.StatusConflict, http.MethodDelete, "/guest-snapshots/"+snap, "")
	theirs.exec(`UPDATE guest_snapshots SET state = 'present', ref = name, taken_at = NOW()`)
	theirs.exec(`UPDATE guest_jobs SET status = 'succeeded'`)
	list := theirs.want(http.StatusOK, http.MethodGet, "/hosts/"+theirs.db01.id+"/guest-snapshots", "")
	matchesFixture(t, "guest_snapshots.json", list)
	matchesFixture(t, "guest_snapshot_delete_response.json", theirs.want(http.StatusAccepted, http.MethodDelete, "/guest-snapshots/"+snap, ""))
}

func TestSavingAPolicyWithHostsThatAreNotReady(t *testing.T) {
	f := newPoliciesFixture(t)
	f.h.WithReadiness(NewGuestReadiness(f.d, agentregistry.New()))
	f.host("h1")
	f.host("h2")
	p := f.create(`{"name":"Snap","settings":{"version":1}}`)
	for _, h := range []string{"h1", "h2"} {
		if rec := f.assign(p.ID, "host", h); rec.Code != http.StatusCreated {
			t.Fatalf("assign: %d %s", rec.Code, rec.Body)
		}
	}
	update := func(extra string) *httptest.ResponseRecorder {
		return f.do(f.h.Update, http.MethodPut, "/policies/"+p.ID, `{"name":"Snap","settings":`+snapshotSettings+extra+`}`, "policyId", p.ID)
	}
	decode := func(rec *httptest.ResponseRecorder) map[string]any {
		var m map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &m)
		return m
	}
	stored := func() string { return f.text(`SELECT settings::text FROM policies WHERE id = $1`, p.ID) }

	first := update("")
	body := decode(first)
	if first.Code != http.StatusConflict || body["code"] != hypervisor.HostsNotReady || body["total"] != 2.0 || body["error"] != "2 hosts are not ready for a snapshot before patching" {
		t.Fatalf("first save: %d %v", first.Code, body)
	}
	if strings.Contains(stored(), "guest_snapshot") {
		t.Fatal("a refused save was stored")
	}
	check := body["check"].(string)
	if rec := update(`,"acknowledge":"` + strings.Repeat("0", 64) + `"`); rec.Code != http.StatusConflict {
		t.Errorf("a wrong answer: %d", rec.Code)
	}
	f.host("h3")
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ($1, 'host', 'h3')`, p.ID)
	if rec := update(`,"acknowledge":"` + check + `"`); rec.Code != http.StatusConflict || decode(rec)["total"] != 3.0 {
		t.Errorf("an answer to an older list: %d %s", rec.Code, rec.Body)
	} else {
		check = decode(rec)["check"].(string)
	}
	if rec := update(`,"acknowledge":"` + check + `","without_snapshot":["h1"]`); rec.Code != http.StatusOK {
		t.Fatalf("answered: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(stored(), `"on_failure": "block"`) || !strings.Contains(stored(), `"keep_days": 3`) {
		t.Errorf("stored = %s", stored())
	}
	if ov := f.text(`SELECT settings::text FROM host_policy_overrides WHERE host_id = 'h1'`); !strings.Contains(ov, `"actions": []`) {
		t.Errorf("override = %s", ov)
	}
	if n := f.auditCount(store.AuditPolicySavedHostsNotReady); n != 1 {
		t.Errorf("%d saves audited", n)
	}
	eff, err := policy.NewResolver(store.NewPoliciesStore(f.d)).ForHost(f.ctx, "h1")
	if err != nil || len(eff.Actions) != 0 || eff.Sources["actions"].Kind != policy.SourceHost {
		t.Errorf("h1 effective actions = %v from %v (%v)", eff.Actions, eff.Sources["actions"], err)
	}
	if got := decode(f.do(f.h.Get, http.MethodGet, "/policies/"+p.ID, "", "policyId", p.ID)); got["not_ready_count"] != 2.0 {
		t.Errorf("not_ready_count = %v", got["not_ready_count"])
	}
	for name, tc := range map[string]struct {
		body  string
		total float64
	}{
		"as saved":      {`{"policy_id":"` + p.ID + `"}`, 2},
		"without it":    {`{"policy_id":"` + p.ID + `","actions":[]}`, 0},
		"continue":      {`{"policy_id":"` + p.ID + `","actions":[{"phase":"pre","kind":"guest_snapshot","on_failure":"continue"}]}`, 0},
		"hosts only":    {`{"host_ids":["h1","h2","nope"]}`, 1},
		"new policy":    {`{"host_ids":["h1","h2"],"actions":[{"phase":"pre","kind":"guest_snapshot"}]}`, 2},
		"none selected": {`{"host_ids":[]}`, 0},
	} {
		rec := f.do(f.h.Readiness, http.MethodPost, "/policies/readiness", tc.body)
		if got := decode(rec); rec.Code != http.StatusOK || got["total"] != tc.total {
			t.Errorf("readiness %s: %d %v, want %v", name, rec.Code, got, tc.total)
		}
	}
	if rec := f.do(f.h.Readiness, http.MethodPost, "/policies/readiness", `{"host_ids":["h1"],"actions":[{"phase":"post","kind":"x"}]}`); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid actions: %d", rec.Code)
	}

	f.host("h4")
	rec := f.assign(p.ID, "host", "h4")
	if rec.Code != http.StatusConflict || f.count(`SELECT count(*) FROM policy_assignments WHERE target_id = 'h4'`) != 0 {
		t.Errorf("assigning an unready host: %d", rec.Code)
	}
	put := f.do(f.h.PutOverride, http.MethodPut, "/hosts/h4/policy-override", `{"settings":`+snapshotSettings+`}`, "hostId", "h4")
	if put.Code != http.StatusConflict || f.count(`SELECT count(*) FROM host_policy_overrides WHERE host_id = 'h4'`) != 0 {
		t.Errorf("an override that needs a snapshot: %d", put.Code)
	}
}

func TestRunsFollowThePolicysSnapshotAction(t *testing.T) {
	f := newPostPatchFixture(t)
	f.h.WithReadiness(NewGuestReadiness(f.d, agentregistry.New())).WithPermissions(store.NewPermissionsStore(f.d))
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.d.Exec(f.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	trigger := func(hostID, extra string) (int, map[string]any) {
		ctx := context.WithValue(f.ctx, middleware.UserRoleKey, "superadmin")
		req := httptest.NewRequest(http.MethodPost, "/patching/trigger", strings.NewReader(`{"host_id":"`+hostID+`","patch_type":"patch_all"`+extra+`}`)).WithContext(ctx)
		rec := httptest.NewRecorder()
		f.h.Trigger(rec, req)
		var m map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &m)
		return rec.Code, m
	}
	override := func(hostID, onFailure string) {
		exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, $2::jsonb)`, hostID,
			`{"version":1,"actions":[{"phase":"pre","kind":"guest_snapshot","on_failure":"`+onFailure+`","keep_days":3}]}`)
	}
	plain, block, cont := insertBulkTestHost(t, f.d, "apt"), insertBulkTestHost(t, f.d, "apt"), insertBulkTestHost(t, f.d, "apt")
	override(block, "block")
	override(cont, "continue")
	actions := func(hostID string) string {
		t.Helper()
		var v string
		if err := f.d.RawQueryRow(f.ctx, `SELECT COALESCE(string_agg(COALESCE(actions::text, 'none'), ','), '-') FROM patch_runs WHERE host_id = $1`, hostID).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if code, m := trigger(plain, ""); code != http.StatusOK || actions(plain) != "none" || m["snapshot_warnings"] != nil {
		t.Errorf("a host without actions: %d %v %s", code, m, actions(plain))
	}
	if code, m := trigger(block, ""); code != http.StatusConflict || m["code"] != hypervisor.SnapshotNotReady || actions(block) != "-" {
		t.Errorf("block: %d %v %s", code, m, actions(block))
	} else if h := m["hosts"].([]any)[0].(map[string]any); h["reason"] != hypervisor.NotLinked {
		t.Errorf("reason = %v", h)
	}
	if code, m := trigger(cont, ""); code != http.StatusOK || !strings.Contains(actions(cont), "guest_snapshot") || m["snapshot_warnings"] == nil {
		t.Errorf("continue: %d %v %s", code, m, actions(cont))
	}
	var notReady *policysched.NotReadyError
	if _, err := f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: block, PolicyID: "p1", PolicyName: "Nightly", RebootPolicy: "never"}); !errors.As(err, &notReady) || notReady.Code != hypervisor.NotLinked || notReady.Waits {
		t.Errorf("a scheduled run: %v", err)
	}
	waiting := uuid.NewString()
	exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, created_at, updated_at) VALUES ($1, $2, $1, 'patch_all', 'pending_approval', NOW(), NOW())`, waiting, block)
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", waiting)
	rec := httptest.NewRecorder()
	f.h.ApproveRun(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{}")).WithContext(context.WithValue(f.ctx, chi.RouteCtxKey, rc)))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), hypervisor.SnapshotNotReady) {
		t.Errorf("approve: %d %s", rec.Code, rec.Body)
	}
	if got := actions(block); got != "none" {
		t.Errorf("runs of the blocked host: %s", got)
	}
}
