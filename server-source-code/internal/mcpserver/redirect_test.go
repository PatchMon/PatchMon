package mcpserver

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestRedirectMatching(t *testing.T) {
	for _, tc := range []struct {
		registered, requested string
		want                  bool
	}{
		{"http://127.0.0.1:8089/callback", "http://127.0.0.1:49152/callback", true},
		{"http://[::1]/callback", "http://[::1]:49152/callback", true},
		{"https://app.example/callback", "https://app.example/callback", true},
		{"https://127.0.0.1:8089/callback", "http://127.0.0.1:8089/callback", false},
		{"https://app.example/callback", "https://app.example:49152/callback", false},
		{"http://localhost:8089/callback", "http://localhost:49152/callback", true},
		{"http://localhost/callback", "http://localhost:3118/callback", true},
		{"http://127.0.0.1/callback", "http://127.0.0.1:3118/callback", true},
		{"http://localhost/callback", "http://localhost:3118/other", false},
		{"http://localhost/callback", "http://localhost:3118/callback?x=1", false},
		{"http://localhost:8089/callback", "http://127.0.0.1:8089/callback", false},
		{"http://localhost:8089/callback", "https://localhost:8089/callback", false},
		{"https://localhost:8089/callback", "http://localhost:8089/callback", false},
		{"http://localhost:8089/callback", "http://LOCALHOST:49152/callback", false},
		{"http://127.0.0.1:8089/callback", "http://127.0.0.1:49152/other", false},
		{"http://127.0.0.1:8089/callback", "http://localhost:49152/callback", false},
		{"http://127.0.0.1:8089/callback", "http://[::1]:49152/callback", false},
		{"http://127.0.0.1:8089/callback", "http://127.0.0.1.evil.example:49152/callback", false},
		{"http://127.0.0.1:8089/callback", "http://user@127.0.0.1:49152/callback", false},
		{"http://127.0.0.1:8089/callback", "http://127.0.0.1:49152/callback?next=evil", false},
		{"http://127.0.0.1:8089/callback", "http://127.0.0.1:49152/callback#fragment", false},
		{"http://127.0.0.1:8089/callback", "http://127.0.0.1:49152/callback#", false},
		{"http://127.0.0.1:8089/callback", "http://127.0.0.1:49152/callback?", false},
		{"http://127.0.0.1:8089/callback", "http://127.0.0.1:49152/%63allback", false},
		{"http://127.0.0.1:8089/callback", "http://127.0.0.1:99999/callback", false},
		{"http://127.0.0.1:8089/callback", "http://127.0.0.1:/callback", false},
	} {
		t.Run(tc.registered+" to "+tc.requested, func(t *testing.T) {
			if got := redirectMatches(tc.registered, tc.requested); got != tc.want {
				t.Fatalf("match=%v, want %v", got, tc.want)
			}
		})
	}
}

func TestLoopbackPortAuthorizationFlow(t *testing.T) {
	f := newFixture(t)
	q := f.authorizeQuery()
	q.Set("redirect_uri", "http://127.0.0.1:49152/callback")
	code := f.code(q)
	// Token redemption must use the callback actually approved in this flow,
	// rather than the registered callback's port or another valid loopback port.
	if out := f.exchange(code, strings.Repeat("v", 43)); out.Code == 200 {
		t.Fatal("changed callback accepted at token exchange")
	}
	form := url.Values{"client_id": {"test"}, "redirect_uri": {q.Get("redirect_uri")}, "grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {strings.Repeat("v", 43)}, "resource": {f.s.config.Issuer + Endpoint}}
	req := httptest.NewRequest("POST", "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	out := httptest.NewRecorder()
	f.s.Token(out, req)
	if out.Code != 200 {
		t.Fatalf("dynamic loopback exchange failed: %d %s", out.Code, out.Body.String())
	}
}
