package msp_test

import (
	"net/http"
	"os"
	"slices"
	"testing"
	"time"
)

func TestSpeedWithAThousandHosts(t *testing.T) {
	if os.Getenv("PATCHMON_MSP_SPEED") == "" {
		t.Skip("PATCHMON_MSP_SPEED not set")
	}
	r := newRig(t, rigOptions{modules: allModules})
	w := newWorld(r)
	r.alpha, r.beta = w.client(r, "alphamark"), w.client(r, "betamark")
	r.exec(`INSERT INTO hosts (id, machine_id, friendly_name, ip, os_type, os_version, api_id, api_key, status, last_update, created_at, updated_at)
		SELECT 'h' || i, 'm' || i, 'host-' || i, '10.0.0.1', 'ubuntu', '24.04', 'api' || i, 'k' || i, 'active', now(), now(), now() FROM generate_series(1, 1000) i`)
	r.exec(`INSERT INTO host_groups (id, name, created_at, updated_at) SELECT 'g' || i, 'group-' || i, now(), now() FROM generate_series(1, 20) i`)
	r.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id, created_at) SELECT 'mm' || i, 'h' || i, 'g' || (i % 20 + 1), now() FROM generate_series(1, 1000) i`)
	r.exec(`INSERT INTO msp_client_groups (host_group_id, client_id) VALUES ('g2', $1), ('g4', $1), ('g3', $2)`, r.alpha.clientID, r.beta.clientID)
	r.exec(`INSERT INTO packages (id, name, created_at, updated_at) SELECT 'p' || i, 'pkg-' || i, now(), now() FROM generate_series(1, 4000) i`)
	r.exec(`INSERT INTO host_packages (id, host_id, package_id, current_version, needs_update, is_security_update, last_checked)
		SELECT 'hp' || h || '-' || p, 'h' || h, 'p' || ((h * 7 + p) % 4000 + 1), '1.0', p % 10 = 0, p % 30 = 0, now() FROM generate_series(1, 1000) h, generate_series(1, 400) p`)
	r.exec(`INSERT INTO vuln_cves (id, severity, doc, fetched_at) SELECT 'CVE-2026-' || (10000 + i), 'high', '{}', now() FROM generate_series(1, 2000) i`)
	r.exec(`INSERT INTO host_vulnerabilities (host_id, cve_id, package_name, source_package, installed_version, source, status, exposed, first_seen, last_seen)
		SELECT 'h' || h, 'CVE-2026-' || (10000 + (h * 3 + c) % 2000 + 1), 'pkg', 'pkg', '1', 'osv', 'fixable', false, now(), now() FROM generate_series(1, 1000) h, generate_series(1, 30) c`)
	r.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, shell_output, dry_run, reboot_policy, created_at, updated_at)
		SELECT gen_random_uuid()::text, 'h' || h, 'j' || h || '-' || n, 'patch_all', 'completed', '', false, 'never', now() - n * interval '1 day', now() FROM generate_series(1, 1000) h, generate_series(1, 20) n`)
	r.exec(`ANALYZE`)
	w.stats(r)
	admin := r.login(staff + "-admin")
	median := func(token, path string) time.Duration {
		var took []time.Duration
		for range 9 {
			start := time.Now()
			rec := r.do(token, http.MethodGet, "/api/v1/"+path, "")
			took = append(took, time.Since(start))
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
			}
		}
		slices.Sort(took)
		return took[len(took)/2].Round(100 * time.Microsecond)
	}
	r.want(admin, "dashboard/host-counts", 200, `"total":1000`)
	r.want(r.alpha.token, "dashboard/host-counts", 200, `"total":100`)
	for _, p := range []string{"auth/heartbeat", "dashboard/stats", "dashboard/navigation-stats", "dashboard/host-counts", "dashboard/hosts", "dashboard/hosts?limit=100", "dashboard/hosts?limit=100&sort=updates",
		"dashboard/hosts?limit=100&filter=needsUpdates", "dashboard/hosts/facets?column=os_version", "dashboard/hosts/h1", "dashboard/packages", "dashboard/package-trends", "packages?limit=50",
		"packages?limit=50&needsUpdate=true", "packages/p100", "patching/dashboard", "patching/runs", "vulnerabilities/summary"} {
		if p == "auth/heartbeat" {
			beat := func(token string) time.Duration {
				start := time.Now()
				for range 50 {
					r.do(token, http.MethodPost, "/api/v1/"+p, "")
				}
				return (time.Since(start) / 50).Round(10 * time.Microsecond)
			}
			t.Logf("%-50s staff %8s  client %8s", p+" (mean of 50)", beat(admin), beat(r.alpha.token))
			continue
		}
		t.Logf("%-50s staff %8s  client %8s", p, median(admin, p), median(r.alpha.token, p))
	}
}
