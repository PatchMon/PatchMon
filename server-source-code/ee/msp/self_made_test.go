package msp_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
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
