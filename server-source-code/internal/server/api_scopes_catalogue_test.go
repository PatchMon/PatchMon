package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
)

func (r *signInRig) group(name string) string {
	id := uuid.NewString()
	r.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ($1, $2, NOW())`, id, name)
	return id
}

func TestTheScopeCatalogueShowsWhatTheCallerCanGive(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	r.exec(`INSERT INTO role_permissions (id, role, can_manage_settings, updated_at, can_view_hosts, can_view_packages, can_manage_alerts) VALUES ($1, 'views', true, NOW(), true, false, false)`, uuid.NewString())
	_, views := r.signedIn(account{name: "views", role: "views"})
	_, user := r.signedIn(account{name: "user", role: "user"})
	if rec := user.do(http.MethodGet, "/api/v1/auto-enrollment/scopes", nil); rec.Code != http.StatusForbidden {
		t.Errorf("without can_manage_settings: %d", rec.Code)
	}
	rec := views.do(http.MethodGet, "/api/v1/auto-enrollment/scopes", nil)
	var out struct {
		Resources []struct {
			Key, Label, Description, Reason string
			Available                       bool
			Actions                         []struct {
				Key, Label, Description, Reason string
				Available, Grantable            bool
				WorksWithGroupLimit             bool `json:"works_with_group_limit"`
			}
		}
	}
	dec := json.NewDecoder(strings.NewReader(rec.Body.String()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%d %v %s", rec.Code, err, rec.Body)
	}
	got := map[string]string{}
	for _, res := range out.Resources {
		if res.Label == "" || res.Description == "" || (res.Reason == "") != res.Available {
			t.Errorf("%+v", res)
		}
		for _, a := range res.Actions {
			if a.Label == "" || a.Description == "" || (a.Reason == "") != a.Grantable || a.Grantable && !a.Available {
				t.Errorf("%s: %+v", res.Key, a)
			}
			got[res.Key+":"+a.Key] = a.Reason
			if a.WorksWithGroupLimit == (res.Key == "host_group" && a.Key == "manage") {
				t.Errorf("%s:%s works with a group limit: %v", res.Key, a.Key, a.WorksWithGroupLimit)
			}
		}
	}
	n := 0
	for _, res := range apiscope.Resources() {
		n += len(res.Actions)
	}
	if len(got) != n {
		t.Errorf("%d actions, want %d", len(got), n)
	}
	for scope, reason := range map[string]string{
		"host:get":       "Your role needs the permission View Hosts and View Packages",
		"host_group:get": "",
		"alert:manage":   "Your role needs the permission Manage Alerts",
		"patching:get":   "",
		"patching:run":   "Your role needs the permission Manage Patching",
		"reboot:run":     "Your role needs the permission Reboot Hosts",
	} {
		if r, ok := got[scope]; !ok || r != reason {
			t.Errorf("%s: %q, want %q", scope, r, reason)
		}
	}
}

func TestTheHostGroupLimitOfACredential(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	_, boss := r.signedIn(account{name: "boss", role: "superadmin"})
	r.exec(`INSERT INTO role_permissions (id, role, can_manage_settings, updated_at, can_view_hosts, can_view_packages) VALUES ($1, 'settings', true, NOW(), false, false)`, uuid.NewString())
	_, settings := r.signedIn(account{name: "settings", role: "settings"})
	a, b := r.group("a"), r.group("b")

	for _, sent := range []any{nil, []string{}} {
		tok, code, body := boss.issueToken("api", map[string]any{"allowed_host_group_ids": sent})
		if code != http.StatusCreated || !strings.Contains(body, `"allowed_host_group_ids":[]`) || r.value(`SELECT allowed_host_group_ids::text FROM auto_enrollment_tokens WHERE id = $1`, tok.id) != "" {
			t.Errorf("create with %v: %d %s", sent, code, body)
		}
	}
	for says, more := range map[string]map[string]any{
		"Host group not found":   {"allowed_host_group_ids": []string{a, "nope"}},
		"Only an API credential": {"allowed_host_group_ids": []string{a}, "metadata": map[string]any{"integration_type": "gethomepage"}},
	} {
		if _, code, body := boss.issueToken("api", more); code != http.StatusBadRequest || !strings.Contains(body, says) {
			t.Errorf("create with %v: %d %s", more, code, body)
		}
	}
	tok, code, body := boss.issueToken("api", map[string]any{"allowed_host_group_ids": []string{a, a}})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	r.exec(`DELETE FROM host_groups WHERE id = $1`, a)
	only := func(ids ...string) string { return "{" + strings.Join(ids, ",") + "}" }
	changes := func() string {
		return r.value(`SELECT COUNT(*)::text FROM audit_logs WHERE event IN ('api_credential_created', 'api_credential_changed') AND user_id IS NOT NULL AND jsonb_typeof(details::jsonb -> 'changes' -> 'allowed_host_group_ids' -> 'new') = 'array'
			OR event = 'api_credential_changed' AND details::jsonb -> 'changes' -> 'allowed_host_group_ids' ->> 'new' = 'all hosts'`)
	}
	if n := changes(); n != "1" {
		t.Errorf("%s audit entries after the create, want 1", n)
	}
	for _, c := range []struct {
		name    string
		who     *browser
		body    map[string]any
		code    int
		want    string
		audited string
	}{
		{"switched off", boss, map[string]any{"is_active": false}, 200, only(a), "1"},
		{"null", boss, map[string]any{"is_active": true, "allowed_host_group_ids": nil}, 200, only(a), "1"},
		{"a deleted group sent back", boss, map[string]any{"allowed_host_group_ids": []string{a}}, 200, only(a), "1"},
		{"an unknown group", boss, map[string]any{"allowed_host_group_ids": []string{a, "nope"}}, 400, only(a), "1"},
		{"wider without the permissions", settings, map[string]any{"allowed_host_group_ids": []string{a, b}}, 403, only(a), "1"},
		{"every host without the permissions", settings, map[string]any{"allowed_host_group_ids": []string{}}, 403, only(a), "1"},
		{"wider", boss, map[string]any{"allowed_host_group_ids": []string{a, b}}, 200, only(a, b), "2"},
		{"narrower without the permissions", settings, map[string]any{"allowed_host_group_ids": []string{b}}, 200, only(b), "3"},
		{"a deleted group it no longer has", boss, map[string]any{"allowed_host_group_ids": []string{a}}, 400, only(b), "3"},
		{"every host", boss, map[string]any{"allowed_host_group_ids": []string{}}, 200, "", "4"},
	} {
		rec := c.who.do(http.MethodPatch, "/api/v1/auto-enrollment/tokens/"+tok.id, c.body)
		got := r.value(`SELECT allowed_host_group_ids::text FROM auto_enrollment_tokens WHERE id = $1`, tok.id)
		if rec.Code != c.code || got != c.want || changes() != c.audited {
			t.Errorf("%s: %d %s, limit %s, %s audit entries", c.name, rec.Code, rec.Body, got, changes())
		}
	}
}

func TestTheRateLimitOfACredentialBelongsToItsContext(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off", contexts: true})
	_, boss := r.signedIn(account{name: "boss", role: "superadmin"})
	tok, code, body := boss.issueToken("api", nil)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	if code, body := r.useToken("api", tok, ""); code != http.StatusOK {
		t.Fatalf("use: %d %s", code, body)
	}
	tok.secret = "wrong"
	if code, _ := r.useToken("api", tok, ""); code != http.StatusUnauthorized {
		t.Fatalf("wrong secret: %d", code)
	}
	found := 0
	for _, key := range r.mr.Keys() {
		if strings.Contains(key, "ratelimit:api-") {
			found++
			if !strings.Contains(key, pathsHost) {
				t.Errorf("%s does not name the context", key)
			}
		}
	}
	if found != 4 {
		t.Errorf("%d rate limit keys, want one for reads and three for sign-ins", found)
	}
}
