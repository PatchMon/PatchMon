package handler

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/patchstream"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type readFixture struct {
	*postPatchFixture
	mux *chi.Mux
}

func newReadFixture(t *testing.T) *readFixture {
	f := &readFixture{newPostPatchFixture(t), chi.NewRouter()}
	f.h.hub = patchstream.NewHub()
	hosts, dashboard := store.NewHostsStore(f.d), store.NewDashboardStore(f.d)
	page := NewDashboardHandler(dashboard, hosts, store.NewPackagesStore(f.d), nil, store.NewDockerStore(f.d), nil, nil)
	api := NewApiHostsHandler(hosts, nil, f.d, dashboard, nil)
	inventory := &HostsHandler{hosts: hosts}
	f.mux.Get("/hosts/{hostId}", page.HostDetail)
	f.mux.Get("/api/{id}/network", api.GetHostNetwork)
	f.mux.Get("/packages", page.Packages)
	f.mux.Get("/api/{id}/packages", api.GetHostPackages)
	f.mux.Get("/api/{id}/system", api.GetHostSystem)
	f.mux.Get("/hosts/{hostId}/integrations/{integrationName}/status", inventory.GetIntegrationStatus)
	f.mux.Patch("/hosts/{hostId}/primary-interface", inventory.SetPrimaryInterface)
	compliance := NewComplianceHandler(store.NewComplianceStore(f.d), hosts, nil, nil, nil, nil, "", nil, nil)
	f.mux.Get("/scans/{hostId}/latest", compliance.GetLatestScan)
	f.mux.Get("/results/{scanId}", compliance.GetScanResults)
	f.mux.Get("/windows-updates/{hostId}", NewWindowsUpdatesHandler(hosts, f.d).ListForHost)
	f.mux.Get("/runs/{id}", f.h.GetRun)
	f.mux.Get("/runs/{id}/stream", f.h.ServeRunStream)
	return f
}

// ServeHTTP serves the context named in X-Context.
func (f *readFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := hostctx.WithDB(r.Context(), f.d)
	if name := r.Header.Get("X-Context"); name != "" {
		ctx = hostctx.WithEntry(ctx, &hostctx.Entry{ID: name, Host: name})
	}
	f.mux.ServeHTTP(w, r.WithContext(ctx))
}

func (f *readFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.d.Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *readFixture) host(interfaces string) string {
	id := newAgentHost(f.t, f.d)
	f.exec(`UPDATE hosts SET network_interfaces = $2::jsonb, disk_details = '[{"name": "/dev/sda1"}]', dns_servers = '["1.1.1.1"]' WHERE id = $1`, id, interfaces)
	return id
}

func (f *readFixture) run(hostID, output string) string {
	id := uuid.NewString()
	f.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, shell_output, created_at, updated_at) VALUES ($1, $2, 'j', 'patch_all', 'completed', $3, NOW(), NOW())`, id, hostID, output)
	return id
}

func (f *readFixture) get(path string) *httptest.ResponseRecorder {
	method, body := http.MethodGet, io.Reader(nil)
	if strings.HasSuffix(path, "primary-interface") {
		method, body = http.MethodPatch, strings.NewReader(`{"interface_name":"eth0"}`)
	}
	rec := httptest.NewRecorder()
	f.ServeHTTP(rec, httptest.NewRequest(method, path, body))
	return rec
}

func shrinkReadLane(t *testing.T, limit int64, wait, slow time.Duration) {
	t.Helper()
	old := readLane
	readLane = newBodyBudget(limit)
	readLane.wait, readLane.slow = wait, slow
	t.Cleanup(func() {
		waitFor(t, "giving every place back", func() bool { return used(readLane) == 0 })
		readLane = old
	})
}

func interfaces(item string, bytes int) string {
	return "[" + strings.Repeat(item+",", bytes/(len(item)+1)) + item + "]"
}

var longInterface = `{"name":"eth1","note":"` + strings.Repeat("x", 1000) + `"}`

func TestLargeAnswersTakeWhatTheyAskFor(t *testing.T) {
	f := newReadFixture(t)
	const eth = `{"name":"eth0","type":"ethernet","macAddress":"02:42:ac:11:00:02","mtu":1500,"status":"up","addresses":[{"address":"10.0.0.4","family":"inet","netmask":"/24"}]}`
	packages, docker := f.host("[]"), f.host("[]")
	f.exec(`WITH p AS (INSERT INTO packages (id, name, description, updated_at) SELECT gen_random_uuid(), 'libexample' || n || '-dev', repeat(E'\\x1b', 1000), NOW() FROM generate_series(1, 10000) n RETURNING id)
		INSERT INTO host_packages (id, host_id, package_id, current_version, available_version, needs_update) SELECT gen_random_uuid(), $1, id, '1:2.36.1-8+deb12u2', '1:2.36.1-8+deb12u3', true FROM p`, packages)
	f.exec(`INSERT INTO docker_containers (id, host_id, container_id, name, image_name, status, created_at, updated_at, labels, ports)
		SELECT gen_random_uuid(), $1, repeat('a', 58) || n, 'svc-' || n, 'registry.example.org/team/app', 'running', NOW(), NOW(), jsonb_build_object('com.docker.compose.project', 'shop', 'note', repeat('x', 300)), '{"80/tcp": "0.0.0.0:8080"}'
		FROM generate_series(1, 5000) n`, docker)
	small := f.host("[]")
	for name, path := range map[string]string{
		"10,000 packages":           "/hosts/" + packages,
		"packages with updates":     "/packages",
		"packages in the API":       "/api/" + packages + "/packages",
		"5,000 containers":          "/hosts/" + docker + "?include=docker",
		"5 MB of interfaces":        "/hosts/" + f.host(interfaces(eth, 5*mib)),
		"300,000 empty interfaces":  "/hosts/" + f.host(interfaces(`{}`, 900_000)),
		"5 MB of <":                 "/hosts/" + f.host(`["`+strings.Repeat("<", 5*mib)+`"]`),
		"their network":             "/api/" + f.host(interfaces(eth, 5*mib)) + "/network",
		"2 MB of output":            "/runs/" + f.run(small, strings.Repeat("Unpacking libexample (1.2) ...\n", 2*mib/31)),
		"2 MB of escapes":           "/runs/" + f.run(small, strings.Repeat("\x1b", 2*mib)),
		"200 packages, 6 addresses": "/hosts/" + f.host(interfaces(eth, 1000)),
	} {
		shrinkReadLane(t, 1<<40, time.Second, time.Minute)
		out := &discardedAnswer{h: http.Header{}}
		live := int64(peakHeap(func() { f.ServeHTTP(out, httptest.NewRequest(http.MethodGet, path, nil)) }))
		t.Logf("%s: %d, answer %.1f MiB, asked for %.1f MiB, took %.1f MiB", name, out.code, float64(out.n)/mib, float64(out.place)/mib, float64(live)/mib)
		if out.code != http.StatusOK || live > out.place*3/2+3*mib {
			t.Errorf("%s: %d, it took more than it asked for", name, out.code)
		}
	}
}

type discardedAnswer struct {
	h        http.Header
	code     int
	n, place int64
}

func (d *discardedAnswer) Header() http.Header { return d.h }
func (d *discardedAnswer) WriteHeader(code int) {
	d.code, d.place = code, used(readLane)+used(usualReadLane)
}
func (d *discardedAnswer) Write(b []byte) (int, error) {
	d.n += int64(len(b))
	return len(b), nil
}

func TestLargeAnswersWaitForAPlace(t *testing.T) {
	f := newReadFixture(t)
	large, usual := f.host(interfaces(longInterface, 2*mib)), f.host(`[{"name":"eth0","addresses":[]}]`)
	largeRun, usualRun := f.run(usual, strings.Repeat("<", 2*mib)), f.run(usual, "Setting up app (2) ...\n")
	paths := func(host, run string) []string {
		return []string{"/hosts/" + host, "/api/" + host + "/network", "/api/" + host + "/system", "/hosts/" + host + "/integrations/compliance/status", "/hosts/" + host + "/primary-interface", "/runs/" + run}
	}
	srv := httptest.NewServer(f)
	defer srv.Close()
	stream := func(run string) (int, string) {
		conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/runs/"+run+"/stream", nil)
		if err != nil {
			return resp.StatusCode, ""
		}
		defer func() { _ = conn.Close() }()
		var first struct {
			Output string `json:"shell_output"`
		}
		_ = conn.ReadJSON(&first)
		return resp.StatusCode, first.Output
	}

	shrinkReadLane(t, 32*mib, 200*time.Millisecond, time.Minute)
	release, err := readLane.acquire(context.Background(), "", 32*mib)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths(large, largeRun) {
		if rec := f.get(path); rec.Code != http.StatusServiceUnavailable || strings.TrimSpace(rec.Body.String()) != wantBusy || rec.Header().Get("Retry-After") != "5" {
			t.Errorf("%s without a place: %d %.200s", path, rec.Code, rec.Body)
		}
	}
	if code, _ := stream(largeRun); code != http.StatusServiceUnavailable {
		t.Errorf("a stream without a place: %d", code)
	}
	for _, path := range paths(usual, usualRun) {
		if rec := f.get(path); rec.Code != http.StatusOK {
			t.Errorf("%s: %d %.200s", path, rec.Code, rec.Body)
		}
	}
	if code, output := stream(usualRun); code != http.StatusSwitchingProtocols || output != "Setting up app (2) ...\n" {
		t.Errorf("a usual stream: %d %.100q", code, output)
	}
	middle := f.host(interfaces(longInterface, mib))
	if rec := f.get("/hosts/" + middle); rec.Code != http.StatusOK || used(usualReadLane) != 0 {
		t.Errorf("a host of middle size beside large ones: %d, %d bytes still held", rec.Code, used(usualReadLane))
	}
	if rec := f.get("/hosts/" + uuid.NewString()); rec.Code != http.StatusNotFound {
		t.Errorf("no such host: %d", rec.Code)
	}
	if rec := f.get("/runs/" + uuid.NewString()); rec.Code != http.StatusNotFound {
		t.Errorf("no such run: %d", rec.Code)
	}
	release()

	f.exec(`WITH p AS (INSERT INTO packages (id, name, updated_at) SELECT gen_random_uuid(), 'pending' || n, NOW() FROM generate_series(1, 5000) n RETURNING id)
		INSERT INTO host_packages (id, host_id, package_id, current_version, needs_update) SELECT gen_random_uuid(), $1, id, '1', true FROM p`, large)
	release, err = readLane.acquire(context.Background(), "", 32*mib)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/packages", "/api/" + large + "/packages"} {
		if rec := f.get(path); rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "5" {
			t.Errorf("%s without a place: %d", path, rec.Code)
		}
	}
	if rec := f.get("/api/" + usual + "/packages"); rec.Code != http.StatusOK {
		t.Errorf("the packages of a usual host: %d", rec.Code)
	}
	release()

	for _, path := range append(paths(large, largeRun), "/packages", "/api/"+large+"/packages") {
		if rec := f.get(path); rec.Code != http.StatusOK {
			t.Errorf("%s: %d %.200s", path, rec.Code, rec.Body)
		}
	}
	if code, output := stream(largeRun); code != http.StatusSwitchingProtocols || len(output) != 2*mib {
		t.Errorf("a large stream: %d, %d bytes", code, len(output))
	}
}

func TestTheInventoryIsPassedOn(t *testing.T) {
	f := newReadFixture(t)
	for stored, want := range map[string]string{
		`[{"name": "eth<0>", "mtu": 1500}]`: `[{"mtu":1500,"name":"eth<0>"}]`, `[]`: `[]`, `{"a": 1}`: `null`, `null`: `null`,
	} {
		id := f.host(stored)
		f.exec(`UPDATE hosts SET disk_details = $2::jsonb WHERE id = $1`, id, stored)
		var page, network, system map[string]any
		for path, v := range map[string]*map[string]any{"/hosts/" + id: &page, "/api/" + id + "/network": &network, "/api/" + id + "/system": &system} {
			if rec := f.get(path); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), v) != nil {
				t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
			}
		}
		text := func(v any) string {
			b := &strings.Builder{}
			enc := json.NewEncoder(b)
			enc.SetEscapeHTML(false)
			_ = enc.Encode(v)
			return strings.TrimSpace(b.String())
		}
		inAPI := want
		if want == "null" {
			inAPI = "[]"
		}
		if text(page["network_interfaces"]) != want || text(network["network_interfaces"]) != inAPI || text(system["disk_details"]) != inAPI || text(page["dns_servers"]) != `["1.1.1.1"]` {
			t.Errorf("%s: page %s, network %s, system %s", stored, text(page["network_interfaces"]), text(network["network_interfaces"]), text(system["disk_details"]))
		}
	}
}

type failingAnswer struct{ discardedAnswer }

func (f *failingAnswer) Write([]byte) (int, error) { panic(http.ErrAbortHandler) }

func TestAPlaceToReadComesBack(t *testing.T) {
	f := newReadFixture(t)
	page := "/hosts/" + f.host(interfaces(longInterface, 5*mib))
	srv := httptest.NewServer(f)
	defer srv.Close()
	ask := func(name string) net.Conn {
		t.Helper()
		c, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		_ = c.(*net.TCPConn).SetReadBuffer(4096)
		_, _ = c.Write([]byte("GET " + page + " HTTP/1.1\r\nHost: x\r\nX-Context: " + name + "\r\n\r\n"))
		return c
	}
	shrinkReadLane(t, 48*mib, 3*time.Second, 300*time.Millisecond)

	func() {
		defer func() { _ = recover() }()
		f.ServeHTTP(&failingAnswer{discardedAnswer{h: http.Header{}}}, httptest.NewRequest(http.MethodGet, page, nil))
	}()
	if n := used(readLane); n != 0 {
		t.Errorf("%d bytes held after a panic", n)
	}

	gone := ask("a")
	waitFor(t, "the page", func() bool { return used(readLane) != 0 })
	time.Sleep(700 * time.Millisecond)
	if used(readLane) == 0 {
		t.Error("a slow reader lost its place although nobody waited")
	}
	_ = gone.Close()
	waitFor(t, "the end of a request whose client left", func() bool { return used(readLane) == 0 })

	for _, name := range []string{"a", "a", "a", "b", "b"} {
		ask(name)
	}
	waitFor(t, "the slow readers", func() bool { return used(readLane) >= 40*mib })
	time.Sleep(400 * time.Millisecond)
	began := time.Now()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+page, nil)
	req.Header.Set("X-Context", "c")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	n, err := io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || n < 5*mib || err != nil {
		t.Errorf("another context beside slow readers: %d, %d bytes, %v after %s", resp.StatusCode, n, err, time.Since(began))
	}
	srv.CloseClientConnections()
}

func TestAnAnswerOfUnknownSizeTakesTheLargestPlace(t *testing.T) {
	f := newReadFixture(t)
	page := "/hosts/" + f.host("[]") + "?include=docker"
	f.exec(`ALTER TABLE docker_host_images RENAME TO unknown`)
	defer f.exec(`ALTER TABLE unknown RENAME TO docker_host_images`)
	shrinkReadLane(t, 32*mib, 200*time.Millisecond, time.Minute)
	out := &discardedAnswer{h: http.Header{}}
	f.ServeHTTP(out, httptest.NewRequest(http.MethodGet, page, nil))
	if out.code != http.StatusOK || out.place != 32*mib {
		t.Errorf("%d with a place of %d bytes", out.code, out.place)
	}
	release, err := readLane.acquire(context.Background(), "", 32*mib)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if rec := f.get(page); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("without a place: %d %.200s", rec.Code, rec.Body)
	}
}

// scan stores a scan with n failed results whose texts have size bytes each, and a passed one with short texts.
func (f *readFixture) scan(hostID string, n, size int) string {
	id := uuid.NewString()
	f.exec(`INSERT INTO compliance_profiles (id, name, type, updated_at) VALUES ($1, $1, 'openscap', NOW())`, id)
	f.exec(`INSERT INTO compliance_scans (id, host_id, profile_id, started_at, completed_at, status, updated_at) VALUES ($1, $2, $1, NOW(), NOW(), 'completed', NOW())`, id, hostID)
	f.exec(`WITH r AS (INSERT INTO compliance_rules (id, profile_id, rule_ref, title, description, remediation) SELECT gen_random_uuid(), $1, 'r' || i, 't', repeat('<', $3::int), repeat('<', $3::int) FROM generate_series(1, $2::int) i RETURNING id)
		INSERT INTO compliance_results (id, scan_id, rule_id, status, finding, actual) SELECT gen_random_uuid(), $1, id, 'fail', repeat('<', $3::int), repeat('<', $3::int) FROM r`, id, n, size)
	f.exec(`WITH r AS (INSERT INTO compliance_rules (id, profile_id, rule_ref, title) VALUES (gen_random_uuid(), $1, 'short', 't') RETURNING id)
		INSERT INTO compliance_results (id, scan_id, rule_id, status) SELECT gen_random_uuid(), $1, id, 'pass' FROM r`, id)
	return id
}

func TestLongTextsWaitForAPlace(t *testing.T) {
	f := newReadFixture(t)
	large, usual := f.host("[]"), f.host("[]")
	largeScan, usualScan := f.scan(large, 40, 100<<10), f.scan(usual, 40, 1000)
	for host, size := range map[string]int{large: 100 << 10, usual: 500} {
		f.exec(`WITH p AS (INSERT INTO packages (id, name, description, updated_at) SELECT gen_random_uuid(), $1::text || i, repeat('<', $2::int), NOW() FROM generate_series(1, 40) i RETURNING id)
			INSERT INTO host_packages (id, host_id, package_id, current_version, wua_guid, wua_description) SELECT gen_random_uuid(), $1::text, id, '1', id, repeat('<', $2::int) FROM p`, host, size)
	}
	long := []string{"/scans/" + large + "/latest", "/results/" + largeScan + "?limit=100", "/windows-updates/" + large}
	short := []string{"/scans/" + usual + "/latest", "/results/" + usualScan + "?limit=100", "/windows-updates/" + usual, "/results/" + largeScan + "?status=pass", "/results/" + largeScan + "?limit=5&offset=40"}

	shrinkReadLane(t, 1<<40, time.Second, time.Minute)
	for _, path := range long {
		out := &discardedAnswer{h: http.Header{}}
		live := int64(peakHeap(func() { f.ServeHTTP(out, httptest.NewRequest(http.MethodGet, path, nil)) }))
		t.Logf("%s: %d, answer %.1f MiB, asked for %.1f MiB, took %.1f MiB", path, out.code, float64(out.n)/mib, float64(out.place)/mib, float64(live)/mib)
		if out.code != http.StatusOK || out.n < 7*mib || out.place < usualRead || live > out.place*3/2+3*mib {
			t.Errorf("%s: %d, it took more than it asked for", path, out.code)
		}
	}
	shrinkReadLane(t, 32*mib, 200*time.Millisecond, time.Minute)
	release, err := readLane.acquire(context.Background(), "", 32*mib)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, path := range long {
		if rec := f.get(path); rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "5" {
			t.Errorf("%s without a place: %d", path, rec.Code)
		}
	}
	for _, path := range short {
		rec := f.get(path)
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "u003c") || rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Content-Type") != "application/json" {
			t.Errorf("%s: %d %.200s", path, rec.Code, rec.Body)
		}
	}
}

func TestAClientWaitsOnlyForTheOutputOfARunItSees(t *testing.T) {
	all, client := pgtest.OpenEmpty(t), pgtest.OpenEmpty(t)
	insert := func(d *database.DB, id, output string) {
		for _, sql := range []string{
			`INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at) VALUES ('h', 'h', 'debian', '13', 'active', 'h', 'h', NOW(), NOW()) ON CONFLICT DO NOTHING`,
			`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, shell_output, created_at, updated_at) VALUES ('` + id + `', 'h', 'j', 'patch_all', 'completed', '` + output + `', NOW(), NOW())`,
		} {
			if _, err := d.Exec(t.Context(), sql); err != nil {
				t.Fatal(err)
			}
		}
	}
	own, foreign := uuid.NewString(), uuid.NewString()
	insert(all, own, strings.Repeat("x", 2*mib))
	insert(all, foreign, strings.Repeat("x", 2*mib))
	insert(client, own, "")
	shrinkReadLane(t, 32*mib, 200*time.Millisecond, time.Minute)
	release, err := readLane.acquire(context.Background(), "", 32*mib)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx := clientscope.WithNormal(hostctx.WithDB(t.Context(), client), all)
	for id, code := range map[string]int{own: http.StatusServiceUnavailable, foreign: http.StatusOK, uuid.NewString(): http.StatusOK} {
		rec := httptest.NewRecorder()
		place := placeForRun(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx), store.NewPatchRunsStore(&hostctx.DBResolver{Default: client}), id)
		if rec.Code != code || (place == nil) != (code != http.StatusOK) {
			t.Errorf("own run %v, foreign run %v: %d, want %d", id == own, id == foreign, rec.Code, code)
		}
	}
}
