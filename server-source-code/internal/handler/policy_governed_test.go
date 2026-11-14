package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const governedOracleSQL = `
WITH won AS (
    SELECT h.id, w.policy_id, COALESCE(w.target_type, '') AS via, COALESCE(w.group_name, '') AS group_name
    FROM hosts h
    LEFT JOIN LATERAL (
        SELECT p.id AS policy_id, pa.target_type, COALESCE(g.name, '') AS group_name
        FROM policy_assignments pa
        JOIN policies p ON p.id = pa.policy_id
        LEFT JOIN host_group_memberships m ON pa.target_type = 'group' AND m.host_group_id = pa.target_id AND m.host_id = h.id
        LEFT JOIN host_groups g ON g.id = m.host_group_id
        WHERE NOT p.is_default AND ((pa.target_type = 'host' AND pa.target_id = h.id) OR m.host_id IS NOT NULL)
        ORDER BY (pa.target_type = 'host') DESC, p.priority, p.created_at, p.id, g.created_at, g.id
        LIMIT 1
    ) w ON true
)
SELECT id || '|' || via || '|' || group_name FROM won
WHERE ($1::BOOLEAN AND policy_id IS NULL) OR policy_id = $2::TEXT ORDER BY id`

func seedGoverned(f *policiesFixture, hosts, groups, policies int) {
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
		SELECT 'h'||i, 'h'||i, 'linux', '1', NOW(), 'a'||i, 'k'||i FROM generate_series(1,$1::INT) i`, hosts)
	f.exec(`INSERT INTO host_groups (id, name, updated_at, created_at)
		SELECT 'g'||i, 'g'||i, NOW(), NOW() - (i % 7) * INTERVAL '1 hour' FROM generate_series(1,$1::INT) i`, groups)
	f.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id)
		SELECT 'm'||i||'-'||j, 'h'||i, 'g'||(((i*7+j*13) % $2::INT)+1) FROM generate_series(1,$1::INT) i, generate_series(1,3) j
		WHERE i % 5 <> 0 ON CONFLICT DO NOTHING`, hosts, groups)
	f.exec(`INSERT INTO policies (id, name, priority, settings, created_at)
		SELECT 'p'||i, 'p'||i, i % 5, '{"version":1}', NOW() - (i % 3) * INTERVAL '1 minute' FROM generate_series(1,$1::INT) i`, policies)
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id)
		SELECT 'p'||((i % $2::INT)+1), 'group', 'g'||i FROM generate_series(1,$1::INT) i WHERE i % 4 <> 0`, groups, policies)
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id)
		SELECT 'p'||((i % $2::INT)+1), 'host', 'h'||i FROM generate_series(1,$1::INT, 11) i`, hosts, policies)
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('policy-default', 'group', 'g4'), ('policy-default', 'host', 'h5')`)
	f.exec(`INSERT INTO host_pending_config (host_id, docker_enabled, apply_requested_at)
		SELECT 'h'||i, true, CASE WHEN i % 2 = 0 THEN NOW() END FROM generate_series(1,$1::INT,3) i`, hosts)
	f.exec(`ANALYZE`)
}

func governedPage(t *testing.T, f *policiesFixture, policyID string) ([]string, map[string]any) {
	t.Helper()
	var ids []string
	var last map[string]any
	for off := 0; ; off += 500 {
		rec := f.do(f.h.Hosts, http.MethodGet, "/?limit=500&offset="+strconv.Itoa(off), "", "policyId", policyID)
		var raw map[string]any
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &raw) != nil {
			t.Fatalf("%s: %d %s", policyID, rec.Code, rec.Body.String())
		}
		last = raw
		for _, hs := range raw["hosts"].([]any) {
			m := hs.(map[string]any)
			via := m["via"].(string)
			if via == "default" {
				via = ""
			}
			ids = append(ids, m["id"].(string)+"|"+via+"|"+m["group_name"].(string))
		}
		if len(raw["hosts"].([]any)) < 500 {
			break
		}
	}
	slices.Sort(ids)
	return ids, last
}

func TestGovernedHostsMatchResolution(t *testing.T) {
	f := newPoliciesFixture(t)
	seedGoverned(f, 600, 40, 12)
	for _, pid := range []string{"policy-default", "p1", "p2", "p7", "p12"} {
		rows, err := f.d.Raw(context.Background(), governedOracleSQL, pid == "policy-default", pid)
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			want = append(want, s)
		}
		rows.Close()
		slices.Sort(want)
		if len(want) == 0 {
			t.Fatalf("%s governs no hosts in the seed", pid)
		}
		got, last := governedPage(t, f, pid)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %d governed hosts, resolution gives %d", pid, len(got), len(want))
		}
		var pending, requested int
		if err := f.d.RawQueryRow(context.Background(), `SELECT count(*), count(apply_requested_at) FROM host_pending_config WHERE host_id = ANY($1)`,
			idsOnly(want)).Scan(&pending, &requested); err != nil {
			t.Fatal(err)
		}
		if int(last["total"].(float64)) != len(want) || int(last["pending_hosts"].(float64)) != pending || int(last["pending_requested"].(float64)) != requested {
			t.Errorf("%s: counts %v %v %v, want %d %d %d", pid, last["total"], last["pending_hosts"], last["pending_requested"], len(want), pending, requested)
		}
		rec := f.do(f.h.Get, http.MethodGet, "/", "", "policyId", pid)
		var one map[string]any
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &one) != nil || int(one["host_count"].(float64)) != len(want) || int(one["pending_hosts"].(float64)) != pending {
			t.Errorf("%s: GET counts %s", pid, rec.Body.String())
		}
	}
}

func idsOnly(rows []string) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i], _, _ = strings.Cut(r, "|")
	}
	return out
}

func TestGovernedHostsTimingAt20kHosts(t *testing.T) {
	if os.Getenv("PATCHMON_GOVERNED_TIMING") == "" {
		t.Skip("set PATCHMON_GOVERNED_TIMING=1 to measure")
	}
	f := newPoliciesFixture(t)
	seedGoverned(f, 20000, 200, 100)
	for _, pid := range []string{"policy-default", "p1"} {
		start := time.Now()
		rows, err := f.d.Raw(context.Background(), governedOracleSQL, pid == "policy-default", pid)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for rows.Next() {
			n++
		}
		rows.Close()
		t.Logf("previous per-host lateral resolution for %s: %d hosts in %v", pid, n, time.Since(start).Round(time.Millisecond))
	}
	for _, pid := range []string{"policy-default", "p1", "p100"} {
		for _, q := range []string{"limit=500", "limit=500&offset=10000"} {
			start := time.Now()
			rec := f.do(f.h.Hosts, http.MethodGet, "/?"+q, "", "policyId", pid)
			t.Logf("GET /policies/%s/hosts?%s -> %d in %v", pid, q, rec.Code, time.Since(start).Round(time.Millisecond))
		}
		start := time.Now()
		rec := f.do(f.h.Get, http.MethodGet, "/", "", "policyId", pid)
		t.Logf("GET /policies/%s -> %d in %v", pid, rec.Code, time.Since(start).Round(time.Millisecond))
	}
}
