package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// Every list of patch runs must stay small when each run keeps the most output it can.
func TestListsOfPatchRunsLeaveTheOutputOut(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := newAgentHost(t, f.d)
	if _, err := f.d.Exec(f.ctx, `INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, shell_output, policy_snapshot, packages_affected, created_at, updated_at)
		SELECT gen_random_uuid()::text, $1, 'j', 'patch_all', CASE WHEN n % 2 = 0 THEN 'completed' ELSE 'validated' END, 'OUTPUT' || repeat('<', 2097000),
			jsonb_build_object('note', repeat('<', 100000)), '["bash"]', NOW(), NOW() FROM generate_series(1, 200) n`, hostID); err != nil {
		t.Fatal(err)
	}
	get := func(name string, serve http.HandlerFunc, target string, wantRuns int) {
		t.Helper()
		rec := httptest.NewRecorder()
		live := peakHeap(func() { serve(rec, httptest.NewRequest(http.MethodGet, target, nil).WithContext(f.ctx)) })
		body := rec.Body.String()
		if rec.Code != http.StatusOK || strings.Count(body, `"packages_affected":["bash"]`) < wantRuns {
			t.Errorf("%s: %d, %d runs, want %d", name, rec.Code, strings.Count(body, `"packages_affected":["bash"]`), wantRuns)
		}
		if live > 16*mib || strings.Contains(body, "OUTPUT") || strings.Contains(body, "shell_output") {
			t.Errorf("%s: %d MiB more heap, %d KiB sent", name, live/mib, len(body)>>10)
		}
	}
	for _, by := range []string{"created_at", "started_at", "completed_at", "status"} {
		for _, dir := range []string{"asc", "desc"} {
			get(by+" "+dir, f.h.ListRuns, fmt.Sprintf("/patching/runs?limit=200&sort_by=%s&sort_dir=%s", by, dir), 200)
		}
	}
	get("active runs", f.h.ActiveRuns, "/patching/runs/active", 100)
	get("dashboard", f.h.Dashboard, "/patching/dashboard", 110)

	var id string
	if err := f.d.RawQueryRow(f.ctx, `SELECT id FROM patch_runs WHERE host_id = $1 LIMIT 1`, hostID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	r.Get("/patching/runs/{id}", f.h.GetRun)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/patching/runs/"+id, nil).WithContext(f.ctx))
	var run struct {
		Output string `json:"shell_output"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil || len(run.Output) != 2097006 {
		t.Errorf("the single run has %d bytes of output, %d, %v", len(run.Output), rec.Code, err)
	}
}

func TestDockerAndPackageListsLeaveLargeTextsOut(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := newAgentHost(t, f.d)
	for _, sql := range []string{
		`INSERT INTO docker_containers (id, host_id, container_id, name, image_name, status, created_at, updated_at, labels, ports)
			SELECT 'big-' || n, $1, 'c' || n, 'big-' || n, 'i', 'running', NOW(), NOW() - interval '1 hour',
			jsonb_build_object('com.docker.compose.project', 'shop', 'com.docker.compose.service', 'web', 'x', repeat('<', 65536)), jsonb_build_object('p', repeat('<', 65536)) FROM generate_series(1, 1000) n`,
		`INSERT INTO docker_containers (id, host_id, container_id, name, image_name, status, created_at, updated_at, labels) VALUES ('usual', $1, 'usual', 'usual', 'i', 'running', NOW(), NOW(), '{"a": "b"}')`,
		`INSERT INTO docker_volumes (id, host_id, volume_id, name, driver, created_at, updated_at, labels, options) SELECT 'v' || n, $1, 'v' || n, 'v', 'local', NOW(), NOW(), jsonb_build_object('x', repeat('<', 65536)), '{"o": "1"}' FROM generate_series(1, 1000) n`,
		`INSERT INTO docker_networks (id, host_id, network_id, name, driver, updated_at, labels, ipam) SELECT 'n' || n, $1, 'n' || n, 'n', 'bridge', NOW(), jsonb_build_object('x', repeat('<', 65536)), '{"driver": "default"}' FROM generate_series(1, 1000) n`,
		`WITH p AS (INSERT INTO packages (id, name, description, updated_at) SELECT 'list-' || n, 'list-' || n, repeat('<', 131072), NOW() FROM generate_series(1, 1000) n RETURNING id)
			INSERT INTO host_packages (id, host_id, package_id, current_version, needs_update) SELECT 'hp-' || id, $1, id, '1', true FROM p`,
	} {
		if _, err := f.d.Exec(f.ctx, sql, hostID); err != nil {
			t.Fatal(err)
		}
	}
	docker, packages := store.NewDockerStore(f.d), store.NewPackagesStore(f.d)
	small := func(name string, read func() (any, error)) string {
		t.Helper()
		var v any
		var err error
		live := peakHeap(func() { v, err = read() })
		b, _ := json.Marshal(v)
		if err != nil || live > 24*mib {
			t.Errorf("%s: %d MiB more heap, %v", name, live/mib, err)
		}
		return string(b)
	}
	out := small("containers", func() (any, error) {
		v, _, err := docker.ListContainers(f.ctx, store.ContainerListParams{HostID: hostID, Limit: 10000})
		return v, err
	})
	if n := strings.Count(out, `"com.docker.compose.project":"shop"`); n != 1000 || !strings.Contains(out, `"labels":{"a":"b"}`) {
		t.Errorf("containers: %d with their compose project, the usual labels are there: %v", n, strings.Contains(out, `"labels":{"a":"b"}`))
	}
	out = small("volumes", func() (any, error) {
		v, _, err := docker.ListVolumes(f.ctx, store.VolumeListParams{Limit: 10000})
		return v, err
	})
	if n := strings.Count(out, `"options":{"o":"1"}`); n < 1000 {
		t.Errorf("volumes: %d with their options", n)
	}
	out = small("networks", func() (any, error) {
		v, _, err := docker.ListNetworks(f.ctx, store.NetworkListParams{Limit: 10000})
		return v, err
	})
	if n := strings.Count(out, `"ipam":{"driver":"default"}`); n < 1000 {
		t.Errorf("networks: %d with their address pool", n)
	}
	for name, read := range map[string]func() (any, error){
		"packages": func() (any, error) {
			v, _, _, err := packages.List(f.ctx, store.ListParams{Host: hostID, Limit: 500})
			return v, err
		},
		"packages of a host": func() (any, error) { return f.d.Queries.GetHostPackagesForScopedApi(f.ctx, hostID) },
	} {
		if out := small(name, read); strings.Count(out, `[...]`) < 500 {
			t.Errorf("%s: %d shortened descriptions", name, strings.Count(out, `[...]`))
		}
	}
	out = small("packages with updates", func() (any, error) { return packages.ListNeedingUpdates(f.ctx) })
	if n := strings.Count(out, `"affectedHostsCount":1`); n < 1000 || strings.Contains(out, "description") {
		t.Errorf("packages with updates: %d, with a description: %v", n, strings.Contains(out, "description"))
	}
}

func TestComplianceOverviewsReadLittle(t *testing.T) {
	d, hosts := identityDB(t)
	host := newTestHost(t, hosts, "active")
	if _, err := d.Exec(t.Context(), `UPDATE hosts SET compliance_docker_bench_enabled = true WHERE id = $1`, host.ID); err != nil {
		t.Fatal(err)
	}
	compliance := store.NewComplianceStore(d)
	h := NewComplianceHandler(compliance, hosts, nil, nil, nil, nil, "", nil, nil)
	srv := httptest.NewServer(http.HandlerFunc(h.ReceiveScans))
	defer srv.Close()
	long := strings.Repeat("é", 20<<10)
	results := make([]string, 300)
	for i := range results {
		results[i] = fmt.Sprintf(`{"rule_ref":"db-%d","title":"t","status":"%s","section":"%d","finding":"%s","remediation":"%s"}`, i, []string{"warn", "pass"}[i%2], i%3, long, long)
	}
	profile := "Docker Bench " + host.ID
	if status, out := postReport(t, srv.URL, host, `{"scans":[{"profile_name":"`+profile+`","profile_type":"docker-bench","status":"completed","total_rules":300,"results":[`+strings.Join(results, ",")+`]}]}`); status != http.StatusOK {
		t.Fatalf("%d %v", status, out)
	}
	var sections []store.SectionCount
	live := peakHeap(func() {
		latest, err := compliance.GetLatestScansByType(t.Context(), host.ID)
		if err != nil {
			t.Error(err)
		}
		for _, s := range latest {
			sections = append(sections, s.SectionBreakdown...)
		}
	})
	total := 0
	for _, s := range sections {
		total += s.Count
	}
	if len(sections) != 3 || total != 150 || live > 4*mib {
		t.Errorf("sections %+v, %d MiB more heap", sections, live/mib)
	}
	var rule string
	if err := d.RawQueryRow(t.Context(), `SELECT r.id FROM compliance_rules r JOIN compliance_profiles p ON p.id = r.profile_id WHERE p.name = $1 AND r.rule_ref = 'db-0'`, profile).Scan(&rule); err != nil {
		t.Fatal(err)
	}
	detail, err := compliance.GetRuleDetail(t.Context(), rule)
	if err != nil || len(detail.AffectedHosts) != 1 || detail.AffectedHosts[0].Finding == nil || *detail.AffectedHosts[0].Finding != strings.Repeat("é", 4000) || detail.AffectedHosts[0].Actual != nil {
		t.Errorf("rule detail: %v", err)
	}
}

// A host can hold 13 MB of inventory. What runs for every request of its agent, and for many hosts at once, must not read it.
func TestAgentRequestsAndGroupsReadCompactHosts(t *testing.T) {
	f := newPostPatchFixture(t)
	hosts := store.NewHostsStore(f.d)
	groupID := uuid.NewString()
	if _, err := f.d.Exec(f.ctx, `INSERT INTO host_groups (id, name, created_at, updated_at) VALUES ($1, $1, NOW(), NOW())`, groupID); err != nil {
		t.Fatal(err)
	}
	var ids []string
	var agent *models.Host
	for range 25 {
		agent = newTestHost(t, hosts, "active")
		ids = append(ids, agent.ID)
	}
	for _, sql := range []string{
		`UPDATE hosts SET network_interfaces = jsonb_build_array(jsonb_build_object('name', repeat('<', 4500000))), disk_details = jsonb_build_array(jsonb_build_object('name', repeat('<', 4500000))),
			compliance_scanner_status = jsonb_build_object('status', 'ready', 'install_events', jsonb_build_array(jsonb_build_object('message', repeat('<', 4500000)))) WHERE id = ANY($1)`,
		`INSERT INTO host_group_memberships (id, host_id, host_group_id, created_at) SELECT gen_random_uuid()::text, h, '` + groupID + `', NOW() FROM unnest($1::text[]) h`,
	} {
		if _, err := f.d.Exec(f.ctx, sql, ids); err != nil {
			t.Fatal(err)
		}
	}
	runID := f.runningRun(agent.ID, "never")
	if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET shell_output = repeat('<', 2097152) WHERE id = $1`, runID); err != nil {
		t.Fatal(err)
	}
	groups := NewHostGroupsHandler(store.NewHostGroupsStore(f.d), hosts)
	for name, read := range map[string]func() error{
		"100 requests of one agent": func() error {
			kept := make([]*models.Host, 100)
			for i := range kept {
				if kept[i] = AuthenticateAgentKey(f.ctx, httptest.NewRecorder(), hosts, agent.ApiID, agent.ApiKey); kept[i] == nil {
					return errors.New("refused")
				}
			}
			runtime.KeepAlive(kept)
			return nil
		},
		"100 pieces of output": func() error {
			kept := make([]*db.GetPatchRunByIDRow, 100)
			for i := range kept {
				run, err := store.NewPatchRunsStore(f.d).GetWithoutOutput(f.ctx, runID)
				if err != nil || run == nil || run.ShellOutput != "" || run.HostID != agent.ID || run.Status != "running" {
					return fmt.Errorf("run %+v, %v", run, err)
				}
				kept[i] = run
			}
			runtime.KeepAlive(kept)
			return nil
		},
		"bulk actions": func() error {
			list, err := hosts.GetByIDs(f.ctx, ids)
			if err == nil && (len(list) != 25 || string(list[0].ComplianceScannerStatus) != `{"status": "ready"}`) {
				return fmt.Errorf("%d hosts, scanner %s", len(list), list[0].ComplianceScannerStatus)
			}
			return err
		},
		"group page": func() error {
			r := chi.NewRouter()
			r.Get("/{id}/hosts", groups.GetHosts)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/"+groupID+"/hosts", nil).WithContext(f.ctx))
			if n := strings.Count(rec.Body.String(), `"friendly_name"`); rec.Code != http.StatusOK || n != 25 {
				return fmt.Errorf("%d, %d hosts", rec.Code, n)
			}
			return nil
		},
	} {
		var err error
		if live := peakHeap(func() { err = read() }); err != nil || live > 8*mib {
			t.Errorf("%s: %d MiB more heap, %v", name, live/mib, err)
		}
	}
}

func TestADockerUploadDoesNotReadStoredLabels(t *testing.T) {
	d, hosts := identityDB(t)
	host := newTestHost(t, hosts, "active")
	if _, err := d.Exec(t.Context(), `INSERT INTO docker_containers (id, host_id, container_id, name, image_name, status, created_at, updated_at, labels, ports)
		SELECT 'labels-' || n || $1, $1, 'c' || n, 'c', 'i', 'running', NOW(), NOW(), jsonb_build_object('x', repeat('<', 65536)), jsonb_build_object('p', repeat('<', 65536)) FROM generate_series(1, 300) n`, host.ID); err != nil {
		t.Fatal(err)
	}
	docker := NewIntegrationsHandler(hosts, store.NewDockerStore(d), nil, d, nil, store.NewReportStore(d), nil)
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"containers":[{"container_id":"c1","name":"c","image_name":"i","status":"exited"}]}`))
	req.Header.Set("X-API-ID", host.ApiID)
	req.Header.Set("X-API-KEY", host.ApiKey)
	rec := httptest.NewRecorder()
	if live := peakHeap(func() { docker.ReceiveDockerData(rec, req) }); rec.Code != http.StatusOK || live > 8*mib {
		t.Errorf("%d %s, %d MiB more heap", rec.Code, rec.Body, live/mib)
	}
}

func TestAListOfRunsCountsAffectedPackages(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := newAgentHost(t, f.d)
	if _, err := f.d.Exec(f.ctx, `INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, packages_affected, created_at, updated_at) VALUES
		(gen_random_uuid()::text, $1, 'long', 'patch_all', 'completed', (SELECT jsonb_agg('package-' || n ORDER BY n) FROM generate_series(1, 5000) n), NOW(), NOW()),
		(gen_random_uuid()::text, $1, 'huge', 'patch_all', 'completed', jsonb_build_array(repeat('x', 40000), 'b'), NOW(), NOW()),
		(gen_random_uuid()::text, $1, 'usual', 'patch_all', 'completed', '["bash", "curl"]', NOW(), NOW()),
		(gen_random_uuid()::text, $1, 'none', 'patch_all', 'completed', NULL, NOW(), NOW())`, hostID); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	f.h.ListRuns(rec, httptest.NewRequest(http.MethodGet, "/patching/runs?limit=200&host_id="+hostID, nil).WithContext(f.ctx))
	var out struct {
		Runs []struct {
			JobID string   `json:"job_id"`
			Names []string `json:"packages_affected"`
			Count int      `json:"packages_affected_count"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range out.Runs {
		got[r.JobID] = fmt.Sprintf("%d of %d", len(r.Names), r.Count)
	}
	for job, want := range map[string]string{"long": "100 of 5000", "huge": "0 of 2", "usual": "2 of 2", "none": "0 of 0"} {
		if got[job] != want {
			t.Errorf("%s: %s names, want %s", job, got[job], want)
		}
	}
}
