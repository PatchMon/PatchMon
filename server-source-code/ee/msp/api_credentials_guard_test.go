package msp_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (w *apiWorld) groupsOf(host string) string {
	return w.text(`SELECT COALESCE(string_agg(host_group_id, ',' ORDER BY host_group_id), '') FROM host_group_memberships WHERE host_id = $1`, host)
}

func TestAnEditChangesEverythingOrNothing(t *testing.T) {
	w := newAPIWorld(t)
	c := w.credential("editor", w.staffID, everyScope())
	host := w.alpha.hosts[0]
	groups, name := w.groupsOf(host), w.text(`SELECT friendly_name FROM hosts WHERE id = $1`, host)
	w.exec(`CREATE FUNCTION refuse_note() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.notes = 'refuse' THEN RAISE 'refused'; END IF; RETURN NEW; END $$`)
	w.exec(`CREATE TRIGGER refuse_note BEFORE UPDATE ON hosts FOR EACH ROW EXECUTE FUNCTION refuse_note()`)
	for want, body := range map[int]map[string]any{
		http.StatusBadRequest:          {"host_group_ids": []string{}, "friendly_name": "a\x00b"},
		http.StatusInternalServerError: {"host_group_ids": []string{}, "friendly_name": "changed", "notes": "refuse"},
	} {
		if rec := c.do(http.MethodPatch, "/hosts/"+host, body); rec.Code != want {
			t.Errorf("%v: %d %s", body, rec.Code, rec.Body)
		}
	}
	for _, body := range []map[string]any{{"host_group_ids": []string{uuid.NewString()}, "friendly_name": "changed"}, {"friendly_name": "changed", "notes": strings.Repeat("x", 10001)}, {"friendly_name": "", "host_group_ids": []string{}}} {
		if rec := c.do(http.MethodPatch, "/hosts/"+host, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%.80v: %d %s", body, rec.Code, rec.Body)
		}
	}
	if g, n := w.groupsOf(host), w.text(`SELECT friendly_name FROM hosts WHERE id = $1`, host); g != groups || n != name {
		t.Errorf("after refused edits: groups %s, name %s", g, n)
	}
	deep := json.RawMessage(strings.Repeat("[", 200) + strings.Repeat("]", 200))
	if rec := c.do(http.MethodPatch, "/hosts/"+host, map[string]any{"friendly_name": "changed", "more": deep}); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("a deeply nested body: %d %s", rec.Code, rec.Body)
	}
	before := w.text(`SELECT COUNT(*)::text FROM hosts`)
	if rec := c.do(http.MethodPost, "/hosts", map[string]any{"friendly_name": "x", "host_group_ids": []string{w.alpha.groupID, uuid.NewString()}}); rec.Code != http.StatusBadRequest || w.text(`SELECT COUNT(*)::text FROM hosts`) != before {
		t.Errorf("create with an unknown group: %d %s", rec.Code, rec.Body)
	}
	if n := w.text(`SELECT hosts_created_today::text FROM auto_enrollment_tokens WHERE id = $1`, c.id); n != "0" {
		t.Errorf("a refused create counted: %s", n)
	}
}

func TestEveryFilterCanBeEmpty(t *testing.T) {
	w := newAPIWorld(t, "pmvas")
	creds := map[string]*apiCredential{"all": w.credential("all", w.staffID, everyScope()), "limited": w.credential("limited", w.staffID, everyScope(), w.alpha.groupID)}
	var spec struct {
		Paths map[string]map[string]struct {
			Parameters []struct{ Name, In string }
		}
	}
	if err := json.Unmarshal(w.do("", http.MethodGet, "/api/v1/openapi.json", "").Body.Bytes(), &spec); err != nil {
		t.Fatal(err)
	}
	tried := 0
	for _, route := range w.scopedRoutes() {
		if route.method != http.MethodGet {
			continue
		}
		for _, p := range spec.Paths["/api"+route.pattern]["get"].Parameters {
			if p.In != "query" {
				continue
			}
			tried++
			for name, c := range creds {
				w.redis.FlushAll()
				path := w.alpha.path(route.pattern)
				_, _, without := c.get(path)
				if code, _, body := c.get(path + "?" + p.Name + "="); code != http.StatusOK || body != without && route.Resource != "patching" {
					t.Errorf("%s: %s?%s=: %d %s", name, route.pattern, p.Name, code, body)
				}
				for _, bad := range []string{"%00", "%ff"} {
					if code, _, body := c.get(path + "?" + p.Name + "=" + bad); code != http.StatusBadRequest {
						t.Errorf("%s: %s?%s=%s: %d %s", name, route.pattern, p.Name, bad, code, body)
					}
				}
				if code, _, body := c.get(path + "?" + p.Name + "=true"); code >= 500 {
					t.Errorf("%s: %s?%s=true: %d %s", name, route.pattern, p.Name, code, body)
				}
			}
		}
	}
	if tried < 50 {
		t.Errorf("only %d filters", tried)
	}
	for _, path := range []string{"/hosts/%ff/info", "/packages/%00", "/vulnerabilities/cves/%ff", "/policies/%ff"} {
		if code, _, body := creds["all"].get(path); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", path, code, body)
		}
	}
	if code, _, _ := creds["all"].get("/packages/%2500"); code != http.StatusNotFound {
		t.Errorf("/packages/%%2500: %d", code)
	}
	unknown := uuid.NewString()
	for _, path := range []string{"/hosts/" + unknown + "/compliance/trends", "/hosts/" + unknown + "/vulnerabilities"} {
		for name, c := range creds {
			if code, _, body := c.get(path); code != http.StatusNotFound {
				t.Errorf("%s, unknown host %s: %d %s", name, path, code, body)
			}
		}
	}
}

func TestHeavyReadsAreKeptForEachLimitAndCounted(t *testing.T) {
	w := newAPIWorld(t, "pmvas")
	all, same := w.credential("all", w.staffID, everyScope()), w.credential("same", w.staffID, everyScope())
	alpha, beta := w.credential("alpha", w.staffID, everyScope(), w.alpha.groupID), w.credential("beta", w.staffID, everyScope(), w.beta.groupID)
	for _, path := range []string{"/compliance/rules", "/compliance/summary", "/vulnerabilities/cves", "/vulnerabilities/packages", "/vulnerabilities/summary", "/packages", "/alerts"} {
		_, _, a := alpha.get(path)
		_, _, b := beta.get(path)
		_, _, everything := all.get(path)
		if strings.Contains(a, "betamark") || strings.Contains(b, "alphamark") || a == everything {
			t.Errorf("%s: alpha %s\nbeta %s", path, a, b)
		}
	}
	_, _, before := all.get("/compliance/rules")
	w.exec(`UPDATE compliance_rules SET title = 'changed'`)
	if _, _, body := same.get("/compliance/rules"); body != before {
		t.Errorf("an equal request was worked out again: %s", body)
	}
	if _, _, body := all.get("/compliance/rules?limit=200"); !strings.Contains(body, "changed") {
		t.Errorf("other parameters got a kept answer: %s", body)
	}
	w.exec(`UPDATE users SET is_active = false WHERE id = $1`, w.staffID)
	if code, _, _ := same.get("/compliance/rules"); code != http.StatusForbidden {
		t.Errorf("a kept answer went out without the owner check: %d", code)
	}
	w.exec(`UPDATE users SET is_active = true WHERE id = $1`, w.staffID)

	_, out, _ := all.get("/compliance/summary")
	hosts := out["hosts_total"].(float64)
	if rec := all.do(http.MethodDelete, "/hosts/"+w.beta.hosts[1], nil); rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if _, out, body := all.get("/compliance/summary"); out["hosts_total"] != hosts-1 {
		t.Errorf("after a deleted host, %v hosts before: %s", hosts, body)
	}

	w.redis.FlushAll()
	for i := range 60 {
		if code, _, body := same.get("/compliance/summary"); code != http.StatusOK {
			t.Fatalf("heavy read %d: %d %s", i, code, body)
		}
	}
	if rec := same.do(http.MethodGet, "/vulnerabilities/summary", nil); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("heavy read 61: %d %s", rec.Code, rec.Body)
	}
	if code, _, _ := same.get("/packages"); code != http.StatusOK {
		t.Errorf("a usual read after too many heavy ones: %d", code)
	}
}

func TestWithoutRedisReadsGoOnAndWritesDoNothing(t *testing.T) {
	w := newAPIWorld(t)
	c := w.credential("all", w.staffID, everyScope())
	w.redis.Close()
	if code, _, body := c.get("/hosts"); code != http.StatusOK {
		t.Errorf("read: %d %s", code, body)
	}
	host := w.alpha.hosts[0]
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		if rec := c.do(method, "/hosts/"+host, map[string]any{"friendly_name": "changed"}); rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
			t.Errorf("%s: %d %s", method, rec.Code, rec.Body)
		}
	}
	if w.text(`SELECT friendly_name FROM hosts WHERE id = $1`, host) != "alphamark-host" || w.text(`SELECT COUNT(*)::text FROM audit_logs WHERE event = 'api_credential_write' AND NOT success`) != "2" {
		t.Error("a write without Redis did something or has no audit entry")
	}
	wrong := &apiCredential{r: w.rig, auth: "Basic " + base64.StdEncoding.EncodeToString([]byte("key-"+c.id+":wrong")), from: "203.0.113.9:1"}
	got := map[int]int{}
	for range 65 {
		code, _, _ := wrong.get("/hosts")
		got[code]++
	}
	if got[http.StatusUnauthorized] != 60 || got[http.StatusTooManyRequests] != 5 {
		t.Errorf("failed sign-ins without Redis: %v", got)
	}
}

func TestFailedSignInsAreCountedPerNetworkAndKey(t *testing.T) {
	w := newAPIWorld(t)
	good := w.credential("good", w.staffID, everyScope())
	try := func(key, secret, from string) (int, string) {
		c := &apiCredential{r: w.rig, auth: "Basic " + base64.StdEncoding.EncodeToString([]byte(key+":"+secret)), from: from}
		code, _, body := c.get("/hosts")
		return code, body
	}
	got := map[int]int{}
	codes := make(chan int, 80)
	for i := range 80 {
		go func() {
			code, _ := try("key-"+good.id, "wrong", fmt.Sprintf("[2001:db8:1:2::%x]:1000", i+1))
			codes <- code
		}()
	}
	for range 80 {
		got[<-codes]++
	}
	if got[http.StatusUnauthorized] != 60 || got[http.StatusTooManyRequests] != 20 {
		t.Errorf("80 wrong secrets at once from one IPv6 network: %v", got)
	}
	if code, body := try("key-"+good.id, testPassword, "[2001:db8:1:3::1]:1000"); code != http.StatusOK {
		t.Errorf("another network: %d %s", code, body)
	}
	other := w.credential("other", w.staffID, everyScope())
	if code, body := try("key-"+other.id, testPassword, "[2001:db8:1:2::1]:1000"); code != http.StatusOK {
		t.Errorf("another credential behind the same network: %d %s", code, body)
	}
	for i := range 300 {
		try(fmt.Sprint("nobody", i), "wrong", "203.0.113.7:1000")
	}
	if code, _ := try("nobody-else", "wrong", "203.0.113.7:1000"); code != http.StatusTooManyRequests {
		t.Errorf("failed sign-in 301 of an address: %d", code)
	}
	known := w.credential("known", w.staffID, everyScope())
	if code, body := try("key-"+known.id, testPassword, "203.0.113.8:1000"); code != http.StatusOK {
		t.Errorf("a first sign-in: %d %s", code, body)
	}
	for range 65 {
		try("key-"+known.id, "wrong", "203.0.113.8:1000")
	}
	busy := make(chan int, 60)
	for range 60 {
		go func() {
			code, _ := try("key-"+known.id, testPassword, "203.0.113.8:1000")
			busy <- code
		}()
	}
	for range 60 {
		if code := <-busy; code != http.StatusOK {
			t.Errorf("a credential that signed in before, after 65 wrong secrets, with 60 requests at once: %d", code)
		}
	}
	start := time.Now()
	if code, _ := try("key-"+known.id, "wrong", "203.0.113.8:1000"); code != http.StatusTooManyRequests || time.Since(start) > time.Second {
		t.Errorf("over the limit: %d after %s", code, time.Since(start))
	}

	fresh := w.credential("fresh", w.staffID, everyScope())
	for range 60 {
		go func() {
			code, _ := try("key-"+fresh.id, testPassword, "203.0.113.11:1")
			busy <- code
		}()
	}
	for range 60 {
		if code := <-busy; code != http.StatusOK {
			t.Errorf("a new credential that starts with 60 requests at once: %d", code)
		}
	}
	w.exec(`UPDATE auto_enrollment_tokens SET is_active = false WHERE id = $1`, other.id)
	disabled := map[int]int{}
	for range 65 {
		code, _ := try("key-"+other.id, testPassword, "203.0.113.12:1")
		disabled[code]++
	}
	if disabled[http.StatusUnauthorized] != 60 || disabled[http.StatusTooManyRequests] != 5 {
		t.Errorf("the right secret of a disabled key, 65 times: %v", disabled)
	}

	_, unknown := try("nobody", "wrong", "203.0.113.10:1")
	w.exec(`UPDATE auto_enrollment_tokens SET is_active = false WHERE id = $1`, other.id)
	if _, body := try("key-"+other.id, "wrong", "203.0.113.10:1"); body != unknown {
		t.Errorf("a wrong secret of a disabled key answers %s, an unknown key %s", body, unknown)
	}
	if code, body := try("key-"+other.id, testPassword, "203.0.113.10:1"); code != http.StatusUnauthorized || !strings.Contains(body, "disabled") {
		t.Errorf("the right secret of a disabled key: %d %s", code, body)
	}
	w.exec(`UPDATE auto_enrollment_tokens SET is_active = true, expires_at = NOW() - interval '1 day' WHERE id = $1`, other.id)
	if code, body := try("key-"+other.id, testPassword, "203.0.113.10:1"); code != http.StatusUnauthorized || !strings.Contains(body, "expired") {
		t.Errorf("the right secret of an expired key: %d %s", code, body)
	}
}

func TestOnlyARoleWithTheScopesMakesACredentialWider(t *testing.T) {
	w := newAPIWorld(t)
	w.insert("role_permissions", map[string]any{"id": uuid.NewString(), "role": "settingsonly", "updated_at": time.Now().UTC(), "can_manage_settings": true, "can_view_hosts": false, "can_view_packages": false})
	w.user("settingsonly", "settingsonly", "")
	settings, boss := w.login("settingsonly"), w.login(staff+"-admin")
	c := w.credential("admins", w.staffID, everyScope())
	reset := func() {
		w.exec(`UPDATE auto_enrollment_tokens SET is_active = false, expires_at = '2027-01-10', allowed_ip_ranges = '{10.9.0.0/16}', allowed_host_group_ids = $2 WHERE id = $1`, c.id, []string{w.alpha.groupID})
	}
	state := func() string {
		return w.text(`SELECT concat_ws('|', is_active, expires_at, allowed_ip_ranges, allowed_host_group_ids) FROM auto_enrollment_tokens WHERE id = $1`, c.id)
	}
	edits := func() string {
		return w.text(`SELECT COUNT(*)::text FROM audit_logs WHERE event = 'api_credential_changed' AND details::jsonb ->> 'credential_id' = $1`, c.id)
	}
	for body, wider := range map[string]bool{
		`{"is_active":true}`:                                    true,
		`{"expires_at":""}`:                                     true,
		`{"expires_at":"2027-02-01T00:00:00Z"}`:                 true,
		`{"allowed_ip_ranges":[]}`:                              true,
		`{"allowed_ip_ranges":["10.0.0.0/8"]}`:                  true,
		`{"allowed_ip_ranges":["10.9.1.1","192.0.2.1"]}`:        true,
		`{"all_hosts":true}`:                                    true,
		`{"allowed_ip_ranges":["0.0.0.0/00"]}`:                  true,
		`{"allowed_ip_ranges":["0.0.0.0/0"]}`:                   true,
		`{"allowed_ip_ranges":["::ffff:0:0/96"]}`:               true,
		`{"allowed_ip_ranges":["::/0"]}`:                        true,
		`{"allowed_ip_ranges":["10.9.0.0/016"]}`:                false,
		`{"allowed_ip_ranges":["::ffff:10.9.1.1", ""]}`:         false,
		`{"allowed_ip_ranges":["10.9.1.0/24","10.9.200.7"]}`:    false,
		`{"expires_at":"2027-01-05T00:00:00Z"}`:                 false,
		`{"is_active":false,"token_name":"still switched off"}`: false,
	} {
		reset()
		before, audited := state(), edits()
		rec := w.do(settings, http.MethodPatch, "/api/v1/auto-enrollment/tokens/"+c.id, body)
		if wider && (rec.Code != http.StatusForbidden || state() != before || edits() != audited) || !wider && (rec.Code != http.StatusOK || edits() == audited) {
			t.Errorf("%s without the permissions: %d %s", body, rec.Code, rec.Body)
		}
		reset()
		if rec := w.do(boss, http.MethodPatch, "/api/v1/auto-enrollment/tokens/"+c.id, body); rec.Code != http.StatusOK {
			t.Errorf("%s by an administrator: %d %s", body, rec.Code, rec.Body)
		}
	}
	reset()
	kept := state()
	for _, list := range []string{`["nonsense"]`, `["10.9.1.1","10.9.1.300"]`, `["10.0.0.0/33"]`, `[" ", ""]`} {
		if rec := w.do(boss, http.MethodPatch, "/api/v1/auto-enrollment/tokens/"+c.id, `{"allowed_ip_ranges":`+list+`}`); rec.Code != http.StatusBadRequest || state() != kept {
			t.Errorf("edit to %s: %d %s", list, rec.Code, rec.Body)
		}
		if rec := w.do(boss, http.MethodPost, "/api/v1/auto-enrollment/tokens", `{"token_name":"x","all_hosts":true,"metadata":{"integration_type":"api"},"allowed_ip_ranges":`+list+`}`); rec.Code != http.StatusBadRequest {
			t.Errorf("create with %s: %d %s", list, rec.Code, rec.Body)
		}
	}
	rec := w.do(boss, http.MethodPost, "/api/v1/auto-enrollment/tokens", `{"token_name":"made","all_hosts":true,"metadata":{"integration_type":"api"},"scopes":{"host":["get"]}}`)
	var made struct {
		Token struct {
			ID     string `json:"id"`
			Secret string `json:"token_secret"`
		} `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &made); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	w.do(boss, http.MethodDelete, "/api/v1/auto-enrollment/tokens/"+made.Token.ID, "")
	if got := w.text(`SELECT string_agg(event, ' ' ORDER BY event) FROM audit_logs WHERE details::jsonb ->> 'credential_id' = $1 AND details::jsonb ->> 'credential_name' = 'made' AND user_id = $2`, made.Token.ID, w.staffID); got != "api_credential_created api_credential_deleted" {
		t.Errorf("audit entries: %s", got)
	}
	if n := w.text(`SELECT COUNT(*)::text FROM audit_logs WHERE position($1 IN details) > 0`, made.Token.Secret); n != "0" {
		t.Error("the audit log holds a secret")
	}
}

func TestALimitedCredentialDoesNotLearnOfOtherGroups(t *testing.T) {
	w := newAPIWorld(t)
	host, now := w.alpha.hosts[0], time.Now().UTC()
	other, pol := uuid.NewString(), uuid.NewString()
	w.insert("host_groups", map[string]any{"id": other, "name": "SecretGroup", "created_at": now, "updated_at": now})
	w.insert("host_group_memberships", map[string]any{"id": uuid.NewString(), "host_id": host, "host_group_id": other})
	w.insert("policies", map[string]any{"id": pol, "name": "strong", "priority": -100, "settings": `{"version": 1, "approval":{"approver_must_differ":true}}`})
	w.insert("policy_assignments", map[string]any{"id": uuid.NewString(), "policy_id": pol, "target_type": "group", "target_id": other})
	for _, typ := range []string{"guest_snapshot_overdue", "guest_storage_high", "guest_snapshot_stuck"} {
		w.insert("alerts", map[string]any{"id": uuid.NewString(), "type": typ, "severity": "warning", "title": "on SecretNode", "message": "SecretGuest on SecretNode", "metadata": `{"host_id":"` + host + `"}`, "updated_at": now})
	}
	w.exec(`UPDATE docker_images SET last_checked = '2031-05-05', created_at = '2031-05-05'`)
	c, all := w.credential("limited", w.staffID, everyScope(), w.alpha.groupID), w.credential("all", w.staffID, everyScope())

	_, _, missing := c.get("/hosts?hostgroup=NoSuchGroup")
	if _, _, got := c.get("/hosts?hostgroup=SecretGroup"); got != strings.ReplaceAll(missing, "NoSuchGroup", "SecretGroup") {
		t.Errorf("a group outside the limit answers %s, an unknown one %s", got, missing)
	}
	if _, out, body := c.get("/hosts?hostgroup=" + url.QueryEscape("alphamark-group,SecretGroup")); total(out) != 2 {
		t.Errorf("its own group with another: %s", body)
	}
	if _, _, got := c.get("/hosts?hostgroup=" + other); got != strings.ReplaceAll(missing, "NoSuchGroup", other) {
		t.Errorf("the ID of a group outside the limit answers %s", got)
	}
	for _, path := range []string{"/hosts/" + host + "/effective_policy", "/alerts", "/hosts", "/hosts/" + host + "/info"} {
		code, _, body := c.get(path)
		if code != http.StatusOK || strings.Contains(body, "Secret") || strings.Contains(body, other) {
			t.Errorf("%s: %d %s", path, code, body)
		}
		if _, _, body := all.get(path); !strings.Contains(body, "Secret") {
			t.Errorf("%s without a limit: %s", path, body)
		}
	}
	if code, _, body := c.get("/docker/images"); code != http.StatusOK || strings.Contains(body, "2031") {
		t.Errorf("times from other hosts: %d %s", code, body)
	}
}

func TestACredentialDeletesAGroupOnlyWhenItMayGiveLaterHostsTheDefaultPolicy(t *testing.T) {
	w := newAPIWorld(t)
	group, pol, now := uuid.NewString(), uuid.NewString(), time.Now().UTC()
	w.exec(`UPDATE policies SET settings = '{"version":1,"schedule":{"trigger":"on_available"},"reboot":{"reboot_policy":"always"}}' WHERE is_default`)
	w.insert("host_groups", map[string]any{"id": group, "name": "by-hand", "created_at": now, "updated_at": now})
	w.insert("policies", map[string]any{"id": pol, "name": "by hand", "priority": -100, "settings": `{"version":1,"schedule":{"trigger":"manual"}}`})
	w.insert("policy_assignments", map[string]any{"id": uuid.NewString(), "policy_id": pol, "target_type": "group", "target_id": group})
	pointing := w.credential("pointing", w.staffID, map[string][]string{"host": {"get"}})
	w.exec(`UPDATE auto_enrollment_tokens SET default_host_group_id = $2 WHERE id = $1`, pointing.id, group)
	for _, c := range []struct {
		name   string
		scopes map[string][]string
		code   int
		says   string
	}{
		{"groups", map[string][]string{"host_group": {"manage"}}, http.StatusForbidden, "needs the scope patching:run"},
		{"patching", map[string][]string{"host_group": {"manage"}, "patching": {"run"}}, http.StatusForbidden, "needs the scope reboot:run"},
		{"rebooting", map[string][]string{"host_group": {"manage"}, "patching": {"run"}, "reboot": {"run"}}, http.StatusOK, ""},
	} {
		rec := w.credential(c.name, w.staffID, c.scopes).do(http.MethodDelete, "/host_groups/"+group, nil)
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.says) {
			t.Errorf("%s: %d %s, want %d %s", c.name, rec.Code, rec.Body, c.code, c.says)
		}
	}
}

func TestAHostThatLeavesTheGroupDuringAWriteIsNotChanged(t *testing.T) {
	w := newAPIWorld(t, "pmvas")
	c := w.credential("limited", w.staffID, everyScope(), w.alpha.groupID)
	host, ctx := w.alpha.hosts[0], context.Background()
	for _, route := range w.scopedRoutes() {
		if route.method == http.MethodGet || route.Limit != "host" {
			continue
		}
		w.redis.FlushAll()
		w.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, uuid.NewString(), host, w.alpha.groupID)
		before := w.text(`SELECT md5((SELECT string_agg(t::text, '' ORDER BY id) FROM hosts t) || (SELECT string_agg(t::text, '' ORDER BY id) FROM alerts t))`)
		tx, err := w.d.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM host_group_memberships WHERE host_id = $1 AND host_group_id = $2`, host, w.alpha.groupID); err != nil {
			t.Fatal(err)
		}
		done := make(chan string, 1)
		go func() {
			rec := c.do(route.method, w.alpha.path(route.pattern), map[string]any{"host_group_ids": []string{w.alpha.groupID}, "friendly_name": "raced", "notes": "raced", "action": "resolved"})
			done <- fmt.Sprint(rec.Code, " ", rec.Body)
		}()
		waiting := false
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && !waiting; time.Sleep(10 * time.Millisecond) {
			waiting = w.text(`SELECT COUNT(*)::text FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) != "0"
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		answer := <-done
		after := w.text(`SELECT md5((SELECT string_agg(t::text, '' ORDER BY id) FROM hosts t) || (SELECT string_agg(t::text, '' ORDER BY id) FROM alerts t))`)
		if !waiting || !strings.HasPrefix(answer, "404 ") || after != before || strings.Contains(w.groupsOf(host), w.alpha.groupID) {
			t.Errorf("%s %s: waited %v, %s, changed %v", route.method, route.pattern, waiting, answer, after != before)
		}
	}
}

func TestAWriteScopeDoesNotRead(t *testing.T) {
	w := newAPIWorld(t)
	host, alert := w.alpha.hosts[0], w.alpha.params["alertId"]
	w.exec(`UPDATE hosts SET notes = 'TOPSECRET', ip = '10.1.2.3', compliance_scanner_status = '{"openscap":{"available":true},"status":"ready"}', compliance_openscap_enabled = true WHERE id = $1`, host)
	only := func(resource, action string) *apiCredential {
		return w.credential(resource, w.staffID, map[string][]string{resource: {action}})
	}
	for _, c := range []struct {
		with         *apiCredential
		method, path string
		body         map[string]any
		want         string
	}{
		{only("host", "edit"), http.MethodPatch, "/hosts/" + host, map[string]any{"friendly_name": "x"}, `{"host":{"friendly_name":"x","id":"` + host + `"}}`},
		{only("alert", "manage"), http.MethodPost, "/alerts/" + alert + "/action", map[string]any{"action": "acknowledged"}, `{"id":"` + alert + `","last_action":"acknowledged"}`},
		{only("alert", "manage"), http.MethodPost, "/alerts/" + alert + "/unassign", nil, `{"assigned_to_user_id":null,"id":"` + alert + `"}`},
		{only("host_group", "manage"), http.MethodPatch, "/host_groups/" + w.alpha.groupID, map[string]any{"color": "#111111"}, `{"host_group":{"color":"#111111","id":"` + w.alpha.groupID + `"}}`},
		{only("docker", "check"), http.MethodPost, "/docker/image_checks", nil, `{"hosts_asked":0}`},
	} {
		rec := c.with.do(c.method, c.path, c.body)
		if got := strings.TrimSpace(rec.Body.String()); got != c.want || rec.Code >= 300 {
			t.Errorf("%s %s: %d %s, want %s", c.method, c.path, rec.Code, got, c.want)
		}
	}
	rec := only("host", "create").do(http.MethodPost, "/hosts", map[string]any{"friendly_name": "new", "host_group_ids": []string{w.alpha.groupID}})
	if rec.Code != http.StatusCreated || strings.Contains(rec.Body.String(), "alphamark") || !strings.Contains(rec.Body.String(), w.alpha.groupID) {
		t.Errorf("create: %d %s", rec.Code, rec.Body)
	}
	rec = only("compliance", "scan").do(http.MethodPost, "/hosts/"+host+"/compliance/scan", nil)
	if rec.Code != http.StatusAccepted || strings.Contains(rec.Body.String(), "connected") || strings.Contains(rec.Body.String(), "offline") {
		t.Errorf("scan: %d %s", rec.Code, rec.Body)
	}
}

func TestImageChecksShareTheLimitOfTheWebPage(t *testing.T) {
	w := newAPIWorld(t)
	c, tok, host := w.credential("all", w.staffID, everyScope()), w.login(staff+"-admin"), w.alpha.hosts[0]
	for range 3 {
		w.do(tok, http.MethodPost, "/api/v1/hosts/"+host+"/docker-image-check", "")
	}
	for path, free := range map[string]int{"/hosts/" + host + "/docker/image_check": 3, "/docker/image_checks": 6} {
		for i := range free + 1 {
			rec := c.do(http.MethodPost, path, nil)
			if limited := rec.Code == http.StatusTooManyRequests; limited != (i == free) {
				t.Errorf("%s %d: %d %s", path, i, rec.Code, rec.Body)
			} else if limited && (rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), `"error"`)) {
				t.Errorf("%s: %s", path, rec.Body)
			}
		}
	}
}

func TestComplianceCountsAndCredentialsOfScans(t *testing.T) {
	w := newAPIWorld(t)
	c := w.credential("all", w.staffID, everyScope())
	host, scan, rule := w.alpha.hosts[0], w.alpha.params["scanId"], w.alpha.params["ruleId"]
	for stored, want := range map[string][2]string{"failed": {"hosts_failed", "fail"}, "failure": {"hosts_failed", "fail"}, "passed": {"hosts_passed", "pass"}, "warning": {"hosts_warned", "warn"}, "warned": {"hosts_warned", "warn"}} {
		w.exec(`UPDATE compliance_results SET status = $2 WHERE scan_id = $1`, scan, stored)
		if _, out, body := c.get("/compliance/rules/" + rule + "?x=" + stored); out[want[0]] != float64(1) {
			t.Errorf("%s: %s", stored, body)
		}
		if _, out, body := c.get("/compliance/scans/" + scan + "/results?status=" + want[1]); total(out) != 1 || !strings.Contains(body, `"status":"`+want[1]+`"`) {
			t.Errorf("results, %s: %s", stored, body)
		}
	}

	compliance, ctx := store.NewComplianceStore(w.d), context.Background()
	profile := w.text(`SELECT profile_id FROM compliance_scans WHERE id = $1`, scan)
	credited := func() string {
		return w.text(`SELECT COALESCE(string_agg(status || ':' || COALESCE(api_credential_name, '-'), ' ' ORDER BY status), '') FROM compliance_scans WHERE host_id = $1`, host)
	}
	submit := func(kind string) {
		t.Helper()
		if _, err := compliance.SubmitScan(ctx, host, kind, true, true, []store.SubmittedScan{{ProfileName: "alphamark-profile", ProfileType: "openscap"}}); err != nil {
			t.Fatal(err)
		}
	}
	name := "robot"
	if _, err := compliance.RecordRunningScans(ctx, host, []string{profile}, &c.id, &name); err != nil {
		t.Fatal(err)
	}
	submit("scheduled")
	if got := credited(); got != "completed:- running:robot" {
		t.Errorf("after a scheduled scan: %s", got)
	}
	tok := w.login(staff + "-admin")
	if rec := w.do(tok, http.MethodGet, "/api/v1/compliance/scans/active", ""); !strings.Contains(rec.Body.String(), `"api_credential_name":"robot"`) {
		t.Errorf("active: %s", rec.Body)
	}
	submit(store.ScanOnDemand)
	if got := credited(); got != "completed:robot" {
		t.Errorf("after the scan itself: %s", got)
	}
	w.exec(`DELETE FROM compliance_scans WHERE host_id = $1`, host)
	ask := func(id, name *string) {
		t.Helper()
		time.Sleep(5 * time.Millisecond)
		w.exec(`INSERT INTO compliance_scans (id, host_id, profile_id, started_at, status, api_credential_id, api_credential_name, updated_at) VALUES (gen_random_uuid()::text, $1, $2, NOW() AT TIME ZONE 'UTC', 'running', $3, $4, NOW())`, host, profile, id, name)
	}
	for what, c := range map[string]struct {
		asked       [2]bool
		first, last string
	}{
		"the web page first":   {[2]bool{false, true}, "completed:- running:-", "completed:-"},
		"the credential first": {[2]bool{true, false}, "completed:- running:-", "completed:-"},
	} {
		for _, api := range c.asked {
			if api {
				ask(&w.staffID, &name)
			} else {
				ask(nil, nil)
			}
		}
		submit(store.ScanOnDemand)
		if got := credited(); got != c.first {
			t.Errorf("two scans, %s, after the first result: %s", what, got)
		}
		submit(store.ScanOnDemand)
		if got := credited(); got != c.last {
			t.Errorf("two scans, %s, after the second result: %s", what, got)
		}
		w.exec(`DELETE FROM compliance_scans WHERE host_id = $1`, host)
	}
	ask(&c.id, &name)
	submit(store.ScanOnDemand)
	for _, path := range []string{"/latest", "/latest-by-type", ""} {
		if rec := w.do(tok, http.MethodGet, "/api/v1/compliance/scans/"+host+path, ""); !strings.Contains(rec.Body.String(), `"api_credential_name":"robot"`) {
			t.Errorf("%s: %s", path, rec.Body)
		}
	}
}

func TestAWriteDoesNotHangOrDeadlockWithADeletedHost(t *testing.T) {
	w := newAPIWorld(t)
	c, tok := w.credential("limited", w.staffID, everyScope(), w.alpha.groupID), w.login(staff+"-admin")
	host, ctx := w.alpha.hosts[0], context.Background()
	w.exec(`UPDATE hosts SET compliance_scanner_status = '{"openscap":{"available":true},"status":"ready"}', compliance_openscap_enabled = true WHERE id = $1`, host)
	hold, err := w.d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Exec(ctx, `LOCK TABLE compliance_queued_scans IN SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	waiting := func(n string) {
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if w.text(`SELECT COUNT(*)::text FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) >= n {
				return
			}
		}
		t.Errorf("nobody waits (%s)", n)
	}
	done := make(chan string, 2)
	go func() {
		done <- fmt.Sprint("scan ", c.do(http.MethodPost, "/hosts/"+host+"/compliance/scan", map[string]any{"profile_type": "openscap"}).Code)
	}()
	waiting("1")
	go func() {
		_, err := w.d.Exec(ctx, `DELETE FROM hosts WHERE id = $1`, host)
		done <- fmt.Sprint("delete ", err)
	}()
	waiting("2")
	if err := hold.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("the write and the delete wait for each other")
		}
	}

	now := time.Now().UTC()
	deadlocks := `SELECT deadlocks::text FROM pg_stat_database WHERE datname = current_database()`
	for _, method := range []string{http.MethodDelete, http.MethodPatch} {
		for i := range 40 {
			w.redis.FlushAll()
			id := uuid.NewString()
			w.insert("hosts", map[string]any{"id": id, "friendly_name": "d", "os_type": "l", "os_version": "1", "updated_at": now, "api_id": id, "api_key": id})
			w.insert("host_group_memberships", map[string]any{"id": uuid.NewString(), "host_id": id, "host_group_id": w.alpha.groupID})
			web := make(chan int, 1)
			go func() {
				time.Sleep(time.Duration(i%12) * 500 * time.Microsecond)
				web <- w.do(tok, http.MethodDelete, "/api/v1/hosts/"+id, "").Code
			}()
			rec := c.do(method, "/hosts/"+id, map[string]any{"friendly_name": "n", "host_group_ids": []string{w.alpha.groupID}})
			if code := <-web; code != http.StatusOK && code != http.StatusNotFound || rec.Code != http.StatusOK && rec.Code != http.StatusNotFound {
				t.Errorf("%s %d against a delete from the web page: %d %s, web page %d", method, i, rec.Code, rec.Body, code)
			}
			if w.text(`SELECT COUNT(*)::text FROM hosts WHERE id = $1`, id) != "0" {
				t.Errorf("%s %d: the host is still there", method, i)
			}
		}
	}
	w.exec(`SELECT pg_stat_force_next_flush()`)
	if n := w.text(deadlocks); n != "0" {
		t.Errorf("%s deadlocks", n)
	}
}

func TestOneAddressCannotFillTheCountsOfFailedSignIns(t *testing.T) {
	w := newAPIWorld(t)
	good := w.credential("good", w.staffID, everyScope())
	good.from = "198.51.100.20:5"
	try := func(i int) {
		c := &apiCredential{r: w.rig, auth: "Basic " + base64.StdEncoding.EncodeToString([]byte(fmt.Sprint("k", i, ":x"))), from: "203.0.113.9:1"}
		c.get("/hosts")
	}
	flood := func(n int) {
		turns := make(chan struct{}, 200)
		for i := range n {
			turns <- struct{}{}
			go func() { try(i); <-turns }()
		}
		for range cap(turns) {
			turns <- struct{}{}
		}
	}
	flood(700)
	if n := len(w.redis.Keys()); n > 310 {
		t.Errorf("%d entries in Redis for one address", n)
	}
	w.redis.Close()
	flood(700)
	if code, _, body := good.get("/hosts"); code != http.StatusOK {
		t.Errorf("a good credential from another address, without Redis: %d %s", code, body)
	}
}

func TestAKeptAnswerNeedsTheLicence(t *testing.T) {
	w := newAPIWorld(t, "pmvas")
	c := w.credential("all", w.staffID, everyScope())
	if code, _, body := c.get("/vulnerabilities/summary"); code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	w.exec(`DELETE FROM license_state`)
	w.lic.EvictHost("")
	if code, _, body := c.get("/vulnerabilities/summary"); code != http.StatusPaymentRequired {
		t.Errorf("without the licence: %d %s", code, body)
	}
}

func TestAWriteWaitsForAGroupChangeOfTheWebPage(t *testing.T) {
	w := newAPIWorld(t)
	c, ctx := w.credential("limited", w.staffID, everyScope(), w.alpha.groupID), context.Background()
	for i, method := range []string{http.MethodPatch, http.MethodDelete} {
		host := w.alpha.hosts[i]
		tx, err := w.d.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('policies_write'))`); err != nil {
			t.Fatal(err)
		}
		done := make(chan int, 1)
		go func() { done <- c.do(method, "/hosts/"+host, map[string]any{"friendly_name": "raced"}).Code }()
		waiting := false
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && !waiting; time.Sleep(10 * time.Millisecond) {
			waiting = w.text(`SELECT COUNT(*)::text FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) != "0"
		}
		_, err = tx.Exec(ctx, `DELETE FROM host_group_memberships WHERE host_id = $1`, host)
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ($1, $2, $3)`, uuid.NewString(), host, w.beta.groupID)
		}
		if err == nil {
			err = tx.Commit(ctx)
		}
		_ = tx.Rollback(ctx)
		if code := <-done; err != nil || !waiting || code != http.StatusNotFound {
			t.Errorf("%s: waited %v, the web page's change: %v, answer %d", method, waiting, err, code)
		}
	}
}
