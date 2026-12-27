package msp_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

func (r *rig) agentReport(o *owner, i int, body string) {
	r.t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("agentkey"), bcrypt.MinCost)
	if err != nil {
		r.t.Fatal(err)
	}
	r.exec(`UPDATE hosts SET api_key = $1 WHERE id = $2`, string(hash), o.hosts[i])
	req := httptest.NewRequest(http.MethodPost, "http://a.example.com/api/v1/hosts/update", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-ID", o.apis[i])
	req.Header.Set("X-API-KEY", "agentkey")
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		r.t.Fatalf("agent report: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAReportFromOneClientsHostReachesNoOtherClient(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	w, _, _ := seedAll(r)
	r.exec(`UPDATE repositories SET url = 'https://archive.example/ubuntu' WHERE id = $1`, r.alpha.repoID)
	get := func(p string) string { return r.do(r.alpha.token, http.MethodGet, "/api/v1/"+p, "").Body.String() }
	before := map[string]string{}
	for _, p := range pageRequests(r.alpha) {
		if a := canonical(get(p)); a == canonical(get(p)) {
			before[p] = a
		}
	}
	exact := map[string]string{}
	for _, p := range []string{"packages", "packages?search=common", "packages/common-pkg", "packages/common-pkg/hosts", "packages/categories/list", "packages/" + r.alpha.pkgID} {
		exact[p] = get(p)
	}
	r.agentReport(r.beta, 0, `{"osType":"ubuntu","osVersion":"24.04","hostname":"b","ip":"10.0.0.9","architecture":"x","agentVersion":"2.2.0","machineId":"m",
		"packages":[{"name":"common-pkg","description":"BETAMARK-DESC","category":"BETAMARK-CAT","currentVersion":"1","availableVersion":"BETAMARK-VER","needsUpdate":true}],
		"repositories":[{"name":"BETAMARK-REPO","url":"https://archive.example/ubuntu","distribution":"noble","components":"main","repoType":"BETAMARK-TYPE","isEnabled":true,"isSecure":true}]}`)
	var stored string
	if err := r.d.RawQueryRow(t.Context(), `SELECT concat_ws(' ', p.description, p.category, p.latest_version, (SELECT name FROM repositories WHERE id = $2)) FROM packages p WHERE p.id = $1`, w.common, r.alpha.repoID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != "BETAMARK-DESC BETAMARK-CAT BETAMARK-VER BETAMARK-REPO" {
		t.Fatalf("the report did not change the shared rows, so this test proves nothing: %s", stored)
	}
	for p, want := range exact {
		if got := get(p); got != want {
			t.Errorf("%s changed\nbefore %.700s\nafter  %.700s", p, want, got)
		}
	}
	for p, want := range before {
		if got := canonical(get(p)); got != want || leaks(got, []string{"betamark"}) != "" {
			t.Errorf("%s changed\nbefore %.500s\nafter  %.500s", p, want, got)
		}
	}
	if len(before) < 60 {
		t.Errorf("only %d pages were compared", len(before))
	}
}

func TestDatesDoNotTellThatAnotherClientHadAPackageBefore(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	id := uuid.NewString()
	r.insert("packages", map[string]any{"id": id, "name": "acme-erp", "created_at": "2025-01-02", "updated_at": "2025-01-03"})
	r.exec(`UPDATE vuln_cves SET fetched_at = '2025-01-02', full_fetched_at = '2025-01-03'`)
	r.insert("host_packages", map[string]any{"id": uuid.NewString(), "host_id": r.alpha.hosts[0], "package_id": id, "current_version": "2.0", "needs_update": false, "is_security_update": false, "last_checked": time.Now().UTC()})
	for _, p := range append(pageRequests(r.alpha), "packages/"+id, "packages?search=acme") {
		if body := r.do(r.alpha.token, http.MethodGet, "/api/v1/"+p, "").Body.String(); strings.Contains(body, "2025-01") {
			t.Errorf("%s shows a date from before the client had it: %s", p, body)
		}
	}
	r.want(r.alpha.token, "packages/"+id, 200, `"name":"acme-erp"`)
}

func TestOneClientCannotTakeEveryConnection(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	release := make(chan struct{})
	started := make(chan struct{}, 64)
	slow := miniRouter(r, r.alpha, func(http.ResponseWriter, *http.Request) { started <- struct{}{}; <-release })
	codes := make(chan *httptest.ResponseRecorder, 64)
	send := func(ctxRouter http.Handler) {
		rec := httptest.NewRecorder()
		ctxRouter.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/hosts/options", nil))
		codes <- rec
	}
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() { send(slow) })
	}
	for range 3 {
		<-started
	}
	for range 40 - 23 {
		var rec *httptest.ResponseRecorder
		select {
		case rec = <-codes:
		case <-time.After(10 * time.Second):
			close(release)
			t.Fatal("a client may have any number of requests open")
		}
		if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), `"code":"client_busy"`) || rec.Header().Get("Retry-After") == "" {
			t.Errorf("a request over the limit: %d %s", rec.Code, rec.Body.String())
		}
	}
	select {
	case <-started:
		t.Error("a fourth request of the same client ran at once")
	case <-time.After(100 * time.Millisecond):
	}
	r.want(r.beta.token, "hosts/options", 200, "betamark-host")
	r.want(r.login(staff+"-admin"), "dashboard/host-counts", 200, `"total":6`)
	close(release)
	wg.Wait()
	for range 23 {
		if rec := <-codes; rec.Code != http.StatusOK {
			t.Errorf("a waiting request: %d %s", rec.Code, rec.Body.String())
		}
	}
	r.want(r.alpha.token, "hosts/options", 200, "alphamark-host")
}

func TestClientQueriesHaveATimeLimit(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	d := clientDB(t, r, r.alpha)
	for range 3 {
		var limit string
		if err := d.RawQueryRow(r.alpha.scoped(t.Context()), `SHOW statement_timeout`).Scan(&limit); err != nil || limit != "15s" {
			t.Fatalf("statement_timeout %q %v", limit, err)
		}
	}
	var limit string
	if err := r.d.RawQueryRow(t.Context(), `SHOW statement_timeout`).Scan(&limit); err != nil || limit != "0" {
		t.Errorf("the staff connection changed: %q %v", limit, err)
	}
}
