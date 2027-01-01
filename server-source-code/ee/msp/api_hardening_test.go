package msp_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestEveryRequestIDLeavesAnAuditEntry(t *testing.T) {
	w := newJobWorld(t)
	c := w.credential("audited", w.staffID, everyScope())
	send := func(id, auth, method, path string, b any) body {
		t.Helper()
		raw, _ := json.Marshal(b)
		req := httptest.NewRequest(method, "http://a.example.com/api/v1"+path, strings.NewReader(string(raw)))
		req.Header["Authorization"], req.Header["X-Request-Id"] = []string{auth}, []string{id}
		req.Header["User-Agent"] = []string{"agent\xff\x00" + strings.Repeat("é", 300)}
		rec := httptest.NewRecorder()
		w.h.ServeHTTP(rec, req)
		if rec.Code >= 300 {
			t.Errorf("%s %s with the ID %q: %d %s", method, path, id, rec.Code, rec.Body)
		}
		if got := rec.Header().Get("X-Request-ID"); (got == id) != (id == "good-ID_1.2") {
			t.Errorf("the ID %q is answered with %q", id, got)
		}
		return decoded(rec)
	}
	entries := func(event string) string {
		return w.count(`audit_logs WHERE event = $1 AND success AND request_id ~ '^[A-Za-z0-9._-]{1,64}$'`, event)
	}
	for i, id := range []string{"\xff", strings.Repeat("a", 63) + "é", "a\x00b", "a b", strings.Repeat("a", 65), "", "good-ID_1.2"} {
		w.endRuns()
		w.exec(`DELETE FROM host_reboots`)
		w.exec(`DELETE FROM audit_logs`)
		w.redis.FlushAll()
		send(id, c.auth, http.MethodPost, "/api/hosts/"+w.host+"/patching/run", body{"updates": "all"})
		if entries("api_credential_write") != "1" || w.count(`patch_runs`) != "1" {
			t.Errorf("%d: a patch run has %s audit entries", i, entries("api_credential_write"))
		}
		w.endRuns()
		send(id, c.auth, http.MethodPost, "/api/hosts/"+w.host+"/reboot", nil)
		made := send(id, c.auth, http.MethodPost, "/api/hosts", body{"friendly_name": "made"})["host"].(body)["id"].(string)
		send(id, c.auth, http.MethodDelete, "/api/hosts/"+made, nil)
		if entries("api_credential_write") != "4" || w.count(`hosts WHERE id = $1`, made) != "0" {
			t.Errorf("%d: a patch run, a reboot, a new host and a deleted one have %s audit entries", i, entries("api_credential_write"))
		}
		send(id, "Bearer "+w.staff, http.MethodPost, "/auto-enrollment/tokens", body{"token_name": "made", "all_hosts": true, "metadata": body{"integration_type": "api"}})
		if entries("api_credential_created") != "1" {
			t.Errorf("%d: a new credential has %s audit entries", i, entries("api_credential_created"))
		}
	}

	audit := store.NewAuditLogsStore(w.d)
	if err := audit.Record(context.Background(), store.AuditEntry{Event: "dirty\xff", ActorUserID: "a\x00b", TargetUserID: "\xff", IPAddress: "\x00", UserAgent: "u\xff", RequestID: "r\x00",
		Metadata: map[string]any{"nul\x00": "a\x00b\xff", "kept": `\u0000`, "deep": []any{map[string]any{"x": "\x00"}}}}); err != nil {
		t.Fatal(err)
	}
	if n := w.count(`audit_logs WHERE event LIKE 'dirty%' AND user_id = 'ab' AND request_id = 'r' AND details::jsonb ->> 'kept' = '\u0000' AND details::jsonb ? 'nul'`); n != "1" {
		t.Errorf("%s entries with cleaned text", n)
	}
}

func TestTheHostGroupFilterTakesAHundredNames(t *testing.T) {
	w := newAPIWorld(t)
	c := w.credential("reader", w.staffID, map[string][]string{"host": {"get"}})
	_, all, _ := c.get("/hosts?hostgroup=alphamark-group")
	_, mixed, raw := c.get("/hosts?hostgroup=" + strings.Repeat("x,", 97) + ",alphamark-group,%20" + w.beta.groupID + ",unknown")
	if total(all) != 2 || total(mixed) != 4 {
		t.Errorf("one name: %v, a hundred: %s", all, raw)
	}
	for _, n := range []int{101, 20000} {
		if code, _, raw := c.get("/hosts?hostgroup=" + strings.Repeat("x,", n)); code != http.StatusBadRequest || !strings.Contains(raw, "at most 100") {
			t.Errorf("%d names: %d %.200s", n, code, raw)
		}
	}
	w.exec(`ALTER TABLE host_groups RENAME TO host_groups_away`)
	if code, _, raw := c.get("/hosts?hostgroup=alphamark-group"); code != http.StatusInternalServerError {
		t.Errorf("without the groups: %d %s", code, raw)
	}
}
