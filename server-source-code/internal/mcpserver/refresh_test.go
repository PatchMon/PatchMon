package mcpserver

import (
	"context"
	"encoding/json"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type tokenPair struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
}

func (f *fixture) pair() tokenPair {
	q := f.authorizeQuery()
	q.Set("scope", HostsRead+" "+PackagesRead+" "+OfflineAccess)
	out := f.exchange(f.code(q), strings.Repeat("v", 43))
	var p tokenPair
	if out.Code != 200 {
		f.t.Fatalf("exchange: %d %s", out.Code, out.Body.String())
	}
	if err := json.Unmarshal(out.Body.Bytes(), &p); err != nil {
		f.t.Fatal(err)
	}
	if p.Refresh == "" {
		f.t.Fatal("no refresh token")
	}
	return p
}
func (f *fixture) refresh(token string, mutate func(url.Values)) *httptest.ResponseRecorder {
	v := url.Values{"client_id": {"test"}, "grant_type": {"refresh_token"}, "refresh_token": {token}, "resource": {f.s.config.Issuer + Endpoint}}
	if mutate != nil {
		mutate(v)
	}
	r := httptest.NewRequest("POST", "/oauth/token", strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	out := httptest.NewRecorder()
	f.s.Token(out, r)
	return out
}
func TestRefreshRotationAndReuse(t *testing.T) {
	f := newFixture(t)
	p := f.pair()
	out := f.refresh(p.Refresh, nil)
	if out.Code != 200 {
		t.Fatalf("refresh: %d %s", out.Code, out.Body.String())
	}
	var next tokenPair
	if err := json.Unmarshal(out.Body.Bytes(), &next); err != nil {
		t.Fatal(err)
	}
	if next.Refresh == "" || next.Refresh == p.Refresh {
		t.Fatal("refresh not rotated")
	}
	if out = f.callWithArgs(next.Access, "list_hosts", map[string]any{}); out.Code != 200 {
		t.Fatal(out.Body.String())
	}
	if out = f.refresh(p.Refresh, nil); out.Code == 200 {
		t.Fatal("replay accepted")
	}
	if out = f.callWithArgs(next.Access, "list_hosts", map[string]any{}); out.Code != 401 {
		t.Fatal("replay did not revoke access")
	}
	if out = f.refresh(next.Refresh, nil); out.Code == 200 {
		t.Fatal("replay did not revoke family")
	}
}
func TestRefreshBoundaries(t *testing.T) {
	for _, name := range []string{"resource", "scope", "disabled", "role", "expired", "revoked"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			p := f.pair()
			var mutate func(url.Values)
			switch name {
			case "resource":
				mutate = func(v url.Values) { v.Set("resource", "https://other.example/mcp") }
			case "scope":
				mutate = func(v url.Values) { v.Set("scope", "admin") }
			case "disabled":
				_, err := f.db.Exec(context.Background(), `UPDATE users SET is_active=false WHERE id=$1`, f.user)
				if err != nil {
					t.Fatal(err)
				}
			case "role":
				_, err := f.db.Exec(context.Background(), `UPDATE users SET role='nonexistent-role' WHERE id=$1`, f.user)
				if err != nil {
					t.Fatal(err)
				}
			case "expired":
				_, err := f.db.Exec(context.Background(), `UPDATE mcp_oauth_grants SET expires_at=now()-interval '1 second' WHERE user_id=$1`, f.user)
				if err != nil {
					t.Fatal(err)
				}
			case "revoked":
				_, err := f.db.Exec(context.Background(), `UPDATE mcp_oauth_grants SET revoked_at=now() WHERE user_id=$1`, f.user)
				if err != nil {
					t.Fatal(err)
				}
			}
			if out := f.refresh(p.Refresh, mutate); out.Code == 200 {
				t.Fatal("invalid refresh accepted")
			}
		})
	}
}
func TestConcurrentRefreshRevokesConnection(t *testing.T) {
	f := newFixture(t)
	p := f.pair()
	results := make(chan int, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- f.refresh(p.Refresh, nil).Code }()
	}
	wg.Wait()
	close(results)
	successes := 0
	for status := range results {
		if status == 200 {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("successful refreshes: %d", successes)
	}
	if out := f.callWithArgs(p.Access, "list_hosts", map[string]any{}); out.Code != 401 {
		t.Fatal("concurrent reuse did not revoke connection")
	}
}

func TestRefreshLifetimeAndStorage(t *testing.T) {
	f := newFixture(t)
	p := f.pair()
	ctx := context.Background()
	var before time.Time
	if err := f.db.RawQueryRow(ctx, `SELECT expires_at FROM mcp_oauth_grants WHERE user_id=$1`, f.user).Scan(&before); err != nil {
		t.Fatal(err)
	}
	out := f.refresh(p.Refresh, nil)
	if out.Code != 200 {
		t.Fatal(out.Body.String())
	}
	var after time.Time
	var raw string
	if err := f.db.RawQueryRow(ctx, `SELECT expires_at FROM mcp_oauth_grants WHERE user_id=$1`, f.user).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if !before.Equal(after) {
		t.Fatal("refresh extended absolute grant lifetime")
	}
	if err := f.db.RawQueryRow(ctx, `SELECT string_agg(s.request::text,'') FROM mcp_oauth_sessions s JOIN mcp_oauth_grants g ON g.id=s.grant_id WHERE g.user_id=$1`, f.user).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var next tokenPair
	if err := json.Unmarshal(out.Body.Bytes(), &next); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{p.Access, p.Refresh, next.Access, next.Refresh} {
		if strings.Contains(raw, secret) {
			t.Fatal("raw credential persisted")
		}
	}
	f.s.config.Clients = append(f.s.config.Clients, Client{ID: "other", Name: "Other", RedirectURIs: []string{"http://127.0.0.1:8089/callback"}})
	if out := f.refresh(p.Refresh, func(v url.Values) { v.Set("client_id", "other") }); out.Code == 200 {
		t.Fatal("wrong client accepted")
	}
	if out := f.refresh(next.Refresh, nil); out.Code != 200 {
		t.Fatal("wrong client revoked unrelated grant")
	}
}

// Exercise actual OAuth client renewal plus the official MCP client over HTTP.
// The standard OAuth transport omits resource on refresh; the stored audience
// must remain bound to the original tenant rather than requiring a client shim.
func TestOAuthClientAutomaticRefreshAndMCP(t *testing.T) {
	f := newFixture(t)
	pair := f.pair()
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/token", f.s.Token)
	mux.HandleFunc("/mcp", f.s.MCP)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	cfg := oauth2.Config{ClientID: "test", Endpoint: oauth2.Endpoint{TokenURL: srv.URL + "/oauth/token", AuthStyle: oauth2.AuthStyleInParams}}
	ctx := context.Background()
	source := cfg.TokenSource(ctx, &oauth2.Token{AccessToken: pair.Access, RefreshToken: pair.Refresh, TokenType: "Bearer", Expiry: time.Now().Add(-time.Minute)})
	client := mcp.NewClient(&mcp.Implementation{Name: "renewal-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: oauth2.NewClient(ctx, source)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 7 {
		t.Fatalf("tools: %d", len(tools.Tools))
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_hosts", Arguments: map[string]any{}})
	if err != nil || result.IsError {
		t.Fatalf("call: %v", err)
	}
	refreshed, err := source.Token()
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.RefreshToken == pair.Refresh {
		t.Fatal("client did not renew")
	}
	if _, err := f.db.Exec(ctx, `UPDATE mcp_oauth_grants SET revoked_at=now() WHERE user_id=$1`, f.user); err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.TokenSource(ctx, &oauth2.Token{RefreshToken: refreshed.RefreshToken}).Token(); err == nil {
		t.Fatal("client renewed revoked connection")
	}
}

func TestRefreshScopeOrderIsNotSignificant(t *testing.T) {
	f := newFixture(t)
	pair := f.pair()
	out := f.refresh(pair.Refresh, func(v url.Values) { v.Set("scope", OfflineAccess+" "+PackagesRead+" "+HostsRead) })
	if out.Code != 200 {
		t.Fatalf("Equivalent scope set rejected: %d", out.Code)
	}
}

func TestForeignBasicClientCannotRevokeRefreshFamily(t *testing.T) {
	f := newFixture(t)
	pair := f.pair()
	out := f.refresh(pair.Refresh, nil)
	if out.Code != 200 {
		t.Fatal(out.Body.String())
	}
	var next tokenPair
	if err := json.Unmarshal(out.Body.Bytes(), &next); err != nil {
		t.Fatal(err)
	}
	f.s.config.Clients = append(f.s.config.Clients, Client{ID: "other", Name: "Other", RedirectURIs: []string{"http://127.0.0.1:8089/callback"}})
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {pair.Refresh}, "resource": {f.s.config.Issuer + Endpoint}}
	req := httptest.NewRequest("POST", "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth("other", "")
	out = httptest.NewRecorder()
	f.s.Token(out, req)
	if out.Code == 200 {
		t.Fatal("foreign client accepted")
	}
	if out = f.refresh(next.Refresh, nil); out.Code != 200 {
		t.Fatal("foreign basic client revoked unrelated connection")
	}
}
