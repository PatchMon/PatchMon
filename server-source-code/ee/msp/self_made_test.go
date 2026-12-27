package msp_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

func TestSignUpOnAServerWithClientsWaitsForStaff(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	r.exec(`UPDATE settings SET signup_enabled = true`)
	rec := r.do("", http.MethodPost, "/api/v1/auth/signup", `{"firstName":"A","lastName":"B","username":"stranger","email":"stranger@example.com","password":"`+testPassword+`"}`)
	var resp struct{ Token string }
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || rec.Code != http.StatusCreated || resp.Token == "" {
		t.Fatalf("sign-up: %d %s", rec.Code, rec.Body)
	}
	marks := []string{"alphamark", "betamark", "sharedmark", "unmappedmark"}
	seen := func(token string) (out []string) {
		body := r.do(token, http.MethodGet, "/api/v1/dashboard/hosts", "").Body.String()
		for _, m := range marks {
			if strings.Contains(body, m) {
				out = append(out, m)
			}
		}
		return out
	}
	if got := seen(resp.Token); len(got) != 0 {
		t.Errorf("a self-made account sees %v", got)
	}
	r.user("chief", "superadmin", "")
	chief := r.login("chief")
	if got := seen(chief); len(got) != len(marks) {
		t.Fatalf("staff see only %v, so the check above proves nothing", got)
	}
	var id string
	if err := r.d.RawQueryRow(t.Context(), `SELECT id FROM users WHERE username = 'stranger'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if rec := r.do(chief, http.MethodPut, "/api/v1/msp/client-users/"+id, `{"client_id":"`+r.alpha.clientID+`","role":"readonly"}`); rec.Code != http.StatusOK {
		t.Fatalf("assign: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(seen(resp.Token), " "); got != "alphamark" {
		t.Errorf("after assigning them to the first client they see %q", got)
	}
}

func TestMovingAHostOnItsPageNamesTheStaffUser(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	staff := r.user("mover", "superadmin", "")
	token, group := r.login("mover"), uuid.NewString()
	r.exec(`INSERT INTO host_groups (id, name, created_at, updated_at) VALUES ($1, 'audited', NOW(), NOW())`, group)
	r.exec(`INSERT INTO msp_client_groups (host_group_id, client_id) VALUES ($1, $2)`, group, r.alpha.clientID)
	var host string
	if err := r.d.RawQueryRow(t.Context(), `SELECT id FROM hosts ORDER BY id LIMIT 1`).Scan(&host); err != nil {
		t.Fatal(err)
	}
	for _, req := range [][3]string{
		{http.MethodPut, "/api/v1/hosts/" + host + "/groups", `{"groupIds":["` + group + `"]}`},
		{http.MethodPut, "/api/v1/hosts/bulk/groups", `{"hostIds":["` + host + `"],"groupIds":[]}`},
		{http.MethodPost, "/api/v1/hosts/bulk/groups/add", `{"hostIds":["` + host + `"],"groupIds":["` + group + `"]}`},
	} {
		r.exec(`DELETE FROM audit_logs WHERE event = 'msp_client_hosts_changed'`)
		if rec := r.do(token, req[0], req[1], req[2]); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", req[1], rec.Code, rec.Body)
		}
		var n int
		var who string
		if err := r.d.RawQueryRow(t.Context(), `SELECT COUNT(*), COALESCE(MIN(user_id), '') FROM audit_logs WHERE event = 'msp_client_hosts_changed' AND details::jsonb->>'host_id' = $1 AND details::jsonb->>'source' = 'user'`, host).Scan(&n, &who); err != nil {
			t.Fatal(err)
		}
		if n != 1 || who != staff {
			t.Errorf("%s: %d entries by %q, want one by %s", req[1], n, who, staff)
		}
	}
}

func TestStaffCanLetAnAccountInWithoutALicence(t *testing.T) {
	r := newRig(t, rigOptions{modules: nil})
	r.exec(`UPDATE settings SET signup_enabled = true`)
	r.insert("msp_clients", map[string]any{"id": "old", "name": "old client"})
	r.user("chief", "superadmin", "")
	chief := r.login("chief")
	arrive := func(name string) (id, token string) {
		t.Helper()
		rec := r.do("", http.MethodPost, "/api/v1/auth/signup", `{"firstName":"A","lastName":"B","username":"`+name+`","email":"`+name+`@example.com","password":"`+testPassword+`"}`)
		var resp struct{ Token string }
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Token == "" {
			t.Fatalf("sign-up: %d %s", rec.Code, rec.Body)
		}
		if err := r.d.RawQueryRow(t.Context(), `SELECT id FROM users WHERE username = $1 AND role = 'patchmon_msp_client'`, name).Scan(&id); err != nil {
			t.Fatalf("%s is staff at once: %v", name, err)
		}
		return id, resp.Token
	}
	release := func(when, id string) {
		t.Helper()
		if rec := r.do(chief, http.MethodDelete, "/api/v1/msp/client-users/"+id, `{"role":"user"}`); rec.Code != http.StatusOK {
			t.Errorf("%s: %d %s", when, rec.Code, rec.Body)
		}
	}
	id, token := arrive("first-hire")
	release("with a client", id)
	if rec := r.do(token, http.MethodGet, "/api/v1/hosts", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("the old session: %d", rec.Code)
	}
	if rec := r.do(r.login("first-hire"), http.MethodGet, "/api/v1/hosts", ""); rec.Code != http.StatusOK {
		t.Errorf("hosts as staff: %d %s", rec.Code, rec.Body)
	}
	if rec := r.do(chief, http.MethodDelete, "/api/v1/msp/clients/old", ""); rec.Code != http.StatusOK {
		t.Errorf("delete the client: %d %s", rec.Code, rec.Body)
	}
	id, _ = arrive("second-hire")
	release("after the last client was deleted", id)
}

func TestStaffAreToldThatThereWereClients(t *testing.T) {
	r := newRig(t, rigOptions{modules: nil})
	r.exec(`INSERT INTO role_permissions (id, role, can_view_hosts, can_view_users, created_at, updated_at) VALUES ('viewer', 'viewer', true, true, NOW(), NOW()), ('no_users', 'no_users', true, false, NOW(), NOW())`)
	r.user("viewer", "viewer", "")
	r.user("no-users", "no_users", "")
	viewer, noUsers := r.login("viewer"), r.login("no-users")
	told := func(token string) (int, any) {
		t.Helper()
		rec := r.do(token, http.MethodGet, "/api/v1/license/entitlements", "")
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		return rec.Code, out["had_clients"]
	}
	want := func(when, token string, status int, had any) {
		t.Helper()
		if code, got := told(token); code != status || got != had {
			t.Errorf("%s: %d %v, want %d %v", when, code, got, status, had)
		}
	}
	want("never a client", viewer, http.StatusOK, nil)
	r.insert("msp_clients", map[string]any{"id": "c", "name": "Acme"})
	want("with a client", viewer, http.StatusOK, true)
	r.exec(`DELETE FROM msp_clients`)
	want("after the last client was deleted", viewer, http.StatusOK, true)
	want("without can_view_users", noUsers, http.StatusOK, nil)
	r.user("waiting", models.RoleMSPClient, "")
	want("an account nobody assigned", r.login("waiting"), http.StatusForbidden, nil)
	r.exec(`ALTER TABLE msp_had_clients RENAME TO msp_had_clients_gone`)
	want("when nobody can tell", viewer, http.StatusOK, nil)

	r = newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	r.exec(`UPDATE role_permissions SET can_view_users = true WHERE role = 'readonly'`)
	want("a client user", r.alpha.token, http.StatusForbidden, nil)
}

func TestTheClientsAPIHasTheLimitsOfOtherRequests(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	r.user("chief", "superadmin", "")
	chief := r.login("chief")
	long := strings.Repeat("x", 256)
	for name, tc := range map[string]struct {
		path, body, says string
		status           int
	}{
		"too deep":      {"clients", `{"name":"Acme","later":` + strings.Repeat("[", 100) + strings.Repeat("]", 100) + `}`, "100 levels", http.StatusRequestEntityTooLarge},
		"long username": {"clients/c/users", `{"username":"` + long + `"}`, "username must be at most 255", http.StatusBadRequest},
		"long name":     {"clients/c/users", `{"username":"abc","last_name":"` + long + `"}`, "last_name must be at most 255", http.StatusBadRequest},
	} {
		if rec := r.do(chief, http.MethodPost, "/api/v1/msp/"+tc.path, tc.body); rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.says) {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}
