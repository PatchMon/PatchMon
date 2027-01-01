package mcpserver

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func (f *fixture) callRaw(token, tool, args string) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tool+`","arguments":`+args+`}}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-11-25")
	out := httptest.NewRecorder()
	f.s.MCP(out, req)
	return out
}

func TestWholeNumbersInAnyNotation(t *testing.T) {
	f := newFixture(t)
	token := f.token(f.authorizeQuery())
	for args, limit := range map[string]float64{`{"limit":3}`: 3, `{"limit":3.0,"offset":0.0}`: 3, `{"limit":1e1}`: 10} {
		if d := patchData(t, f.callRaw(token, "list_hosts", args)); d["limit"] != limit {
			t.Errorf("%s: limit = %v", args, d["limit"])
		}
	}
	if got := toolError(t, f.callRaw(token, "list_hosts", `{"limit":3.5}`)); !strings.Contains(got, "limit") {
		t.Errorf("a fraction: %q", got)
	}
}
