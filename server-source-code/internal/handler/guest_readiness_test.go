package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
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
	r := l.router.(chi.Router)
	r.Post("/hosts/guest-jobs/{jobId}/result", l.h.JobResult)
	r.Post("/hosts/{hostId}/hypervisor-link/verify", l.h.VerifyLink)
	r.Post("/hosts/{hostId}/hypervisor-link/confirm", l.h.ConfirmLink)
	r.Post("/hosts/{hostId}/guests/verify-all", l.h.VerifyAll)
	r.Get("/hosts/{hostId}/guest-snapshots", l.h.ListSnapshots)
	r.Delete("/guest-snapshots/{snapshotId}", l.h.DeleteSnapshot)
	r.Post("/guest-snapshots/{snapshotId}/confirm-thawed", l.h.ConfirmThawed)
	l.node, l.db01 = l.host("pve1"), l.host("db-01")
	l.registry.Register(l.node.apiID, true, "", hypervisor.CapabilityGuestJobs)
	l.registry.Register(l.db01.apiID, true, "", hypervisor.CapabilityGuestProof)
	l.report(l.db01, hvUUID, hvMACVM)
	l.allowed()
	return l
}

func (l *snapLab) allowed() {
	l.t.Helper()
	l.now = l.now.Add(hypervisor.MinInventoryGap)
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
		{hypervisor.LinkMismatch, sql(`UPDATE host_hypervisor_links SET problem = 'mismatch'`), sql(`UPDATE host_hypervisor_links SET problem = NULL`)},
		{hypervisor.LinkAmbiguous, sql(`UPDATE host_hypervisor_links SET trust = 'linked', verified_by = NULL, problem = 'ambiguous'`), sql(`UPDATE host_hypervisor_links SET trust = 'verified', verified_by = 'proof'`)},
		{"", sql(`UPDATE host_hypervisor_links SET problem = 'ambiguous'`), sql(`UPDATE host_hypervisor_links SET verified_by = 'person'`)},
		{hypervisor.LinkAmbiguous, func() {}, sql(`UPDATE host_hypervisor_links SET verified_by = 'proof', problem = NULL`)},
		{"", sql(`UPDATE hypervisor_guests SET platform_uid = NULL WHERE external_id = '104'`), sql(`UPDATE hypervisor_guests SET platform_uid = 'k2v9x0q7m4c8b1z6t3ha' WHERE external_id = '104'`)},
		{hypervisor.LinkChanged, sql(`UPDATE hypervisor_guests SET platform_uid = 'other' WHERE external_id = '104'`), sql(`UPDATE hypervisor_guests SET platform_uid = 'k2v9x0q7m4c8b1z6t3ha' WHERE external_id = '104'`)},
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
	if job, err := store.NewGuestSnapshotsStore(l.d).Claim(context.Background(), jobID, op, l.now); err != nil || job == nil {
		l.t.Fatalf("claim: %v %v", job, err)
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
	matchesFixture(t, "link_verifying.json", l.link(l.db01))
	if got := l.link(l.db01); got["verifying"] != true {
		t.Errorf("while the proof is under way: %v", got["verifying"])
	}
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
	for name, end := range map[string]func(job string) string{
		"no answer": func(string) string {
			l.now = l.now.Add(3 * time.Minute)
			if err := store.NewGuestSnapshotsStore(l.d).Expire(context.Background(), l.now); err != nil {
				t.Fatal(err)
			}
			return hypervisor.NodeNoAnswer
		},
		"gave up": func(job string) string {
			l.result(l.node, job, map[string]any{"status": "failed", "code": hypervisor.SnapshotTimeout})
			return hypervisor.NodeNoAnswer
		},
		"an error": func(job string) string {
			l.result(l.node, job, map[string]any{"status": "failed", "code": hypervisor.SnapshotFailed, "error": "could not record this job"})
			return hypervisor.CheckFailed
		},
	} {
		l.now = l.now.Add(time.Second)
		job = l.want(http.StatusAccepted, http.MethodPost, link+"/verify", "")["job_id"].(string)
		l.send(job, store.GuestJobReadProof)
		want := end(job)
		if got := l.link(l.db01); got["problem_code"] != want || got["verifying"] != false {
			t.Errorf("%s: %v", name, got)
		}
	}
	l.now = l.now.Add(time.Second)
	job = l.want(http.StatusAccepted, http.MethodPost, link+"/verify", "")["job_id"].(string)
	proof := l.send(job, store.GuestJobReadProof)
	answer := map[string]any{"status": "succeeded", "result": map[string]any{"proof": proof}}
	if code, _ := l.result(l.node, job, answer); code != http.StatusOK {
		t.Errorf("proof: %d", code)
	}
	if got := l.link(l.db01); got["trust"] != "verified" || got["verified_by"] != "proof" || got["problem_code"] != nil || got["verifying"] != false {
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

func TestConfirmNeedsTheOnlyMatch(t *testing.T) {
	l := newSnapLab(t, pgtest.OpenEmpty(t))
	link := "/hosts/" + l.db01.id + "/hypervisor-link"
	guest := l.link(l.db01)["guest"].(map[string]any)["id"].(string)
	confirm := func(status int, code string) {
		t.Helper()
		if out := l.want(status, http.MethodPost, link+"/confirm", `{"guest_id":"`+guest+`","external_id":"104"}`); code != "" && out["code"] != code {
			t.Errorf("confirm = %v, want %s", out, code)
		}
	}
	l.want(http.StatusOK, http.MethodPut, link, `{"guest_id":"`+guest+`"}`)
	fake := l.host("fake")
	list := func(uuid, mac string) {
		l.inventory(fake, func(inv map[string]any) {
			only("104")(inv)
			inv["cluster_key"], inv["node_name"] = "ca:fake", "fake"
			g := inv["guests"].([]any)[0].(map[string]any)
			g["external_id"], g["hardware_uuid"], g["platform_uid"], g["macs"] = "900", uuid, "other", []any{mac}
		})
	}
	for name, ids := range map[string][2]string{"same uuid": {hvUUID, "02:00:00:00:00:01"}, "same mac": {uuid.NewString(), hvMACVM}} {
		list(ids[0], ids[1])
		if got := l.link(l.db01); got["can_confirm"] != false || got["can_verify"] != true || got["trust"] != "linked" {
			t.Errorf("%s: link = %v", name, got)
		}
		confirm(http.StatusConflict, "confirm_ambiguous")
	}
	list(uuid.NewString(), "02:00:00:00:00:01")
	if got := l.link(l.db01); got["can_confirm"] != true {
		t.Errorf("with one match again: %v", got)
	}
	confirm(http.StatusOK, "")
}

func TestConfirmLooksBeyondTheFlag(t *testing.T) {
	const same = "confirm_ambiguous"
	for name, tc := range map[string]struct {
		rival func(l *snapLab)
		code  string
	}{
		"an exact copy on a node that was heard a moment ago": {func(l *snapLab) { l.inventory(l.host("pve2"), only("104")) }, same},
		"more guests than matching compares": {func(l *snapLab) {
			l.inventory(l.host("fake"), falseList(crowdOf(manyMoreThan, hvUUID, hvMACVM)...))
		}, same},
		"more guests than Confirm compares": {func(l *snapLab) {
			l.inventory(l.host("fake"), falseList(crowdOf(200, hvUUID, hvMACVM)...))
		}, same},
		"another host with the UUID":        {func(l *snapLab) { l.report(l.host("twin"), hvUUID, "02:00:00:00:00:01") }, "confirm_other_host"},
		"another host with the MAC address": {func(l *snapLab) { l.report(l.host("twin"), uuid.NewString(), hvMACVM) }, "confirm_other_host"},
	} {
		t.Run(name, func(t *testing.T) {
			l := newSnapLab(t, pgtest.OpenEmpty(t))
			link := "/hosts/" + l.db01.id + "/hypervisor-link"
			guest := l.link(l.db01)["guest"].(map[string]any)["id"].(string)
			body := `{"guest_id":"` + guest + `","external_id":"104"}`
			if got := l.link(l.db01); got["can_confirm"] != true {
				t.Fatalf("before: %v", got)
			}
			tc.rival(l)
			l.exec(`UPDATE host_hypervisor_links SET problem = NULL WHERE host_id = $1`, l.db01.id)
			if got := l.link(l.db01); got["can_confirm"] != false || got["can_verify"] != true {
				t.Errorf("link: %v", got)
			}
			if out := l.want(http.StatusConflict, http.MethodPost, link+"/confirm", body); out["code"] != tc.code {
				t.Errorf("confirm = %v, want %s", out, tc.code)
			}
		})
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
	snap, job, ok, err := store.StartSnapshot(context.Background(), theirs.d.Queries, theirs.now, g, run, theirs.now.Add(time.Hour), time.Time{}, nil)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	mine.want(http.StatusNotFound, http.MethodDelete, "/guest-snapshots/"+snap, "")
	mine.want(http.StatusNotFound, http.MethodPost, "/guest-snapshots/"+snap+"/confirm-thawed", "")
	mine.want(http.StatusNotFound, http.MethodGet, "/hosts/"+theirs.db01.id+"/guest-snapshots", "")
	for _, p := range []string{"/hypervisor-link/verify", "/hypervisor-link/confirm", "/guests/verify-all"} {
		mine.want(http.StatusNotFound, http.MethodPost, "/hosts/"+theirs.db01.id+p, `{"guest_id":"a","external_id":"b"}`)
	}
	if code, out := mine.result(mine.node, job, map[string]any{"status": "started"}); code != http.StatusConflict || out["code"] != hypervisor.JobNotActive {
		t.Errorf("a job of another context: %d %v", code, out)
	}

	theirs.want(http.StatusConflict, http.MethodDelete, "/guest-snapshots/"+snap, "")
	if out := theirs.want(http.StatusConflict, http.MethodPost, "/guest-snapshots/"+snap+"/confirm-thawed", ""); out["code"] != "thaw_not_confirmable" {
		t.Errorf("nothing to confirm: %v", out)
	}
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
	matchesFixture(t, "hosts_not_ready.json", body)
	outcome := func(m map[string]any) any { return m["hosts"].([]any)[0].(map[string]any)["outcome"] }
	if outcome(body) != hypervisor.OutcomeNotPatched {
		t.Errorf("outcome with block = %v", outcome(body))
	}
	check := body["check"].(string)
	cont := strings.Replace(snapshotSettings, `"guest_snapshot"`, `"guest_snapshot","on_failure":"continue"`, 1)
	rec := f.do(f.h.Update, http.MethodPut, "/policies/"+p.ID, `{"name":"Snap","settings":`+cont+`,"acknowledge":"`+check+`"}`, "policyId", p.ID)
	if m := decode(rec); rec.Code != http.StatusConflict || outcome(m) != hypervisor.OutcomeWithoutSnapshot || m["check"] == check {
		t.Errorf("switching to continue with the answer for block: %d %v", rec.Code, m)
	}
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
	put := func(name, settings string) (int, map[string]any) {
		rec := f.do(f.h.Update, http.MethodPut, "/policies/"+p.ID, `{"name":"`+name+`","settings":`+settings+`}`, "policyId", p.ID)
		return rec.Code, decode(rec)
	}
	if code, m := put("Renamed", snapshotSettings); code != http.StatusOK {
		t.Errorf("a rename asks again: %d %v", code, m)
	}
	if code, m := put("Renamed", strings.Replace(snapshotSettings, `"guest_snapshot"`, `"guest_snapshot","keep_days":7`, 1)); code != http.StatusOK {
		t.Errorf("a longer keep time asks again: %d %v", code, m)
	}
	if code, m := put("Renamed", cont); code != http.StatusConflict || m["total"] != 2.0 {
		t.Errorf("another failure rule: %d %v", code, m)
	}
	f.host("h5")
	f.host("h6")
	f.group("g", "h2", "h5", "h6")
	if rec := f.assign(p.ID, "group", "g"); rec.Code != http.StatusConflict || decode(rec)["total"] != 2.0 {
		t.Errorf("a group with one host the policy already covers: %d %s", rec.Code, rec.Body)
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
		"continue":      {`{"policy_id":"` + p.ID + `","actions":[{"phase":"pre","kind":"guest_snapshot","on_failure":"continue"}]}`, 2},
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
	rec = f.assign(p.ID, "host", "h4")
	if rec.Code != http.StatusConflict || f.count(`SELECT count(*) FROM policy_assignments WHERE target_id = 'h4'`) != 0 {
		t.Errorf("assigning an unready host: %d", rec.Code)
	}
	ov := f.do(f.h.PutOverride, http.MethodPut, "/hosts/h4/policy-override", `{"settings":`+snapshotSettings+`}`, "hostId", "h4")
	if ov.Code != http.StatusConflict || f.count(`SELECT count(*) FROM host_policy_overrides WHERE host_id = 'h4'`) != 0 {
		t.Errorf("an override that needs a snapshot: %d", ov.Code)
	}
}

func TestProofSettlesAClaimedLink(t *testing.T) {
	l := newSnapLab(t, pgtest.OpenEmpty(t))
	link := "/hosts/" + l.db01.id + "/hypervisor-link"
	fake := l.host("pve9")
	claim := func() {
		l.inventory(fake, func(inv map[string]any) {
			only("104")(inv)
			g := inv["guests"].([]any)[0].(map[string]any)
			inv["cluster_key"], g["external_id"], g["platform_uid"] = "ca:fake", "900", "fake"
		})
	}
	claim()
	if got := l.link(l.db01); got["trust"] != "linked" || got["problem"] != "ambiguous" || got["can_verify"] != true || got["can_confirm"] != false {
		t.Fatalf("claimed: %v", got)
	}
	job := l.want(http.StatusAccepted, http.MethodPost, "/hosts/"+l.node.id+"/guests/verify-all", "")
	if job["queued"] != 1.0 {
		t.Errorf("verify all: %v", job)
	}
	id := l.want(http.StatusAccepted, http.MethodPost, link+"/verify", "")["job_id"].(string)
	proof := l.send(id, store.GuestJobReadProof)
	l.exec(`UPDATE hypervisor_guests SET platform_uid = NULL WHERE external_id = '104'`)
	if code, out := l.result(l.node, id, map[string]any{"status": "succeeded", "result": map[string]any{"proof": proof}}); code != http.StatusOK {
		t.Fatalf("proof: %d %v", code, out)
	}
	proven := func(when string) {
		t.Helper()
		if got := l.link(l.db01); got["trust"] != "verified" || got["problem"] != "ambiguous" || got["guest"].(map[string]any)["external_id"] != "104" {
			t.Errorf("%s: %v", when, got)
		}
	}
	proven("after the proof")
	claim()
	proven("after the claim came again")
	var uid string
	if err := l.d.RawQueryRow(context.Background(), `SELECT pinned_uid FROM host_hypervisor_links WHERE host_id = $1`, l.db01.id).Scan(&uid); err != nil || uid != "k2v9x0q7m4c8b1z6t3ha" {
		t.Errorf("pinned uid = %q (%v)", uid, err)
	}
	if n := l.audits(store.AuditHypervisorLinkProblem, l.db01.id); n != 1 {
		t.Errorf("%d problems audited", n)
	}
	id = l.want(http.StatusAccepted, http.MethodPost, link+"/verify", "")["job_id"].(string)
	l.send(id, store.GuestJobReadProof)
	l.result(l.node, id, map[string]any{"status": "failed", "code": hypervisor.ProofFailed, "error": "no"})
	if got := l.link(l.db01); got["trust"] != "linked" || got["problem"] != "ambiguous" {
		t.Errorf("after a failed proof beside a claim: %v", got)
	}
}

func TestClosingTheSnapshotOfADestroyedGuest(t *testing.T) {
	type lab struct {
		*snapLab
		other      hvHost
		snap, link string
	}
	start := func(t *testing.T, code string) *lab {
		l := &lab{snapLab: newSnapLab(t, pgtest.OpenEmpty(t))}
		l.verified(l.db01)
		l.link = "/hosts/" + l.db01.id + "/hypervisor-link"
		g, err := hypervisor.VerifiedGuest(context.Background(), l.d.Queries, l.db01.id)
		if err != nil {
			t.Fatal(err)
		}
		run := uuid.NewString()
		l.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, updated_at) VALUES ($1, $2, $1, 'patch_all', 'completed', NOW())`, run, l.db01.id)
		snap, _, ok, err := store.StartSnapshot(context.Background(), l.d.Queries, l.now, g, run, l.now, time.Time{}, nil)
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		l.snap = snap
		l.exec(`UPDATE guest_jobs SET status = 'failed'`)
		l.exec(`UPDATE guest_snapshots SET state = 'present', ref = name, taken_at = NOW(), last_code = $1`, code)
		l.other = l.host("pve2")
		return l
	}
	list := func(l *lab, node hvHost, name string, guests func(map[string]any)) {
		l.inventory(node, func(inv map[string]any) {
			guests(inv)
			inv["node_name"], inv["snapshots"] = name, map[string]any{"allowed": true, "max_used_percent": 85}
		})
	}
	remove := func(l *lab, status int, code string, says ...string) map[string]any {
		t.Helper()
		out := l.want(status, http.MethodDelete, "/guest-snapshots/"+l.snap, "")
		if code != "" && out["code"] != code {
			t.Errorf("code = %v, want %s", out["code"], code)
		}
		for _, s := range says {
			if !strings.Contains(fmt.Sprint(out["error"]), s) {
				t.Errorf("%v does not say %q", out["error"], s)
			}
		}
		return out
	}
	state := func(l *lab) (s string) {
		if err := l.d.RawQueryRow(context.Background(), `SELECT state FROM guest_snapshots`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	t.Run("really gone", func(t *testing.T) {
		l := start(t, hypervisor.GuestNotHere)
		list(l, l.node, "pve1", only())
		list(l, l.other, "pve2", only())
		if out := remove(l, http.StatusOK, ""); out["state"] != "missing" || state(l) != "missing" {
			t.Errorf("%v, stored %s", out, state(l))
		}
		if o, err := store.NewGuestSnapshotsStore(l.d).OverdueSnapshots(context.Background(), l.now.Add(48*time.Hour)); err != nil || len(o) != 0 {
			t.Errorf("%d still overdue (%v)", len(o), err)
		}
		var who string
		if err := l.d.RawQueryRow(context.Background(), `SELECT concat_ws(' ', details::jsonb->>'host_name', details::jsonb->>'node_name', details::jsonb->>'external_id', details::jsonb->>'link_trust_dropped') FROM audit_logs WHERE event = $1`,
			store.AuditGuestSnapshotClosed).Scan(&who); err != nil || who != "db-01 pve1 104 true" {
			t.Errorf("audit = %q (%v)", who, err)
		}
		list(l, l.node, "pve1", only("104"))
		if got := l.want(http.StatusOK, http.MethodGet, l.link, ""); got["state"] != "linked" || got["trust"] != "linked" {
			t.Errorf("a guest that comes back: %v", got)
		}
		if why := l.reason(l.db01); why.Code != hypervisor.LinkNotVerified {
			t.Errorf("a guest that comes back is %q", why.Code)
		}
	})
	t.Run("on another node", func(t *testing.T) {
		l := start(t, hypervisor.GuestNotHere)
		l.exec(`UPDATE host_hypervisor_links SET verified_by = 'person'`)
		list(l, l.node, "pve1", only())
		list(l, l.other, "pve2", only("104"))
		remove(l, http.StatusConflict, hypervisor.GuestElsewhere, "VMID 104 is on pve2.")
		l.role = "user"
		l.exec(`UPDATE role_permissions SET can_view_hosts = false, can_manage_patching = true WHERE role = 'user'`)
		if out := remove(l, http.StatusConflict, hypervisor.GuestElsewhere, "on another node"); strings.Contains(fmt.Sprint(out), "pve2") {
			t.Errorf("names a node: %v", out)
		}
		if state(l) != "present" {
			t.Errorf("snapshot is %s", state(l))
		}
	})
	t.Run("a node is silent", func(t *testing.T) {
		l := start(t, hypervisor.GuestNotHere)
		list(l, l.other, "pve2", only())
		since := l.now
		l.now = l.now.Add(2 * time.Hour)
		list(l, l.node, "pve1", only())
		remove(l, http.StatusConflict, hypervisor.ClusterSilent, "pve2 has not sent its guest list since "+since.UTC().Format("2 Jan 2006, 15:04 UTC"))
		l.role = "user"
		l.exec(`UPDATE role_permissions SET can_view_hosts = false, can_manage_patching = true WHERE role = 'user'`)
		if out := remove(l, http.StatusConflict, hypervisor.ClusterSilent, "A node of the cluster has not sent"); strings.Contains(fmt.Sprint(out), "pve2") {
			t.Errorf("names a node: %v", out)
		}
		l.role = "admin"
		list(l, l.other, "pve2", func(inv map[string]any) { inv["inventory_allowed"], inv["guests"] = false, []any{} })
		remove(l, http.StatusConflict, hypervisor.ClusterSilent, "pve2 does not send its guest list")
		list(l, l.other, "pve2", only())
		for left, says := range map[int]string{1: "pve2 has 1 guest that PatchMon does not store, and it may be VMID 104.", 12: "pve2 has 12 guests that PatchMon does not store, and one of them may be VMID 104."} {
			l.exec(`UPDATE hypervisors SET left_out = $1 WHERE host_id = $2`, left, l.other.id)
			remove(l, http.StatusConflict, hypervisor.ClusterSilent, says)
		}
		l.exec(`UPDATE hypervisors SET left_out = 0`)
		remove(l, http.StatusOK, "")
	})
	t.Run("its host was removed from PatchMon", func(t *testing.T) {
		l := start(t, hypervisor.SnapshotFailed)
		l.exec(`UPDATE guest_snapshots SET stuck_code = 'task_hanging', stuck_answers = 2, stuck_at = $1`, l.now)
		onNode := func() []any {
			return l.want(http.StatusOK, http.MethodGet, "/hosts/"+l.node.id+"/guest-snapshots", "")["snapshots"].([]any)
		}
		if got := onNode(); len(got) != 0 {
			t.Errorf("the node lists %v of a host that has its own page", got)
		}
		l.exec(`DELETE FROM hosts WHERE id = $1`, l.db01.id)
		matchesFixture(t, "guest_snapshots_of_a_deleted_host.json", l.want(http.StatusOK, http.MethodGet, "/hosts/"+l.node.id+"/guest-snapshots", ""))
		got := onNode()
		if len(got) != 1 {
			t.Fatalf("the node lists %v", got)
		}
		s := got[0].(map[string]any)
		if s["id"] != l.snap || s["host_id"] != nil || s["host_name"] != "db-01" || s["stuck_code"] != "task_hanging" || s["stuck_at"] == nil {
			t.Errorf("snapshot = %v", s)
		}
		l.exec(`UPDATE guest_snapshots SET stuck_code = NULL, stuck_answers = 0, stuck_at = NULL`)
		if out := remove(l, http.StatusAccepted, ""); out["state"] != "deleting" {
			t.Errorf("%v", out)
		}
	})
	t.Run("the ID is used again", func(t *testing.T) {
		l := start(t, hypervisor.IdentityChanged)
		reused := func(id any, uid string) func(map[string]any) {
			return func(inv map[string]any) {
				only("104")(inv)
				g := inv["guests"].([]any)[0].(map[string]any)
				g["hardware_uuid"], g["platform_uid"], g["macs"] = id, uid, []any{"02:00:00:00:00:77"}
			}
		}
		list(l, l.node, "pve1", func(inv map[string]any) {
			reused(nil, "")(inv)
			inv["guests"].([]any)[0].(map[string]any)["platform_uid"] = nil
		})
		remove(l, http.StatusConflict, hypervisor.GuestElsewhere)
		list(l, l.node, "pve1", reused(uuid.NewString(), "another"))
		remove(l, http.StatusOK, "")
	})
	t.Run("back on its node", func(t *testing.T) {
		l := start(t, hypervisor.GuestNotHere)
		if out := remove(l, http.StatusAccepted, ""); out["state"] != "deleting" || state(l) != "deleting" {
			t.Errorf("%v, stored %s", out, state(l))
		}
	})
	for _, stored := range []string{"creating", "present", "deleting"} {
		t.Run("node removed from PatchMon while it was "+stored, func(t *testing.T) {
			l := start(t, hypervisor.SnapshotFailed)
			l.exec(`UPDATE guest_snapshots SET state = $1`, stored)
			l.exec(`UPDATE hypervisors SET clustered = true WHERE host_id = $1`, l.node.id)
			if got := l.want(http.StatusOK, http.MethodGet, "/hosts/"+l.db01.id+"/guest-snapshots", "")["snapshots"].([]any)[0].(map[string]any); got["clustered"] != true {
				t.Errorf("clustered = %v", got["clustered"])
			}
			l.exec(`DELETE FROM hosts WHERE id = $1`, l.node.id)
			l.exec(`UPDATE patch_runs SET status = 'running', phase = 'pre'`)
			l.exec(`INSERT INTO patch_run_steps (id, patch_run_id, ordinal, kind, snapshot_id) SELECT 's', id, 9, 'guest_snapshot', $1 FROM patch_runs`, l.snap)
			remove(l, http.StatusConflict, "snapshot_in_use")
			l.exec(`UPDATE patch_runs SET status = 'failed'`)
			if out := remove(l, http.StatusOK, ""); out["state"] != "missing" || state(l) != "missing" {
				t.Errorf("%v, stored %s", out, state(l))
			}
			var n int
			if err := l.d.RawQueryRow(context.Background(), `SELECT count(*) FROM audit_logs WHERE event = $1 AND details::jsonb->>'node_name' = 'pve1'`, store.AuditGuestSnapshotClosed).Scan(&n); err != nil || n != 1 {
				t.Errorf("%d entries (%v)", n, err)
			}
			if got := l.want(http.StatusOK, http.MethodGet, "/hosts/"+l.db01.id+"/guest-snapshots", "")["snapshots"].([]any)[0].(map[string]any); got["clustered"] != nil || got["node_host_id"] != nil {
				t.Errorf("after closing: %v", got)
			}
			remove(l, http.StatusConflict, "snapshot_in_use")
		})
	}
	t.Run("another answer", func(t *testing.T) {
		l := start(t, hypervisor.NotOurSnapshot)
		list(l, l.node, "pve1", only())
		if out := remove(l, http.StatusAccepted, ""); out["state"] != "deleting" {
			t.Errorf("%v", out)
		}
	})
}

func TestEffectivePolicyActionsAreAlwaysAList(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("plain")
	f.host("covered")
	f.host("off")
	p := f.create(`{"name":"Snap","settings":` + snapshotSettings + `}`)
	for _, h := range []string{"covered", "off"} {
		if rec := f.assign(p.ID, "host", h); rec.Code != http.StatusCreated {
			t.Fatalf("assign: %d %s", rec.Code, rec.Body)
		}
	}
	if rec := f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"actions":[]}}`, "hostId", "off"); rec.Code != http.StatusOK {
		t.Fatalf("override: %d %s", rec.Code, rec.Body)
	}
	for host, want := range map[string]string{"plain": `"actions":[]`, "off": `"actions":[]`,
		"covered": `"actions":[{"phase":"pre","kind":"guest_snapshot","on_failure":"block","keep_days":3}]`} {
		if rec := f.do(f.h.EffectivePolicy, http.MethodGet, "/", "", "hostId", host); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: %d %s, want %s", host, rec.Code, rec.Body, want)
		}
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
	} else {
		matchesFixture(t, "snapshot_not_ready.json", m)
		if h := m["hosts"].([]any)[0].(map[string]any); h["reason"] != hypervisor.NotLinked || h["outcome"] != hypervisor.OutcomeNotPatched {
			t.Errorf("reason = %v", h)
		}
	}
	if code, m := trigger(cont, ""); code != http.StatusOK || !strings.Contains(actions(cont), "guest_snapshot") || m["snapshot_warnings"] == nil {
		t.Errorf("continue: %d %v %s", code, m, actions(cont))
	} else {
		matchesFixture(t, "snapshot_warnings.json", map[string]any{"snapshot_warnings": m["snapshot_warnings"]})
	}
	scheduled := insertBulkTestHost(t, f.d, "apt")
	override(scheduled, "continue")
	if _, err := f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: scheduled, PolicyID: "p1", PolicyName: "Nightly", RebootPolicy: "never"}); err != nil || !strings.Contains(actions(scheduled), "guest_snapshot") {
		t.Errorf("a scheduled run with continue: %v %s", err, actions(scheduled))
	}
	bulk := httptest.NewRequest(http.MethodPost, "/patching/trigger/bulk", strings.NewReader(`{"host_ids":["`+block+`"],"patch_type":"patch_all"}`)).WithContext(context.WithValue(f.ctx, middleware.UserRoleKey, "superadmin"))
	bulkRec := httptest.NewRecorder()
	f.h.TriggerBulk(bulkRec, bulk)
	var skipped map[string]any
	_ = json.Unmarshal(bulkRec.Body.Bytes(), &skipped)
	matchesFixture(t, "bulk_skipped.json", map[string]any{"skipped": skipped["skipped"]})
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

func TestNotReadyWithoutHostPermissionNamesNothing(t *testing.T) {
	r := hypervisor.Reason{Code: hypervisor.SnapshotsNotAllowed, HostID: "h", HostName: "db-01", NodeID: "n", NodeName: "pve1", IDLabel: "VMID", ExternalID: "104", Outcome: hypervisor.OutcomeNotPatched}
	b, _ := json.Marshal(notReadyJSON([]hypervisor.Reason{r}, false))
	if strings.Contains(string(b), "db-01") || strings.Contains(string(b), "pve1") {
		t.Errorf("named without can_view_hosts: %s", b)
	}
	var got any
	_ = json.Unmarshal(b, &got)
	var want any
	_ = json.Unmarshal(hvFixture(t, "not_ready_without_names.json"), &want)
	sameShape(t, "not_ready_without_names", want, got)
	for _, code := range []string{hypervisor.NotLinked, hypervisor.GuestGone, hypervisor.NodeOffline, hypervisor.InventoryStale, hypervisor.StorageTooFull, hypervisor.GuestLocked, hypervisor.ProofFailed,
		hypervisor.ProviderBusy, hypervisor.SnapshotFailed, hypervisor.GuestOffline, hypervisor.LinkChanged, hypervisor.StorageUnsupported, hypervisor.NotOurSnapshot} {
		r.Code, r.UsedPercent, r.MaxPercent = code, 91, 85
		if m := r.Message(false); strings.Contains(m, "db-01") || strings.Contains(m, "pve1") || m[0] < 'A' || m[0] > 'Z' {
			t.Errorf("%s: %q", code, m)
		}
	}
}

func TestNotReadyFixturesMatchTheServer(t *testing.T) {
	type list struct {
		Check string         `json:"check"`
		Total int            `json:"total"`
		Hosts []notReadyHost `json:"hosts"`
	}
	read := func(name string, v any) {
		t.Helper()
		d := json.NewDecoder(bytes.NewReader(hvFixture(t, name)))
		d.DisallowUnknownFields()
		if err := d.Decode(v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	reasons := func(hosts []notReadyHost) []hypervisor.Reason {
		out := make([]hypervisor.Reason, len(hosts))
		for i, h := range hosts {
			out[i] = hypervisor.Reason{HostID: h.HostID, Code: h.Reason, Outcome: h.Outcome}
		}
		return out
	}
	checks := map[string]bool{}
	for name, outcome := range map[string]string{"hosts_not_ready.json": hypervisor.OutcomeNotPatched, "hosts_not_ready_continue.json": hypervisor.OutcomeWithoutSnapshot} {
		var l struct {
			list
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		read(name, &l)
		if l.Code != hypervisor.HostsNotReady || l.Total != len(l.Hosts) || l.Error != notReadySentence(l.Total) || l.Check != notReadyCheck(reasons(l.Hosts)) {
			t.Errorf("%s does not match what the server sends", name)
		}
		for _, h := range l.Hosts {
			if h.Outcome != outcome {
				t.Errorf("%s: outcome %q", name, h.Outcome)
			}
		}
		checks[l.Check] = true
	}
	if len(checks) != 2 {
		t.Error("block and continue have the same check")
	}
	var ready list
	read("readiness.json", &ready)
	if ready.Check != notReadyCheck(reasons(ready.Hosts)) {
		t.Error("readiness.json has another check")
	}
	var warnings struct {
		Items []notReadyHost `json:"snapshot_warnings"`
	}
	read("snapshot_warnings.json", &warnings)
	if len(warnings.Items) != 1 || warnings.Items[0].Outcome != hypervisor.OutcomeWithoutSnapshot {
		t.Errorf("snapshot_warnings.json = %+v", warnings.Items)
	}
	var all []notReadyHost
	read("not_ready_reasons.json", &all)
	if len(all) != 18 {
		t.Errorf("%d reasons in the fixture", len(all))
	}
	for _, h := range all {
		r := hypervisor.Reason{Code: h.Reason, HostID: h.HostID, HostName: h.HostName, Outcome: h.Outcome}
		for dst, v := range map[*string]*string{&r.NodeName: h.Params.Node, &r.ExternalID: h.Params.ID, &r.IDLabel: h.Params.Label} {
			if v != nil {
				*dst = *v
			}
		}
		if h.Params.N != nil && h.Params.M != nil {
			r.UsedPercent, r.MaxPercent = *h.Params.N, *h.Params.M
		}
		if h.Fix != nil {
			r.NodeID = h.Fix.HostID
		}
		got, _ := json.Marshal(notReadyJSON([]hypervisor.Reason{r}, true)[0])
		want, _ := json.Marshal(h)
		if string(got) != string(want) {
			t.Errorf("%s:\n got %s\nwant %s", h.Reason, got, want)
		}
	}
}

func TestVerifySaysWhyBeforeAJobIsMade(t *testing.T) {
	l := newSnapLab(t, pgtest.OpenEmpty(t))
	link, all := "/hosts/"+l.db01.id+"/hypervisor-link/verify", "/hosts/"+l.node.id+"/guests/verify-all"
	jobs := func() int {
		t.Helper()
		var n int
		if err := l.d.RawQueryRow(context.Background(), `SELECT count(*) FROM guest_jobs`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	node := func(caps ...string) func() { return func() { l.registry.Register(l.node.apiID, true, "", caps...) } }
	guest := func(caps ...string) func() { return func() { l.registry.Register(l.db01.apiID, true, "", caps...) } }
	for _, tc := range []struct {
		code, says   string
		change, undo func()
		wholeNode    bool
	}{
		{hypervisor.NodeOffline, "The agent on pve1 is offline.", func() { l.registry.Unregister(l.node.apiID) }, node(hypervisor.CapabilityGuestJobs), true},
		{hypervisor.NodeAgentTooOld, "The agent on pve1 is too old to take snapshots.", node(), node(hypervisor.CapabilityGuestJobs), true},
		{hypervisor.GuestOffline, "The agent on db-01 is offline.", func() { l.registry.Unregister(l.db01.apiID) }, guest(hypervisor.CapabilityGuestProof), false},
		{hypervisor.HostAgentTooOld, "The agent on db-01 is too old to prove the link.", guest(), guest(hypervisor.CapabilityGuestProof), false},
	} {
		tc.change()
		out := l.want(http.StatusConflict, http.MethodPost, link, "")
		if out["code"] != tc.code || out["error"] != tc.says || out["params"].(map[string]any)["node"] != "pve1" {
			t.Errorf("%s: %v", tc.code, out)
		}
		if tc.wholeNode {
			if out := l.want(http.StatusConflict, http.MethodPost, all, ""); out["code"] != tc.code {
				t.Errorf("verify all, %s: %v", tc.code, out)
			}
		} else {
			out := l.want(http.StatusAccepted, http.MethodPost, all, "")
			left := out["not_ready"].([]any)
			if out["queued"] != 0.0 || len(left) != 1 || left[0].(map[string]any)["reason"] != tc.code || left[0].(map[string]any)["host_name"] != "db-01" {
				t.Errorf("verify all, %s: %v", tc.code, out)
			}
		}
		if n := jobs(); n != 0 {
			t.Fatalf("%s: %d jobs were made", tc.code, n)
		}
		tc.undo()
	}
	if got := l.link(l.db01); got["verifying"] != false || got["problem_code"] != nil {
		t.Errorf("the link after the refusals: %v", got)
	}
	if out := l.want(http.StatusAccepted, http.MethodPost, link, ""); out["job_id"] == "" || jobs() != 1 {
		t.Errorf("once both agents are there: %v", out)
	}
}

func TestVerifyIsRefusedForAnAgentInAnotherContext(t *testing.T) {
	l := newSnapLab(t, pgtest.OpenEmpty(t))
	l.registry.Register(l.node.apiID, true, "other.example.com", hypervisor.CapabilityGuestJobs)
	if out := l.want(http.StatusConflict, http.MethodPost, "/hosts/"+l.db01.id+"/hypervisor-link/verify", ""); out["code"] != hypervisor.NodeOffline {
		t.Errorf("%v", out)
	}
}

// notReadyCheck is the check of a whole list, worked out in one piece.
func notReadyCheck(reasons []hypervisor.Reason) string {
	pairs := make([]string, len(reasons))
	for i, r := range reasons {
		pairs[i] = r.HostID + ":" + r.Code + ":" + r.Outcome
	}
	slices.Sort(pairs)
	sum := sha256.Sum256([]byte(strings.Join(pairs, "\n")))
	return hex.EncodeToString(sum[:])
}

func swapReadLanes(t *testing.T, wait time.Duration) (full func() (release func())) {
	t.Helper()
	oldLarge, oldUsual := readLane, usualReadLane
	readLane, usualReadLane = newBodyBudget(32*mib), newBodyBudget(32*mib)
	readLane.wait, usualReadLane.wait = wait, wait
	t.Cleanup(func() {
		if n := used(readLane) + used(usualReadLane); n != 0 {
			t.Errorf("%d bytes of places were not given back", n)
		}
		readLane, usualReadLane = oldLarge, oldUsual
	})
	return func() func() {
		release, err := usualReadLane.acquire(context.Background(), "", 32*mib)
		if err != nil {
			t.Fatal(err)
		}
		return release
	}
}

func TestManyHostsThatAreNotReady(t *testing.T) {
	f := newPoliciesFixture(t)
	f.h.WithReadiness(NewGuestReadiness(f.d, agentregistry.New()))
	swapReadLanes(t, time.Second)
	n := 2*hypervisor.HostsAtATime + 30
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
		SELECT id, (ARRAY['Web','web','db'])[1 + i % 3] || '-' || i % 40, 'linux', '1', NOW(), id, id
		FROM (SELECT i, CASE WHEN i % 2 = 0 THEN 'h' || i / 2 ELSE 'h' || i / 2 || '-1' END AS id FROM generate_series(1, $1::int) i) x`, n)
	f.group("g")
	f.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) SELECT id || '-g', id, 'g' FROM hosts`)
	p := f.create(`{"name":"Snap","settings":{"version":1}}`)
	if rec := f.assign(p.ID, "group", "g"); rec.Code != http.StatusCreated {
		t.Fatalf("assign: %d %s", rec.Code, rec.Body)
	}

	var all []hypervisor.Reason
	rows, err := f.d.Raw(f.ctx, `SELECT id, friendly_name FROM hosts`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		r := hypervisor.Reason{Code: hypervisor.NotLinked, Outcome: hypervisor.OutcomeNotPatched}
		if err := rows.Scan(&r.HostID, &r.HostName); err != nil {
			t.Fatal(err)
		}
		all = append(all, r)
	}
	rows.Close()
	slices.SortFunc(all, byName)

	type answer struct {
		Total int            `json:"total"`
		Check string         `json:"check"`
		Hosts []notReadyHost `json:"hosts"`
	}
	same := func(name string, rec *httptest.ResponseRecorder, code int) answer {
		t.Helper()
		var a answer
		if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil || rec.Code != code {
			t.Fatalf("%s: %d %v", name, rec.Code, err)
		}
		if a.Total != n || a.Check != notReadyCheck(all) || len(a.Hosts) != maxNotReadyHosts {
			t.Fatalf("%s: total %d, %d hosts, check %s", name, a.Total, len(a.Hosts), a.Check)
		}
		for i, h := range a.Hosts {
			if h.HostID != all[i].HostID {
				t.Fatalf("%s: host %d is %s, want %s", name, i, h.HostID, all[i].HostID)
			}
		}
		return a
	}
	update := func(extra string) *httptest.ResponseRecorder {
		return f.do(f.h.Update, http.MethodPut, "/policies/"+p.ID, `{"name":"Snap","settings":`+snapshotSettings+extra+`}`, "policyId", p.ID)
	}
	asked := same("save", update(""), http.StatusConflict)
	twice := make([]string, 0, 2*n)
	for _, r := range all {
		twice = append(twice, r.HostID, r.HostID)
	}
	ids, _ := json.Marshal(twice)
	same("hosts listed twice", f.do(f.h.Readiness, http.MethodPost, "/policies/readiness", `{"host_ids":`+string(ids)+`,"actions":[{"phase":"pre","kind":"guest_snapshot"}]}`), http.StatusOK)

	if rec := update(`,"acknowledge":"` + asked.Check + `","without_snapshot":["` + all[1].HostID + `","` + all[0].HostID + `","nobody"]`); rec.Code != http.StatusOK {
		t.Fatalf("answered: %d %s", rec.Code, rec.Body)
	}
	var saved struct {
		Hosts   int      `json:"hosts"`
		HostIDs []string `json:"host_ids"`
	}
	if err := json.Unmarshal([]byte(f.text(`SELECT details::text FROM audit_logs WHERE event = $1`, store.AuditPolicySavedHostsNotReady)), &saved); err != nil {
		t.Fatal(err)
	}
	want := make([]string, 0, maxAuditedNotReadyIDs)
	for _, r := range all[2 : 2+maxAuditedNotReadyIDs] {
		want = append(want, r.HostID)
	}
	if saved.Hosts != n-2 || !slices.Equal(saved.HostIDs, want) {
		t.Errorf("audited %d hosts, first %v, want %v", saved.Hosts, saved.HostIDs, want)
	}
	if got := f.count(`SELECT count(*) FROM host_policy_overrides`); got != 2 {
		t.Errorf("%d overrides", got)
	}
	var got policyResponse
	if rec := f.do(f.h.Get, http.MethodGet, "/policies/"+p.ID, "", "policyId", p.ID); json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.NotReadyCount == nil || *got.NotReadyCount != n-2 {
		t.Errorf("not ready count: %d %s", rec.Code, rec.Body)
	}
}

func TestAFullServerRefusesTheWholePolicyWrite(t *testing.T) {
	f := newPoliciesFixture(t)
	f.h.WithReadiness(NewGuestReadiness(f.d, agentregistry.New()))
	f.host("h1")
	f.host("h2")
	p := f.create(`{"name":"Snap","settings":{"version":1}}`)
	if rec := f.assign(p.ID, "host", "h1"); rec.Code != http.StatusCreated {
		t.Fatalf("assign: %d %s", rec.Code, rec.Body)
	}
	state := func() string {
		return f.text(`SELECT (SELECT string_agg(p::text, ',' ORDER BY p.id) FROM policies p) || (SELECT string_agg(a::text, ',' ORDER BY a.target_id) FROM policy_assignments a)
			|| (SELECT count(*) FROM host_policy_overrides) || '/' || (SELECT count(*) FROM audit_logs)`)
	}
	f.exec(`UPDATE hosts SET status = 'pending'`)
	fill := swapReadLanes(t, 50*time.Millisecond)
	release, before := fill(), state()
	for name, call := range map[string]func() *httptest.ResponseRecorder{
		"read": func() *httptest.ResponseRecorder {
			return f.do(f.h.Get, http.MethodGet, "/policies/"+p.ID, "", "policyId", p.ID)
		},
		"check": func() *httptest.ResponseRecorder {
			return f.do(f.h.Readiness, http.MethodPost, "/policies/readiness", `{"policy_id":"`+p.ID+`"}`)
		},
		"save": func() *httptest.ResponseRecorder {
			return f.do(f.h.Update, http.MethodPut, "/policies/"+p.ID, `{"name":"Renamed","settings":{"version":1,"actions":[]}}`, "policyId", p.ID)
		},
		"assign": func() *httptest.ResponseRecorder { return f.assign(p.ID, "host", "h2") },
	} {
		if rec := call(); rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
			t.Errorf("%s on a full server: %d %s", name, rec.Code, rec.Body)
		}
	}
	if after := state(); after != before {
		t.Errorf("a refused write left something behind:\n%s\n%s", before, after)
	}
	release()
	if rec := f.assign(p.ID, "host", "h2"); rec.Code != http.StatusCreated {
		t.Errorf("once there is room: %d %s", rec.Code, rec.Body)
	}
}

func TestReadinessOfWhatAGuestReported(t *testing.T) {
	l := newSnapLab(t, pgtest.OpenEmpty(t))
	l.verified(l.db01)
	for snapshot, want := range map[string]hypervisor.Reason{
		`{"supported":true,"reason":null,"storage":[{"name":"a","used_percent":84.99,"metadata_percent":null}]}`:           {},
		`{"supported":true,"reason":null,"storage":[{"name":"a","used_percent":85}]}`:                                      {Code: hypervisor.StorageTooFull, UsedPercent: 85},
		`{"supported":true,"reason":null,"storage":[{"name":"a","used_percent":10,"metadata_percent":91.9},{"name":"b"}]}`: {Code: hypervisor.StorageTooFull, UsedPercent: 91},
		`{"supported":true,"reason":null,"storage":[{"name":"a","used_percent":90.2},{"name":"b","used_percent":99.9}]}`:   {Code: hypervisor.StorageTooFull, UsedPercent: 99},
		`{"supported":true,"reason":null,"storage":null}`:                                                                  {},
		`{"supported":true,"reason":"guest_protected"}`:                                                                    {},
		`{"supported":false,"reason":"guest_protected","storage":[{"name":"a","used_percent":99}]}`:                        {Code: hypervisor.GuestProtected},
		`{"supported":false,"reason":"something_new","storage":[]}`:                                                        {Code: hypervisor.SnapshotsNotSupported},
		`{"supported":false,"reason":null,"storage":[]}`:                                                                   {Code: hypervisor.SnapshotsNotSupported},
		`{}`:   {Code: hypervisor.SnapshotsNotSupported},
		`null`: {Code: hypervisor.SnapshotsNotSupported},
		``:     {Code: hypervisor.SnapshotsNotSupported},
	} {
		l.exec(`UPDATE hypervisor_guests SET snapshot = NULLIF($1, '')::jsonb WHERE id = (SELECT guest_id FROM host_hypervisor_links WHERE host_id = $2)`, snapshot, l.db01.id)
		if got := l.reason(l.db01); got.Code != want.Code || got.UsedPercent != want.UsedPercent {
			t.Errorf("%s: %s %d, want %s %d", snapshot, got.Code, got.UsedPercent, want.Code, want.UsedPercent)
		}
	}
}
