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
		{"settings only", []string{"get"}, "View Hosts and View Packages"},
		{"settings only", []string{"delete"}, "Manage Hosts"},
		{"hosts", []string{"get"}, "View Hosts and View Packages"},
		{"hosts and packages", []string{"get"}, ""},
		{"hosts and packages", []string{"get", "delete"}, "Manage Hosts"},
		{"hosts and packages", []string{"get", "edit"}, "Manage Hosts"},
		{"manages hosts", []string{"delete"}, ""},
		{"manages hosts", []string{"delete", "get"}, "View Hosts and View Packages"},
		{"admin", []string{"get", "create", "edit", "report", "delete"}, ""},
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

func TestATokenOnlyGetsScopesPatchMonKnows(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	_, boss := r.signedIn(account{name: "boss", role: "superadmin"})
	r.exec(`INSERT INTO role_permissions (id, role, can_manage_settings, updated_at, can_view_hosts, can_view_packages, can_manage_hosts) VALUES ($1, 'manages_hosts', true, NOW(), false, false, true)`, uuid.NewString())
	_, manages := r.signedIn(account{name: "manages", role: "manages_hosts"})
	stored := func(id string) string {
		return r.value(`SELECT scopes::text FROM auto_enrollment_tokens WHERE id = $1`, id)
	}
	edit := func(b *browser, id string, scopes any) (int, string) {
		rec := b.do(http.MethodPatch, "/api/v1/auto-enrollment/tokens/"+id, map[string]any{"token_name": "edited", "scopes": scopes})
		return rec.Code, rec.Body.String()
	}
	empty, code, body := manages.issueToken("api", map[string]any{"scopes": map[string]any{"host": []string{}}})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	for _, action := range []string{" get", "get ", "get\n", "\u00a0get"} {
		scopes := map[string]any{"host": []string{action}}
		if _, code, body := manages.issueToken("api", map[string]any{"scopes": scopes}); code != http.StatusForbidden {
			t.Errorf("create with %q by a role that may not view hosts: %d %s", action, code, body)
		}
		if code, body := edit(manages, empty.id, scopes); code != http.StatusForbidden || stored(empty.id) != `{"host": []}` {
			t.Errorf("edit to %q by a role that may not view hosts: %d %s, stored %s", action, code, body, stored(empty.id))
		}
		tok, code, body := boss.issueToken("api", map[string]any{"scopes": scopes})
		if code != http.StatusCreated || stored(tok.id) != `{"host": ["get"]}` {
			t.Errorf("create with %q by a superadmin: %d %s, stored %s", action, code, body, stored(tok.id))
		}
	}
	for says, scopes := range map[string]any{
		`Unknown scope \"*\"`:               map[string]any{"*": []string{"*"}},
		`vulnerability:get cannot be added`: map[string]any{"host": []string{"get"}, "vulnerability": []string{"get"}},
		`Unknown action \"approve\" for`:    map[string]any{"patching": []string{"run", "approve"}},
		`host:put does nothing`:             map[string]any{"host": []string{"put"}},
		`Unknown scope \"users\"`:           map[string]any{"users": []string{"get"}},
		`Unknown scope \"Host\"`:            map[string]any{"Host": []string{"get"}},
		`Unknown action \"*\" for`:          map[string]any{"host": []string{"*"}},
		`Unknown action \"GET\" for`:        map[string]any{"host": []string{"GET"}},
		`Unknown action \"\" for`:           map[string]any{"host": []string{" "}},
		"must be an array of actions":       map[string]any{"host": "get"},
		"must be strings":                   map[string]any{"host": []any{1}},
	} {
		if _, code, body := boss.issueToken("api", map[string]any{"scopes": scopes}); code != http.StatusBadRequest || !strings.Contains(body, says) {
			t.Errorf("create with %v: %d %s, want %s", scopes, code, body, says)
		}
		if code, body := edit(boss, empty.id, scopes); code != http.StatusBadRequest || !strings.Contains(body, says) || stored(empty.id) != `{"host": []}` {
			t.Errorf("edit to %v: %d %s, want %s", scopes, code, body, says)
		}
	}

	old, _, _ := boss.issueToken("api", nil)
	r.exec(`UPDATE auto_enrollment_tokens SET scopes = '{"host": [" get"], "patching": ["run"]}' WHERE id = $1`, old.id)
	if code, body := r.useToken("api", old, ""); code != http.StatusOK {
		t.Errorf("a stored token: %d %s", code, body)
	}
	if code, body := edit(manages, old.id, map[string]any{"host": []string{" get"}, "patching": []string{"run"}}); code != http.StatusOK || stored(old.id) != `{"host": ["get"], "patching": ["run"]}` {
		t.Errorf("sending back what a token has: %d %s, stored %s", code, body, stored(old.id))
	}
	if code, body := edit(boss, old.id, map[string]any{"host": []string{"get"}, "patching": []string{"run", "approve"}}); code != http.StatusBadRequest {
		t.Errorf("one more unknown action: %d %s", code, body)
	}
	if code, body := r.useToken("api", old, ""); code != http.StatusOK {
		t.Errorf("a stored token after an edit: %d %s", code, body)
	}
}
