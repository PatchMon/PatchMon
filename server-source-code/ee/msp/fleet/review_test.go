package fleet

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func (n *node) lookupStatus(code string) reply {
	n.t.Helper()
	return n.api("POST", "/fleet-membership/lookup", map[string]string{"code": code})
}

func TestLookupAfterALostJoinAnswer(t *testing.T) {
	home, client, other := newNode(t, "home", "core", "msp"), newNode(t, "client"), newNode(t, "other")
	id, code := home.addClient("Harbour Dental", false)
	home.loseAnswers(joinPath, joinTries)
	if out := client.join(code); out.status != 502 {
		t.Fatalf("%d %s", out.status, out.body)
	}
	home.direct()
	if out := client.lookupStatus(code); out.status != 200 || out.get("home.name") != "Example MSP" {
		t.Fatalf("the server that used the code cannot look it up again: %d %s", out.status, out.body)
	}
	if out := other.lookupStatus(code); out.code() != "code_refused" {
		t.Errorf("another server can look up a used code: %d %s", out.status, out.body)
	}
	guess := lookupRequest{Secret: rawJoin(code).Secret, TokenHash: hashToken(randomText(secretBytes))}
	if out := home.public(lookupPath, "", guess); out.status != 403 {
		t.Errorf("a used code with another token: %d %s", out.status, out.body)
	}
	client.mustJoin(code)
	home.wantStatus(id, statusConfirm)
}

func TestLateRepeatLeavesNoGhost(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	id, code := home.addClient("Rollout", true)
	home.loseAnswers(joinPath, joinTries)
	client.join(code)
	home.direct()
	home.wantStatus(id, statusOK)
	advance(t, joinRepeatFor+time.Minute)
	if out := client.lookupStatus(code); out.code() != "code_refused" {
		t.Errorf("lookup after ten minutes: %d %s", out.status, out.body)
	}
	if out := client.join(code); out.code() != "code_refused" {
		t.Fatalf("join after ten minutes: %d %s", out.status, out.body)
	}
	client.send("", "")
	home.wantStatus(id, statusLeft)
	if n := client.count(`SELECT COUNT(*) FROM msp_fleet_homes WHERE token_enc IS NOT NULL`); n != 0 {
		t.Error("the token is kept after the home was told")
	}
	if v := client.must(200, "GET", "/fleet-membership", nil); v.get("join_error.code") != "code_refused" || v.json["last"] != nil {
		t.Errorf("%s", v.body)
	}
}

func TestHomeThatCannotReadItsLicenceDoesNotRefuse(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	_, code := home.addClient("Harbour Dental", false)
	home.exec(`ALTER TABLE license_state RENAME TO license_state_gone`)
	home.lic.EvictHost("")
	if out := home.public(joinPath, "", rawJoin(code)); out.status != 503 || out.code() != "unavailable" {
		t.Fatalf("%d %s", out.status, out.body)
	}
	if out := client.join(code); out.code() != "home_unreachable" || client.state() != "joining" {
		t.Fatalf("the member: %d %s", out.status, out.body)
	}
	home.exec(`ALTER TABLE license_state_gone RENAME TO license_state`)
	home.lic.EvictHost("")
	client.mustJoin(code)
}

func TestTheLicenceRequestFollowsTheConfirmation(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	byClick, byCode := p.node("click"), p.node("code")
	click, clickCode := home.addProvided("Click", false)
	_, selfCode := home.addProvided("Code", true)
	byClick.mustJoin(clickCode)
	byClick.report()
	if n := home.count(`SELECT COUNT(*) FROM msp_fleet_licences`); n != 0 {
		t.Fatalf("%d licences before anybody confirmed", n)
	}
	home.confirm(click)
	byCode.mustJoin(selfCode)
	byCode.report()
	for _, n := range []*node{byClick, byCode} {
		install, _ := n.lic.InstallID(t.Context())
		hash, _ := n.request1()
		if home.count(`SELECT COUNT(*) FROM msp_fleet_licences l JOIN msp_fleet_members m ON m.id = l.membership_id
			WHERE m.install_id = $1 AND l.install_id = $1 AND l.secret_hash = $3 AND m.confirmed_at IS NOT NULL AND m.address = $2 AND m.new_address IS NULL`, install, "https://"+n.host, hash) != 1 {
			t.Errorf("%s: no licence asked for on the confirmed row", n.host)
		}
	}
}

func TestLostAnswerAfterManyReports(t *testing.T) {
	home, client, id := joined(t)
	for range rememberIDs + 3 {
		client.report()
	}
	home.loseAnswers(reportPath, 1)
	client.report()
	client.report()
	client.report()
	home.wantStatus(id, statusOK)
	if n := home.count(`SELECT cardinality(report_ids) FROM msp_fleet_members`); n != rememberIDs {
		t.Errorf("%d IDs remembered, want %d", n, rememberIDs)
	}
}

func TestSweepIsScheduled(t *testing.T) {
	for _, task := range testUnit.tasks(nil, false) {
		switch task.Type {
		case taskSweep:
			if task.Cron != "* * * * *" || task.Unique <= time.Minute {
				t.Errorf("cron %q, unique %v", task.Cron, task.Unique)
			}
		case taskSend:
			if task.Cron != "" {
				t.Errorf("the send task runs on its own: %q", task.Cron)
			}
		}
	}
}

func TestClosedBrowserDoesNotCutAJoinInHalf(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	id, code := home.addClient("Harbour Dental", false)
	ctx, closeBrowser := context.WithCancel(t.Context())
	home.intercept(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		closeBrowser()
		time.Sleep(50 * time.Millisecond)
		next.ServeHTTP(w, r)
	})
	body, _ := json.Marshal(map[string]string{"code": code})
	req := httptest.NewRequest("POST", "/api/v1/fleet-membership/join", strings.NewReader(string(body))).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+client.token)
	client.h.ServeHTTP(httptest.NewRecorder(), req)
	home.direct()
	if row := client.current(); row.State != stateJoined || deref(row.MembershipID) != home.membershipID(id) {
		t.Fatalf("%+v", row)
	}
}

func TestOneMemberCannotFloodTheHome(t *testing.T) {
	home := newNode(t, "home", "core", "msp")
	send := func(name string) (post func() int) {
		_, code := home.addClient(name, true)
		token := randomText(secretBytes)
		join := rawJoin(code)
		join.TokenHash = hashToken(token)
		if out := home.public(joinPath, "", join); out.status != 200 {
			t.Fatalf("%d %s", out.status, out.body)
		}
		report := reportRequest{Number: 1, ID: randomText(reportIDBytes), Summary: testSummary()}
		return func() int { return home.public(reportPath, token, report).status }
	}
	noisy, quiet := send("Noisy"), send("Quiet")
	for i := range 60 {
		if got := noisy(); got != 200 {
			t.Fatalf("report %d: %d", i+1, got)
		}
	}
	if got := noisy(); got != http.StatusTooManyRequests {
		t.Errorf("report 61: %d", got)
	}
	if got := quiet(); got != 200 {
		t.Errorf("another member at the same address: %d", got)
	}
}

func TestRefusalEndsOnlyWhatItSaw(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	id, code := home.addClient("Harbour Dental", false)
	home.intercept(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		client.exec(`UPDATE msp_fleet_homes SET state = 'joined', joined_at = NOW(), membership_id = $1`, uuid.NewString())
		writeError(w, http.StatusForbidden, codeRefusedByHome, "Request refused")
	})
	if out := client.join(code); out.code() != "code_refused" {
		t.Fatalf("%d %s", out.status, out.body)
	}
	if client.state() != "joined" {
		t.Error("a refused repeat ended a membership another request had just joined")
	}
	home.wantStatus(id, statusWaiting)
}

func TestCancelThenRefusedSaysRefused(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	unknown, _ := newJoinCode(home.host)
	home.intercept(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		client.must(200, "POST", "/fleet-membership/leave", nil)
		next.ServeHTTP(w, r)
	})
	if out := client.join(unknown); out.status != 422 || out.code() != "code_refused" {
		t.Fatalf("%d %s", out.status, out.body)
	}
}

func TestUnreadableTokenIsNotBlamedOnTheHome(t *testing.T) {
	_, client, _ := joined(t)
	client.exec(`UPDATE msp_fleet_homes SET token_enc = 'made with another key'`)
	client.report()
	if v := client.must(200, "GET", "/fleet-membership", nil); v.get("reports.last_error") != "token_unreadable" {
		t.Fatalf("%s", v.body)
	}
	if out := client.must(200, "POST", "/fleet-membership/leave", nil); out.json["state"] != "none" {
		t.Errorf("%s", out.body)
	}
}

type countingBody struct {
	*strings.Reader
	read int
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	b.read += n
	return n, err
}

func (*countingBody) Close() error { return nil }

func TestLicenceIsNotVisibleFromOutside(t *testing.T) {
	for _, n := range []*node{newNode(t, "home", "core", "msp"), newNode(t, "bare")} {
		body := &countingBody{Reader: strings.NewReader(`{"secret":"x"}`)}
		req := httptest.NewRequest("POST", "/api/v1"+lookupPath, body)
		rec := httptest.NewRecorder()
		n.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden || body.read != len(`{"secret":"x"}`) {
			t.Errorf("%s: %d after %d bytes", n.host, rec.Code, body.read)
		}
	}
}

func TestUnusableExpiryCountsAsUnreachable(t *testing.T) {
	client := newNode(t, "client")
	var expiry string
	serveTLS(t, "odd.example.test", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"x","expires_at":` + expiry + `}`))
	}), nil)
	text, _ := newJoinCode("odd.example.test")
	for expiry = range map[string]bool{`"9999-12-31T23:59:59-23:00"`: true, `"0001-01-01T00:00:00Z"`: true, `null`: true, `"tomorrow"`: true} {
		if out := client.lookupStatus(text); out.status != 502 || out.code() != "home_unreachable" {
			t.Errorf("%s: %d %q", expiry, out.status, out.body)
		}
	}
}

func TestPausedMemberCanBeReplaced(t *testing.T) {
	home, client, id := joined(t)
	client.report()
	token := client.secretOf()
	thief := func(number int64) int {
		b, _ := json.Marshal(reportRequest{Number: number, ID: randomText(reportIDBytes), Summary: testSummary()})
		return home.from("198.51.100.66:1", reportPath, token, string(b)).Code
	}
	if got := thief(1_000_000); got != 200 {
		t.Fatalf("%d", got)
	}
	client.report()
	v := home.wantStatus(id, statusPaused)
	var ips []string
	for _, ip := range v.get("client.member.paused.ips").([]any) {
		ips = append(ips, ip.(string))
	}
	if len(ips) != 2 || !slices.Contains(ips, "198.51.100.66") || !slices.IsSorted(ips) {
		t.Fatalf("both addresses, in an order that blames nobody: %v", ips)
	}
	code := home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]bool{"confirms_itself": false}).json["code"].(string)
	client.must(200, "POST", "/fleet-membership/leave", nil)
	client.mustJoin(code)
	home.wantStatus(id, statusConfirm)
	if rec := home.from("198.51.100.66:1", reportPath, token, `{"number":1000001,"id":"`+randomText(reportIDBytes)+`","summary":{"v":1,"version":"2"}}`); !strings.Contains(rec.Body.String(), `"removed":true`) {
		t.Errorf("the stolen token still works: %d %s", rec.Code, rec.Body)
	}
}

func TestReplacedCodeIsAudited(t *testing.T) {
	home := newNode(t, "home", "core", "msp")
	id, _ := home.addClient("Harbour Dental", false)
	home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]bool{"confirms_itself": false})
	if n := home.count(`SELECT COUNT(*) FROM audit_logs WHERE event = $1 AND details::jsonb->>'reason' = 'replaced'`, auditCodeCancelled); n != 1 {
		t.Errorf("%d entries for the code that was replaced", n)
	}
	home.must(200, "DELETE", "/fleet/clients/"+id+"/code", nil)
	home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]bool{"confirms_itself": false})
	if n := home.audits(auditCodeCancelled); n != 2 {
		t.Errorf("%d entries, want one per cancelled code", n)
	}
}
