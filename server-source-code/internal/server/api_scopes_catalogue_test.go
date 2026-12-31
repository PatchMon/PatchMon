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
		"host:get":       "Your role needs can_view_hosts and can_view_packages",
		"host_group:get": "",
		"alert:manage":   "Your role needs can_manage_alerts",
		"patching:get":   "",
		"patching:run":   "Not available in this version yet",
		"reboot:run":     "Not available in this version yet",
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
		return r.value(`SELECT COUNT(*)::text FROM audit_logs WHERE event = 'api_credential_host_groups_changed' AND user_id IS NOT NULL AND details::jsonb ?& '{old,new,credential_id,credential_name}'`)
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
