package handler

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func (f *postPatchFixture) post(handler http.HandlerFunc, hostID, runID, path, body string) int {
	f.t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/patching/runs/"+runID+path, bytes.NewReader([]byte(body)))
	r.Header.Set("X-API-ID", hostID)
	r.Header.Set("X-API-KEY", hostID)
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", runID)
	r = r.WithContext(context.WithValue(f.ctx, chi.RouteCtxKey, rc))
	rec := httptest.NewRecorder()
	handler(rec, r)
	return rec.Code
}

const lateWUAItem = `{"kind":"wua","id":"6f0e3c4a-1b2d-4c5e-8f90-0a1b2c3d4e5f","revision":200,"title":"2026-11 Cumulative Update","kb":"KB5099999","status":"installed_pending_reboot","reboot_required":true}`

func TestItemsSentWithALateFinalAreRecorded(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := newAgentHost(t, f.d)
	if _, err := f.d.Exec(f.ctx, `UPDATE hosts SET os_type = 'Windows Server 2025' WHERE id = $1`, hostID); err != nil {
		t.Fatal(err)
	}
	runID := f.runningRun(hostID, "if_required")
	if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET status = 'agent_disconnected', updated_at = NOW() - INTERVAL '2 hours', completed_at = NOW() - INTERVAL '2 hours' WHERE id = $1`, runID); err != nil {
		t.Fatal(err)
	}

	if code := f.post(f.h.ServePatchItems, hostID, runID, "/items", `{"items":[`+lateWUAItem+`]}`); code != http.StatusConflict {
		t.Fatalf("a separate item report after the grace is still refused: %d", code)
	}
	if code := f.post(f.h.ServePatchOutput, hostID, runID, "/output", `{"stage":"completed","output":"done","items":[`+lateWUAItem+`]}`); code != http.StatusOK {
		t.Fatalf("final: %d", code)
	}
	items, err := f.runs.ListItems(f.ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Status != "installed_pending_reboot" {
		t.Fatalf("items sent with the final are recorded: %+v", items)
	}
	if v := f.verdict(runID); v == nil || !*v {
		t.Errorf("the restart need comes from those items: %v", v)
	}

	if code := f.post(f.h.ServePatchOutput, hostID, runID, "/output", `{"stage":"completed","output":"done","items":[{"kind":"wua","id":"6f0e3c4a-1b2d-4c5e-8f90-0a1b2c3d4e5f","revision":200,"title":"x","status":"failed"}]}`); code != http.StatusOK {
		t.Fatalf("a replayed final is still acknowledged: %d", code)
	}
	if items, _ := f.runs.ListItems(f.ctx, runID); len(items) != 1 || items[0].Status != "installed_pending_reboot" {
		t.Errorf("a final replayed against a finished run does not rewrite its items: %+v", items)
	}

	many := f.runningRun(hostID, "if_required")
	var b strings.Builder
	for i := range 250 {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"kind":"winget","id":"App.Number%d","status":"installed"}`, i)
	}
	if code := f.post(f.h.ServePatchOutput, hostID, many, "/output", `{"stage":"completed","items":[`+b.String()+`]}`); code != http.StatusOK {
		t.Fatalf("final with many items: %d", code)
	}
	if items, _ := f.runs.ListItems(f.ctx, many); len(items) != 250 {
		t.Errorf("more items than one report holds are all recorded with the final: %d", len(items))
	}

	other := f.runningRun(hostID, "if_required")
	if code := f.post(f.h.ServePatchOutput, hostID, other, "/output", `{"stage":"completed","items":[{"kind":"wua","id":"bad"},{"kind":"winget","id":"Good.App","status":"installed"}]}`); code != http.StatusOK {
		t.Errorf("invalid items never block the final: %d", code)
	}
	if items, _ := f.runs.ListItems(f.ctx, other); len(items) != 1 || items[0].Identifier != "Good.App" {
		t.Errorf("an invalid item drops only itself: %+v", items)
	}

	flood := f.runningRun(hostID, "if_required")
	b.Reset()
	for i := range 2000 {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"kind":"winget","id":"Flood.App%d","status":"installed"}`, i%10)
	}
	if code := f.post(f.h.ServePatchOutput, hostID, flood, "/output", `{"stage":"completed","items":[`+b.String()+`]}`); code != http.StatusOK {
		t.Fatalf("flood final: %d", code)
	}
	if items, _ := f.runs.ListItems(f.ctx, flood); len(items) != 10 {
		t.Errorf("repeated items collapse to one row each: %d", len(items))
	}
}
