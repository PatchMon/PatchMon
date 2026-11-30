package handler

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func TestAutoPatchAPI(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	hosts := store.NewHostsStore(d)
	h := &PatchingHandler{
		patchPolicies: store.NewPatchPoliciesStore(d),
		assignments:   store.NewPatchPolicyAssignmentsStore(d),
		exclusions:    store.NewPatchPolicyExclusionsStore(d),
		hosts:         hosts,
		log:           slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	h.SetAuditLogs(store.NewAuditLogsStore(d))
	router := chi.NewRouter()
	router.Post("/policies", h.CreatePolicy)
	router.Get("/policies", h.ListPolicies)
	router.Get("/policies/{id}", h.GetPolicy)
	router.Put("/policies/{id}", h.UpdatePolicy)
	router.Get("/policies/{id}/auto-patch-hosts", h.ListAutoPatchHosts)
	router.Put("/hosts/{hostId}/auto-patch", h.SetHostAutoPatch)
	call := func(method, path, body string, want int, out any) {
		t.Helper()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		if rec.Code != want {
			t.Fatalf("%s %s %s = %d %s, want %d", method, path, body, rec.Code, rec.Body, want)
		}
		if out != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	audits := func(event string) int {
		t.Helper()
		var n int
		if err := d.RawQueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE event = $1`, event).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	host := newPendingHost("ap-"+uuid.NewString()[:8], "m-"+uuid.NewString(), "patchmon_"+uuid.NewString()[:16], "hash-"+uuid.NewString())
	host.ID = uuid.NewString()
	if err := hosts.Create(ctx, host); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(ctx, `DELETE FROM hosts WHERE id = $1`, host.ID) })

	policies0, hosts0 := audits(auditEventAutoPatchPolicy), audits(auditEventAutoPatchHost)
	base := `{"name":"` + uuid.NewString() + `","patch_delay_type":"immediate"`
	for _, extra := range []string{
		`,"auto_patch_enabled":true`,
		`,"auto_patch_enabled":true,"auto_patch_days":"1"`,
		`,"auto_patch_days":"9"`,
		`,"auto_patch_time":"25:00"`,
		`,"auto_patch_stagger_minutes":0`,
		`,"auto_patch_stagger_minutes":241`,
	} {
		call("POST", "/policies", base+extra+"}", 400, nil)
	}
	call("POST", "/policies", "nope", 400, nil)

	var pol map[string]any
	call("POST", "/policies", base+"}", 201, &pol)
	id, _ := pol["id"].(string)
	t.Cleanup(func() { _ = h.patchPolicies.Delete(ctx, id) })
	if pol["auto_patch_enabled"] != false || pol["auto_patch_stagger_minutes"] != float64(store.DefaultAutoPatchStaggerMinutes) || audits(auditEventAutoPatchPolicy) != policies0 {
		t.Fatalf("new policy %v", pol)
	}
	call("PUT", "/policies/"+id, base+`,"auto_patch_enabled":true,"auto_patch_days":"6,0","auto_patch_time":"03:00","auto_patch_stagger_minutes":20,"auto_reboot":true}`, 200, &pol)
	if pol["auto_patch_days"] != "0,6" || pol["auto_patch_stagger_minutes"] != 20.0 || pol["auto_reboot"] != true || audits(auditEventAutoPatchPolicy) != policies0+1 {
		t.Fatalf("updated policy %v", pol)
	}
	// An older client does not know the schedule and must not switch it off.
	call("PUT", "/policies/"+id, base+`}`, 200, &pol)
	if pol["auto_patch_enabled"] != true || pol["auto_patch_time"] != "03:00" || audits(auditEventAutoPatchPolicy) != policies0+1 {
		t.Fatalf("policy saved by an older client %v", pol)
	}
	call("GET", "/policies/"+id, "", 200, &pol)
	if pol["auto_patch_days"] != "0,6" || pol["assignments"] == nil || pol["exclusions"] == nil {
		t.Fatalf("policy %v", pol)
	}
	var list []map[string]any
	call("GET", "/policies", "", 200, &list)
	found := false
	for _, p := range list {
		if p["id"] == id {
			found = p["_count"] != nil && p["auto_patch_enabled"] == true
		}
	}
	if !found {
		t.Fatalf("list %v", list)
	}
	call("PUT", "/policies/"+uuid.NewString(), base+`}`, 404, nil)
	call("GET", "/policies/"+uuid.NewString(), "", 404, nil)

	if _, err := h.assignments.Create(ctx, id, "host", host.ID); err != nil {
		t.Fatal(err)
	}
	state := func() (string, bool) {
		t.Helper()
		var out []map[string]any
		call("GET", "/policies/"+id+"/auto-patch-hosts", "", 200, &out)
		if len(out) != 1 || out[0]["id"] != host.ID {
			t.Fatalf("hosts %v", out)
		}
		return out[0]["state"].(string), out[0]["allowed"].(bool)
	}
	if s, allowed := state(); s != "not_allowed" || allowed {
		t.Fatalf("a host starts as %q, allowed %v", s, allowed)
	}
	path := "/hosts/" + host.ID + "/auto-patch"
	call("PUT", path, `{}`, 400, nil)
	call("PUT", path, `nope`, 400, nil)
	call("PUT", "/hosts/nope/auto-patch", `{"enabled":true}`, 400, nil)
	call("PUT", "/hosts/"+uuid.NewString()+"/auto-patch", `{"enabled":true}`, 404, nil)
	call("GET", "/policies/"+uuid.NewString()+"/auto-patch-hosts", "", 404, nil)
	call("PUT", path, `{"enabled":true}`, 200, nil)
	call("PUT", path, `{"enabled":true}`, 200, nil)
	if s, allowed := state(); s != "included" || !allowed || audits(auditEventAutoPatchHost) != hosts0+1 {
		t.Fatalf("after allowing: %q %v, %d audits", s, allowed, audits(auditEventAutoPatchHost)-hosts0)
	}
	// A direct assignment does not override an exclusion here.
	if _, err := h.exclusions.Create(ctx, id, host.ID); err != nil {
		t.Fatal(err)
	}
	if s, _ := state(); s != "excluded" {
		t.Fatalf("excluded host is %q", s)
	}
	call("PUT", path, `{"enabled":false}`, 200, nil)
	if _, allowed := state(); allowed || audits(auditEventAutoPatchHost) != hosts0+2 {
		t.Fatal("withdrawal not saved or not audited")
	}

	// Without a database the policy is not reported as missing.
	gone, cancel := context.WithCancel(ctx)
	cancel()
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/policies/"+id, nil).WithContext(gone))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("failed lookup = %d", rec.Code)
	}
}
