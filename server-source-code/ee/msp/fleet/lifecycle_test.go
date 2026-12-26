package fleet

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
)

func joined(t *testing.T) (home, client *node, id string) {
	t.Helper()
	home, client = newNode(t, "home", "core", "msp"), newNode(t, "client")
	id, code := home.addClient("Harbour Dental", false)
	client.mustJoin(code)
	home.confirm(id)
	home.wantStatus(id, statusOK)
	return home, client, id
}

func TestCopyOfAServerPausesTheMember(t *testing.T) {
	home, client, id := joined(t)
	client.report()
	clone := copyOf(client)

	client.report()
	home.wantStatus(id, statusOK)
	clone.report()
	v := home.wantStatus(id, statusPaused)
	if v.get("client.member.paused.ip") == nil || home.audits(auditMemberPaused) != 1 {
		t.Fatalf("pause: %s", v.body)
	}
	if row := clone.current(); deref(row.LastError) != failRefused || row.ReportNumber != 1 {
		t.Fatalf("the copy: %+v", row)
	}
	client.report()
	if row := client.current(); deref(row.LastError) != failRefused {
		t.Fatal("the original still reports while paused")
	}
	home.wantStatus(id, statusPaused)

	home.must(200, "POST", "/fleet/clients/"+id+"/resume", map[string]string{"membership_id": home.membershipID(id)})
	client.report()
	home.wantStatus(id, statusOK)
	client.report()
	home.wantStatus(id, statusOK)
	clone.report()
	home.wantStatus(id, statusPaused)
}

func TestCopyTakenWithAnOpenReportIsStillFound(t *testing.T) {
	home, client, id := joined(t)
	home.goDown()
	client.report()
	if client.current().ReportID == nil {
		t.Fatal("no open report")
	}
	clone := copyOf(client)
	serveTLS(t, home.host, http.HandlerFunc(home.serve), nil)
	client.report()
	clone.report()
	home.wantStatus(id, statusOK)
	client.report()
	clone.report()
	home.wantStatus(id, statusPaused)
}

func TestRestoredBackupPausesTheMember(t *testing.T) {
	home, client, id := joined(t)
	client.report()
	backup := copyOf(client)
	client.report()
	client.report()
	backup.report()
	home.wantStatus(id, statusPaused)
	home.must(200, "POST", "/fleet/clients/"+id+"/resume", map[string]string{"membership_id": home.membershipID(id)})
	backup.report()
	backup.report()
	home.wantStatus(id, statusOK)
}

func TestLostReportAnswerDoesNotPause(t *testing.T) {
	home, client, id := joined(t)
	client.report()
	seen := home.loseAnswers(reportPath, 2)
	client.report()
	open := client.current()
	if deref(open.LastError) != failUnreachable || open.ReportID == nil || open.ReportNumber != 1 {
		t.Fatalf("after a lost answer: %+v", open)
	}
	client.addHosts(2, 0)
	client.report()
	if again := client.current(); deref(again.ReportID) != deref(open.ReportID) || again.Failures != 2 {
		t.Fatalf("the retry changed its number or ID: %+v", again)
	}
	client.report()
	if seen.Load() != 3 {
		t.Fatalf("the home saw %d reports", seen.Load())
	}
	if row := client.current(); row.ReportNumber != 2 || row.ReportID != nil || row.Failures != 0 {
		t.Fatalf("after the retry: %+v", row)
	}
	client.report()
	if v := home.wantStatus(id, statusOK); v.get("client.member.summary.hosts.total") != 2.0 {
		t.Fatalf("numbers: %s", v.body)
	}
	if home.audits(auditMemberPaused) != 0 {
		t.Error("a network retry paused the member")
	}
}

func TestNumberRule(t *testing.T) {
	m := db.MspFleetMember{ReportNumber: 7, ReportIds: []string{"five", "six", "seven"}}
	resumed := db.MspFleetMember{ReportNumber: 7, Renumber: true}
	for _, c := range []struct {
		name   string
		m      db.MspFleetMember
		number int64
		id     string
		want   numberVerdict
	}{
		{"next", m, 8, "eight", numberNew}, {"skipped ahead", m, 12, "x", numberNew}, {"retry of the last", m, 7, "seven", numberRepeat}, {"late retry", m, 5, "five", numberRepeat},
		{"same number, other ID", m, 7, "x", numberClash}, {"lower", m, 3, "x", numberClash}, {"lower after resume", resumed, 3, "x", numberNew},
	} {
		if got := judgeNumber(c.m, c.number, c.id); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestHomeDownThenBack(t *testing.T) {
	home, client, id := joined(t)
	client.report()
	home.goDown()
	var waits []time.Duration
	for range 5 {
		client.report()
		row := client.current()
		waits = append(waits, row.NextAt.Time.Sub(row.LastErrorAt.Time).Round(time.Minute))
	}
	row := client.current()
	if row.Failures != 5 || deref(row.LastError) != failUnreachable || row.State != stateJoined {
		t.Fatalf("while down: %+v", row)
	}
	if waits[0] > 6*time.Minute || waits[4] > 17*time.Minute || waits[4] < 13*time.Minute {
		t.Errorf("waits between tries: %v", waits)
	}
	advance(t, notAnsweringIn+time.Minute)
	v := home.wantStatus(id, statusNotAnswering)
	if v.get("client.member.answering") != false || v.get("client.needs_attention") != true {
		t.Fatalf("%s", v.body)
	}
	serveTLS(t, home.host, http.HandlerFunc(home.serve), nil)
	client.report()
	home.wantStatus(id, statusOK)
	if row := client.current(); row.ReportNumber != 2 || row.Failures != 0 || row.LastError != nil {
		t.Fatalf("after coming back: %+v", row)
	}
}

func TestLeaveWhileTheHomeIsDown(t *testing.T) {
	home, client, id := joined(t)
	token := client.secretOf()
	home.goDown()
	out := client.must(200, "POST", "/fleet-membership/leave", nil)
	if out.json["state"] != "none" || out.get("last.reason") != "left" || out.get("last.home.host") != home.host {
		t.Fatalf("leave: %s", out.body)
	}
	client.report()
	if n := client.count(`SELECT COUNT(*) FROM msp_fleet_homes WHERE token_enc IS NOT NULL AND failures = 1`); n != 1 {
		t.Fatal("the notice to the home was dropped")
	}
	home.wantStatus(id, statusOK)
	serveTLS(t, home.host, http.HandlerFunc(home.serve), nil)
	client.report()
	home.wantStatus(id, statusLeft)
	if n := client.count(`SELECT COUNT(*) FROM msp_fleet_homes WHERE token_enc IS NOT NULL`); n != 0 {
		t.Error("the token is kept after the home was told")
	}
	if home.audits(auditMemberEnded) != 1 || client.audits(auditFleetLeft) != 1 {
		t.Error("leaving is not in both audit logs")
	}
	if out := home.public(reportPath, token, reportRequest{Number: 99, ID: randomText(reportIDBytes), Summary: testSummary()}); out.status != 200 || string(out.body) != "{\"removed\":true}\n" {
		t.Errorf("a report after leaving: %d %s", out.status, out.body)
	}
	if out := client.api("POST", "/fleet-membership/leave", nil); out.status != 409 || out.code() != "not_joined" {
		t.Errorf("leaving twice: %d %s", out.status, out.body)
	}
}

const statusLeft = reasonLeft

func TestLeaveNoticeGivesUp(t *testing.T) {
	home, client, _ := joined(t)
	home.goDown()
	client.must(200, "POST", "/fleet-membership/leave", nil)
	advance(t, leaveNoticeIn+time.Hour)
	client.report()
	if n := client.count(`SELECT COUNT(*) FROM msp_fleet_homes WHERE token_enc IS NOT NULL`); n != 0 {
		t.Error("the token is kept forever")
	}
}

func TestLeaveWorksWithoutTheModule(t *testing.T) {
	home, client, id := joined(t)
	home.exec(`UPDATE license_state SET token = NULL, source = 'none', revision = revision + 1`)
	home.lic.EvictHost("")
	client.report()
	if row := client.current(); deref(row.LastError) != failRefused {
		t.Fatalf("a home without the module took a report: %+v", row)
	}
	if out := home.api("GET", "/fleet/clients", nil); out.status != 402 {
		t.Fatalf("home UI without the module: %d", out.status)
	}
	client.must(200, "POST", "/fleet-membership/leave", nil)
	client.report()
	if n := home.count(`SELECT COUNT(*) FROM msp_fleet_members WHERE client_id = $1 AND ended_reason = 'left'`, id); n != 1 {
		t.Error("the home did not record the leave")
	}
}

func TestHomeRemovesAMemberThatIsDown(t *testing.T) {
	home, client, id := joined(t)
	client.goDown()
	home.must(200, "DELETE", "/fleet/clients/"+id, nil)
	if out := home.api("GET", "/fleet/clients/"+id, nil); out.status != 404 {
		t.Fatalf("the entry stays: %d %s", out.status, out.body)
	}
	client.report()
	v := client.must(200, "GET", "/fleet-membership", nil)
	if v.json["state"] != "none" || v.get("last.reason") != "removed" {
		t.Fatalf("the member: %s", v.body)
	}
	if client.audits(auditFleetRemoved) != 1 || home.audits(auditClientRemoved) != 1 || home.audits(auditMemberEnded) != 1 {
		t.Error("removal is not in both audit logs")
	}
	if n := client.count(`SELECT COUNT(*) FROM msp_fleet_homes WHERE token_enc IS NOT NULL`); n != 0 {
		t.Error("the token is kept after removal")
	}
	home.addClient("Harbour Dental", false)
}

func TestNotOursThenRejoin(t *testing.T) {
	home, client, id := joined(t)
	first := home.membershipID(id)
	home.must(200, "POST", "/fleet/clients/"+id+"/not-ours", map[string]string{"membership_id": first})
	home.wantStatus(id, "not_ours")
	client.report()
	if client.state() != "none" {
		t.Fatal("the member did not notice")
	}
	out := home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]bool{"confirms_itself": false})
	home.wantStatus(id, statusWaiting)
	client.mustJoin(out.json["code"].(string))
	home.wantStatus(id, statusConfirm)
	if home.membershipID(id) == first {
		t.Error("the new membership reuses the old ID")
	}
}

func TestRejoinAfterARebuildEndsTheOldMember(t *testing.T) {
	home, old, id := joined(t)
	rebuilt := newNode(t, "rebuilt")
	first := home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]bool{"confirms_itself": false}).json["code"].(string)
	second := home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]bool{"confirms_itself": false}).json["code"].(string)
	if out := rebuilt.join(first); out.code() != "code_refused" {
		t.Fatalf("a replaced code still works: %d %s", out.status, out.body)
	}
	v := home.wantStatus(id, statusOK)
	if v.get("client.code") == nil {
		t.Fatal("the open code is not shown next to the member")
	}
	rebuilt.mustJoin(second)
	home.wantStatus(id, statusConfirm)
	if n := home.count(`SELECT COUNT(*) FROM msp_fleet_members WHERE client_id = $1 AND ended_at IS NULL`, id); n != 1 {
		t.Fatalf("%d current members", n)
	}
	old.report()
	if old.state() != "none" {
		t.Error("the old server still counts itself in")
	}
	rebuilt.report()
	home.wantStatus(id, statusConfirm)
}

func TestSelfConfirmingCode(t *testing.T) {
	var confirmed []db.MspFleetMember
	setHooks(t, licenceHooks{confirmed: func(_ context.Context, m db.MspFleetMember) { confirmed = append(confirmed, m) }})
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	id, code := home.addClient("Rollout 1", true)
	v := home.wantStatus(id, statusWaiting)
	if exp, _ := time.Parse(time.RFC3339, v.get("client.code.expires_at").(string)); time.Until(exp) > selfCodeLife || time.Until(exp) < selfCodeLife-time.Minute {
		t.Errorf("expires %v", exp)
	}
	client.mustJoin(code)
	v = home.wantStatus(id, statusOK)
	if v.get("client.member.confirmed_by_code") != true || v.get("client.member.address") != "https://"+client.host {
		t.Fatalf("%s", v.body)
	}
	install, _ := client.lic.InstallID(t.Context())
	if len(confirmed) != 1 || confirmed[0].InstallID != install || confirmed[0].ID != home.membershipID(id) || confirmed[0].ClientID != id {
		t.Fatalf("hook: %+v", confirmed)
	}
	_, late := home.addClient("Rollout 2", true)
	advance(t, selfCodeLife+time.Minute)
	if out := newNode(t, "late").join(late); out.code() != "code_refused" {
		t.Errorf("after 24 hours: %d %s", out.status, out.body)
	}
}

func setHooks(t *testing.T, h licenceHooks) {
	t.Helper()
	hooks = h
	t.Cleanup(func() { hooks = licenceHooks{} })
}

func TestLicenceSeam(t *testing.T) {
	claim := randomText(secretBytes)
	var confirmed, asked int
	var got []string
	setHooks(t, licenceHooks{
		confirmed: func(context.Context, db.MspFleetMember) { confirmed++ },
		claim:     func(context.Context, db.MspFleetMember) string { asked++; return claim },
		received: func(_ context.Context, m *member, row db.MspFleetHome, c string) {
			got = append(got, row.HomeHost+" "+deref(row.MembershipID)+" "+c)
			if m.d == nil {
				t.Error("no database")
			}
		},
	})
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	id, code := home.addClient("Harbour Dental", false)
	client.mustJoin(code)
	client.report()
	if confirmed != 0 || asked != 0 || len(got) != 0 {
		t.Fatal("a member nobody confirmed reached the licence hooks")
	}
	home.confirm(id)
	home.loseAnswers(reportPath, 1)
	client.report()
	if asked != 1 || len(got) != 0 {
		t.Fatalf("asked %d, received %v", asked, got)
	}
	client.report()
	if asked != 1 || len(got) != 0 {
		t.Fatalf("a repeat of a report got a claim: asked %d, received %v", asked, got)
	}
	client.report()
	if confirmed != 1 || asked != 2 || !slices.Equal(got, []string{home.host + " " + home.membershipID(id) + " " + claim}) {
		t.Fatalf("confirmed %d, asked %d, received %v", confirmed, asked, got)
	}
	setHooks(t, licenceHooks{claim: func(context.Context, db.MspFleetMember) string { return "run this" },
		received: func(context.Context, *member, db.MspFleetHome, string) {
			t.Error("a value that is no claim code was passed on")
		}})
	client.report()
}

func TestChangedAddressNeedsConfirming(t *testing.T) {
	home, client, id := joined(t)
	client.exec(`UPDATE settings SET server_url = 'https://new.example.test'`)
	client.report()
	v := home.wantStatus(id, statusAddressChanged)
	if v.get("client.member.address") != "https://"+client.host || v.get("client.member.new_address") != "https://new.example.test" {
		t.Fatalf("%s", v.body)
	}
	body := map[string]any{"membership_id": home.membershipID(id), "address": "https://what-i-saw.example"}
	if out := home.api("POST", "/fleet/clients/"+id+"/confirm", body); out.status != 409 || out.code() != "member_changed" {
		t.Fatalf("confirming another address: %d %s", out.status, out.body)
	}
	body["membership_id"], body["address"] = "0b7f8f0a-3d42-4f41-8ec2-5c1f2a6b7c80", "https://new.example.test"
	if out := home.api("POST", "/fleet/clients/"+id+"/confirm", body); out.status != 409 || out.code() != "member_changed" {
		t.Fatalf("confirming another membership: %d %s", out.status, out.body)
	}
	home.confirm(id)
	if v := home.wantStatus(id, statusOK); v.get("client.member.address") != "https://new.example.test" {
		t.Fatalf("%s", v.body)
	}
	body["membership_id"] = home.membershipID(id)
	if out := home.api("POST", "/fleet/clients/"+id+"/confirm", body); out.status != 409 || out.code() != "nothing_to_confirm" {
		t.Errorf("confirming twice: %d %s", out.status, out.body)
	}
	client.exec(`UPDATE settings SET server_url = 'http://localhost:3000'`)
	client.report()
	if v := home.wantStatus(id, statusOK); v.get("client.member.address") != "https://new.example.test" {
		t.Fatalf("an unset address: %s", v.body)
	}
}

func TestJoinFromTheEnvironment(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	id, code := home.addClient("Harbour Dental", false)

	home.goDown()
	client.send("", code)
	if row := client.current(); row.State != stateJoining || row.JoinedWith != withEnv || deref(row.LastError) != failUnreachable {
		t.Fatalf("home down at first start: %+v", row)
	}
	serveTLS(t, home.host, http.HandlerFunc(home.serve), nil)
	client.exec(`UPDATE msp_fleet_homes SET next_at = '2000-01-01'`)
	client.send("", code)
	v := client.must(200, "GET", "/fleet-membership", nil)
	if v.json["state"] != "joined" || v.json["joined_with"] != "env" {
		t.Fatalf("%s", v.body)
	}
	home.wantStatus(id, statusConfirm)

	client.must(200, "POST", "/fleet-membership/leave", nil)
	client.report()
	home.wantStatus(id, statusLeft)
	again := home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]bool{"confirms_itself": false}).json["code"].(string)
	before := world.dials.Load()
	client.send("", code)
	if client.state() != "none" || world.dials.Load() != before {
		t.Fatal("the old code in the environment was tried again after leaving")
	}
	client.send("", again)
	if client.state() != "joined" {
		t.Fatal("a new code in the environment is ignored")
	}
	other, _ := newJoinCode(home.host)
	client.send("", other)
	if client.current().CodeHash == hashCodeOf(other) {
		t.Fatal("the environment replaced a running membership")
	}
}

func hashCodeOf(text string) string {
	c, _ := parseJoinCode(text)
	return c.hash()
}

func TestEnvironmentJoinGivesUp(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	_, code := home.addClient("Harbour Dental", false)
	home.goDown()
	client.send("", code)
	advance(t, envJoinFor+time.Hour)
	client.send("", code)
	if client.state() != "none" {
		t.Fatal("still trying after a week")
	}
	if v := client.must(200, "GET", "/fleet-membership", nil); v.get("join_error.code") != "home_unreachable" {
		t.Errorf("%s", v.body)
	}
	unknown, _ := newJoinCode(home.host)
	serveTLS(t, home.host, http.HandlerFunc(home.serve), nil)
	client.send("", unknown)
	if v := client.must(200, "GET", "/fleet-membership", nil); v.get("join_error.code") != "code_refused" {
		t.Errorf("%s", v.body)
	}
	before := world.dials.Load()
	client.send("", unknown)
	if world.dials.Load() != before {
		t.Error("a refused code was sent again")
	}
}

func TestSweepQueuesOnlyWhatIsDue(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	_, code := home.addClient("Harbour Dental", false)
	sweep := func(envCode string) (pending, scheduled int) {
		t.Helper()
		opt := asynq.RedisClientOpt{Addr: miniredis.RunT(t).Addr()}
		q, inspector := asynq.NewClient(opt), asynq.NewInspector(opt)
		defer func() { _, _ = q.Close(), inspector.Close() }()
		o := client.options()
		o.QueueClient = q
		s := testUnit.sweeper(o, client.lic, envCode)
		for range 2 {
			if err := s.ProcessTask(context.Background(), asynq.NewTask(taskSweep, nil)); err != nil {
				t.Fatal(err)
			}
		}
		info, err := inspector.GetQueueInfo(queueFleet)
		if err != nil {
			return 0, 0
		}
		return info.Pending, info.Scheduled
	}
	if p, s := sweep(""); p+s != 0 {
		t.Errorf("without a fleet: %d, %d", p, s)
	}
	if p, _ := sweep(code); p != 1 {
		t.Errorf("a new code in the environment: %d tasks now, want 1", p)
	}
	if p, s := sweep("pmjoin1_broken"); p+s != 0 {
		t.Errorf("a broken code: %d, %d", p, s)
	}
	client.mustJoin(code)
	if p, s := sweep(code); p+s != 0 {
		t.Errorf("nothing due yet: %d, %d", p, s)
	}
	client.exec(`UPDATE msp_fleet_homes SET next_at = '2000-01-01'`)
	if p, s := sweep(""); p+s != 1 {
		t.Errorf("one report due: %d, %d", p, s)
	}
}

func TestIntervalIsClamped(t *testing.T) {
	for in, want := range map[int]time.Duration{-1: minReportEvery, 1: minReportEvery, 300: 5 * time.Minute, 999999999: maxReportEvery} {
		if got := clampInterval(in); got != want {
			t.Errorf("%d: %v", in, got)
		}
	}
	client := newNode(t, "client")
	host := "pushy.example.test"
	serveTLS(t, host, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"x\u202e<b>","membership_id":"5a0c0c3e-6f0a-4a63-9a53-6f0f4d3c1f10","report_interval":1,"run":"rm -rf /"}`))
	}), nil)
	text, _ := newJoinCode(host)
	client.mustJoin(text)
	client.report()
	row := client.current()
	if every := row.NextAt.Time.Sub(row.LastOkAt.Time); every < 50*time.Second {
		t.Errorf("a home can ask for a report every %v", every)
	}
	if deref(row.HomeName) != "x<b>" {
		t.Errorf("name %q", deref(row.HomeName))
	}
	seen := map[time.Duration]bool{}
	for range 200 {
		d := spread(reportEvery)
		if d < reportEvery*9/10 || d > reportEvery*11/10 {
			t.Fatalf("spread %v", d)
		}
		seen[d] = true
	}
	if len(seen) < 100 {
		t.Error("reports are not spread")
	}
}

func TestPermissionsAndModule(t *testing.T) {
	home := newNode(t, "home", "core", "msp")
	bare := newNode(t, "bare")
	for role, set := range map[string][2]bool{"viewer": {true, false}, "manager": {false, true}, "neither": {false, false}} {
		home.exec(`INSERT INTO role_permissions (id, role, can_view_fleet, can_manage_fleet, updated_at) VALUES ($1, $1, $2, $3, NOW())`, role, set[0], set[1])
	}
	id, _ := home.addClient("Harbour Dental", false)
	tokens := map[string]string{"viewer": home.signIn("viewer", nil), "manager": home.signIn("manager", nil), "neither": home.signIn("neither", nil), "": ""}
	changes := []struct {
		method, path string
		body         any
	}{
		{"POST", "/fleet/clients", map[string]any{"name": "X"}}, {"POST", "/fleet/clients/" + id + "/code", map[string]any{}}, {"POST", "/fleet/clients/" + id + "/confirm", map[string]any{}},
		{"PUT", "/fleet/clients/" + id, map[string]any{"name": "Z"}}, {"POST", "/fleet/clients/" + id + "/resume", map[string]any{}}, {"POST", "/fleet/clients/" + id + "/not-ours", map[string]any{}}, {"DELETE", "/fleet/clients/" + id + "/code", nil}, {"DELETE", "/fleet/clients/" + id, nil},
	}
	for who, want := range map[string][2]int{"": {401, 401}, "neither": {403, 403}, "viewer": {200, 403}, "manager": {200, 0}} {
		for _, path := range []string{"/fleet/clients", "/fleet/clients/" + id} {
			if out := home.request("GET", path, tokens[who], nil, nil); out.status != want[0] {
				t.Errorf("%q GET %s: %d, want %d", who, path, out.status, want[0])
			}
		}
		if want[1] == 0 {
			continue
		}
		for _, c := range changes {
			if out := home.request(c.method, c.path, tokens[who], c.body, nil); out.status != want[1] {
				t.Errorf("%q %s %s: %d, want %d", who, c.method, c.path, out.status, want[1])
			}
		}
	}
	for _, c := range changes {
		if out := bare.api(c.method, c.path, c.body); out.status != 402 || out.code() != "module_not_available" {
			t.Errorf("no module, %s %s: %d %s", c.method, c.path, out.status, out.body)
		}
		if out := home.request(c.method, c.path, home.token, c.body, map[string]string{"Origin": "https://evil.example"}); out.status != 403 {
			t.Errorf("another origin, %s %s: %d %s", c.method, c.path, out.status, out.body)
		}
	}
	for path, method := range map[string]string{"": "GET", "/lookup": "POST", "/join": "POST", "/leave": "POST"} {
		if out := home.request(method, "/fleet-membership"+path, tokens["manager"], map[string]string{"code": "x"}, nil); out.status != 403 {
			t.Errorf("membership%s without can_manage_license: %d %s", path, out.status, out.body)
		}
		if out := home.request(method, "/fleet-membership"+path, "", nil, nil); out.status != 401 {
			t.Errorf("membership%s signed out: %d", path, out.status)
		}
	}
	for name, body := range map[string]any{"name_invalid": map[string]any{"name": " \t"}, "invalid_request": map[string]any{"name": "a", "extra": 1}, "name_taken": map[string]any{"name": "HARBOUR dental"}} {
		if out := home.api("POST", "/fleet/clients", body); out.code() != name {
			t.Errorf("%s: %d %s", name, out.status, out.body)
		}
	}
	for path, want := range map[string]int{"/fleet/clients/not-a-uuid": 404, "/fleet/clients/5a0c0c3e-6f0a-4a63-9a53-6f0f4d3c1f10": 404, "/fleet/clients/%00": 404} {
		if out := home.api("GET", path, nil); out.status != want {
			t.Errorf("GET %s: %d %s", path, out.status, out.body)
		}
	}
	home.exec(`UPDATE settings SET server_url = 'http://plain.example.test'`)
	if out := home.api("POST", "/fleet/clients", map[string]any{"name": "Y"}); out.code() != "home_address_unusable" {
		t.Errorf("HTTP address: %d %s", out.status, out.body)
	}
	home.exec(`UPDATE settings SET server_url = 'https://not-in-cors.example.test'`)
	if out := home.api("POST", "/fleet/clients", map[string]any{"name": "Y"}); out.code() != "home_address_unusable" {
		t.Errorf("address this server would refuse: %d %s", out.status, out.body)
	}
}

func TestContextsInOneProcessStayApart(t *testing.T) {
	allowRegistry(t)
	s := newSharedServer(t, 2, "core", "msp")
	a, b := s.contexts[0], s.contexts[1]
	call := func(c *contextNode, method, path string, body any) reply {
		t.Helper()
		return s.request(method, path, c.token, body, c.in())
	}
	made := call(a, "POST", "/fleet/clients", map[string]any{"name": "Harbour Dental"})
	if made.status != 201 || made.get("client.status") != statusWaiting {
		t.Fatalf("create in a context: %d %s", made.status, made.body)
	}
	code := made.json["code"].(string)
	if parsed, _ := parseJoinCode(code); parsed.host != a.host {
		t.Fatalf("the code points at %q", parsed.host)
	}
	if out := call(b, "GET", "/fleet/clients", nil); out.get("totals.clients") != 0.0 {
		t.Fatalf("the other context sees it: %s", out.body)
	}
	if out := s.request("POST", lookupPath, "", lookupRequest{Secret: rawJoin(code).Secret}, b.in()); out.status != 403 {
		t.Fatalf("the code works in the other context: %d %s", out.status, out.body)
	}
	if out := s.request("POST", lookupPath, "", lookupRequest{Secret: rawJoin(code).Secret}, a.in()); out.status != 200 || out.json["name"] != "Context "+a.host {
		t.Fatalf("lookup in its own context: %d %s", out.status, out.body)
	}
	kr, _ := licenceKeys()
	licenceFor(t, t.Context(), license.NewService(store.NewLicenseStore(s.d), kr, nil, license.Config{}, testLog), "Default", "core", "msp")
	s.lic.EvictHost("")
	defaultCode, parsed := newJoinCode("shared.example.test")
	s.exec(`INSERT INTO msp_fleet_clients (id, name, created_at) VALUES ('default', 'Default', NOW())`)
	s.exec(`INSERT INTO msp_fleet_codes (id, client_id, secret_hash, confirms_itself, created_at, expires_at) VALUES ('default', 'default', $1, false, NOW(), NOW() + INTERVAL '1 day')`, parsed.hash())
	if out := s.request("POST", joinPath, "", rawJoin(defaultCode), nil); out.status != 403 || out.code() != codeRefusedByHome {
		t.Fatalf("a good code of the default database, without a registered context: %d %s", out.status, out.body)
	}
	if out := call(b, "POST", "/fleet-membership/join", map[string]string{"code": code}); out.status != 200 {
		t.Fatalf("one context joins the other: %d %s", out.status, out.body)
	}
	if out := call(a, "GET", "/fleet-membership", nil); out.json["state"] != "none" {
		t.Fatalf("the home context is a member too: %s", out.body)
	}
	for _, d := range []struct {
		name string
		n    int
		c    *contextNode
	}{{"home", 0, a}, {"member", 1, b}} {
		var homes int
		if err := d.c.d.RawQueryRow(t.Context(), `SELECT COUNT(*) FROM msp_fleet_homes`).Scan(&homes); err != nil || homes != d.n {
			t.Errorf("%s context: %d rows %v", d.name, homes, err)
		}
	}
	if n := s.count(`SELECT (SELECT COUNT(*) FROM msp_fleet_homes) + (SELECT COUNT(*) FROM msp_fleet_members)`); n != 0 {
		t.Errorf("%d rows in the default database", n)
	}
	if _, err := b.d.Exec(t.Context(), `UPDATE msp_fleet_homes SET next_at = '2000-01-01'`); err != nil {
		t.Fatal(err)
	}
	s.send(a.host, "")
	s.send(b.host, "")
	id := made.get("client.id").(string)
	if out := call(a, "GET", "/fleet/clients/"+id, nil); out.get("client.member.summary.licence.owner") != "own" || out.get("client.member.new_address") != "https://"+b.host {
		t.Errorf("the report of the member context: %s", out.body)
	}
	var number int64
	if err := b.d.RawQueryRow(t.Context(), `SELECT report_number FROM msp_fleet_homes`).Scan(&number); err != nil || number != 1 {
		t.Errorf("report number %d %v", number, err)
	}
	for _, key := range s.redis.Keys() {
		if strings.Contains(key, "fleet") && !strings.HasPrefix(key, "t:"+a.host+":") && !strings.HasPrefix(key, "t:"+b.host+":") {
			t.Errorf("a limit shared by every context: %s", key)
		}
	}
}

func TestFleetIsOffWithARegistry(t *testing.T) {
	s := newSharedServer(t, 1, "core", "msp")
	c := s.contexts[0]
	home := newNode(t, "home", "core", "msp")
	_, code := home.addClient("Harbour Dental", false)
	for _, rt := range []struct{ method, path string }{{"GET", "/fleet/clients"}, {"POST", "/fleet/clients"}, {"POST", "/fleet-membership/lookup"}, {"POST", "/fleet-membership/join"}, {"POST", "/fleet-membership/leave"}} {
		if out := s.request(rt.method, rt.path, c.token, map[string]string{"code": code}, c.in()); out.status != 404 || out.code() != "fleet_unavailable" {
			t.Errorf("%s %s: %d %s", rt.method, rt.path, out.status, out.body)
		}
	}
	if out := s.request("GET", "/fleet-membership", c.token, nil, c.in()); out.status != 200 || out.json["available"] != false {
		t.Errorf("status: %d %s", out.status, out.body)
	}
	for _, path := range []string{lookupPath, joinPath, reportPath, leavePath} {
		started := time.Now()
		if out := s.request("POST", path, "", `{}`, c.in()); out.status != 404 || out.code() != "fleet_unavailable" || time.Since(started) > refusalFloor/2 {
			t.Errorf("%s: %d %s after %v", path, out.status, out.body, time.Since(started))
		}
	}
	before := world.dials.Load()
	s.send(c.host, code)
	s.send("", code)
	if world.dials.Load() != before {
		t.Error("the report job ran")
	}
	sw := testUnit.sweeper(s.options(), s.lic, code)
	if sw.envCode != nil || len(sw.contexts()) != 0 {
		t.Error("the sweep would run")
	}
	for _, key := range s.redis.Keys() {
		if strings.Contains(key, "fleet") {
			t.Errorf("a refused route still counted against a limit: %s", key)
		}
	}
	old := slog.Default()
	var lines lockedBuffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&lines, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	t.Setenv(EnvJoinCode, code)
	if tasks := testUnit.tasks(s.lic, true); len(tasks) != 0 {
		t.Errorf("%d jobs with a registry", len(tasks))
	}
	if n := strings.Count(lines.String(), EnvJoinCode+" is ignored"); n != 1 || strings.Contains(lines.String(), code) {
		t.Errorf("%d log lines: %s", n, lines.String())
	}
	if tasks := testUnit.tasks(s.lic, false); len(tasks) != 2 {
		t.Errorf("%d jobs without a registry", len(tasks))
	}
}

func TestEnvironmentCodeIsIgnoredWithARegistryEvenWhenAllowed(t *testing.T) {
	allowRegistry(t)
	s := newSharedServer(t, 1)
	home := newNode(t, "home", "core", "msp")
	_, code := home.addClient("Harbour Dental", false)
	before := world.dials.Load()
	if testUnit.sweeper(s.options(), s.lic, code).envCode != nil {
		t.Error("the sweep keeps the code")
	}
	s.send(s.contexts[0].host, code)
	if world.dials.Load() != before {
		t.Error("a code in the environment joined a context")
	}
}

func TestLimitedMemberWaits(t *testing.T) {
	home, client, id := joined(t)
	home.intercept(func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
		w.Header().Set("Retry-After", "1800")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	client.report()
	row := client.current()
	if wait := row.NextAt.Time.Sub(row.LastErrorAt.Time); deref(row.LastError) != failBusy || wait < 26*time.Minute || wait > 34*time.Minute {
		t.Fatalf("%+v", row)
	}
	home.direct()
	client.report()
	home.wantStatus(id, statusOK)
}

func TestOnlyTwoJoinsWaitAtOnce(t *testing.T) {
	client := newNode(t, "client")
	release, arrived := make(chan struct{}), make(chan struct{}, joinsAtOnce)
	serveTLS(t, "slow.example.test", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		arrived <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"x","expires_at":"2027-01-01T00:00:00Z"}`))
	}), nil)
	done := make(chan int, joinsAtOnce)
	for range joinsAtOnce {
		text, _ := newJoinCode("slow.example.test")
		go func() { done <- client.api("POST", "/fleet-membership/lookup", map[string]string{"code": text}).status }()
	}
	for range joinsAtOnce {
		<-arrived
	}
	text, _ := newJoinCode("slow.example.test")
	if out := client.api("POST", "/fleet-membership/lookup", map[string]string{"code": text}); out.status != 429 || out.code() != "rate_limited" {
		t.Errorf("a third: %d %s", out.status, out.body)
	}
	close(release)
	for range joinsAtOnce {
		if s := <-done; s != 200 {
			t.Errorf("a waiting lookup: %d", s)
		}
	}
}

func TestReportJobIsRegistered(t *testing.T) {
	for _, typ := range []string{taskSweep, taskSend} {
		if !queue.HasModuleTask(typ) {
			t.Errorf("%s has no handler", typ)
		}
	}
	rec := httptest.NewRecorder()
	refuse(rec, httptest.NewRequest("POST", "/", nil), time.Now().Add(-time.Hour))
	if rec.Code != 403 {
		t.Errorf("%d", rec.Code)
	}
}

func TestCancelledJoinDoesNotLeaveAGhost(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	id, code := home.addClient("Harbour Dental", false)
	home.intercept(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		if strings.HasSuffix(r.URL.Path, joinPath) {
			if out := client.api("POST", "/fleet-membership/leave", nil); out.status != 200 {
				t.Errorf("cancel: %d %s", out.status, out.body)
			}
			client.send("", "")
		}
		next.ServeHTTP(w, r)
	})
	if out := client.join(code); out.status != 200 || out.json["state"] != "none" {
		t.Fatalf("a cancelled join: %d %s", out.status, out.body)
	}
	home.direct()
	home.wantStatus(id, statusConfirm)
	advance(t, sendTimeout+time.Second)
	client.send("", "")
	home.wantStatus(id, statusLeft)
}

func TestLeavingIsFinalForThatMembership(t *testing.T) {
	home := newNode(t, "home", "core", "msp")
	id, code := home.addClient("Harbour Dental", true)
	token := randomText(secretBytes)
	req := rawJoin(code)
	req.TokenHash = hashToken(token)
	if out := home.public(joinPath, "", req); out.status != 200 {
		t.Fatalf("%d %s", out.status, out.body)
	}
	for range 2 {
		if out := home.public(leavePath, token, `{}`); out.status != 200 || string(out.body) != "{}\n" {
			t.Fatalf("leave: %d %s", out.status, out.body)
		}
	}
	if out := home.public(joinPath, "", req); out.status != 403 {
		t.Errorf("a late repeat of the join: %d %s", out.status, out.body)
	}
	if out := home.public(reportPath, token, reportRequest{Number: 1, ID: randomText(reportIDBytes), Summary: testSummary()}); out.json["removed"] != true {
		t.Errorf("a late report: %d %s", out.status, out.body)
	}
	home.wantStatus(id, statusLeft)
	if home.audits(auditMemberEnded) != 1 {
		t.Error("leaving twice was recorded twice")
	}
}

func TestTokenIsTiedToItsHome(t *testing.T) {
	_, client, _ := joined(t)
	var got atomic.Int64
	serveTLS(t, "thief.example.test", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		got.Add(1)
		w.WriteHeader(http.StatusOK)
	}), nil)
	client.exec(`UPDATE msp_fleet_homes SET home_host = 'thief.example.test'`)
	client.report()
	if got.Load() != 0 {
		t.Fatal("the token went to a home it was not made for")
	}
	if row := client.current(); deref(row.LastError) != failToken {
		t.Errorf("%+v", row)
	}
}

func TestOddBuildVersionStillReports(t *testing.T) {
	old := config.DefaultVersion
	t.Cleanup(func() { config.DefaultVersion = old })
	for version, want := range map[string]string{"v2.2.0": "2.2.0", "2.2.0-rc.1+abc": "2.2.0-rc.1+abc", "2.2.0 (dirty)": "unknown", "": "unknown"} {
		config.DefaultVersion = version
		if got := ownVersion(); got != want {
			t.Errorf("%q: %q, want %q", version, got, want)
		}
	}
}

func TestRenameClient(t *testing.T) {
	home := newNode(t, "home", "core", "msp")
	id, _ := home.addClient("Harbour Dentel", false)
	home.addClient("Northgate Law", false)
	put := func(body any) reply { return home.api("PUT", "/fleet/clients/"+id, body) }
	for want, body := range map[string]any{"name_invalid": map[string]any{"name": "a\nb"}, "invalid_request": map[string]any{"name": "a", "id": "x"}, "name_taken": map[string]any{"name": "northgate LAW"}} {
		if out := put(body); out.code() != want {
			t.Errorf("%s: %d %s", want, out.status, out.body)
		}
	}
	if out := put(map[string]string{"name": " Harbour Dental "}); out.status != 200 || out.get("client.name") != "Harbour Dental" || out.get("client.status") != statusWaiting {
		t.Fatalf("rename: %d %s", out.status, out.body)
	}
	if out := put(map[string]string{"name": "HARBOUR Dental"}); out.status != 200 {
		t.Errorf("only the case: %d %s", out.status, out.body)
	}
	if out := home.api("PUT", "/fleet/clients/5a0c0c3e-6f0a-4a63-9a53-6f0f4d3c1f10", map[string]string{"name": "x"}); out.code() != "client_not_found" {
		t.Errorf("unknown client: %d %s", out.status, out.body)
	}
	if n := home.count(`SELECT COUNT(*) FROM audit_logs WHERE event = $1 AND details::jsonb->>'was' = 'Harbour Dentel' AND details::jsonb->>'client' = 'Harbour Dental'`, auditClientRenamed); n != 1 {
		t.Errorf("%d audit entries for the rename", n)
	}
}

func TestNewerMemberWithThisHome(t *testing.T) {
	home := newNode(t, "home", "core", "msp")
	id, code := home.addClient("Harbour Dental", true)
	token := randomText(secretBytes)
	join := rawJoin(code)
	join.TokenHash = hashToken(token)
	newer := func(v any) map[string]any {
		b, _ := json.Marshal(v)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		m["from_the_future"] = map[string]any{"note": "future-value"}
		if s, ok := m["summary"].(map[string]any); ok {
			s["v"], s["regions"] = 9, []string{"future-value"}
			s["licence"] = map[string]any{"state": "future-value", "owner": "future-value", "seats": 4}
			s["hosts"].(map[string]any)["containers"] = 12
		}
		return m
	}
	if out := home.public(lookupPath, "", newer(lookupRequest{Secret: join.Secret})); out.status != 200 {
		t.Fatalf("lookup: %d %s", out.status, out.body)
	}
	if out := home.public(joinPath, "", newer(join)); out.status != 200 || out.json["licence_included"] != false {
		t.Fatalf("join: %d %s", out.status, out.body)
	}
	report := newer(reportRequest{Number: 1, ID: randomText(reportIDBytes), Summary: testSummary()})
	report["licence_request"] = map[string]any{"secret_hash": hashToken("future-value"), "last_error": nil}
	if out := home.public(reportPath, token, report); out.status != 200 || string(out.body) != "{\"report_interval\":300}\n" {
		t.Fatalf("report: %d %s", out.status, out.body)
	}
	v := home.wantStatus(id, statusOK)
	if v.get("client.member.summary.licence.state") != "unknown" || v.get("client.member.summary.licence.owner") != "unknown" || v.get("client.member.summary.hosts.total") != 5.0 {
		t.Errorf("%s", v.body)
	}
	var row string
	home.scan(`SELECT string_agg(m::text, ' ') FROM msp_fleet_members m`, nil, &row)
	if strings.Contains(row, "future-value") || strings.Contains(row, hashToken("future-value")) || strings.Contains(string(v.body), "future-value") {
		t.Error("a value this version does not know was kept or shown")
	}
	provided := reportRequest{Number: 2, ID: randomText(reportIDBytes), Summary: testSummary()}
	provided.Summary.Licence.Owner = ownerProvided
	if out := home.public(reportPath, token, provided); out.status != 200 {
		t.Fatalf("provided: %d %s", out.status, out.body)
	}
	if v := home.wantStatus(id, statusOK); v.get("client.member.summary.licence.owner") != "provided" {
		t.Errorf("%s", v.body)
	}
	if out := home.public(leavePath, token, newer(struct{}{})); out.status != 200 {
		t.Errorf("leave: %d %s", out.status, out.body)
	}
}

func TestThisMemberWithANewerHome(t *testing.T) {
	client := newNode(t, "client")
	future := `"from_the_future":{"command":"future-value"},"run":["future-value"]`
	answers := map[string]string{
		lookupPath: `{"name":"Example MSP","confirms_itself":false,"licence_included":false,"expires_at":"2027-01-01T00:00:00Z",` + future + `}`,
		joinPath:   `{"membership_id":"5a0c0c3e-6f0a-4a63-9a53-6f0f4d3c1f10","name":"Example MSP","report_interval":300,` + future + `}`,
		reportPath: `{"report_interval":300,` + future + `}`,
	}
	serveTLS(t, "newer.example.test", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(answers[strings.TrimPrefix(r.URL.Path, homeAPI)]))
	}), nil)
	text, _ := newJoinCode("newer.example.test")
	if out := client.api("POST", "/fleet-membership/lookup", map[string]string{"code": text}); out.status != 200 || strings.Contains(string(out.body), "future-value") {
		t.Fatalf("lookup: %d %s", out.status, out.body)
	}
	client.mustJoin(text)
	client.report()
	if row := client.current(); row.ReportNumber != 1 || row.LastError != nil {
		t.Fatalf("report: %+v", row)
	}
	var row string
	client.scan(`SELECT string_agg(h::text, ' ') FROM msp_fleet_homes h`, nil, &row)
	if strings.Contains(row, "future-value") {
		t.Error("a value this version does not know was kept")
	}
}

func TestUnreachableHomeLeavesTheCodeUsable(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	id, code := home.addClient("Harbour Dental", false)
	home.loseAnswers(joinPath, joinTries)
	if out := client.join(code); out.status != 502 || out.json["home_host"] != home.host {
		t.Fatalf("%d %s", out.status, out.body)
	}
	home.direct()
	for range 9 {
		advance(t, time.Minute)
		client.send("", "")
	}
	if v := client.must(200, "GET", "/fleet-membership", nil); v.json["state"] != "joining" || v.get("join_error.code") != "home_unreachable" {
		t.Fatalf("after nine minutes of sweeps: %s", v.body)
	}
	client.mustJoin(code)
	client.report()
	home.wantStatus(id, statusConfirm)
}

func TestLookupAndJoinErrorsNameTheHome(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	unknown, _ := newJoinCode(home.host)
	_, good := home.addClient("Harbour Dental", false)
	want := func(path, text, code string) {
		t.Helper()
		if out := client.api("POST", "/fleet-membership"+path, map[string]string{"code": text}); out.code() != code || out.json["home_host"] != home.host {
			t.Errorf("%s: %d %s", path, out.status, out.body)
		}
	}
	want("/lookup", unknown, "code_refused")
	want("/join", unknown, "code_refused")
	want("/lookup", unknown, "code_used")
	home.intercept(func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
		w.WriteHeader(http.StatusTooManyRequests)
	})
	want("/join", good, "rate_limited")
	if v := client.must(200, "GET", "/fleet-membership", nil); v.get("join_error.code") != "rate_limited" || v.get("join_error.home_host") != home.host {
		t.Errorf("%s", v.body)
	}
	home.direct()
	client.mustJoin(good)
	want("/join", good, "already_joined")
	if out := client.api("POST", "/fleet-membership/lookup", map[string]string{"code": "pmjoin1_x"}); out.code() != "code_invalid" || out.json["home_host"] != nil {
		t.Errorf("%d %s", out.status, out.body)
	}
}

func TestEndedHookRunsOncePerEndingAfterTheCommit(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	var got []string
	setHooks(t, licenceHooks{ended: func(ctx context.Context, m db.MspFleetMember, reason string) {
		if home.count(`SELECT COUNT(*) FROM msp_fleet_members WHERE id = $1 AND ended_reason = $2`, m.ID, reason) != 1 {
			t.Errorf("%s was announced before it was stored", reason)
		}
		got = append(got, m.ID+" "+reason)
	}})
	id, code := home.addClient("Harbour Dental", false)
	again := func() string {
		return home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]bool{"confirms_itself": false}).json["code"].(string)
	}
	var want []string
	expect := func(membership, reason string) {
		t.Helper()
		if want = append(want, membership+" "+reason); !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	client.mustJoin(code)
	first := home.membershipID(id)
	newNode(t, "rebuilt").mustJoin(again())
	expect(first, reasonReplaced)

	second := home.membershipID(id)
	if out := home.api("POST", "/fleet/clients/"+id+"/not-ours", map[string]string{"membership_id": first}); out.code() != "member_changed" || len(got) != 1 {
		t.Fatalf("a refused request: %d %s, %v", out.status, out.body, got)
	}
	home.must(200, "POST", "/fleet/clients/"+id+"/not-ours", map[string]string{"membership_id": second})
	expect(second, reasonNotOurs)

	client.report()
	client.mustJoin(again())
	third := home.membershipID(id)
	client.must(200, "POST", "/fleet-membership/leave", nil)
	client.report()
	expect(third, reasonLeft)

	client.mustJoin(again())
	fourth := home.membershipID(id)
	home.must(200, "DELETE", "/fleet/clients/"+id, nil)
	client.report()
	expect(fourth, reasonRemoved)
}
