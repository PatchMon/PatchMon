package fleet

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func rawJoin(code string) joinRequest {
	c, _ := parseJoinCode(code)
	return joinRequest{Secret: c.secret, TokenHash: hashToken(randomText(secretBytes)), InstallID: uuid.NewString(), Summary: testSummary()}
}

func testSummary() summary {
	return summary{V: 1, Version: "2.2.0", Licence: licenceInfo{State: "active", Owner: "own"}, Hosts: hostCounts{Total: 5, Active30d: 5, Outdated: 2, Security: 1}, SecurityUpdates: 3}
}

func (n *node) public(path, token string, body any) reply {
	n.t.Helper()
	return n.request("POST", path, token, body, nil)
}

func TestRefusedCodesAllLookTheSame(t *testing.T) {
	home, bare := newNode(t, "home", "core", "msp"), newNode(t, "bare")

	unknown, _ := newJoinCode(home.host)
	_, expired := home.addClient("Expired", false)
	expiredCode, _ := parseJoinCode(expired)
	home.exec(`UPDATE msp_fleet_codes SET expires_at = NOW() - INTERVAL '1 second' WHERE secret_hash = $1`, expiredCode.hash())
	cancelledID, cancelled := home.addClient("Cancelled", false)
	home.must(200, "DELETE", "/fleet/clients/"+cancelledID+"/code", nil)
	home.wantStatus(cancelledID, statusNoCode)
	removedID, removed := home.addClient("Removed", false)
	home.must(200, "DELETE", "/fleet/clients/"+removedID, nil)
	usedID, used := home.addClient("Used", false)
	if out := home.public(joinPath, "", rawJoin(used)); out.status != 200 {
		t.Fatalf("first use: %d %s", out.status, out.body)
	}
	_, own := home.addClient("Own", false)
	ownJoin := rawJoin(own)
	ownJoin.InstallID, _ = home.lic.InstallID(t.Context())
	noModule, _ := newJoinCode(bare.host)
	bad := rawJoin(unknown)
	bad.TokenHash = "x"
	_, open := home.addClient("Open", false)
	padded, _ := json.Marshal(rawJoin(open))
	tooLarge := string(padded) + strings.Repeat(" ", smallBodyLimit)

	var want []byte
	for _, c := range []struct {
		name string
		on   *node
		path string
		body any
	}{
		{"unknown lookup", home, lookupPath, lookupRequest{Secret: rawJoin(unknown).Secret}},
		{"unknown", home, joinPath, rawJoin(unknown)},
		{"expired lookup", home, lookupPath, lookupRequest{Secret: rawJoin(expired).Secret}},
		{"expired", home, joinPath, rawJoin(expired)},
		{"cancelled lookup", home, lookupPath, lookupRequest{Secret: rawJoin(cancelled).Secret}},
		{"cancelled", home, joinPath, rawJoin(cancelled)},
		{"client removed", home, joinPath, rawJoin(removed)},
		{"used lookup", home, lookupPath, lookupRequest{Secret: rawJoin(used).Secret}},
		{"used by another", home, joinPath, rawJoin(used)},
		{"this very server", home, joinPath, ownJoin},
		{"malformed", home, joinPath, `{"secret":`},
		{"unknown field", home, joinPath, `{"secret":"x","extra":1}`},
		{"bad hash", home, joinPath, bad},
		{"too large", home, joinPath, tooLarge},
		{"no module", bare, joinPath, rawJoin(noModule)},
		{"no module lookup", bare, lookupPath, lookupRequest{Secret: rawJoin(noModule).Secret}},
		{"no token", home, reportPath, reportRequest{Number: 1, ID: randomText(reportIDBytes), Summary: testSummary()}},
		{"leave without a token", home, leavePath, `{}`},
	} {
		started := time.Now()
		out := c.on.public(c.path, "", c.body)
		took := time.Since(started)
		if want == nil {
			want = out.body
		}
		if out.status != http.StatusForbidden || out.code() != codeRefusedByHome || string(out.body) != string(want) {
			t.Errorf("%s: %d %s", c.name, out.status, out.body)
		}
		if took < 300*time.Millisecond || took > 800*time.Millisecond {
			t.Errorf("%s took %v", c.name, took)
		}
	}
	if n := home.count(`SELECT COUNT(*) FROM msp_fleet_members`); n != 1 {
		t.Errorf("%d members, want the one that joined", n)
	}
	home.wantStatus(usedID, statusConfirm)
}

func TestMemberKeepsAwayFromARefusedCode(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	unknown, _ := newJoinCode(home.host)
	if out := client.join(unknown); out.status != 422 || out.code() != "code_refused" {
		t.Fatalf("join: %d %s", out.status, out.body)
	}
	v := client.must(200, "GET", "/fleet-membership", nil)
	if v.json["state"] != "none" || v.get("join_error.code") != "code_refused" || v.get("join_error.home_host") != home.host {
		t.Fatalf("status: %s", v.body)
	}
	if out := client.join(unknown); out.status != 409 || out.code() != "code_used" {
		t.Fatalf("again: %d %s", out.status, out.body)
	}
	if client.audits(auditFleetJoinFailed) != 1 {
		t.Error("the failed join is not in the audit log")
	}
	_, good := home.addClient("Harbour Dental", false)
	client.mustJoin(good)
	if v := client.must(200, "GET", "/fleet-membership", nil); v.json["join_error"] != nil {
		t.Errorf("the old error stays after joining: %s", v.body)
	}
	if out := client.join(good); out.status != 409 || out.code() != "already_joined" {
		t.Errorf("join while joined: %d %s", out.status, out.body)
	}
	if out := client.api("POST", "/fleet-membership/join", map[string]string{"code": "pmjoin1_nonsense"}); out.status != 400 || out.code() != "code_invalid" {
		t.Errorf("malformed: %d %s", out.status, out.body)
	}
}

func TestOneCodeOneMemberAtTheSameMoment(t *testing.T) {
	home := newNode(t, "home", "core", "msp")
	id, code := home.addClient("Harbour Dental", false)
	c, _ := parseJoinCode(code)

	// Holding the code's row lines every join up behind it, so all of them have seen an unspent code when it is let go.
	hold, err := home.d.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Exec(t.Context(), `SELECT 1 FROM msp_fleet_codes WHERE secret_hash = $1 FOR UPDATE`, c.hash()); err != nil {
		t.Fatal(err)
	}
	const servers = 6
	var ok, refused atomic.Int64
	var wg sync.WaitGroup
	for range servers {
		wg.Go(func() {
			switch out := home.public(joinPath, "", rawJoin(code)); out.status {
			case 200:
				ok.Add(1)
			case 403:
				refused.Add(1)
			default:
				t.Errorf("%d %s", out.status, out.body)
			}
		})
	}
	waiting := func() int {
		return home.count(`SELECT COUNT(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`)
	}
	for deadline := time.Now().Add(10 * time.Second); waiting() < servers && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if n := waiting(); n != servers {
		t.Errorf("%d of %d joins are waiting", n, servers)
	}
	if err := hold.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if ok.Load() != 1 || refused.Load() != servers-1 {
		t.Errorf("%d joined, %d refused", ok.Load(), refused.Load())
	}
	if n := home.count(`SELECT COUNT(*) FROM msp_fleet_members WHERE client_id = $1`, id); n != 1 {
		t.Errorf("%d member rows", n)
	}
}

func TestTwoServersWithOneCode(t *testing.T) {
	home, first, second := newNode(t, "home", "core", "msp"), newNode(t, "first"), newNode(t, "second")
	id, code := home.addClient("Harbour Dental", false)
	var wg sync.WaitGroup
	results := make([]reply, 2)
	for i, n := range []*node{first, second} {
		wg.Go(func() { results[i] = n.join(code) })
	}
	wg.Wait()
	if s := results[0].status + results[1].status; s != 200+422 {
		t.Fatalf("%d %s and %d %s", results[0].status, results[0].body, results[1].status, results[1].body)
	}
	home.wantStatus(id, statusConfirm)
	if n := home.count(`SELECT COUNT(*) FROM msp_fleet_members`); n != 1 {
		t.Fatalf("%d members", n)
	}
}

func TestLostJoinAnswer(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	id, code := home.addClient("Harbour Dental", false)

	home.loseAnswers(joinPath, joinTries)
	if out := client.join(code); out.status != 502 || out.code() != "home_unreachable" {
		t.Fatalf("both answers lost: %d %s", out.status, out.body)
	}
	if client.state() != "joining" {
		t.Fatal("the attempt is not kept")
	}
	home.wantStatus(id, statusConfirm)
	home.direct()
	first := home.membershipID(id)
	client.mustJoin(code)
	if home.membershipID(id) != first || home.count(`SELECT COUNT(*) FROM msp_fleet_members`) != 1 || home.audits(auditMemberJoined) != 1 {
		t.Fatal("the repeat made another member")
	}
	client.report()
	home.confirm(id)
	home.wantStatus(id, statusOK)
}

func TestJoinRepeatIsBoundToTheToken(t *testing.T) {
	home := newNode(t, "home", "core", "msp")
	_, code := home.addClient("Harbour Dental", false)
	req := rawJoin(code)
	first := home.public(joinPath, "", req)
	if first.status != 200 {
		t.Fatalf("%d %s", first.status, first.body)
	}
	if again := home.public(joinPath, "", req); again.status != 200 || again.json["membership_id"] != first.json["membership_id"] {
		t.Fatalf("same token: %d %s", again.status, again.body)
	}
	other := req
	other.TokenHash = hashToken(randomText(secretBytes))
	if out := home.public(joinPath, "", other); out.status != 403 {
		t.Fatalf("another token with the same install ID: %d %s", out.status, out.body)
	}
	other = req
	other.InstallID = uuid.NewString()
	if out := home.public(joinPath, "", other); out.status != 403 {
		t.Fatalf("another install ID with the same token: %d %s", out.status, out.body)
	}
	advance(t, joinRepeatFor+time.Second)
	if out := home.public(joinPath, "", req); out.status != 403 {
		t.Fatalf("after ten minutes: %d %s", out.status, out.body)
	}
}

func TestMalformedAndOversizedReports(t *testing.T) {
	home := newNode(t, "home", "core", "msp")
	id, code := home.addClient("Harbour Dental", true)
	token := randomText(secretBytes)
	join := rawJoin(code)
	join.TokenHash = hashToken(token)
	if out := home.public(joinPath, "", join); out.status != 200 {
		t.Fatalf("%d %s", out.status, out.body)
	}
	edit := func(fn func(m, sum map[string]any)) string {
		b, _ := json.Marshal(reportRequest{Number: 1, ID: randomText(reportIDBytes), Summary: testSummary()})
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		fn(m, m["summary"].(map[string]any))
		b, _ = json.Marshal(m)
		return string(b)
	}
	labels := make([]labelTotals, maxLabels+1)
	for i := range labels {
		labels[i] = labelTotals{Label: fmt.Sprintf("c%d", i)}
	}
	for name, body := range map[string]string{
		"not JSON":             `hello`,
		"empty":                ``,
		"trailing content":     edit(func(_, _ map[string]any) {}) + `{}`,
		"unknown field":        edit(func(m, _ map[string]any) { m["hosts"] = []string{"web-1"} }),
		"unknown summary part": edit(func(_, s map[string]any) { s["hostnames"] = []string{"web-1"} }),
		"negative count":       edit(func(_, s map[string]any) { s["hosts"].(map[string]any)["total"] = -1 }),
		"huge count":           edit(func(_, s map[string]any) { s["security_updates"] = maxCount + 1 }),
		"count as text":        edit(func(_, s map[string]any) { s["security_updates"] = "3" }),
		"licence state":        edit(func(_, s map[string]any) { s["licence"].(map[string]any)["state"] = "gold" }),
		"licence owner":        edit(func(_, s map[string]any) { s["licence"].(map[string]any)["owner"] = "provided" }),
		"version":              edit(func(_, s map[string]any) { s["version"] = "<b>2</b>" }),
		"summary version":      edit(func(_, s map[string]any) { s["v"] = 2 }),
		"zero number":          edit(func(m, _ map[string]any) { m["number"] = 0 }),
		"short id":             edit(func(m, _ map[string]any) { m["id"] = "abc" }),
		"script address":       edit(func(m, _ map[string]any) { m["address"] = "javascript:alert(1)" }),
		"address with a path":  edit(func(m, _ map[string]any) { m["address"] = "https://a.example/login" }),
		"label text":           edit(func(_, s map[string]any) { s["labels"] = []labelTotals{{Label: "a\u202eb"}} }),
		"too many labels":      edit(func(_, s map[string]any) { s["labels"] = labels }),
		"oversized":            edit(func(_, _ map[string]any) {}) + strings.Repeat(" ", reportBodyLimit),
	} {
		if out := home.public(reportPath, token, body); out.status != 403 || out.code() != codeRefusedByHome {
			t.Errorf("%s: %d %s", name, out.status, out.body)
		}
	}
	v := home.wantStatus(id, statusOK)
	if v.get("client.member.paused") != nil || home.count(`SELECT report_number FROM msp_fleet_members`) != 0 {
		t.Fatalf("a refused report changed the member: %s", v.body)
	}
	good := edit(func(_, s map[string]any) { s["labels"] = []labelTotals{{Label: "Acme Bakery", Hosts: 4}} })
	if out := home.public(reportPath, token, good); out.status != 200 || string(out.body) != "{\"report_interval\":300}\n" {
		t.Fatalf("a good report: %d %s", out.status, out.body)
	}
	if home.count(`SELECT COUNT(*) FROM msp_fleet_members WHERE labels->0->>'label' = 'Acme Bakery'`) != 1 {
		t.Error("labels are not kept")
	}
}

func TestMemberTrustsOnlyAProperHome(t *testing.T) {
	client := newNode(t, "client")
	var followed atomic.Int64
	serveTLS(t, "elsewhere.example.test", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		followed.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"x","membership_id":"` + uuid.NewString() + `","report_interval":300}`))
	}), nil)
	wrongName := world.cert("other.example.test")
	selfSigned := newFakeNet().cert("selfsigned.example.test")
	answer := func(status int, contentType, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", contentType)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	const good = `{"name":"x","membership_id":"5a0c0c3e-6f0a-4a63-9a53-6f0f4d3c1f10","report_interval":300}`
	serveTLS(t, "redirect.example.test", http.RedirectHandler("https://elsewhere.example.test/api/v1/fleet-link/join", http.StatusTemporaryRedirect), nil)
	serveTLS(t, "wrongname.example.test", answer(200, "application/json", good), &wrongName)
	serveTLS(t, "selfsigned.example.test", answer(200, "application/json", good), &selfSigned)
	serveTLS(t, "html.example.test", answer(200, "text/html", good), nil)
	serveTLS(t, "huge.example.test", answer(200, "application/json", `{"name":"`+strings.Repeat("a", answerLimit)+`"}`), nil)
	serveTLS(t, "waf.example.test", answer(403, "application/json", `{"code":"blocked"}`), nil)
	serveTLS(t, "nothing.example.test", answer(200, "application/json", `{"name":"x"}`), nil)
	world.set("private.example.test", "", netip.MustParseAddr("127.0.0.1"))
	for _, host := range []string{"redirect", "wrongname", "selfsigned", "html", "huge", "waf", "nothing", "private", "missing"} {
		text, _ := newJoinCode(host + ".example.test")
		out := client.join(text)
		if out.status != 502 || out.code() != "home_unreachable" || strings.Contains(string(out.body), "blocked") || strings.Contains(string(out.body), "certificate") {
			t.Errorf("%s: %d %s", host, out.status, out.body)
		}
		client.exec(`DELETE FROM msp_fleet_homes`)
	}
	if followed.Load() != 0 {
		t.Error("a redirect was followed")
	}
	if text, _ := newJoinCode("ok.example.test"); true {
		serveTLS(t, "ok.example.test", answer(200, "application/json", good), nil)
		client.mustJoin(text)
	}
}

func TestAddressPolicy(t *testing.T) {
	l := listenOnly(t)
	var accepted atomic.Int64
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			_ = c.Close()
		}
	}()
	_, port, _ := strings.Cut(l.Addr().String(), ":")
	at := func(ip string) network {
		return network{lookup: func(_ context.Context, _ string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr(ip)}, nil
		}}
	}
	for _, c := range []struct {
		ip            string
		shared, alone bool
	}{
		{"93.184.215.14", true, true}, {"10.0.0.5", false, true}, {"192.168.1.10", false, true}, {"100.64.1.1", false, true}, {"fd12::1", false, true},
		{"127.0.0.1", false, false}, {"::1", false, false}, {"169.254.169.254", false, false}, {"fe80::1", false, false}, {"0.0.0.0", false, false},
		{"fd00:ec2::254", false, false}, {"::ffff:127.0.0.1", false, false}, {"224.0.0.1", false, false},
	} {
		addr := netip.MustParseAddr(c.ip)
		if got := testUnit.allowedAddresses(true)(addr); got != c.shared {
			t.Errorf("%s from a shared server: %v", c.ip, got)
		}
		if got := testUnit.allowedAddresses(false)(addr); got != c.alone {
			t.Errorf("%s from a self-hosted server: %v", c.ip, got)
		}
	}
	for _, multi := range []bool{true, false} {
		err := homeClient{net: at("127.0.0.1"), allow: testUnit.allowedAddresses(multi)}.post(t.Context(), "home.example.test:"+port, lookupPath, "", lookupRequest{}, &lookupAnswer{})
		if err == nil || !strings.Contains(err.Error(), "not allowed") {
			t.Errorf("loopback: %v", err)
		}
	}
	if accepted.Load() != 0 {
		t.Error("a refused address was dialled")
	}
}

func TestJoinCodeText(t *testing.T) {
	text, want := newJoinCode("patchmon.example-msp.example:8443")
	if got, ok := parseJoinCode("  " + text + "\n"); !ok || got != want {
		t.Fatalf("round trip: %+v %v", got, ok)
	}
	for i := range text {
		b := []byte(text)
		b[i] ^= 1
		if got, ok := parseJoinCode(string(b)); ok {
			t.Fatalf("one changed character at %d still gives %+v", i, got)
		}
	}
	for _, host := range []string{"", "UPPER.example", "a.example:443", "a.example/path", "user@a.example", "a b", "a.example:0", "a.example:70000", "[::1", "fe80::1%eth0"} {
		if _, ok := parseJoinCode(joinCode{secret: randomText(secretBytes), host: host}.text()); ok {
			t.Errorf("host %q accepted", host)
		}
	}
	sum := sha256.Sum256([]byte("abc"))
	if hashToken("abc") != hex.EncodeToString(sum[:]) {
		t.Error("the token hash is not plain SHA-256, as the contract says")
	}
}

func TestCleanAddress(t *testing.T) {
	for raw, want := range map[string]string{
		"https://a.example": "https://a.example", "https://A.example:443/": "https://a.example", "https://a.example:8443": "https://a.example:8443",
		"http://10.0.0.5:3000": "http://10.0.0.5:3000", "http://a.example:80": "http://a.example", "http://a.example:443": "http://a.example:443", "https://a.example:80": "https://a.example:80",
		"https://[2001:db8::1]:8443": "https://[2001:db8::1]:8443", "http://[2001:db8::1]": "http://[2001:db8::1]",
		"http://localhost:3000": "", "https://127.0.0.1": "", "https://a.example/x": "", "https://a.example?x": "", "https://a.example#x": "", "https://u:p@a.example": "",
		"ftp://a.example": "", "javascript:alert(1)": "", "": "", "a.example": "",
	} {
		if got := cleanAddress(raw); got != want {
			t.Errorf("%q: %q, want %q", raw, got, want)
		}
		if want != "" && cleanAddress(want) != want {
			t.Errorf("%q changes when cleaned twice", want)
		}
	}
}

func TestRateLimitIsPerAddress(t *testing.T) {
	home := newNode(t, "home", "core", "msp")
	post := func(addr string) int {
		req := httptest.NewRequest("POST", "/api/v1"+lookupPath, strings.NewReader(`{`))
		req.RemoteAddr = addr
		rec := httptest.NewRecorder()
		home.h.ServeHTTP(rec, req)
		return rec.Code
	}
	key := "ratelimit:fleet-link:198.51.100.7"
	if post("198.51.100.7:1") != 403 {
		t.Fatal("the first request was not served")
	}
	if !home.redis.Exists(key) {
		t.Fatalf("no bucket %s: %v", key, home.redis.Keys())
	}
	_ = home.redis.Set(key, "300")
	home.redis.SetTTL(key, time.Minute)
	if got := post("198.51.100.7:1"); got != http.StatusTooManyRequests {
		t.Errorf("over the limit: %d", got)
	}
	if got := post("198.51.100.8:1"); got != http.StatusForbidden {
		t.Errorf("another address: %d", got)
	}
	if got, _ := home.redis.Get("ratelimit:context:fleet-link"); got != "2" {
		t.Errorf("a limited address still used the context's allowance: %s", got)
	}
}
