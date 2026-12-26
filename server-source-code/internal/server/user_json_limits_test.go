package server

import (
	"encoding/json"
	"net/http"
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
