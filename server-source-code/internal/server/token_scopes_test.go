package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestATokenCarriesOnlyWhatItsCreatorMayDo(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	who := map[string]*browser{}
	for name, may := range map[string][3]bool{
		"settings only":      {},
		"hosts":              {true, false, false},
		"hosts and packages": {true, true, false},
		"manages hosts":      {false, false, true},
	} {
		role := strings.ReplaceAll(name, " ", "_")
		r.exec(`INSERT INTO role_permissions (id, role, can_manage_settings, updated_at, can_view_hosts, can_view_packages, can_manage_hosts) VALUES ($1, $2, true, NOW(), $3, $4, $5)`,
			uuid.NewString(), role, may[0], may[1], may[2])
		_, who[name] = r.signedIn(account{name: role, role: role})
	}
	_, who["admin"] = r.signedIn(account{name: "adam", role: "admin"})
	tokens := func() string { return r.value(`SELECT COUNT(*)::text FROM auto_enrollment_tokens`) }

	if rec := who["settings only"].do(http.MethodGet, "/api/v1/hosts", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("hosts in the session: %d", rec.Code)
	}
	for _, c := range []struct {
		who     string
		actions []string
		needs   string
	}{
		{"settings only", []string{}, ""},
		{"settings only", []string{"get"}, "can_view_hosts and can_view_packages"},
		{"settings only", []string{"delete"}, "can_manage_hosts"},
		{"hosts", []string{"get"}, "can_view_hosts and can_view_packages"},
		{"hosts and packages", []string{"get"}, ""},
		{"hosts and packages", []string{"get", "delete"}, "can_manage_hosts"},
		{"hosts and packages", []string{"put"}, "can_manage_hosts"},
		{"manages hosts", []string{"delete"}, ""},
		{"manages hosts", []string{"delete", "get"}, "can_view_hosts and can_view_packages"},
		{"admin", []string{"get", "put", "patch", "update", "delete"}, ""},
	} {
		before := tokens()
		_, code, body := who[c.who].issueToken("api", map[string]any{"scopes": map[string]any{"host": c.actions}})
		switch {
		case c.needs == "" && code != http.StatusCreated:
			t.Errorf("%s, %v: %d %s", c.who, c.actions, code, body)
		case c.needs != "" && (code != http.StatusForbidden || !strings.Contains(body, c.needs) || tokens() != before):
			t.Errorf("%s, %v: %d %s, want 403 with %s", c.who, c.actions, code, body, c.needs)
		}
	}
	if _, code, body := who["settings only"].issueToken("direct-host", nil); code != http.StatusCreated {
		t.Errorf("an enrolment token: %d %s", code, body)
	}

	tok, code, body := who["admin"].issueToken("api", nil)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	for _, c := range []struct {
		name    string
		actions []string
		code    int
		want    string
	}{
		{"kept", []string{"get"}, 200, `{"host": ["get"]}`},
		{"one more", []string{"get", "delete"}, 403, `{"host": ["get"]}`},
		{"taken away", []string{}, 200, `{"host": []}`},
		{"back again", []string{"get"}, 403, `{"host": []}`},
	} {
		if c.name == "taken away" {
			if status, body := r.useToken("api", tok, ""); status != http.StatusOK {
				t.Errorf("the token of an admin after an edit: %d %s", status, body)
			}
		}
		rec := who["settings only"].do(http.MethodPatch, "/api/v1/auto-enrollment/tokens/"+tok.id, map[string]any{"token_name": c.name, "scopes": map[string]any{"host": c.actions}})
		got := r.value(`SELECT scopes::text FROM auto_enrollment_tokens WHERE id = $1`, tok.id)
		saved := r.value(`SELECT token_name FROM auto_enrollment_tokens WHERE id = $1`, tok.id) == c.name
		if rec.Code != c.code || got != c.want || saved != (c.code == 200) {
			t.Errorf("%s: %d %s, scopes %s, renamed %v", c.name, rec.Code, rec.Body, got, saved)
		}
	}
}
