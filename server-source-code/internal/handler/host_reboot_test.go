package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hostreboot"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

func TestRebootHosts(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	hosts := store.NewHostsStore(d)
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rc.Close() })
	reg := agentregistry.New()
	svc := hostreboot.New(hosts, reg, store.NewIntegrationStatusStore(&hostctx.RedisResolver{Default: rc})).WithAckWait(2 * time.Second)
	h := (&HostsHandler{hosts: hosts}).WithReboot(svc, store.NewAuditLogsStore(d))

	add := func(needs bool) (id, apiID string) {
		host := newPendingHost("r-"+uuid.NewString()[:8], "m-"+uuid.NewString(), "patchmon_"+uuid.NewString()[:16], "hash-"+uuid.NewString())
		host.ID = uuid.NewString()
		if err := hosts.Create(ctx, host); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.Exec(ctx, `DELETE FROM hosts WHERE id = $1`, host.ID) })
		if _, err := d.Exec(ctx, `UPDATE hosts SET needs_reboot = $2 WHERE id = $1`, host.ID, needs); err != nil {
			t.Fatal(err)
		}
		return host.ID, host.ApiID
	}
	single := func(id, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.RebootHost(rec, withHostIDParam(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), id))
		return rec
	}
	bulk := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.BulkRebootHosts(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
		return rec
	}

	needsID, needsAPI := add(true)
	calmID, calmAPI := add(false)
	offlineID, _ := add(true)
	calmGot := connectCapturingAgent(t, reg, calmAPI)
	got := connectCapturingAgent(t, reg, needsAPI)
	seen := make(chan map[string]any, 4)
	go func() {
		for raw := range got {
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			seen <- m
			reply, _ := json.Marshal(map[string]any{"request_id": m["request_id"], "ok": true})
			svc.HandleAgentResult(ctx, needsAPI, reply)
		}
	}()

	for _, tc := range []struct {
		name, id, body string
		want           int
	}{
		{"delay zero", needsID, `{"delay_minutes":0}`, 400},
		{"delay too long", needsID, `{"delay_minutes":61}`, 400},
		{"not json", needsID, `nope`, 400},
		{"bad id", "nope", `{}`, 400},
		{"unknown host", uuid.NewString(), `{}`, 404},
		{"not needed", calmID, `{}`, 409},
		{"offline", offlineID, `{}`, 503},
		{"scheduled with no body", needsID, ``, 200},
	} {
		if rec := single(tc.id, tc.body); rec.Code != tc.want {
			t.Fatalf("%s: %d, want %d (%s)", tc.name, rec.Code, tc.want, rec.Body)
		}
	}
	if m := <-seen; m["reboot_delay_minutes"] != float64(1) {
		t.Fatalf("agent got %v", m)
	}

	many := make([]string, maxBulkReboot+1)
	for i := range many {
		many[i] = uuid.NewString()
	}
	tooMany, _ := json.Marshal(map[string]any{"hostIds": many})
	for _, body := range []string{`{}`, `{"hostIds":[]}`, `{"hostIds":["x"]}`, `{"hostIds":["` + needsID + `"],"delay_minutes":99}`, string(tooMany)} {
		if rec := bulk(body); rec.Code != 400 {
			t.Fatalf("%.60s: %d", body, rec.Code)
		}
	}
	missing := uuid.NewString()
	body, _ := json.Marshal(map[string]any{"hostIds": []string{needsID, calmID, offlineID, missing, needsID}, "delay_minutes": 5, "reason": "kernel\nupdate"})
	rec := bulk(string(body))
	var out struct {
		Scheduled int
		Results   []struct {
			HostID string `json:"host_id"`
			Code   string
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Scheduled != 1 || len(out.Results) != 4 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	for i, want := range []string{"scheduled", "not_needed", "not_connected", "not_found"} {
		if out.Results[i].Code != want {
			t.Fatalf("result %d = %+v, want %s", i, out.Results[i], want)
		}
	}
	if m := <-seen; m["reboot_delay_minutes"] != float64(5) || m["reboot_reason"] != "kernel update" {
		t.Fatalf("agent got %v", m)
	}
	if len(seen) != 0 || len(calmGot) != 0 {
		t.Fatal("an agent got a reboot it should not have")
	}

	var n, ok int
	if err := d.RawQueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE success) FROM audit_logs WHERE event = 'host_reboot' AND details LIKE ANY (ARRAY['%'||$1||'%','%'||$2||'%','%'||$3||'%'])`, needsID, calmID, offlineID).Scan(&n, &ok); err != nil {
		t.Fatal(err)
	}
	if n != 6 || ok != 2 {
		t.Fatalf("audit rows %d (%d ok), want 6 (2 ok)", n, ok)
	}

	svc.WithBlockedHosts([]string{needsID})
	if rec := single(needsID, ``); rec.Code != 409 || !strings.Contains(rec.Body.String(), `"blocked"`) {
		t.Fatalf("blocked host: %d %s", rec.Code, rec.Body)
	}
	if rec := bulk(`{"hostIds":["` + needsID + `"]}`); !strings.Contains(rec.Body.String(), `"code":"blocked"`) || !strings.Contains(rec.Body.String(), `"scheduled":0`) {
		t.Fatalf("bulk with a blocked host: %s", rec.Body)
	}
	if len(seen) != 0 {
		t.Fatal("a blocked host's agent got a reboot request")
	}

	if rec := httptest.NewRecorder(); true {
		(&HostsHandler{hosts: hosts}).RebootHost(rec, withHostIDParam(httptest.NewRequest(http.MethodPost, "/", nil), needsID))
		if rec.Code != 503 {
			t.Fatalf("without Redis: %d", rec.Code)
		}
	}
}
