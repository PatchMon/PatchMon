package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

func TestUsersCannotSendTooMuchJSON(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true})
	_, admin := r.signedIn(account{name: "json-admin", role: "superadmin", cost: bcrypt.MinCost})
	list := func(item string, n int) string { return "[" + strings.Repeat(item+",", n-1) + item + "]" }
	const tooMany, tooDeep = "it holds more than 100,000 values", "it is nested more than 100 levels deep"
	for _, c := range []struct{ method, path, body, says string }{
		{http.MethodPost, "/alerts/config/bulk-update", `{"configs":` + list(`{}`, 100_000) + `}`, tooMany},
		{http.MethodPost, "/notifications/destinations", `{"channel_type":"webhook","display_name":"d","config":{"a":` + list(`[]`, 100_000) + `}}`, tooMany},
		{http.MethodPatch, "/user/preferences", `{"hosts_column_config":` + list(`0`, 100_000) + `}`, tooMany},
		{http.MethodPatch, "/user/preferences", `{"hosts_column_config":` + strings.Repeat("[", 100) + strings.Repeat("]", 100) + `}`, tooDeep},
		{http.MethodPost, "/policies", `{"name":"p","settings":{"a":` + list(`0`, 100_000) + `}}`, tooMany},
	} {
		rec := admin.do(c.method, "/api/v1"+c.path, json.RawMessage(c.body))
		if rec.Code != http.StatusRequestEntityTooLarge || jsonField(t, rec, "error") != "The request is too large: "+c.says {
			t.Errorf("%s %s: %d %.200s", c.method, c.path, rec.Code, rec.Body)
		}
	}
	ids := make([]string, 10_000)
	for i := range ids {
		ids[i] = uuid.NewString()
	}
	for path, body := range map[string]any{
		"/compliance/trigger/bulk": map[string]any{"hostIds": ids},
		"/hosts/bulk/groups/add":   map[string]any{"hostIds": ids, "groupIds": []string{}},
	} {
		if rec := admin.do(http.MethodPost, "/api/v1"+path, body); rec.Code == http.StatusRequestEntityTooLarge {
			t.Errorf("%s with 10,000 hosts: %d %.200s", path, rec.Code, rec.Body)
		}
	}
	if rec := admin.do(http.MethodPatch, "/api/v1/user/preferences", json.RawMessage(`{"hosts_column_config":[{"id":"host","visible":true}]}`)); rec.Code != http.StatusOK {
		t.Errorf("a normal request: %d %s", rec.Code, rec.Body)
	}
	if rec := admin.do(http.MethodPatch, "/api/v1/user/preferences", json.RawMessage(`{"hosts_column_config":[`)); rec.Code != http.StatusBadRequest {
		t.Errorf("a body cut off: %d %s", rec.Code, rec.Body)
	}
}

func TestTextsOfUsersHaveALimit(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{})
	userID, admin := r.signedIn(account{name: "text-admin", role: "superadmin", cost: bcrypt.MinCost})
	host, group, repo := uuid.NewString(), uuid.NewString(), uuid.NewString()
	r.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, notes, created_at, updated_at)
		VALUES ($1, 'h', 'Ubuntu', '24.04', 'active', $1, $1, repeat('n', 20000), NOW(), NOW())`, host)
	r.exec(`INSERT INTO host_groups (id, name, description, created_at, updated_at) VALUES ($1, 'g', repeat('d', 20000), NOW(), NOW())`, group)
	r.exec(`INSERT INTO repositories (id, name, url, distribution, components, repo_type, created_at, updated_at) VALUES ($1, 'r', 'u', 'd', 'c', 'deb', NOW(), NOW())`, repo)

	rec := admin.do(http.MethodGet, "/api/v1/hosts/"+host, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), strings.Repeat("n", 20000)) {
		t.Errorf("a host with long notes from before: %d, %d bytes", rec.Code, rec.Body.Len())
	}
	if rec := admin.do(http.MethodPut, "/api/v1/host-groups/"+group, map[string]any{"name": "g2"}); rec.Code != http.StatusOK {
		t.Errorf("renaming a group with a long description from before: %d %s", rec.Code, rec.Body)
	}

	text := func(n int) any { return strings.Repeat("é", n) }
	object := func(n int) any { return map[string]any{"a": strings.Repeat("x", n-9)} }
	raw := func(n int) any { return map[string]any{"a": strings.Repeat("x", n-8)} }
	texts := func(n int) any { return []string{strings.Repeat("x", n-5)} }
	const post, put, patch = http.MethodPost, http.MethodPut, http.MethodPatch
	for _, c := range []struct {
		method, path, field string
		max                 int
		value               func(int) any
		also                map[string]any
	}{
		{post, "/hosts/create", "friendly_name", 255, text, nil},
		{post, "/hosts/create", "expected_platform", 100, text, map[string]any{"friendly_name": "n"}},
		{patch, "/hosts/" + host + "/friendly-name", "friendly_name", 255, text, nil},
		{patch, "/hosts/" + host + "/notes", "notes", 10000, text, nil},
		{patch, "/hosts/" + host + "/connection", "hostname", 255, text, nil},
		{patch, "/hosts/" + host + "/primary-interface", "interface_name", 255, text, nil},
		{post, "/host-groups", "name", 255, text, nil},
		{post, "/host-groups", "description", 2000, text, map[string]any{"name": "g3"}},
		{post, "/host-groups", "color", 50, text, map[string]any{"name": "g4"}},
		{put, "/host-groups/" + group, "name", 255, text, nil},
		{put, "/host-groups/" + group, "description", 2000, text, nil},
		{put, "/host-groups/" + group, "color", 50, text, nil},
		{put, "/repositories/" + repo, "name", 1000, text, nil},
		{put, "/repositories/" + repo, "description", 2000, text, nil},
		{post, "/auth/admin/users", "username", 255, text, nil},
		{post, "/auth/admin/users", "email", 255, text, nil},
		{post, "/auth/admin/users", "first_name", 255, text, nil},
		{post, "/auth/admin/users", "last_name", 255, text, nil},
		{post, "/auth/admin/users", "role", 255, text, nil},
		{put, "/auth/admin/users/" + userID, "username", 255, text, nil},
		{put, "/auth/admin/users/" + userID, "email", 255, text, nil},
		{put, "/auth/admin/users/" + userID, "first_name", 255, text, nil},
		{put, "/auth/admin/users/" + userID, "last_name", 255, text, nil},
		{put, "/auth/admin/users/" + userID, "role", 255, text, nil},
		{put, "/auth/profile", "username", 255, text, nil},
		{put, "/auth/profile", "email", 255, text, nil},
		{put, "/auth/profile", "first_name", 255, text, nil},
		{put, "/auth/profile", "lastName", 255, text, nil},
		{post, "/auth/signup", "username", 255, text, nil},
		{post, "/auth/signup", "email", 255, text, nil},
		{post, "/auth/signup", "firstName", 255, text, nil},
		{post, "/auth/signup", "lastName", 255, text, nil},
		{post, "/auto-enrollment/tokens", "allowed_ip_ranges", 64 << 10, texts, map[string]any{"token_name": "t"}},
		{post, "/auto-enrollment/tokens", "metadata", 16 << 10, raw, map[string]any{"token_name": "t"}},
		{post, "/auto-enrollment/tokens", "scopes", 16 << 10, raw, map[string]any{"token_name": "t"}},
		{post, "/notifications/destinations", "channel_type", 50, text, nil},
		{post, "/notifications/destinations", "display_name", 255, text, nil},
		{post, "/notifications/destinations", "config", 64 << 10, object, nil},
		{put, "/notifications/destinations/x", "display_name", 255, text, nil},
		{put, "/notifications/destinations/x", "config", 64 << 10, object, nil},
		{post, "/notifications/routes", "event_types", 16 << 10, texts, nil},
		{post, "/notifications/routes", "min_severity", 50, text, nil},
		{post, "/notifications/routes", "host_group_ids", 1 << 20, texts, nil},
		{post, "/notifications/routes", "host_ids", 1 << 20, texts, nil},
		{post, "/notifications/routes", "match_rules", 16 << 10, object, nil},
		{put, "/notifications/routes/x", "event_types", 16 << 10, texts, nil},
		{put, "/notifications/routes/x", "min_severity", 50, text, nil},
		{put, "/notifications/routes/x", "host_group_ids", 1 << 20, texts, nil},
		{put, "/notifications/routes/x", "host_ids", 1 << 20, texts, nil},
		{put, "/notifications/routes/x", "match_rules", 16 << 10, object, nil},
		{post, "/notifications/scheduled-reports", "name", 255, text, map[string]any{"cron_expr": "x"}},
		{post, "/notifications/scheduled-reports", "cron_expr", 255, text, map[string]any{"name": "r"}},
		{post, "/notifications/scheduled-reports", "definition", 512 << 10, object, map[string]any{"cron_expr": "x"}},
		{post, "/notifications/scheduled-reports", "destination_ids", 64 << 10, texts, map[string]any{"cron_expr": "x"}},
		{put, "/notifications/scheduled-reports/x", "name", 255, text, nil},
		{put, "/notifications/scheduled-reports/x", "cron_expr", 255, text, nil},
		{put, "/notifications/scheduled-reports/x", "definition", 512 << 10, object, nil},
		{put, "/notifications/scheduled-reports/x", "destination_ids", 64 << 10, texts, nil},
		{put, "/alerts/config/host_down", "default_severity", 50, text, nil},
		{put, "/alerts/config/host_down", "auto_assign_rule", 255, text, nil},
		{put, "/alerts/config/host_down", "category", 255, text, nil},
		{put, "/alerts/config/host_down", "auto_assign_conditions", 16 << 10, object, nil},
		{put, "/alerts/config/host_down", "metadata", 16 << 10, object, nil},
		{post, "/alerts/x/action", "metadata", 1 << 10, object, map[string]any{"action": "acknowledge"}},
		{put, "/dashboard-preferences", "preferences", 64 << 10, func(n int) any {
			return []map[string]any{{"cardId": strings.Repeat("x", n)}}
		}, nil},
		{patch, "/user/preferences", "hosts_column_config", 64 << 10, object, nil},
	} {
		unit, shown := "characters", c.max
		if c.max >= 16<<10 || c.field == "metadata" {
			unit, shown = "KB", c.max>>10
		}
		want := c.field + " must be at most " + strconv.Itoa(shown) + " " + unit
		send := func(n int) *httptest.ResponseRecorder {
			body := map[string]any{c.field: c.value(n)}
			for k, v := range c.also {
				body[k] = v
			}
			return admin.do(c.method, "/api/v1"+c.path, body)
		}
		if rec := send(c.max + 1); rec.Code != http.StatusBadRequest || jsonField(t, rec, "error") != want {
			t.Errorf("%s %s, %s over the limit: %d %.150s", c.method, c.path, c.field, rec.Code, rec.Body)
		}
		if c.field == "preferences" {
			continue
		}
		if rec := send(c.max); strings.Contains(rec.Body.String(), "must be at most") {
			t.Errorf("%s %s, %s at the limit: %d %.150s", c.method, c.path, c.field, rec.Code, rec.Body)
		}
	}

	before := r.value(`SELECT default_severity FROM alert_config WHERE alert_type = 'host_down'`)
	rec = admin.do(post, "/api/v1/alerts/config/bulk-update", map[string]any{"configs": []map[string]any{
		{"alert_type": "host_down", "default_severity": "critical-now"}, {"alert_type": "x", "metadata": object(17 << 10)},
	}})
	if after := r.value(`SELECT default_severity FROM alert_config WHERE alert_type = 'host_down'`); rec.Code != http.StatusBadRequest || after != before {
		t.Errorf("a bulk update with one entry over the limit: %d %.150s, severity %q -> %q", rec.Code, rec.Body, before, after)
	}
}

type countedBody struct {
	io.Reader
	read int64
}

func (c *countedBody) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.read += int64(n)
	return n, err
}

func (c *countedBody) Close() error { return nil }

func TestRoutesWithoutSignInReadSmallBodies(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{})
	r.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at) VALUES ('h', 'h', 'Ubuntu', '24.04', 'active', 'agent', 'agent-key', NOW(), NOW())`)
	hash, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	r.exec(`INSERT INTO auto_enrollment_tokens (id, token_name, token_key, token_secret, allowed_ip_ranges, max_hosts_per_day, hosts_created_today, updated_at) VALUES ('t', 't', 'enrol', $1, '{}', 10, 0, NOW())`, string(hash))

	nobody := r.browser("d0")
	nobody.headers = map[string]string{"X-API-ID": "agent", "X-API-KEY": "agent-key", "X-Auto-Enrollment-Key": "enrol", "X-Auto-Enrollment-Secret": "secret"}
	for _, path := range []string{
		"/auth/login", "/auth/verify-tfa", "/auth/setup-admin", "/auth/signup", "/auth/oidc/link", "/marketing/subscribe",
		"/hosts/bootstrap/exchange", "/auto-enrollment/enroll", "/hosts/reboots/" + uuid.NewString() + "/status",
	} {
		nobody.readsAtMost("/api/v1"+path, 64<<10)
	}
}

func (b *browser) readsAtMost(path string, limit int64) {
	b.r.t.Helper()
	const sent = 1 << 20
	for _, length := range []int64{sent, -1} {
		req := b.request(context.Background(), path, `{"x":"`+strings.Repeat("x", sent-8)+`"}`)
		for k, v := range b.headers {
			req.Header.Set(k, v)
		}
		body := &countedBody{Reader: req.Body}
		req.Body, req.ContentLength = body, length
		rec := httptest.NewRecorder()
		b.r.h.ServeHTTP(rec, req)
		if body.read != limit+1 || rec.Code != http.StatusBadRequest {
			b.r.t.Errorf("%s, length %d: read %d bytes with a limit of %d, %d %.200s", path, length, body.read, limit, rec.Code, rec.Body)
		}
	}
}
