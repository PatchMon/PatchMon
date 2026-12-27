package msp_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

func (r *rig) want(token, path string, status int, contains string) {
	r.t.Helper()
	rec := r.do(token, http.MethodGet, "/api/v1/"+path, "")
	if rec.Code != status || !strings.Contains(rec.Body.String(), contains) {
		r.t.Errorf("%s: %d %.300s, want %d with %q", path, rec.Code, rec.Body.String(), status, contains)
	}
}

func TestStaffAreUnchanged(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	admin := r.login(staff + "-admin")
	r.want(admin, "dashboard/host-counts", 200, `"total":6`)
	r.want(r.alpha.token, "dashboard/host-counts", 200, `"total":2`)
	r.want(admin, "dashboard/host-counts", 200, `"total":6`)
	r.want(admin, "ws/status/summary", 200, `"connected":6`)
	r.want(admin, "vulnerabilities/hosts", 200, "unmappedmark-host")
	r.want(admin, "hosts/"+r.alpha.hosts[0], 200, private)
	r.want(admin, "settings", 200, private)
}

func TestAnAccountNobodyAssignedIsToldSoAndReachesNothing(t *testing.T) {
	const answer = `{"code":"msp_not_assigned","error":"This account has no access yet"}`
	pages := []string{"auth/profile", "hosts/options", "settings", "permissions/user-permissions", "msp/me"}
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	r.user("lostmark", models.RoleMSPClient, "")
	token := r.login("lostmark")
	for _, p := range pages {
		if rec := r.do(token, http.MethodGet, "/api/v1/"+p, ""); rec.Code != http.StatusForbidden || strings.TrimSpace(rec.Body.String()) != answer {
			t.Errorf("%s: %d %s", p, rec.Code, rec.Body.String())
		}
	}
	if rec := r.do(token, http.MethodPost, "/api/v1/auth/logout", ""); rec.Code != http.StatusOK {
		t.Errorf("sign-out: %d %s", rec.Code, rec.Body.String())
	}
	t.Run("also without a licence", func(t *testing.T) {
		r := newRig(t, rigOptions{modules: []string{"pmvas"}})
		r.user("lostmark", models.RoleMSPClient, "")
		r.want(r.login("lostmark"), "auth/profile", 403, `"code":"msp_not_assigned"`)
		r.insert("msp_clients", map[string]any{"id": "c", "name": "Acme"})
		r.user("assignedmark", "readonly", "c")
		r.want(r.login("assignedmark"), "auth/profile", 403, `"code":"msp_not_licensed"`)
	})
	t.Run("also when the token still names a staff role", func(t *testing.T) {
		id := r.user("exstaffmark", "superadmin", "")
		old := r.login("exstaffmark")
		r.want(old, "hosts/options", 200, "unmappedmark-host")
		r.exec(`UPDATE users SET role = $1 WHERE id = $2`, models.RoleMSPClient, id)
		r.want(old, "hosts/options", 403, `"code":"msp_not_assigned"`)
		r.insert("msp_client_users", map[string]any{"user_id": id, "client_id": r.beta.clientID, "role": "readonly"})
		r.want(old, "hosts/options", 200, "betamark-host")
		r.want(old, "settings", 403, `"code":"client_scope"`)
		r.want(old, "dashboard/host-counts", 200, `"total":2`)
	})
}

func TestWithoutTheEnterpriseHookClientsReachNothing(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules, noHook: true})
	seedAll(r)
	for _, p := range []string{"auth/profile", "hosts/options", "settings", "dashboard/stats", "permissions/user-permissions"} {
		r.want(r.alpha.token, p, 403, `"code":"client_scope"`)
	}
	r.want(r.login(staff+"-admin"), "dashboard/host-counts", 200, `"total":6`)
}

func TestEitherLicenceModuleOpensClientLogins(t *testing.T) {
	for name, c := range map[string]struct {
		modules  []string
		licensed bool
	}{
		"MSP mode alone":      {[]string{"msp"}, true},
		"client logins alone": {[]string{"msp_clients"}, true},
		"both":                {[]string{"msp", "msp_clients"}, true},
		"neither":             {[]string{"pmvas"}, false},
		"no licence":          {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, rigOptions{modules: c.modules})
			seedAll(r)
			if got := msp.ClientLoginsLicensed(t.Context(), r.lic); got != c.licensed {
				t.Errorf("ClientLoginsLicensed = %v", got)
			}
			if c.licensed {
				r.want(r.alpha.token, "auth/profile", 200, `"role":"patchmon_msp_client"`)
				r.want(r.alpha.token, "hosts/options", 200, "alphamark-host")
				r.want(r.alpha.token, "vulnerabilities/hosts", 402, "module_not_available")
			} else {
				for _, p := range []string{"auth/profile", "hosts/options", "settings"} {
					r.want(r.alpha.token, p, 403, `"code":"msp_not_licensed"`)
				}
				if rec := r.do(r.alpha.token, http.MethodPost, "/api/v1/auth/logout", ""); rec.Code != http.StatusOK {
					t.Errorf("sign-out without a licence: %d %s", rec.Code, rec.Body.String())
				}
			}
			r.want(r.login(staff+"-admin"), "dashboard/host-counts", 200, `"total":6`)
		})
	}
	if msp.ClientLoginsLicensed(t.Context(), nil) {
		t.Error("licensed without a licence service")
	}
}

func TestALookupThatFailsAnswers503(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	admin := r.login(staff + "-admin")
	r.exec(`ALTER TABLE msp_client_users RENAME TO msp_client_users_gone`)
	for who, token := range map[string]string{"client": r.alpha.token, "staff": admin} {
		if rec := r.do(token, http.MethodGet, "/api/v1/hosts/options", ""); rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
			t.Errorf("%s: %d %s", who, rec.Code, rec.Body.String())
		}
	}
}

func TestWithoutTheDatabaseRoleClientPagesAnswer503(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules, noRole: true})
	useOwnRole(t)
	seedAll(r)
	r.want(r.alpha.token, "auth/profile", 200, "alphamark-user")
	r.want(r.alpha.token, "hosts/options", 503, "Temporarily unavailable")
	r.want(r.alpha.token, "permissions/user-permissions", 503, "Temporarily unavailable")
}

func TestADeactivatedClientUserIsSignedOut(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	r.want(r.alpha.token, "hosts/options", 200, "alphamark-host")
	r.exec(`UPDATE users SET is_active = FALSE WHERE id = $1`, r.alpha.userID)
	r.want(r.alpha.token, "hosts/options", 401, "")
	r.want(r.alpha.token, "auth/profile", 401, "")
}

func TestMappingChangesCountFromTheNextRequest(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	_, shared, unmapped := seedAll(r)
	counts := func(total string) { t.Helper(); r.want(r.alpha.token, "dashboard/host-counts", 200, `"total":`+total) }
	counts("2")
	r.insert("msp_client_groups", map[string]any{"host_group_id": unmapped.groupID, "client_id": r.alpha.clientID})
	counts("3")
	r.want(r.alpha.token, "dashboard/hosts/"+unmapped.hosts[0], 200, "unmappedmark-host")
	r.exec(`UPDATE msp_client_groups SET client_id = $1 WHERE host_group_id = $2`, r.beta.clientID, unmapped.groupID)
	counts("2")
	r.want(r.alpha.token, "dashboard/hosts/"+unmapped.hosts[0], 404, "")
	r.exec(`DELETE FROM host_group_memberships WHERE host_id = $1 AND host_group_id = $2`, shared.hosts[0], r.beta.groupID)
	counts("3")
	r.exec(`DELETE FROM msp_client_groups WHERE client_id = $1`, r.alpha.clientID)
	counts("0")
	r.want(r.alpha.token, "host-groups", 200, "[]")
	r.exec(`UPDATE msp_client_users SET client_id = $1 WHERE user_id = $2`, r.beta.clientID, r.alpha.userID)
	r.want(r.alpha.token, "hosts/options", 200, "betamark-host")
}

func TestTheClientsRoleStillDecides(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	r.insert("role_permissions", map[string]any{"id": uuid.NewString(), "role": "everything", "can_view_dashboard": true, "can_view_hosts": true, "can_view_packages": true, "can_manage_hosts": true,
		"can_manage_patching": true, "can_reboot_hosts": true, "can_manage_settings": true, "can_manage_users": true, "can_view_users": true, "can_export_data": true, "updated_at": "2026-01-01"})
	r.insert("role_permissions", map[string]any{"id": uuid.NewString(), "role": "packagesonly", "can_view_packages": true, "can_view_hosts": false, "updated_at": "2026-01-01"})
	set := func(role string) {
		r.exec(`UPDATE msp_client_users SET role = $1 WHERE user_id = $2`, role, r.alpha.userID)
	}
	set("everything")
	body := r.do(r.alpha.token, http.MethodGet, "/api/v1/permissions/user-permissions", "").Body.String()
	if n := strings.Count(body, "true"); n != 3 {
		t.Errorf("a client with an all-powerful role holds %d permissions, want 3: %s", n, body)
	}
	r.want(r.alpha.token, "settings", 403, `"code":"client_scope"`)
	r.want(r.alpha.token, "vulnerabilities/cves/"+strings.ToUpper(r.alpha.cve), 200, "alphamark")
	set("packagesonly")
	r.want(r.alpha.token, "packages", 200, "alphamark-pkg")
	r.want(r.alpha.token, "hosts/options", 403, "Insufficient permissions")
	if _, err := r.d.Exec(t.Context(), `DELETE FROM role_permissions WHERE role = 'packagesonly'`); err == nil {
		t.Error("a role a client user holds was deleted")
	}
	r.exec(`UPDATE role_permissions SET can_view_packages = FALSE WHERE role = 'packagesonly'`)
	r.want(r.alpha.token, "packages", 403, "Insufficient permissions")
	r.want(r.alpha.token, "auth/profile", 200, "alphamark-user")
}

func TestACVELookupIsNeverSpentByAClient(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	r.exec(`UPDATE vuln_cves SET full_doc = NULL`)
	r.want(r.alpha.token, "vulnerabilities/cves/"+strings.ToUpper(r.alpha.cve)+"?full=1", 403, "Manage hosts")
	var n int
	if err := r.d.RawQueryRow(t.Context(), `SELECT count(*) FROM vuln_lookup_log`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d lookups logged (%v)", n, err)
	}
}

func TestAClientUserCannotChangeUsernameOrEmail(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	put := func(token, body string) (int, string) {
		rec := r.do(token, http.MethodPut, "/api/v1/auth/profile", body)
		return rec.Code, rec.Body.String()
	}
	var first string
	for _, body := range []string{
		`{"username": "staffmark-admin"}`, `{"username": "nobody-has-this"}`, `{"username": "x"}`, `{"email": "staffmark-admin@example.com"}`,
		`{"email": "nobody@example.com"}`, `{"email": "not an address"}`, `{"username": "alphamark-user", "email": "betamark-user@example.com"}`,
	} {
		code, answer := put(r.alpha.token, body)
		if first == "" {
			first = answer
		}
		if code != http.StatusForbidden || !strings.Contains(answer, `"code":"managed_by_provider"`) || answer != first {
			t.Errorf("%s: %d %s", body, code, answer)
		}
	}
	if code, answer := put(r.alpha.token, `{"username": "alphamark-user", "email": "Alphamark-User@example.com", "first_name": "New", "last_name": "Name"}`); code != http.StatusOK ||
		!strings.Contains(answer, `"first_name":"New"`) || !strings.Contains(answer, `"email":"alphamark-user@example.com"`) {
		t.Errorf("own name with an unchanged username and email: %d %s", code, answer)
	}
	if code, answer := put(r.login(staff+"-admin"), `{"username": "staffmark-renamed"}`); code != http.StatusOK || !strings.Contains(answer, "staffmark-renamed") {
		t.Errorf("staff rename: %d %s", code, answer)
	}
}

func TestLatestVersionComesOnlyFromTheClientsHosts(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	w, _, _ := seedAll(r)
	common := "packages/" + w.common
	r.want(r.alpha.token, common, 200, `"latest_version":"2-alphamark"`)
	r.want(r.beta.token, common, 200, `"latest_version":"2-betamark"`)
	r.exec(`UPDATE host_packages SET needs_update = FALSE, available_version = NULL, current_version = '3-alphamark' WHERE package_id = $1 AND host_id = ANY($2)`, w.common, r.alpha.hosts)
	r.want(r.alpha.token, common, 200, `"latest_version":"3-alphamark"`)
}

func TestWindowsCategoriesComeFromTheClientsOwnRows(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	w, _, _ := seedAll(r)
	category := func(want string) {
		t.Helper()
		r.want(r.alpha.token, "packages/"+w.common, 200, `"category":`+want)
	}
	category(`"Windows Update"`)
	r.exec(`UPDATE host_packages SET wua_guid = NULL`)
	category("null")
	r.exec(`UPDATE hosts SET os_type = 'Windows Server' WHERE id = $1`, r.alpha.hosts[0])
	category(`"Application"`)
	r.want(r.alpha.token, "packages?category=Application", 200, "common-pkg")
}
