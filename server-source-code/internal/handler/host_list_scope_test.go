package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

var sensitiveHostKeys = []string{
	"MachineID", "machine_id", "IdentityFingerprint", "identity_fingerprint",
	"IdentityPrevFingerprint", "identity_prev_fingerprint", "IdentityFingerprintChangedAt",
	"IdentityConflictAt", "identity_conflict_at", "EnrolmentTokenID", "enrolment_token_id",
	"EnrolmentMachineID", "enrolment_machine_id", "PackagesHash", "packages_hash", "ReposHash",
	"InterfacesHash", "HostnameHash", "DockerHash", "ComplianceHash", "ApiID", "api_id", "ApiKey", "api_key",
}

const sensitiveHostMarker = "secret-marker-"

func TestHostListEndpointsAreScoped(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	hostID := "scope-" + uuid.NewString()
	groupID := uuid.NewString()
	m := sensitiveHostMarker
	exec := func(sql string, args ...interface{}) {
		t.Helper()
		if _, err := d.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO hosts (id, friendly_name, hostname, ip, os_type, os_version, last_update, updated_at, api_id, api_key,
			machine_id, identity_fingerprint, identity_prev_fingerprint, enrolment_machine_id,
			packages_hash, repos_hash, interfaces_hash, hostname_hash, docker_hash, compliance_hash)
		VALUES ($1, 'scope-web', 'scope-web.local', '10.9.8.7', 'Debian', '13', now() + interval '100 years', now(), $2, $2,
			$2, $2, $2, $2, $3, $3, $3, $3, $3, $3)`, hostID, m+hostID, m+strings.Repeat("0", 64-len(m)))
	exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ($1, $1, now())`, groupID)
	exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ($1, $2, $3)`, uuid.NewString(), hostID, groupID)
	t.Cleanup(func() {
		_, _ = d.Exec(ctx, `DELETE FROM hosts WHERE id = $1`, hostID)
		_, _ = d.Exec(ctx, `DELETE FROM host_groups WHERE id = $1`, groupID)
	})

	hosts := store.NewHostsStore(d)
	hostsH := &HostsHandler{hosts: hosts}
	groupsH := &HostGroupsHandler{hostGroups: store.NewHostGroupsStore(d), hosts: hosts}
	dashH := &DashboardHandler{dashboard: store.NewDashboardStore(d), hosts: hosts}

	cases := []struct {
		name string
		fn   http.HandlerFunc
		url  string
	}{
		{"GET /hosts", hostsH.List, "/api/v1/hosts"},
		{"GET /host-groups/{id}/hosts", groupsH.GetHosts, "/api/v1/host-groups/" + groupID + "/hosts"},
		{"GET /dashboard/recent-collection", dashH.RecentCollection, "/api/v1/dashboard/recent-collection"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.url, nil)
			rctx := chi.NewRouteContext()
			rctx.URLParams.Add("id", groupID)
			req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
			rec := httptest.NewRecorder()
			tc.fn(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("code %d: %s", rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), m) {
				t.Fatalf("response leaks an internal host field: %s", rec.Body.String())
			}
			var list []map[string]interface{}
			if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
				t.Fatal(err)
			}
			var got map[string]interface{}
			for _, h := range list {
				if h["id"] == hostID {
					got = h
				}
			}
			if got == nil {
				t.Fatalf("host %s missing from %d results", hostID, len(list))
			}
			for k, v := range map[string]string{"friendly_name": "scope-web", "hostname": "scope-web.local", "ip": "10.9.8.7", "os_type": "Debian"} {
				if got[k] != v {
					t.Errorf("%s = %v, want %q", k, got[k], v)
				}
			}
			if _, ok := got["last_update"]; !ok {
				t.Error("last_update missing")
			}
			for _, k := range sensitiveHostKeys {
				if _, ok := got[k]; ok {
					t.Errorf("response contains %q", k)
				}
			}
		})
	}

	t.Run("dashboard hosts list drops machine_id", func(t *testing.T) {
		res, err := store.NewDashboardStore(d).GetHostsWithCounts(ctx, store.HostsListParams{Search: "scope-web", Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Items) == 0 || res.Items[0]["friendly_name"] != "scope-web" {
			t.Fatalf("items = %v", res.Items)
		}
		if _, ok := res.Items[0]["machine_id"]; ok {
			t.Error("dashboard hosts list still returns machine_id")
		}
	})

	t.Run("host detail keeps machine_id", func(t *testing.T) {
		detail, err := store.NewDashboardStore(d).GetHostDetail(ctx, hostID, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		mid, _ := detail["machine_id"].(*string)
		if mid == nil || *mid != m+hostID {
			t.Errorf("machine_id = %v", detail["machine_id"])
		}
	})
}
