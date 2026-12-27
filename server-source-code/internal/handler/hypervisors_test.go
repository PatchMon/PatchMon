package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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
	l.h.matcher.now = l.h.now
	l.install = NewInstallHandler(hosts, nil, nil, store.NewReportStore(resolver), nil).WithHypervisorLinks(links, l.h.matcher)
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

// inventory sends a guest list, a little later than anything before it.
func (l *hvLab) inventory(node hvHost, change func(inv map[string]any)) {
	l.t.Helper()
	l.now = l.now.Add(hypervisor.MinInventoryGap)
	var inv map[string]any
	if err := json.Unmarshal(hvFixture(l.t, "inventory.json"), &inv); err != nil {
		l.t.Fatal(err)
	}
	if change != nil {
		change(inv)
	}
	b, _ := json.Marshal(inv)
	if code, out := l.call(http.MethodPost, "/hosts/guests", b, &node); code != http.StatusOK || out["ok"] != true || out["left_out"] != nil {
		l.t.Fatalf("inventory: %d %v", code, out)
	}
}

func (l *hvLab) report(h hvHost, machineID string, macs ...string) {
	l.t.Helper()
	cards := []map[string]any{}
	for i, mac := range macs {
		cards = append(cards, map[string]any{"name": fmt.Sprint("eth", i), "type": "ethernet", "macAddress": mac, "addresses": []any{}})
	}
	b, _ := json.Marshal(map[string]any{
		"packages": []map[string]any{{"name": "bash", "currentVersion": "5"}}, "hostname": "h", "osType": "debian", "osVersion": "13",
		"machineId": machineID, "networkInterfaces": cards,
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
	other := l.want(http.StatusOK, http.MethodGet, "/hypervisor-guests?search=131", "")["guests"].([]any)[0].(map[string]any)["id"].(string)
	l.want(http.StatusOK, http.MethodPut, "/hosts/"+l.host("db-02").id+"/hypervisor-link", `{"guest_id":"`+other+`"}`)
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
		l.now = l.now.Add(hypervisor.MinInventoryGap)
		if code, out := l.call(http.MethodPost, "/hosts/guests", tc.body, &a); code != tc.status || out["code"] != "invalid_inventory" {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	if got := l.want(http.StatusOK, http.MethodGet, "/hosts/"+a.id+"/guests", ""); got["total"] != 3.0 {
		t.Error("a refused guest list changed the stored one")
	}
	wrong := hvHost{apiID: a.apiID, key: "wrong"}
	l.now = l.now.Add(time.Minute)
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
	stored := 0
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
		c := <-codes
		if c != http.StatusOK && c != http.StatusTooManyRequests {
			t.Errorf("inventory: %d", c)
		}
		if c == http.StatusOK {
			stored++
		}
	}
	if stored < len(nodes) || stored > 2*len(nodes) {
		t.Errorf("%d lists stored from %d nodes at the same moment", stored, len(nodes))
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
	l.exec(`UPDATE hypervisor_guests SET gone_at = NOW() WHERE external_id = '112'`)
	if got, _ := list(""); got["web-02"] != nil || got["db-01"] == nil {
		t.Errorf("a host whose guest is gone still shows a hypervisor: %v", got)
	}
	for query, want := range map[string]int{"guest_kind=container": 0, "guest_kind=none": 2, "hypervisor=" + node.id: 1, "search=112": 0} {
		if _, n := list(query); n != want {
			t.Errorf("%s with a guest that is gone: %d hosts, want %d", query, n, want)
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

func (l *hvLab) exec(sql string, args ...any) {
	l.t.Helper()
	if _, err := l.d.Exec(context.Background(), sql, args...); err != nil {
		l.t.Fatalf("%s: %v", sql, err)
	}
}

func only(ids ...string) func(map[string]any) {
	return func(inv map[string]any) {
		var kept []any
		for _, g := range inv["guests"].([]any) {
			if slices.Contains(ids, g.(map[string]any)["external_id"].(string)) {
				kept = append(kept, g)
			}
		}
		inv["guests"] = kept
	}
}

func TestHypervisorUnchangedListIsNotMatchedAgain(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node, h := l.host("pve1"), l.host("db-01")
	l.report(h, hvUUID, hvMACVM)
	l.inventory(node, nil)
	linked := func() bool { return l.link(h)["state"] == "linked" }
	forget := func() { l.exec(`DELETE FROM host_hypervisor_links`) }
	forget()
	l.now = l.now.Add(15 * time.Minute)
	l.inventory(node, func(inv map[string]any) {
		g := inv["guests"].([]any)[0].(map[string]any)
		g["name"], g["state"], inv["version"] = "renamed", "stopped", "9.9"
	})
	if linked() {
		t.Error("a list with the same identifiers was matched again")
	}
	if got := l.want(http.StatusOK, http.MethodGet, "/hosts/"+node.id+"/guests?search=renamed", ""); got["matching"] != 1.0 {
		t.Error("the new name was not stored")
	}
	for name, change := range map[string]func(map[string]any){
		"a guest went": only("104", "112"),
		"a guest came": nil,
		"new MAC": func(inv map[string]any) {
			inv["guests"].([]any)[1].(map[string]any)["macs"] = []string{"bc:24:11:00:00:01"}
		},
		"other cluster": func(inv map[string]any) { inv["cluster_key"] = "id:other" },
	} {
		l.inventory(node, nil)
		if name == "a guest came" {
			l.inventory(node, only("104", "112"))
		}
		forget()
		l.inventory(node, change)
		if !linked() {
			t.Errorf("%s: not matched", name)
		}
	}
	forget()
	l.now = l.now.Add(2 * time.Hour)
	l.inventory(node, func(inv map[string]any) { inv["cluster_key"] = "id:other" })
	if !linked() {
		t.Error("a node that came back after a silence was not matched")
	}
}

func TestHypervisorLinkFollowsWhenANodeGoesSilent(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	a, b, h := l.host("pve1"), l.host("pve2"), l.host("db-01")
	l.report(h, hvUUID, hvMACVM)
	l.inventory(a, only("104"))
	first := l.now
	on := func() any { return l.link(h)["node"].(map[string]any)["name"] }
	for range 4 {
		l.now = l.now.Add(15 * time.Minute)
		l.inventory(b, only("104"))
		if l.now.Sub(first) <= hypervisor.StaleAfter && on() != "pve1" {
			t.Fatal("the link moved while the old node may still report")
		}
	}
	l.now = l.now.Add(15 * time.Minute)
	l.inventory(b, only("104"))
	if on() != "pve2" {
		t.Error("the link did not follow once the old node was silent for an hour")
	}
}

func TestHypervisorReplacedContainerLosesTrust(t *testing.T) {
	for _, by := range []string{"proof", "person"} {
		l := newHVLab(t, pgtest.OpenEmpty(t))
		node, h := l.host("pve1"), l.host("web-02")
		l.report(h, "", hvMACCt)
		l.inventory(node, nil)
		guest := l.link(h)["guest"].(map[string]any)["id"].(string)
		l.want(http.StatusOK, http.MethodPut, "/hosts/"+h.id+"/hypervisor-link", `{"guest_id":"`+guest+`"}`)
		l.exec(`UPDATE host_hypervisor_links SET trust = 'verified', verified_by = $1, verified_at = NOW()`, by)
		l.report(h, "", "02:00:00:00:00:01")
		l.report(h, "", hvMACCt)
		l.exec(`UPDATE host_hypervisor_links SET trust = 'verified', verified_by = $1, verified_at = NOW(), problem = NULL`, by)
		replaced := func(inv map[string]any) {
			inv["guests"].([]any)[1].(map[string]any)["macs"] = []string{"bc:24:11:00:00:99"}
		}
		for range 2 {
			l.inventory(node, replaced)
			if got := l.link(h); got["trust"] != "linked" || got["problem"] != "changed" || got["method"] != "manual" {
				t.Errorf("verified by %s, then replaced: %v", by, got)
			}
		}
		if got := l.want(http.StatusOK, http.MethodPost, "/hosts/"+h.id+"/hypervisor-link/detect", ""); got["state"] != "linked" || got["problem"] != "changed" {
			t.Errorf("detect after a replaced pick, with nothing that matches: %v", got)
		} else {
			matchesFixture(t, "link_changed.json", got)
		}
	}
}

func TestHypervisorDetectReplacesABrokenPick(t *testing.T) {
	for _, problem := range []string{"mismatch", "gone"} {
		l := newHVLab(t, pgtest.OpenEmpty(t))
		node, h := l.host("pve1"), l.host("db-01")
		l.inventory(node, nil)
		wrong := l.want(http.StatusOK, http.MethodGet, "/hypervisor-guests?search=131", "")["guests"].([]any)[0].(map[string]any)["id"].(string)
		l.want(http.StatusOK, http.MethodPut, "/hosts/"+h.id+"/hypervisor-link", `{"guest_id":"`+wrong+`"}`)
		if problem == "gone" {
			l.inventory(node, only("104", "112"))
		}
		l.report(h, hvUUID, hvMACVM)
		if got := l.link(h); got["problem"] != problem || got["method"] != "manual" {
			t.Fatalf("%s: %v", problem, got)
		}
		if got := l.want(http.StatusOK, http.MethodPost, "/hosts/"+h.id+"/hypervisor-link/detect", ""); got["method"] != "uuid" || got["problem"] != nil || got["guest"].(map[string]any)["external_id"] != "104" {
			t.Errorf("detect after %s: %v", problem, got)
		}
	}
}

func TestHypervisorOtherHostsRelinkedByAUserAreAutomatic(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node, first, second := l.host("pve1"), l.host("db-01"), l.host("clone")
	l.exec(`INSERT INTO users (id, username, email, role, is_active, updated_at) VALUES ('u', 'u', 'u@example.com', 'admin', true, NOW())`)
	l.report(first, hvUUID, hvMACVM)
	l.inventory(node, nil)
	l.report(second, hvUUID, hvMACVM)
	if err := l.h.links.RemoveLink(hostctx.WithDB(context.Background(), l.d), first.id, store.AuditEntry{ActorUserID: "u"}, l.now); err != nil {
		t.Fatal(err)
	}
	if got := l.link(second); got["state"] != "linked" {
		t.Fatalf("the clone was not linked: %v", got)
	}
	who := func(event, host string) (out string) {
		if err := l.d.RawQueryRow(context.Background(), `SELECT COALESCE(user_id, '-') || ' ' || (details::jsonb->>'automatic') FROM audit_logs WHERE event = $1 AND details::jsonb->>'host_id' = $2 ORDER BY created_at DESC LIMIT 1`, event, host).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := who(store.AuditHypervisorLinkRemoved, first.id); got != "u false" {
		t.Errorf("the user's own change: %s", got)
	}
	if got := who(store.AuditHypervisorLinkSet, second.id); got != "- true" {
		t.Errorf("the other host: %s", got)
	}
}

func TestHypervisorHostDeletes(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node, first, second := l.host("pve1"), l.host("db-01"), l.host("clone")
	l.report(first, hvUUID, hvMACVM)
	l.inventory(node, nil)
	l.report(second, hvUUID, hvMACVM)
	if got := l.link(second); got["state"] != "ambiguous" {
		t.Fatalf("clone: %v", got)
	}
	if err := store.NewHostsStore(l.d).Delete(context.Background(), first.id); err != nil {
		t.Fatal(err)
	}
	if got := l.link(second); got["state"] != "linked" {
		t.Errorf("after the other host was deleted: %v", got)
	}

	l.exec(`DELETE FROM host_hypervisor_links`)
	l.exec(`CREATE SEQUENCE tries`)
	l.exec(`CREATE FUNCTION deleted_meanwhile() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		IF nextval('tries') = 1 THEN RAISE foreign_key_violation; END IF; RETURN NEW; END $$`)
	l.exec(`CREATE TRIGGER deleted_meanwhile BEFORE INSERT ON host_hypervisor_links FOR EACH ROW EXECUTE FUNCTION deleted_meanwhile()`)
	l.inventory(node, only("104"))
	if got := l.link(second); got["state"] != "linked" {
		t.Errorf("after a host was deleted during a guest list: %v", got)
	}
}

// smallPool is an empty database with a context's default of five connections.
func smallPool(t *testing.T) *database.DB {
	t.Helper()
	empty := pgtest.OpenEmpty(t)
	ctx := context.Background()
	var name string
	if err := empty.RawQueryRow(ctx, `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(os.Getenv(pgtest.EnvURL))
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	q := u.Query()
	q.Set("application_name", smallPoolName)
	u.RawQuery = q.Encode()
	d, err := database.NewFromURL(ctx, u.String(), 5, 1, &config.Config{DBConnectTimeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

const smallPoolName = "hv-small-pool"

// reaches waits for a state. Its limit only ends a test that hangs.
func reaches(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(time.Minute); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited a minute for %s", what)
		}
	}
}

// waitingForLocks counts the connections to tx's database that wait for a lock.
func waitingForLocks(t *testing.T, tx pgx.Tx) (n int) {
	t.Helper()
	ctx := context.Background()
	if _, err := tx.Exec(ctx, `SELECT pg_stat_clear_snapshot()`); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestHypervisorBurstLeavesThePoolFree(t *testing.T) {
	d, ctx := smallPool(t), context.Background()
	l := newHVLab(t, d)
	const nodes, each = 60, 50
	l.exec(`ALTER TABLE hosts SET (autovacuum_enabled = false)`)
	l.exec(`ALTER TABLE hypervisor_guests SET (autovacuum_enabled = false)`)
	l.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, api_id, api_key, updated_at, network_interfaces)
		SELECT 'h' || i, 'h' || i, 'debian', '13', 'h' || i, 'k' || i, NOW(), (SELECT jsonb_agg(jsonb_build_object('name', 'eth' || j, 'macAddress', 'bc:24:' || lpad(to_hex(j), 2, '0') || ':00:' || lpad(to_hex(i / 256), 2, '0') || ':' || lpad(to_hex(i % 256), 2, '0'))) FROM generate_series(1, 5) j)
		FROM generate_series(1, 5000) i`)
	at := time.Now().UTC()
	send := func(changed int) time.Duration {
		at = at.Add(time.Minute)
		var wg sync.WaitGroup
		done := make(chan struct{})
		for n := range nodes {
			inv := &hypervisor.Inventory{Platform: "testhv", PlatformName: "T", Version: "1", IDLabel: "ID", ClusterKey: fmt.Sprint("c", n), NodeName: "n", InventoryAllowed: true}
			for g := range each {
				i := n*each + g + 1000
				inv.Guests = append(inv.Guests, hypervisor.ReportedGuest{ExternalID: fmt.Sprint(100 + g + changed), Kind: "container", Name: "g", State: "running", MACs: []string{fmt.Sprintf("bc:24:01:00:%02x:%02x", i/256, i%256)}})
			}
			wg.Go(func() {
				ctx := hostctx.WithDB(ctx, d)
				match, _, err := l.h.links.SaveInventory(ctx, fmt.Sprint("h", n+1), inv, at)
				if err != nil {
					t.Errorf("node %d: %v", n, err)
				}
				if match {
					l.h.matcher.Request(ctx)
				}
			})
		}
		go func() { wg.Wait(); close(done) }()
		worst := time.Duration(0)
		for {
			select {
			case <-done:
				return worst
			case <-time.After(5 * time.Millisecond):
			}
			start := time.Now()
			if _, err := d.Exec(ctx, `SELECT 1`); err != nil {
				t.Fatal(err)
			}
			worst = max(worst, time.Since(start))
		}
	}
	for i, name := range []string{"first lists", "changed lists", "repeated lists"} {
		start := time.Now()
		worst := send(min(i, 1))
		var opened int
		if err := d.RawQueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND application_name = $1`, smallPoolName).Scan(&opened); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d nodes in %s, an unrelated query waited at most %s, %d connections opened", name, nodes, time.Since(start), worst, opened)
		// The pool opens its fifth and last connection only when the other four are in use at once.
		if opened < 1 || opened > 4 {
			t.Fatalf("%s: %d connections opened, want one of the five never needed", name, opened)
		}
	}
}

func TestHypervisorRepeatedMACsStayCheap(t *testing.T) {
	l := newHVLab(t, smallPool(t))
	node, victim, attacker := l.host("pve1"), l.host("web-02"), l.host("attacker")
	mac := func(i int) string {
		return fmt.Sprintf("bc:24:%02x:%02x:%02x:%02x", 0x20+i>>24, i>>16&255, i>>8&255, i&255)
	}
	guests := make([]map[string]any, 310)
	for i := range guests {
		macs := make([]string, 32)
		for j := range macs {
			macs[j] = hvMACCt
			if i > 0 {
				macs[j] = mac(j)
			}
		}
		guests[i] = map[string]any{"external_id": fmt.Sprint(100 + i), "kind": "container", "name": "g", "state": "running", "macs": macs}
	}
	guests[0]["macs"] = []string{hvMACCt, hvMACCt}
	l.report(victim, "", hvMACCt)
	l.inventory(node, func(inv map[string]any) { inv["guests"] = guests })
	known := []string{hvMACCt}
	for j := range 32 {
		known = append(known, mac(j))
	}
	// 32 different addresses stay below the cap per host; one address repeated is a case of its own; 40 are above it.
	for _, tc := range []struct{ interfaces, addresses int }{{4000, 1}, {4000, 32}, {4000, 40}, {19000, 32}} {
		interfaces := make([]map[string]any, tc.interfaces)
		for i := range interfaces {
			interfaces[i] = map[string]any{"name": fmt.Sprint("eth", i), "type": "ethernet", "macAddress": mac(i % tc.addresses), "addresses": []any{}}
		}
		report, _ := json.Marshal(map[string]any{"packages": []map[string]any{{"name": "bash", "currentVersion": "5"}}, "hostname": "h", "osType": "debian", "osVersion": "13", "networkInterfaces": interfaces})
		if code, out := l.call(http.MethodPost, "/hosts/update", report, &attacker); code != http.StatusOK {
			t.Fatalf("report: %d %v", code, out)
		}
		start := time.Now()
		if err := l.h.links.Match(hostctx.WithDB(context.Background(), l.d), l.now, nil); err != nil {
			t.Fatal(err)
		}
		took := time.Since(start)
		t.Logf("%d interfaces with %d addresses, a report of %d KB: matched in %s", tc.interfaces, tc.addresses, len(report)>>10, took)
		rows, err := l.d.Queries.ListHostsWithMACs(context.Background(), db.ListHostsWithMACsParams{Macs: known, Most: hypervisor.MaxShared})
		if err != nil {
			t.Fatal(err)
		}
		if want := 1 + min(tc.addresses, 32); len(rows) != want {
			t.Errorf("%d interfaces with %d addresses: %d rows to compare with the guests, want %d", tc.interfaces, tc.addresses, len(rows), want)
		}
		if got := l.link(victim); got["state"] != "linked" {
			t.Errorf("the honest host: %v", got)
		}
	}
}

func TestHypervisorLockedMatchingLeavesThePoolFree(t *testing.T) {
	d, ctx := smallPool(t), context.Background()
	l := newHVLab(t, d)
	h := l.host("db-01")
	nodes := make([]hvHost, 8)
	for i := range nodes {
		nodes[i] = l.host(fmt.Sprint("n", i))
	}
	held, err := d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback(ctx) }()
	if _, err := held.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('hypervisor_matching'))`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, n := range nodes {
		wg.Go(func() { l.inventoryAs(n) })
	}
	waiting := 0
	reaches(t, "every list to be stored", func() bool {
		var stored int
		if err := held.QueryRow(ctx, `SELECT count(*) FROM hypervisors`).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		waiting = max(waiting, waitingForLocks(t, held))
		return waiting > 1 || waiting == 1 && stored == len(nodes)
	})
	if waiting > 1 {
		t.Errorf("%d connections wait for the matching lock, want 1", waiting)
	}
	var gaveUp atomic.Bool
	giveUp := time.AfterFunc(20*time.Second, func() { gaveUp.Store(true); _ = held.Rollback(ctx) })
	l.link(h)
	if giveUp.Stop(); gaveUp.Load() {
		t.Error("reading a link waited until the matching lock was free")
	}
	_ = held.Rollback(ctx)
	wg.Wait()
}

func (l *hvLab) inventoryAs(node hvHost) {
	req := httptest.NewRequest(http.MethodPost, "/hosts/guests", bytes.NewReader(hvFixture(l.t, "inventory.json")))
	req.Header.Set("X-API-ID", node.apiID)
	req.Header.Set("X-API-KEY", node.key)
	rec := httptest.NewRecorder()
	l.router.ServeHTTP(rec, req.WithContext(hostctx.WithDB(context.Background(), l.d)))
	if rec.Code != http.StatusOK {
		l.t.Errorf("a list while matching was locked: %d %s", rec.Code, rec.Body)
	}
}

func TestHypervisorOneHostCannotHoldEveryPlace(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	slow, node := l.host("slow"), l.host("pve1")
	send := func(h hvHost, body io.Reader) int {
		req := httptest.NewRequest(http.MethodPost, "/hosts/guests", body)
		req.Header.Set("X-API-ID", h.apiID)
		req.Header.Set("X-API-KEY", h.key)
		rec := httptest.NewRecorder()
		l.router.ServeHTTP(rec, req.WithContext(hostctx.WithDB(context.Background(), l.d)))
		return rec.Code
	}
	body, writer := io.Pipe()
	ended := make(chan int, 1)
	go func() { ended <- send(slow, body) }()
	if _, err := writer.Write([]byte("{")); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		if code := send(slow, strings.NewReader("{}")); code != http.StatusTooManyRequests {
			t.Errorf("a second list while the first is still coming in: %d", code)
		}
	}
	if code := send(node, bytes.NewReader(hvFixture(t, "inventory.json"))); code != http.StatusOK {
		t.Errorf("another host meanwhile: %d", code)
	}
	_ = writer.Close()
	if code := <-ended; code != http.StatusBadRequest {
		t.Errorf("the slow list: %d", code)
	}
	if code := send(slow, strings.NewReader("{}")); code != http.StatusTooManyRequests {
		t.Errorf("right after a refused list: %d", code)
	}
	l.now = l.now.Add(hypervisor.MinInventoryGap)
	if code := send(slow, strings.NewReader("{}")); code != http.StatusBadRequest {
		t.Errorf("after the pause: %d", code)
	}
}

func TestHypervisorFirstReportIsAudited(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node := l.host("pve1")
	want := func(when string, n int) {
		t.Helper()
		if got := l.audits(store.AuditHypervisorReported, node.id); got != n {
			t.Errorf("%s: %d entries, want %d", when, got, n)
		}
	}
	l.inventory(node, nil)
	l.inventory(node, only("104"))
	want("after two lists", 1)
	var meta string
	if err := l.d.RawQueryRow(context.Background(), `SELECT concat_ws(' ', details::jsonb->>'host_name', details::jsonb->>'node_name', details::jsonb->>'platform_name', details::jsonb->>'cluster_name', details::jsonb->>'automatic') FROM audit_logs WHERE event = $1`,
		store.AuditHypervisorReported).Scan(&meta); err != nil || meta != "pve1 pve1 Proxmox VE office true" {
		t.Errorf("entry = %q (%v)", meta, err)
	}
	l.now = l.now.Add(hypervisor.MinInventoryGap)
	if code, _ := l.call(http.MethodPost, "/hosts/guests", hvFixture(t, "inventory_not_a_hypervisor.json"), &node); code != http.StatusOK {
		t.Fatalf("no longer a hypervisor: %d", code)
	}
	l.inventory(node, nil)
	want("after it was none for a while", 2)
}

func TestHypervisorGoneGuestsDoNotPileUp(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node, h := l.host("pve1"), l.host("db-01")
	l.report(h, hvUUID, hvMACVM)
	l.inventory(node, nil)
	rows := func() (n int) {
		if err := l.d.RawQueryRow(context.Background(), `SELECT count(*) FROM hypervisor_guests`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for i := range 6 {
		l.inventory(node, func(inv map[string]any) {
			for j, g := range inv["guests"].([]any) {
				g.(map[string]any)["external_id"], g.(map[string]any)["hardware_uuid"], g.(map[string]any)["macs"] = fmt.Sprint(1000+i*10+j), nil, []string{}
			}
		})
	}
	if n := rows(); n != 4 {
		t.Errorf("%d rows after six new sets of three guests, want those three and the linked one", n)
	}
	if got := l.link(h); got["problem"] != "gone" {
		t.Errorf("the linked guest: %v", got)
	}
	code, _ := l.call(http.MethodPost, "/hosts/guests", hvFixture(t, "inventory.json"), &node)
	if code != http.StatusTooManyRequests {
		t.Errorf("a second list at once: %d", code)
	}
}

func TestHypervisorRivalAfterLinking(t *testing.T) {
	for by, trust := range map[string]string{"": "linked", "person": "linked", "proof": "verified"} {
		t.Run("verified by "+by, func(t *testing.T) {
			l := newHVLab(t, pgtest.OpenEmpty(t))
			fake, node, h := l.host("pve2"), l.host("pve1"), l.host("db-01")
			l.report(h, hvUUID, hvMACVM)
			l.inventory(node, only("104"))
			if by != "" {
				l.exec(`UPDATE host_hypervisor_links SET trust = 'verified', verified_by = $1, verified_at = NOW()`, by)
			}
			claim := func(inv map[string]any) {
				only("104")(inv)
				g := inv["guests"].([]any)[0].(map[string]any)
				inv["cluster_key"], g["external_id"], g["platform_uid"] = "ca:fake", "666", "fake"
			}
			holds := func(when, problem string) {
				t.Helper()
				got := l.link(h)
				guest, _ := got["guest"].(map[string]any)
				if got["state"] != "linked" || guest["external_id"] != "104" || got["trust"] != trust || fmt.Sprint(got["problem"]) != problem {
					t.Fatalf("%s: %v", when, got)
				}
				if want := map[string]int{"ambiguous": 2}[problem]; len(got["candidates"].([]any)) != want {
					t.Errorf("%s: candidates = %v", when, got["candidates"])
				}
			}
			for range 2 {
				l.inventory(fake, claim)
				holds("while another node claims the guest", "ambiguous")
			}
			matchesFixture(t, map[string]string{"linked": "link_claimed.json", "verified": "link_claimed_verified.json"}[trust], l.link(h))
			var claims int
			if err := l.d.RawQueryRow(context.Background(), `SELECT count(*) FROM audit_logs WHERE event = $1 AND details::jsonb->>'claimed_by_node_host_id' = $2 AND details::jsonb->>'node_host_id' = $3`,
				store.AuditHypervisorLinkProblem, fake.id, node.id).Scan(&claims); err != nil || claims != 1 {
				t.Errorf("%d claims audited (%v)", claims, err)
			}
			if by == "proof" {
				l.want(http.StatusOK, http.MethodPost, "/hosts/"+h.id+"/hypervisor-link/detect", "")
				holds("after detecting again", "ambiguous")
				guest := l.link(h)["guest"].(map[string]any)["id"].(string)
				l.want(http.StatusOK, http.MethodPut, "/hosts/"+h.id+"/hypervisor-link", `{"guest_id":"`+guest+`"}`)
				holds("after a person kept it", "ambiguous")
			}
			l.inventory(fake, only())
			holds("after the claim went away", "<nil>")
		})
	}
}

func (l *hvLab) prove(h hvHost) {
	l.t.Helper()
	l.exec(`UPDATE host_hypervisor_links SET trust = 'verified', verified_by = 'proof', verified_at = NOW() WHERE host_id = $1`, h.id)
}

// claimed is a list that names the guest 104 as another cluster's 666.
func claimed(inv map[string]any) {
	only("104")(inv)
	g := inv["guests"].([]any)[0].(map[string]any)
	inv["cluster_key"], g["external_id"], g["platform_uid"] = "ca:fake", "666", "fake"
}

func brief(got map[string]any) string {
	g, _ := got["guest"].(map[string]any)
	n, _ := got["node"].(map[string]any)
	return fmt.Sprint(got["state"], " ", g["external_id"], " ", n["name"], " ", got["method"], " ", got["trust"], " ", got["problem"])
}

func TestHypervisorProvenLinkWaitsForItsGuest(t *testing.T) {
	for name, claim := range map[string]func(map[string]any){
		"claimed by UUID and MAC": claimed,
		"claimed by MAC": func(inv map[string]any) {
			claimed(inv)
			inv["guests"].([]any)[0].(map[string]any)["hardware_uuid"] = uuid.NewString()
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newHVLab(t, pgtest.OpenEmpty(t))
			fake, one, two, h := l.host("fake"), l.host("pve1"), l.host("pve2"), l.host("db-01")
			l.report(h, hvUUID, hvMACVM)
			l.inventory(one, only("104"))
			l.prove(h)
			l.inventory(fake, claim)
			l.inventory(one, only())
			if got := brief(l.link(h)); got != "linked 104 pve1 uuid verified gone" {
				t.Errorf("after the guest left its node: %s", got)
			}
			l.inventory(fake, claim)
			if got := brief(l.link(h)); got != "linked 104 pve1 uuid verified gone" {
				t.Errorf("after the claim came again: %s", got)
			}
			l.inventory(two, only("104"))
			if got := l.link(h); got["node"].(map[string]any)["name"] != "pve2" || got["trust"] != "verified" {
				t.Errorf("after the new node reported: %s", brief(got))
			}
			l.inventory(two, func(inv map[string]any) { inv["inventory_allowed"], inv["guests"] = false, []any{} })
			var trust, problem string
			if err := l.d.RawQueryRow(context.Background(), `SELECT trust, problem FROM host_hypervisor_links WHERE host_id = $1`, h.id).Scan(&trust, &problem); err != nil || trust != "verified" || problem != "gone" {
				t.Errorf("after the node's guests were deleted: %s %s (%v)", trust, problem, err)
			}
		})
	}
}

func TestHypervisorCopyOfAGuestIsFlagged(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	one, two, h := l.host("pve1"), l.host("pve2"), l.host("db-01")
	ctx := hostctx.WithDB(context.Background(), l.d)
	l.report(h, hvUUID, hvMACVM)
	l.inventory(one, only("104"))
	l.prove(h)
	both := func() {
		l.inventory(one, only("104"))
		l.inventory(two, only("104"))
	}
	both()
	l.now = l.now.Add(29 * time.Minute)
	both()
	if err := l.h.links.Tidy(ctx, l.now); err != nil {
		t.Fatal(err)
	}
	if got := brief(l.link(h)); got != "linked 104 pve1 uuid verified <nil>" {
		t.Errorf("while the guest could still be moving: %s", got)
	}
	l.now = l.now.Add(2 * time.Minute)
	both()
	if err := l.h.links.Tidy(ctx, l.now); err != nil {
		t.Fatal(err)
	}
	if got := brief(l.link(h)); got != "linked 104 pve1 uuid verified ambiguous" {
		t.Errorf("a copy: %s", got)
	}
	l.inventory(two, only())
	if got := brief(l.link(h)); got != "linked 104 pve1 uuid verified <nil>" {
		t.Errorf("after the copy went away: %s", got)
	}

	for _, step := range []struct{ from, to hvHost }{{one, two}, {two, one}, {one, two}} {
		l.now = l.now.Add(40 * time.Minute)
		l.inventory(step.to, only("104"))
		if err := l.h.links.Tidy(ctx, l.now); err != nil {
			t.Fatal(err)
		}
		if got := l.link(h); got["problem"] != nil || got["trust"] != "verified" {
			t.Errorf("a guest that moves there and back is flagged: %s", brief(got))
		}
		l.inventory(step.from, only())
	}
}

func TestHypervisorManyClaimedAddressesKeepTheLink(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	fake, node, h := l.host("fake"), l.host("pve1"), l.host("web-02")
	macs := []string{hvMACCt}
	for i := range 40 {
		macs = append(macs, fmt.Sprintf("02:42:ac:11:00:%02x", i))
	}
	l.report(h, "", macs...)
	l.inventory(node, only("112"))
	l.prove(h)
	l.inventory(fake, func(inv map[string]any) {
		only("104", "112")(inv)
		inv["cluster_key"] = "ca:fake"
		for i, g := range inv["guests"].([]any) {
			g.(map[string]any)["external_id"], g.(map[string]any)["hardware_uuid"], g.(map[string]any)["kind"], g.(map[string]any)["macs"] = fmt.Sprint(900+i), nil, "container", macs[1+20*i:21+20*i]
		}
	})
	if got := brief(l.link(h)); got != "linked 112 pve1 mac verified ambiguous" {
		t.Errorf("a host with 40 claimed addresses: %s", got)
	}
}

func TestHypervisorClaimsAreAuditedOnceADay(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	fake, second, node, h, free := l.host("fake"), l.host("fake2"), l.host("pve1"), l.host("db-01"), l.host("web-02")
	l.report(h, hvUUID, hvMACVM)
	l.report(free, "", hvMACCt)
	l.inventory(node, only("104", "112"))
	l.prove(h)
	claimsBoth := func(key string) func(map[string]any) {
		return func(inv map[string]any) {
			only("104", "112")(inv)
			inv["cluster_key"] = key
			for i, g := range inv["guests"].([]any) {
				g.(map[string]any)["external_id"], g.(map[string]any)["platform_uid"] = fmt.Sprint(900+i), "fake"
			}
		}
	}
	toggle := func(n hvHost, key string) {
		for range 3 {
			l.inventory(n, claimsBoth(key))
			l.inventory(n, only())
		}
	}
	want := func(when string, n int) {
		t.Helper()
		for _, host := range []hvHost{h, free} {
			if got := l.audits(store.AuditHypervisorLinkProblem, host.id); got != n {
				t.Errorf("%s: %d entries, want %d", when, got, n)
			}
		}
	}
	toggle(fake, "ca:one")
	want("one node, six lists", 1)
	toggle(second, "ca:two")
	want("a second node", 2)
	l.exec(`UPDATE policy_scheduler_leases SET expires_at = NOW() - INTERVAL '1 second'`)
	toggle(fake, "ca:one")
	want("the next day", 3)
}

func TestHypervisorOneNodeCannotFillTheCandidates(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	fake, node, h := l.host("a-fake"), l.host("pve1"), l.host("db-01")
	l.report(h, hvUUID, hvMACVM)
	l.inventory(node, only("104"))
	l.inventory(fake, func(inv map[string]any) {
		inv["cluster_key"] = "ca:fake"
		guests := make([]any, 30)
		for i := range guests {
			guests[i] = map[string]any{"external_id": fmt.Sprint(500 + i), "kind": "vm", "name": "x", "state": "running", "hardware_uuid": hvUUID, "platform_uid": nil, "macs": []string{hvMACVM}, "snapshot": nil}
		}
		inv["guests"] = guests
	})
	got := l.link(h)
	list := got["candidates"].([]any)
	if len(list) != 3 || got["candidates_total"] != 31.0 || list[0].(map[string]any)["external_id"] != "104" {
		t.Errorf("%d candidates of %v, the first is %v", len(list), got["candidates_total"], list[0])
	}
	found := l.want(http.StatusOK, http.MethodGet, "/hypervisor-guests?unlinked=true&search=104&host_id="+h.id, "")["guests"].([]any)
	if len(found) != 1 || found[0].(map[string]any)["external_id"] != "104" {
		t.Errorf("searching for the linked guest: %v", found)
	}
	all := l.want(http.StatusOK, http.MethodGet, "/hypervisor-guests?unlinked=true&host_id="+h.id, "")["guests"].([]any)
	if len(all) != 31 || all[0].(map[string]any)["external_id"] != "104" {
		t.Errorf("%d guests to pick from, the first is %v", len(all), all[0])
	}
	if others := l.want(http.StatusOK, http.MethodGet, "/hypervisor-guests?unlinked=true&search=104", "")["guests"].([]any); len(others) != 0 {
		t.Errorf("another host is offered a linked guest: %v", others)
	}
}

func TestHypervisorPickAgainstTheMatchHasItsOwnProblem(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node, h := l.host("pve1"), l.host("db-01")
	l.report(h, hvUUID, hvMACVM)
	l.inventory(node, nil)
	other := l.want(http.StatusOK, http.MethodGet, "/hypervisor-guests?search=131", "")["guests"].([]any)[0].(map[string]any)["id"].(string)
	if got := brief(l.want(http.StatusOK, http.MethodPut, "/hosts/"+h.id+"/hypervisor-link", `{"guest_id":"`+other+`"}`)); got != "linked 131 pve1 manual linked mismatch" {
		t.Errorf("after the pick: %s", got)
	}
	if got := brief(l.want(http.StatusOK, http.MethodPost, "/hosts/"+h.id+"/hypervisor-link/detect", "")); got != "linked 104 pve1 uuid linked <nil>" {
		t.Errorf("after detecting again: %s", got)
	}
}

func TestHypervisorRefusedListsAreLoggedShort(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node := l.host("pve1")
	var logged bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	defer slog.SetDefault(before)
	body := append(append([]byte(`{"snapshots":{"max_used_percent":`), bytes.Repeat([]byte("9"), 500000)...), "}}"...)
	if code, _ := l.call(http.MethodPost, "/hosts/guests", body, &node); code != http.StatusBadRequest {
		t.Fatalf("refused with %d", code)
	}
	if n := logged.Len(); n == 0 || n > 600 {
		t.Errorf("%d bytes logged", n)
	}
}

func TestHypervisorGuestThatArrivesWithoutItsUIDLosesTheTrust(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	one, two, h := l.host("pve1"), l.host("pve2"), l.host("db-01")
	l.report(h, hvUUID, hvMACVM)
	l.inventory(one, only("104"))
	l.prove(h)
	bare := func(inv map[string]any) {
		only("104")(inv)
		inv["guests"].([]any)[0].(map[string]any)["platform_uid"] = nil
	}
	l.inventory(one, bare)
	if got := l.link(h); got["trust"] != "verified" {
		t.Errorf("the uid went missing in place: %s", brief(got))
	}
	l.inventory(one, only())
	l.inventory(two, bare)
	if got := brief(l.link(h)); got != "linked 104 pve2 uuid linked <nil>" {
		t.Errorf("after the move: %s", got)
	}
}

func TestHypervisorDetectKeepsALinkWithoutABetterMatch(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	fake, node, h := l.host("fake"), l.host("pve1"), l.host("db-01")
	detect := func(want string) {
		t.Helper()
		if got := brief(l.want(http.StatusOK, http.MethodPost, "/hosts/"+h.id+"/hypervisor-link/detect", "")); got != want {
			t.Errorf("detect: %s, want %s", got, want)
		}
	}
	l.report(h, hvUUID, hvMACVM)
	l.inventory(node, only("104"))
	l.inventory(fake, claimed)
	detect("linked 104 pve1 uuid linked ambiguous")

	other := l.host("other")
	l.report(other, "", "02:00:00:00:00:09")
	l.inventory(node, only("104", "131"))
	pick := l.want(http.StatusOK, http.MethodGet, "/hypervisor-guests?search=131", "")["guests"].([]any)[0].(map[string]any)["id"].(string)
	l.want(http.StatusOK, http.MethodPut, "/hosts/"+other.id+"/hypervisor-link", `{"guest_id":"`+pick+`"}`)
	l.inventory(node, only("104"))
	h = other
	detect("linked 131 pve1 manual linked gone")
	if n := l.audits(store.AuditHypervisorLinkRemoved, other.id); n != 0 {
		t.Errorf("%d removals audited", n)
	}
	l.report(other, "", hvMACOff)
	l.inventory(node, func(inv map[string]any) {
		only("104", "131")(inv)
		inv["guests"].([]any)[1].(map[string]any)["external_id"] = "140"
	})
	detect("linked 140 pve1 mac linked <nil>")
}

func TestHypervisorEveryChoiceOfAPersonIsAudited(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	fake, node, h := l.host("fake"), l.host("pve1"), l.host("db-01")
	l.exec(`INSERT INTO users (id, username, email, password_hash, role, updated_at) VALUES ('u', 'u', 'u@example.com', 'x', 'admin', NOW())`)
	l.report(h, hvUUID, hvMACVM)
	l.inventory(node, only("104"))
	guest := l.link(h)["guest"].(map[string]any)["id"].(string)
	keep := func(want string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/hosts/"+h.id+"/hypervisor-link", strings.NewReader(`{"guest_id":"`+guest+`"}`))
		ctx := context.WithValue(context.WithValue(hostctx.WithDB(req.Context(), l.d), middleware.UserRoleKey, l.role), middleware.UserIDKey, "u")
		rec := httptest.NewRecorder()
		l.router.ServeHTTP(rec, req.WithContext(ctx))
		if rec.Code != http.StatusOK {
			t.Fatalf("keep: %d %s", rec.Code, rec.Body)
		}
		var got string
		if err := l.d.RawQueryRow(context.Background(), `SELECT concat_ws(' ', user_id, details::jsonb->>'automatic', details::jsonb->>'kept', details::jsonb->>'settled_problem') FROM audit_logs
			WHERE event = $1 AND details::jsonb->>'host_id' = $2 ORDER BY created_at DESC, ctid DESC LIMIT 1`, store.AuditHypervisorLinkSet, h.id).Scan(&got); err != nil || got != want {
			t.Errorf("entry = %q, want %q (%v)", got, want, err)
		}
	}
	keep("u false true")
	l.exec(`UPDATE host_hypervisor_links SET method = 'uuid'`)
	l.inventory(fake, claimed)
	keep("u false true ambiguous")
	if got := brief(l.link(h)); got != "linked 104 pve1 manual linked <nil>" {
		t.Errorf("kept: %s", got)
	}
	l.exec(`UPDATE host_hypervisor_links SET method = 'uuid'`)
	l.prove(h)
	if err := l.h.links.Tidy(hostctx.WithDB(context.Background(), l.d), l.now); err != nil {
		t.Fatal(err)
	}
	keep("u false true ambiguous")
	if got := brief(l.link(h)); got != "linked 104 pve1 uuid verified ambiguous" {
		t.Errorf("a proven link that was kept: %s", got)
	}
	if n := l.audits(store.AuditHypervisorLinkSet, h.id); n != 4 {
		t.Errorf("%d choices audited, want the first link and three", n)
	}
	l.report(h, uuid.NewString(), "02:00:00:00:00:55")
	l.inventory(node, only("104"))
	if got := l.link(h); got["trust"] != "linked" || got["problem"] != "changed" {
		t.Errorf("a kept link after the host became another machine: %s", brief(got))
	}
}

func TestHypervisorRealNodeReportsAfterAFalseOne(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	fake, node, h := l.host("fake"), l.host("pve1"), l.host("db-01")
	l.report(h, hvUUID, hvMACVM)
	l.inventory(fake, func(inv map[string]any) {
		only("104")(inv)
		inv["cluster_key"], inv["guests"].([]any)[0].(map[string]any)["external_id"] = "ca:fake", "666"
	})
	l.exec(`UPDATE host_hypervisor_links SET trust = 'verified', verified_by = 'person'`)
	l.inventory(node, only("104"))
	got := l.link(h)
	if got["state"] != "linked" || got["problem"] != "ambiguous" || got["trust"] != "linked" || len(got["candidates"].([]any)) != 2 {
		t.Fatalf("after the real node reported the same guest: %v", got)
	}
	free := l.want(http.StatusOK, http.MethodGet, "/hypervisor-guests?search=104", "")["guests"].([]any)[0].(map[string]any)["id"].(string)
	got = l.want(http.StatusOK, http.MethodPut, "/hosts/"+h.id+"/hypervisor-link", `{"guest_id":"`+free+`"}`)
	if got["guest"].(map[string]any)["external_id"] != "104" || got["problem"] != nil {
		t.Errorf("after a person picked the real one: %v", got)
	}
}

func TestHypervisorNodeEnds(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node, h := l.host("pve1"), l.host("db-01")
	l.report(h, hvUUID, hvMACVM)
	l.inventory(node, nil)
	for range 2 {
		l.now = l.now.Add(hypervisor.MinInventoryGap)
		if code, out := l.call(http.MethodPost, "/hosts/guests", []byte(`{"hypervisor": false}`), &node); code != http.StatusOK || out["ok"] != true {
			t.Fatalf("no longer a hypervisor: %d %v", code, out)
		}
		if got := l.want(http.StatusOK, http.MethodGet, "/hosts/"+node.id+"/guests", ""); got["reported_at"] != nil || l.link(h)["state"] != "none" {
			t.Errorf("the node's data is still there: %v", got)
		}
	}
	l.inventory(node, nil)
	links := l.h.links
	ctx := hostctx.WithDB(context.Background(), l.d)
	if err := links.Tidy(ctx, l.now.Add(hypervisor.KeepSilentNodeFor-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if l.link(h)["state"] != "linked" {
		t.Error("a node was forgotten too early")
	}
	if err := links.Tidy(ctx, l.now.Add(hypervisor.KeepSilentNodeFor+time.Minute)); err != nil {
		t.Fatal(err)
	}
	if l.link(h)["state"] != "none" {
		t.Error("a node without a list for a week is still there")
	}
}

func TestHypervisorMatchesAgainWhenARivalLeaves(t *testing.T) {
	for name, leave := range map[string]func(l *hvLab, node, clone hvHost){
		"hosts deleted in bulk": func(l *hvLab, _, clone hvHost) {
			if n, err := store.NewHostsStore(l.d).DeleteMany(context.Background(), []string{clone.id}); err != nil || n != 1 {
				l.t.Fatal(n, err)
			}
		},
		"node is no hypervisor any more": func(l *hvLab, node, _ hvHost) {
			l.now = l.now.Add(hypervisor.MinInventoryGap)
			if code, out := l.call(http.MethodPost, "/hosts/guests", []byte(`{"hypervisor": false}`), &node); code != http.StatusOK {
				l.t.Fatal(code, out)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newHVLab(t, pgtest.OpenEmpty(t))
			node, second, h, clone := l.host("pve1"), l.host("pve2"), l.host("db-01"), l.host("clone")
			l.inventory(node, only("104"))
			if strings.HasPrefix(name, "node") {
				l.inventory(second, claimed)
			} else {
				l.report(clone, hvUUID, hvMACVM)
				l.exec(`DELETE FROM host_hypervisor_links`)
				l.exec(`INSERT INTO host_hypervisor_links (host_id, trust, problem, created_at, updated_at) VALUES ($1, 'linked', 'ambiguous', NOW(), NOW())`, clone.id)
			}
			l.report(h, hvUUID, hvMACVM)
			if got := l.link(h); got["state"] != "ambiguous" {
				t.Fatalf("before: %v", got)
			}
			leave(l, node, clone)
			if got := l.link(h); got["state"] != "linked" {
				t.Errorf("after: %v", got)
			}
		})
	}
}

func TestHypervisorHidesNamesWithoutViewHosts(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node, h, other := l.host("secret-node"), l.host("secret-host"), l.host("mine")
	l.report(h, hvUUID, hvMACVM)
	l.inventory(node, nil)
	l.role = "no-such-role"
	seen := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	clean := func(what string, v any) {
		t.Helper()
		for _, secret := range []string{"secret-", node.id, h.id, "db-01", "web-02", "office"} {
			if strings.Contains(seen(v), secret) {
				t.Errorf("%s shows %q: %s", what, secret, seen(v))
			}
		}
	}
	picker := l.want(http.StatusOK, http.MethodGet, "/hypervisor-guests", "")
	clean("picker", picker)
	if g := picker["guests"].([]any)[0].(map[string]any); g["host"] == nil {
		t.Error("the picker does not say that the guest is taken")
	}
	if got := l.want(http.StatusOK, http.MethodGet, "/hypervisor-guests?search=db-01", ""); got["total"] != 0.0 {
		t.Error("a search by name tells which guests exist")
	}
	held := picker["guests"].([]any)[0].(map[string]any)["id"].(string)
	free := picker["guests"].([]any)[2].(map[string]any)["id"].(string)
	clean("conflict", l.want(http.StatusConflict, http.MethodPut, "/hosts/"+other.id+"/hypervisor-link", `{"guest_id":"`+held+`"}`))
	clean("link", l.want(http.StatusOK, http.MethodPut, "/hosts/"+other.id+"/hypervisor-link", `{"guest_id":"`+free+`"}`))

	fake := l.host("secret-fake")
	l.inventory(fake, func(inv map[string]any) {
		claimed(inv)
		inv["node_name"] = "secret-fake"
	})
	got := l.link(h)
	if list := got["candidates"].([]any); len(list) != 2 || list[0].(map[string]any)["host"] == nil {
		t.Errorf("candidates = %v", list)
	}
	clean("candidates of a linked host", got)
	l.exec(`DELETE FROM host_hypervisor_links`)
	if err := l.h.links.Tidy(hostctx.WithDB(context.Background(), l.d), l.now); err != nil {
		t.Fatal(err)
	}
	if got = l.link(h); got["state"] != "ambiguous" || len(got["candidates"].([]any)) != 2 {
		t.Errorf("without a link: %v", got)
	}
	clean("candidates of a host without a link", got)
}

func TestGuestInventoryPermissionNeedsANode(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node := l.host("pve1")
	stored := func() bool {
		b, _ := json.Marshal(map[string]any{"packages": []map[string]any{{"name": "bash", "currentVersion": "5"}}, "hostname": "h", "osType": "debian", "osVersion": "13",
			"host_permissions": map[string]any{"mode": "full", "allow_guest_inventory": true}})
		if code, out := l.call(http.MethodPost, "/hosts/update", b, &node); code != http.StatusOK {
			t.Fatalf("report: %d %v", code, out)
		}
		var v bool
		if err := l.d.RawQueryRow(context.Background(), `SELECT COALESCE(agent_permissions ? 'allow_guest_inventory', false) FROM hosts WHERE id = $1`, node.id).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if stored() {
		t.Error("a host that is not a node set a node's permission")
	}
	l.inventory(node, nil)
	if !stored() {
		t.Error("a node's permission was not stored")
	}
}

func TestHypervisorBurstLeavesOtherContextsAlone(t *testing.T) {
	busy, calm := newHVLab(t, smallPool(t)), newHVLab(t, smallPool(t))
	nodes := make([]hvHost, 60)
	for i := range nodes {
		nodes[i] = busy.host(fmt.Sprint("n", i))
	}
	other := calm.host("pve1")
	calm.inventory(other, nil)
	var wg sync.WaitGroup
	done := make(chan struct{})
	for _, n := range nodes {
		wg.Go(func() { busy.inventoryAs(n) })
	}
	go func() { wg.Wait(); close(done) }()
	worst, lists := time.Duration(0), 0
	for running := true; running; lists++ {
		start := time.Now()
		calm.inventory(other, func(inv map[string]any) { only("104")(inv); inv["cluster_key"] = fmt.Sprint("id:", lists) })
		worst = max(worst, time.Since(start))
		select {
		case <-done:
			running = false
		default:
		}
	}
	t.Logf("%d lists of another context during the burst, the slowest in %s", lists, worst)
	// Counted and not timed, so a slow machine does not matter: about 35 on their own, at most 14 when the contexts share a queue or a pool.
	if lists < len(nodes)/3 {
		t.Errorf("another context got only %d lists through during a burst of %d", lists, len(nodes))
	}
}

type trackedBody struct {
	io.Reader
	once    sync.Once
	reading *atomic.Int32
	most    *atomic.Int32
}

func (b *trackedBody) Read(p []byte) (int, error) {
	b.once.Do(func() {
		n := b.reading.Add(1)
		for m := b.most.Load(); n > m && !b.most.CompareAndSwap(m, n); m = b.most.Load() {
		}
	})
	return b.Reader.Read(p)
}

func (b *trackedBody) Close() error { return nil }

func TestHypervisorWaitingListsAreNotRead(t *testing.T) {
	d, ctx := smallPool(t), context.Background()
	l := newHVLab(t, d)
	first := l.host("first")
	l.inventory(first, nil)
	held, err := d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := held.Exec(ctx, `SELECT 1 FROM hypervisors WHERE host_id = $1 FOR UPDATE`, first.id); err != nil {
		t.Fatal(err)
	}
	l.now = l.now.Add(time.Minute)
	nodes := []hvHost{first}
	for i := range 40 {
		nodes = append(nodes, l.host(fmt.Sprint("n", i)))
	}
	var reading, most atomic.Int32
	var wg sync.WaitGroup
	for i, n := range nodes {
		wg.Go(func() {
			req := httptest.NewRequest(http.MethodPost, "/hosts/guests", &trackedBody{Reader: bytes.NewReader(hvFixture(t, "inventory.json")), reading: &reading, most: &most})
			req.Header.Set("X-API-ID", n.apiID)
			req.Header.Set("X-API-KEY", n.key)
			rec := httptest.NewRecorder()
			l.router.ServeHTTP(rec, req.WithContext(hostctx.WithDB(ctx, d)))
			if rec.Code != http.StatusOK {
				t.Errorf("list %d: %d %s", i, rec.Code, rec.Body)
			}
		})
		if i == 0 {
			reaches(t, "the first list to wait for its row", func() bool { return waitingForLocks(t, held) == 1 })
		}
	}
	reaches(t, "eight lists to be read", func() bool { return most.Load() >= 8 })
	time.Sleep(300 * time.Millisecond)
	if n := most.Load(); n != 8 {
		t.Errorf("%d lists were read while the first waited, want 8", n)
	}
	_ = held.Rollback(ctx)
	wg.Wait()
}

func TestHypervisorNewClusterKeyKeepsLinksAndTrust(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	one, two := l.host("pve1"), l.host("pve2")
	vm, ct, picked := l.host("db-01"), l.host("web-02"), l.host("picked")
	key := func(k string, guests func(map[string]any)) func(map[string]any) {
		return func(inv map[string]any) {
			inv["cluster_key"] = k
			guests(inv)
		}
	}
	const old, upgraded = "ca:0123456789abcdef", "id:w5qczgiem26qnwzwsoil"
	l.report(vm, hvUUID, hvMACVM)
	l.report(ct, "", hvMACCt)
	l.inventory(one, key(old, only("104", "112", "131")))
	l.inventory(two, key(old, only()))
	free := l.want(http.StatusOK, http.MethodGet, "/hypervisor-guests?search=131", "")["guests"].([]any)[0].(map[string]any)["id"].(string)
	l.want(http.StatusOK, http.MethodPut, "/hosts/"+picked.id+"/hypervisor-link", `{"guest_id":"`+free+`"}`)
	l.exec(`UPDATE host_hypervisor_links SET trust = 'verified', verified_by = 'proof', verified_at = NOW()`)

	hosts := map[string]hvHost{"uuid": vm, "mac": ct, "manual": picked}
	check := func(when, node string) {
		t.Helper()
		for method, h := range hosts {
			got := l.link(h)
			if got["state"] != "linked" || got["trust"] != "verified" || got["problem"] != nil || got["method"] != method || got["node"].(map[string]any)["name"] != node {
				t.Errorf("%s, linked by %s: %v", when, method, got)
			}
		}
		var stale int
		if err := l.d.RawQueryRow(context.Background(), `SELECT count(*) FROM host_hypervisor_links l JOIN hypervisor_guests g ON g.id = l.guest_id JOIN hypervisors h ON h.host_id = g.node_host_id
			WHERE l.pinned_cluster_key IS DISTINCT FROM h.cluster_key`).Scan(&stale); err != nil || stale != 0 {
			t.Errorf("%s: %d links pin another key (%v)", when, stale, err)
		}
	}
	check("before", "pve1")
	l.inventory(one, key(upgraded, only("104", "112", "131")))
	check("after the first node was upgraded", "pve1")
	l.inventory(two, key(upgraded, only()))
	check("after both nodes were upgraded", "pve1")
	for event, want := range map[string]int{store.AuditHypervisorLinkProblem: 0, store.AuditHypervisorLinkRemoved: 0, store.AuditHypervisorLinkSet: 1} {
		for _, h := range hosts {
			if n := l.audits(event, h.id); n != want {
				t.Errorf("%s audited %d times for one host, want %d", event, n, want)
			}
		}
	}

	l.inventory(two, key(upgraded, only("104", "112", "131")))
	l.inventory(one, key(upgraded, only()))
	check("after the guests moved", "pve2")
}
