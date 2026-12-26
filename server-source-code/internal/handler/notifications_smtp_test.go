package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/go-chi/chi/v5"
)

func TestSMTPTestDestination(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	h := NewNotificationsHandler(d, testEncryption(t), nil, nil, nil, nil, nil)
	call := func(fn http.HandlerFunc, id, body string) (int, map[string]any) {
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", id)
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		rec := httptest.NewRecorder()
		fn(rec, req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx)))
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	create := func(body string) string {
		t.Helper()
		code, out := call(h.CreateDestination, "", body)
		if code != http.StatusCreated {
			t.Fatalf("create: %d %v", code, out)
		}
		id, _ := out["id"].(string)
		return id
	}
	const loopback = `{"smtp_host":"127.0.0.1","smtp_port":25,"from":"a@example.com","to":"b@example.com","tls_mode":"none"}`

	if code, _ := call(h.TestSMTP, "no-such-destination", loopback); code != http.StatusNotFound {
		t.Errorf("override with an unknown destination: %d, want 404", code)
	}
	hook := create(`{"channel_type":"webhook","display_name":"Hook","config":{"url":"https://93.184.216.34/x"}}`)
	if code, _ := call(h.TestSMTP, hook, loopback); code != http.StatusBadRequest {
		t.Errorf("override with a webhook destination: %d, want 400", code)
	}
	mail := create(`{"channel_type":"email","display_name":"Mail","config":{"smtp_host":"93.184.216.34","from":"a@example.com","to":"b@example.com"}}`)
	code, out := call(h.TestSMTP, mail, loopback)
	if code != http.StatusOK || out["ok"] != false || !strings.Contains(out["message"].(string), "does not connect to this address") {
		t.Errorf("override to loopback: %d %v", code, out)
	}
	if code, _ := call(h.CreateDestination, "", `{"channel_type":"email","display_name":"Mail","config":`+loopback+`}`); code != http.StatusBadRequest {
		t.Errorf("saving a loopback mail server: %d, want 400", code)
	}

	private := strings.Replace(loopback, "127.0.0.1", "10.0.0.5", 1)
	if err := validateDestinationOutbound(context.Background(), "email", map[string]any{"smtp_host": "10.0.0.5"}); err != nil {
		t.Errorf("private mail server refused by default: %v", err)
	}
	netguard.Configure(false, false)
	defer netguard.Configure(false, true)
	relay := func(port string) (int, map[string]any) {
		return call(h.CreateDestination, "", `{"channel_type":"email","display_name":"Relay","config":{"smtp_host":"127.0.0.1"`+port+`,"from":"a@example.com","to":"b@example.com"}}`)
	}
	for _, port := range []string{"", `,"smtp_port":25`, `,"smtp_port":2525`} {
		if code, out := relay(port); code != http.StatusCreated {
			t.Errorf("saving a relay on the server itself%s: %d %v", port, code, out)
		}
	}
	if code, out := relay(`,"smtp_port":5432`); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "25, 465, 587 or 2525") {
		t.Errorf("saving a relay on another port: %d %v", code, out)
	}
	if _, out := call(h.TestSMTP, mail, strings.Replace(loopback, `"smtp_port":25`, `"smtp_port":5432`, 1)); out["ok"] != false || !strings.Contains(out["message"].(string), "25, 465, 587 or 2525") {
		t.Errorf("testing a relay on another port: %v", out)
	}
	if code, _ := call(h.CreateDestination, "", `{"channel_type":"webhook","display_name":"Hook","config":{"url":"http://127.0.0.1:25/"}}`); code != http.StatusBadRequest {
		t.Errorf("saving a loopback webhook: %d, want 400", code)
	}

	netguard.SetBlockPrivate(true)
	defer netguard.SetBlockPrivate(false)
	if code, _ := call(h.CreateDestination, "", `{"channel_type":"email","display_name":"Mail","config":`+private+`}`); code != http.StatusBadRequest {
		t.Errorf("saving a private mail server with private addresses blocked: %d, want 400", code)
	}
	if _, out := call(h.TestSMTP, mail, private); out["ok"] != false || !strings.Contains(out["message"].(string), "does not connect to this address") {
		t.Errorf("override to a private address: %v", out)
	}
}
