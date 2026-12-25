package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type hvLab struct {
	t        *testing.T
	d        *database.DB
	h        *HypervisorsHandler
	install  *InstallHandler
	router   http.Handler
	registry *agentregistry.Registry
	role     string
	now      time.Time
}

type hvHost struct{ id, apiID, key string }

func newHVLab(t *testing.T, d *database.DB) *hvLab {
	t.Helper()
	l := &hvLab{t: t, d: d, registry: agentregistry.New(), role: "admin", now: time.Now().UTC().Truncate(time.Microsecond)}
	resolver := &hostctx.DBResolver{}
	hosts := store.NewHostsStore(resolver)
	links := store.NewHypervisorsStore(resolver)
	l.h = NewHypervisorsHandler(links, hosts, store.NewPermissionsStore(resolver), l.registry)
	l.h.now = func() time.Time { return l.now }
	l.h.WithGuestJobs(store.NewGuestSnapshotsStore(resolver), nil)
	l.install = NewInstallHandler(hosts, nil, nil, store.NewReportStore(resolver), nil).WithHypervisorLinks(links)
	r := chi.NewRouter()
	r.Post("/hosts/guests", l.h.ReceiveInventory)
	r.Post("/hosts/update", l.install.ServeUpdate)
	r.Get("/hosts/{hostId}/hypervisor-link", l.h.GetLink)
	r.Put("/hosts/{hostId}/hypervisor-link", l.h.PutLink)
	r.Delete("/hosts/{hostId}/hypervisor-link", l.h.DeleteLink)
	r.Post("/hosts/{hostId}/hypervisor-link/detect", l.h.DetectLink)
	r.Get("/hosts/{hostId}/guests", l.h.ListGuests)
	r.Get("/hypervisor-guests", l.h.PickerGuests)
	l.router = r
	return l
}

func (l *hvLab) host(name string) hvHost {
	l.t.Helper()
	h := hvHost{id: uuid.NewString(), apiID: "hv-" + uuid.NewString()[:8], key: uuid.NewString()}
	ctx := hostctx.WithDB(context.Background(), l.d)
	if err := store.NewHostsStore(l.d).Create(ctx, &models.Host{ID: h.id, FriendlyName: name, OSType: "debian", OSVersion: "13", Status: "active", ApiID: h.apiID, ApiKey: h.key}); err != nil {
		l.t.Fatal(err)
	}
	return h
}

func (l *hvLab) call(method, path string, body []byte, as *hvHost) (int, map[string]any) {
	l.t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	ctx := hostctx.WithDB(req.Context(), l.d)
	if as != nil {
		req.Header.Set("X-API-ID", as.apiID)
		req.Header.Set("X-API-KEY", as.key)
	} else {
		ctx = context.WithValue(ctx, middleware.UserRoleKey, l.role)
	}
	rec := httptest.NewRecorder()
	l.router.ServeHTTP(rec, req.WithContext(ctx))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func (l *hvLab) want(status int, method, path, body string) map[string]any {
	l.t.Helper()
	code, out := l.call(method, path, []byte(body), nil)
	if code != status {
		l.t.Fatalf("%s %s: %d %v, want %d", method, path, code, out, status)
	}
	return out
}

func (l *hvLab) inventory(node hvHost, change func(inv map[string]any)) {
	l.t.Helper()
	var inv map[string]any
	if err := json.Unmarshal(hvFixture(l.t, "inventory.json"), &inv); err != nil {
		l.t.Fatal(err)
	}
	if change != nil {
		change(inv)
	}
	b, _ := json.Marshal(inv)
	if code, out := l.call(http.MethodPost, "/hosts/guests", b, &node); code != http.StatusOK || out["ok"] != true {
		l.t.Fatalf("inventory: %d %v", code, out)
	}
}

func (l *hvLab) report(h hvHost, machineID, mac string) {
	l.t.Helper()
	b, _ := json.Marshal(map[string]any{
		"packages": []map[string]any{{"name": "bash", "currentVersion": "5"}}, "hostname": "h", "osType": "debian", "osVersion": "13",
		"machineId": machineID, "networkInterfaces": []map[string]any{{"name": "eth0", "type": "ethernet", "macAddress": mac, "addresses": []any{}}},
	})
	if code, out := l.call(http.MethodPost, "/hosts/update", b, &h); code != http.StatusOK {
		l.t.Fatalf("report: %d %v", code, out)
	}
}

func (l *hvLab) link(h hvHost) map[string]any {
	l.t.Helper()
	return l.want(http.StatusOK, http.MethodGet, "/hosts/"+h.id+"/hypervisor-link", "")
}

func (l *hvLab) audits(event, hostID string) (n int) {
	l.t.Helper()
	if err := l.d.RawQueryRow(context.Background(), `SELECT count(*) FROM audit_logs WHERE event = $1 AND details::jsonb->>'host_id' = $2`, event, hostID).Scan(&n); err != nil {
		l.t.Fatal(err)
	}
	return n
}

func hvFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../hypervisor/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func sameShape(t *testing.T, path string, want, got any) {
	t.Helper()
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			t.Errorf("%s: got %T, want an object", path, got)
			return
		}
		for k, v := range w {
			if _, ok := g[k]; !ok {
				t.Errorf("%s.%s is missing", path, k)
				continue
			}
			sameShape(t, path+"."+k, v, g[k])
		}
		for k := range g {
			if _, ok := w[k]; !ok {
				t.Errorf("%s.%s is not in the fixture", path, k)
			}
		}
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			t.Errorf("%s: got %v, want %d items", path, got, len(w))
			return
		}
		for i := range w {
			sameShape(t, fmt.Sprintf("%s[%d]", path, i), w[i], g[i])
		}
	default:
		if want != nil && got != nil && fmt.Sprintf("%T", want) != fmt.Sprintf("%T", got) {
			t.Errorf("%s: got %T, want %T", path, got, want)
		}
	}
}

func matchesFixture(t *testing.T, name string, got map[string]any) {
	t.Helper()
	var want any
	if err := json.Unmarshal(hvFixture(t, name), &want); err != nil {
		t.Fatal(err)
	}
	sameShape(t, strings.TrimSuffix(name, ".json"), want, got)
}

const (
	hvUUID   = "5b0c0f5e-0d0b-4f0e-9a55-3f1f4c1f7f10"
	hvMACVM  = "bc:24:11:aa:bb:cc"
	hvMACCt  = "bc:24:11:aa:bb:dd"
	hvMACOff = "bc:24:11:aa:bb:ee"
)

func TestHypervisorLinksFromInventoryAndReports(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node, db01, web02, other := l.host("pve1"), l.host("db-01"), l.host("web-02"), l.host("other")

	matchesFixture(t, "link_none.json", l.link(db01))
	matchesFixture(t, "guests_not_a_hypervisor.json", l.want(http.StatusOK, http.MethodGet, "/hosts/"+db01.id+"/guests", ""))
	l.report(db01, strings.ToUpper(hvUUID), strings.ToUpper(hvMACVM))
	l.inventory(node, nil)
	l.report(web02, "0123456789abcdef", hvMACCt)

	linked := l.link(db01)
	matchesFixture(t, "link_linked.json", linked)
	if linked["state"] != "linked" || linked["method"] != "uuid" || linked["trust"] != "linked" || linked["can_verify"] != false {
		t.Errorf("db-01 link = %v", linked)
	}
	if n := linked["node"].(map[string]any); n["name"] != "pve1" || n["host_id"] != node.id || n["online"] != false {
		t.Errorf("node = %v", n)
	}
	if got := l.link(web02); got["method"] != "mac" {
		t.Errorf("web-02 link = %v", got)
	}
	l.registry.Register(node.apiID, true, "another-context")
	if l.link(db01)["node"].(map[string]any)["online"] != false {
		t.Error("a connection in another context counts as online")
	}
	l.registry.Register(node.apiID, true, hostctx.TenantHostKey(context.Background()))
	if l.link(db01)["node"].(map[string]any)["online"] != true {
		t.Error("connected node shown as offline")
	}

	guests := l.want(http.StatusOK, http.MethodGet, "/hosts/"+node.id+"/guests", "")
	matchesFixture(t, "guests.json", guests)
	for query, want := range map[string]float64{"filter=with": 2, "filter=without": 1, "search=112": 1, "search=DB-01": 1, "search=%25": 0, "filter=without&search=db": 0} {
		got := l.want(http.StatusOK, http.MethodGet, "/hosts/"+node.id+"/guests?"+query, "")
		if got["matching"] != want || float64(len(got["guests"].([]any))) != want || got["total"] != 3.0 || got["with_host"] != 2.0 {
			t.Errorf("%s: %v", query, got)
		}
	}
	l.want(http.StatusBadRequest, http.MethodGet, "/hosts/"+node.id+"/guests?filter=x", "")

	picker := l.want(http.StatusOK, http.MethodGet, "/hypervisor-guests?unlinked=true", "")
	matchesFixture(t, "guest_picker.json", picker)
	free := picker["guests"].([]any)[0].(map[string]any)["id"].(string)

	held := linked["guest"].(map[string]any)["id"].(string)
	conflict := l.want(http.StatusConflict, http.MethodPut, "/hosts/"+other.id+"/hypervisor-link", `{"guest_id":"`+held+`"}`)
	if conflict["code"] != "guest_already_linked" || conflict["error"] != "VMID 104 is already linked to another host." || conflict["host"].(map[string]any)["name"] != "db-01" {
		t.Errorf("conflict = %v", conflict)
	}
	l.role = "no-such-role"
	if got := l.want(http.StatusConflict, http.MethodPut, "/hosts/"+other.id+"/hypervisor-link", `{"guest_id":"`+held+`"}`); got["host"] != nil {
		t.Error("the other host is named for a user who may not see hosts")
	}
	for _, g := range l.want(http.StatusOK, http.MethodGet, "/hypervisor-guests", "")["guests"].([]any) {
		if host, ok := g.(map[string]any)["host"].(map[string]any); ok && host["name"] != nil {
			t.Errorf("the picker names a host for a user who may not see hosts: %v", host)
		}
	}
	l.role = "admin"
	l.want(http.StatusBadRequest, http.MethodPut, "/hosts/"+node.id+"/hypervisor-link", `{"guest_id":"`+free+`"}`)
	l.want(http.StatusBadRequest, http.MethodPut, "/hosts/"+other.id+"/hypervisor-link", `{}`)
	l.want(http.StatusNotFound, http.MethodPut, "/hosts/"+other.id+"/hypervisor-link", `{"guest_id":"nope"}`)

	if got := l.want(http.StatusOK, http.MethodPut, "/hosts/"+other.id+"/hypervisor-link", `{"guest_id":"`+free+`"}`); got["method"] != "manual" || got["trust"] != "linked" {
		t.Errorf("picked link = %v", got)
	}
	matchesFixture(t, "link_unlinked.json", l.want(http.StatusOK, http.MethodDelete, "/hosts/"+db01.id+"/hypervisor-link", ""))
	l.inventory(node, nil)
	if got := l.link(db01); got["state"] != "unlinked" {
		t.Errorf("an unlinked host was linked again: %v", got)
	}
	if got := l.want(http.StatusOK, http.MethodPost, "/hosts/"+db01.id+"/hypervisor-link/detect", ""); got["state"] != "linked" || got["method"] != "uuid" {
		t.Errorf("detect = %v", got)
	}

	if s, r := l.audits(store.AuditHypervisorLinkSet, db01.id), l.audits(store.AuditHypervisorLinkRemoved, db01.id); s != 2 || r != 1 {
		t.Errorf("db-01 audit: %d set, %d removed", s, r)
	}
	if n := l.audits(store.AuditHypervisorLinkSet, web02.id); n != 1 {
		t.Errorf("web-02 linked %d times in the audit log", n)
	}

	l.inventory(node, func(inv map[string]any) { inv["guests"] = inv["guests"].([]any)[1:] })
	if got := l.link(db01); got["problem"] != "gone" || got["guest"] == nil {
		t.Errorf("after the guest went: %v", got)
	}
	if got := l.want(http.StatusOK, http.MethodGet, "/hosts/"+node.id+"/guests", ""); got["total"] != 2.0 {
		t.Errorf("a guest that is gone is still listed: %v", got["total"])
	}
	if n := l.audits(store.AuditHypervisorLinkProblem, db01.id); n != 1 {
		t.Errorf("%d problem events", n)
	}
	l.now = l.now.Add(hypervisor.KeepGoneFor + time.Hour)
	l.inventory(node, func(inv map[string]any) { inv["guests"] = inv["guests"].([]any)[1:] })
	if got := l.link(db01); got["state"] != "none" {
		t.Errorf("after a week: %v", got)
	}

	l.inventory(node, func(inv map[string]any) { inv["guests"], inv["inventory_allowed"] = []any{}, false })
	matchesFixture(t, "guests_not_allowed.json", l.want(http.StatusOK, http.MethodGet, "/hosts/"+node.id+"/guests", ""))
	if got := l.link(web02); got["state"] != "none" {
		t.Errorf("link without a guest list: %v", got)
	}
}

func TestHypervisorAmbiguousLink(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node, h := l.host("pve1"), l.host("db-01")
	l.inventory(node, nil)
	l.report(h, hvUUID, hvMACOff)
	matchesFixture(t, "link_ambiguous.json", l.link(h))
	if n := l.audits(store.AuditHypervisorLinkProblem, h.id); n != 1 {
		t.Errorf("%d problem events", n)
	}
	l.report(h, hvUUID, hvMACVM)
	if got := l.link(h); got["state"] != "linked" || got["problem"] != nil {
		t.Errorf("after the MAC agreed: %v", got)
	}
}

func TestHypervisorInventoryLimitsAndOwnership(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	a, b := l.host("pve1"), l.host("pve2")
	l.inventory(a, nil)
	l.inventory(b, func(inv map[string]any) { inv["node_name"], inv["guests"] = "pve2", inv["guests"].([]any)[:1] })
	for node, want := range map[string]float64{a.id: 3, b.id: 1} {
		if got := l.want(http.StatusOK, http.MethodGet, "/hosts/"+node+"/guests", ""); got["total"] != want {
			t.Errorf("node has %v guests, want %v", got["total"], want)
		}
	}
	for name, tc := range map[string]struct {
		body   []byte
		status int
	}{
		"not valid": {[]byte(`{"platform":"X"}`), http.StatusBadRequest},
		"too large": {append([]byte(`{"platform":"`), bytes.Repeat([]byte("a"), hypervisor.MaxInventoryBytes)...), http.StatusRequestEntityTooLarge},
	} {
		if code, out := l.call(http.MethodPost, "/hosts/guests", tc.body, &a); code != tc.status || out["code"] != "invalid_inventory" {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	if got := l.want(http.StatusOK, http.MethodGet, "/hosts/"+a.id+"/guests", ""); got["total"] != 3.0 {
		t.Error("a refused guest list changed the stored one")
	}
	wrong := hvHost{apiID: a.apiID, key: "wrong"}
	if code, _ := l.call(http.MethodPost, "/hosts/guests", hvFixture(t, "inventory.json"), &wrong); code != http.StatusUnauthorized {
		t.Errorf("wrong key: %d", code)
	}
}

func TestHypervisorOtherContextIsNotFound(t *testing.T) {
	mine, theirs := newHVLab(t, pgtest.OpenEmpty(t)), newHVLab(t, pgtest.OpenEmpty(t))
	node, h := theirs.host("pve1"), theirs.host("db-01")
	theirs.inventory(node, nil)
	guest := theirs.want(http.StatusOK, http.MethodGet, "/hypervisor-guests", "")["guests"].([]any)[0].(map[string]any)["id"].(string)
	own := mine.host("own")

	mine.want(http.StatusNotFound, http.MethodPut, "/hosts/"+own.id+"/hypervisor-link", `{"guest_id":"`+guest+`"}`)
	for _, id := range []string{node.id, h.id} {
		mine.want(http.StatusNotFound, http.MethodGet, "/hosts/"+id+"/hypervisor-link", "")
		mine.want(http.StatusNotFound, http.MethodPut, "/hosts/"+id+"/hypervisor-link", `{"guest_id":"`+guest+`"}`)
		mine.want(http.StatusNotFound, http.MethodDelete, "/hosts/"+id+"/hypervisor-link", "")
		mine.want(http.StatusNotFound, http.MethodPost, "/hosts/"+id+"/hypervisor-link/detect", "")
		mine.want(http.StatusNotFound, http.MethodGet, "/hosts/"+id+"/guests", "")
	}
	if got := mine.want(http.StatusOK, http.MethodGet, "/hypervisor-guests", ""); got["total"] != 0.0 {
		t.Errorf("guests of another context: %v", got)
	}
	if code, _ := mine.call(http.MethodPost, "/hosts/guests", hvFixture(t, "inventory.json"), &node); code != http.StatusUnauthorized {
		t.Errorf("a node of another context may report: %d", code)
	}
	mine.report(own, hvUUID, hvMACVM)
	if got := mine.link(own); got["state"] != "none" {
		t.Errorf("linked across contexts: %v", got)
	}
}

func TestHypervisorInventoriesInParallel(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	h := l.host("db-01")
	l.report(h, hvUUID, hvMACVM)
	nodes := []hvHost{l.host("n1"), l.host("n2"), l.host("n3"), l.host("n4")}
	body := hvFixture(t, "inventory.json")
	codes := make(chan int, 40)
	for i := range 40 {
		go func() {
			req := httptest.NewRequest(http.MethodPost, "/hosts/guests", bytes.NewReader(body))
			req.Header.Set("X-API-ID", nodes[i%4].apiID)
			req.Header.Set("X-API-KEY", nodes[i%4].key)
			rec := httptest.NewRecorder()
			l.router.ServeHTTP(rec, req.WithContext(hostctx.WithDB(context.Background(), l.d)))
			codes <- rec.Code
		}()
	}
	for range 40 {
		if c := <-codes; c != http.StatusOK {
			t.Errorf("inventory: %d", c)
		}
	}
	var guests, links int
	if err := l.d.RawQueryRow(context.Background(), `SELECT (SELECT count(*) FROM hypervisor_guests), (SELECT count(*) FROM host_hypervisor_links WHERE host_id = $1)`, h.id).Scan(&guests, &links); err != nil {
		t.Fatal(err)
	}
	if guests != 12 || links != 1 {
		t.Errorf("%d guests, %d links", guests, links)
	}
}

func TestHostsListHypervisor(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	l := newHVLab(t, d)
	node, db01, web02 := l.host("pve1"), l.host("db-01"), l.host("web-02")
	l.inventory(node, nil)
	l.report(db01, hvUUID, hvMACVM)
	l.report(web02, "", hvMACCt)
	dash := store.NewDashboardStore(d)
	h := &DashboardHandler{dashboard: dash}
	list := func(query string) (map[string]any, int) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.Hosts(rec, httptest.NewRequest(http.MethodGet, "/dashboard/hosts?limit=50&"+query, nil))
		var out struct {
			Items []map[string]any `json:"items"`
			Total int              `json:"total"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
			t.Fatalf("%s: %d %s", query, rec.Code, rec.Body)
		}
		if out.Total != len(out.Items) {
			t.Errorf("%s: total %d, %d rows", query, out.Total, len(out.Items))
		}
		byName := map[string]any{}
		for _, i := range out.Items {
			byName[i["friendly_name"].(string)] = i["hypervisor"]
		}
		return byName, out.Total
	}
	for _, sort := range []string{"", "&sort=updates"} {
		for query, want := range map[string]string{
			"": "db-01 pve1 web-02", "hypervisor=" + node.id: "db-01 web-02", "hypervisor=nope": "", "guest_kind=vm": "db-01",
			"guest_kind=container": "web-02", "guest_kind=none": "pve1", "search=104": "db-01", "hypervisor=" + node.id + "&guest_kind=container": "web-02",
		} {
			got, n := list(query + sort)
			names := strings.Fields(want)
			if n != len(names) {
				t.Errorf("%s%s: %v, want %q", query, sort, got, want)
			}
			for _, name := range names {
				if _, ok := got[name]; !ok {
					t.Errorf("%s%s: %s is missing", query, sort, name)
				}
			}
		}
	}
	all, _ := list("")
	matchesFixture(t, "hosts_row_hypervisor.json", map[string]any{"hypervisor": all["db-01"]})
	if all["pve1"] != nil {
		t.Errorf("the node itself has a hypervisor: %v", all["pve1"])
	}
	rec := httptest.NewRecorder()
	h.Hosts(rec, httptest.NewRequest(http.MethodGet, "/dashboard/hosts?guest_kind=pod", nil))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("unknown guest kind: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.HostFacets(rec, httptest.NewRequest(http.MethodGet, "/dashboard/hosts/facets?column=os&guest_kind=vm", nil))
	if !strings.Contains(rec.Body.String(), `"count":1`) {
		t.Errorf("facets ignore the guest kind: %s", rec.Body)
	}
	opts, err := dash.GetHostFilterOptions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"hypervisors": opts["hypervisors"]})
	var got map[string]any
	_ = json.Unmarshal(b, &got)
	matchesFixture(t, "hosts_filter_hypervisors.json", got)
}

func TestGuestInventoryPermissionIsStored(t *testing.T) {
	off := false
	if b := (&models.HostPermissions{Mode: "full", AllowGuestInventory: &off}).Normalised(); !strings.Contains(string(b), `"allow_guest_inventory":false`) {
		t.Errorf("stored permissions = %s", b)
	}
	if b := (&models.HostPermissions{Mode: "full"}).Normalised(); strings.Contains(string(b), "guest") {
		t.Errorf("a host that said nothing about guests: %s", b)
	}
}
