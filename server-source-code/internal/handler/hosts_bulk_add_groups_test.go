package handler

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (f *policiesFixture) groupsOf(host string) string {
	f.t.Helper()
	groups, err := store.NewHostsStore(f.d).GetHostGroups(f.ctx, host)
	if err != nil {
		f.t.Fatal(err)
	}
	ids := make([]string, 0, len(groups))
	for _, g := range groups {
		ids = append(ids, g.ID)
	}
	slices.Sort(ids)
	return strings.Join(ids, ",")
}

func TestBulkAddGroupsKeepsMemberships(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.host("h2")
	f.group("prod", "h1")
	f.group("web", "h2")
	f.group("linux", "h2")
	on := f.create(`{"name":"On","settings":{"version":1,"integrations":{"vuln_scanning_enabled":true}}}`)
	f.assign(on.ID, "group", "linux")
	f.takeStarted()
	loops := &recordingTaskQueue{}
	cs := store.NewCoordinationStore(f.d)
	notifier := NewCoordinationLoopNotifier(cs, loops)
	rules := NewCoordinationHandler(cs, store.NewAuditLogsStore(f.d), store.NewPermissionsStore(f.d)).WithLoops(notifier)
	if rec := f.do(rules.Create, http.MethodPost, "/", `{"name":"r","kind":"after","targets":[{"type":"group","id":"linux"},{"type":"host","id":"h1","role":"predecessor"}]}`); rec.Code != http.StatusCreated {
		t.Fatalf("rule: %d %s", rec.Code, rec.Body.String())
	}
	loops.tasks = nil
	hh := NewHostsHandler(store.NewHostsStore(f.d), store.NewHostGroupsStore(f.d), nil, nil, nil, nil, nil, f.d, nil).WithVulnScanFlips(f.h.flips)
	hh.loopNotes = notifier

	call := func(fn http.HandlerFunc, method, body string, status int) {
		t.Helper()
		if rec := f.do(fn, method, "/", body); rec.Code != status {
			t.Fatalf("%s %s: %d %s, want %d", method, body, rec.Code, rec.Body.String(), status)
		}
	}
	want := func(h1, h2 string) {
		t.Helper()
		if g1, g2 := f.groupsOf("h1"), f.groupsOf("h2"); g1 != h1 || g2 != h2 {
			t.Fatalf("groups = %q and %q, want %q and %q", g1, g2, h1, h2)
		}
	}

	call(hh.BulkAddGroups, http.MethodPost, `{"hostIds":["h1","h2"],"groupIds":["linux"]}`, http.StatusOK)
	want("linux,prod", "linux,web")
	if got := f.takeStarted(); len(got) != 1 || strings.Join(got[0], ",") != "h1" {
		t.Errorf("scans started for %v, want h1", got)
	}
	if len(loops.tasks) != 1 {
		t.Errorf("%d loop checks queued, want 1", len(loops.tasks))
	}

	for _, body := range []string{
		`{"hostIds":["h1"]}`,
		`{"hostIds":["h1"],"groupIds":null}`,
		`{"hostIds":["h1"],"groupIds":[]}`,
		`{"hostIds":["h1"],"addGroupIds":["web"]}`,
		`{"groupIds":["web"]}`,
		`{"hostIds":null,"groupIds":["web"]}`,
		`{"hostIds":[],"groupIds":["web"]}`,
		`{"hostIds":["h1"],"groupIds":["web","missing"]}`,
		`not json`,
	} {
		call(hh.BulkAddGroups, http.MethodPost, body, http.StatusBadRequest)
		want("linux,prod", "linux,web")
	}

	call(hh.BulkUpdateGroups, http.MethodPut, `{"hostIds":["h1","h2"],"groupIds":["web"]}`, http.StatusOK)
	want("web", "web")
	call(hh.BulkUpdateGroups, http.MethodPut, `{"hostIds":["h1","h2"]}`, http.StatusOK)
	want("", "")
}

func TestBulkAddGroupsRollsBackWhenThePolicyGuardRefuses(t *testing.T) {
	f := newPoliciesFixture(t)
	for _, h := range []string{"h1", "h2"} {
		f.host(h)
	}
	f.group("prod", "h1", "h2")
	f.group("auto")
	p := f.create(`{"name":"Auto","settings":{"version":1,"schedule":{"trigger":"on_available"}}}`)
	f.assign(p.ID, "group", "auto")
	f.exec(`INSERT INTO role_permissions (id, role, can_manage_hosts, updated_at) VALUES ('r1', 'hosts_only', true, NOW())`)
	hh := NewHostsHandler(store.NewHostsStore(f.d), store.NewHostGroupsStore(f.d), nil, nil, nil, nil, nil, f.d, nil).
		WithPolicyGuard(NewPolicyGuard(store.NewPermissionsStore(f.d)))
	f.ctx = context.WithValue(f.ctx, middleware.UserRoleKey, "hosts_only")

	rec := f.do(hh.BulkAddGroups, http.MethodPost, "/", `{"hostIds":["h1","h2"],"groupIds":["auto"]}`)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "patching_permission_required") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if g1, g2 := f.groupsOf("h1"), f.groupsOf("h2"); g1 != "prod" || g2 != "prod" {
		t.Errorf("groups after a refusal = %q and %q", g1, g2)
	}
}

func TestConcurrentBulkAddGroupsLoseNothing(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.host("h2")
	groups := []string{"g1", "g2", "g3", "g4", "g5", "g6"}
	for _, g := range groups {
		f.group(g)
	}
	hh := NewHostsHandler(store.NewHostsStore(f.d), store.NewHostGroupsStore(f.d), nil, nil, nil, nil, nil, f.d, nil)
	var wg sync.WaitGroup
	for _, g := range groups {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rec := f.do(hh.BulkAddGroups, http.MethodPost, "/", `{"hostIds":["h1","h2"],"groupIds":["`+g+`"]}`); rec.Code != http.StatusOK {
				t.Errorf("%s: %d %s", g, rec.Code, rec.Body.String())
			}
		}()
	}
	wg.Wait()
	want := strings.Join(groups, ",")
	if g1, g2 := f.groupsOf("h1"), f.groupsOf("h2"); g1 != want || g2 != want {
		t.Errorf("groups = %q and %q, want %q", g1, g2, want)
	}
}
