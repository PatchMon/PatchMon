package mcpserver

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

type metadataHost struct {
	srv      *httptest.Server
	mu       sync.Mutex
	docs     map[string]string
	headers  map[string]http.Header
	statuses map[string]int
	hits     atomic.Int64
	block    chan struct{}
}

func newMetadataHost(t *testing.T) *metadataHost {
	h := &metadataHost{docs: map[string]string{}, headers: map[string]http.Header{}, statuses: map[string]int{}}
	h.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.hits.Add(1)
		h.mu.Lock()
		doc, header, status, block := h.docs[r.URL.Path], h.headers[r.URL.Path], h.statuses[r.URL.Path], h.block
		h.mu.Unlock()
		if block != nil {
			<-block
		}
		for k, v := range header {
			w.Header()[k] = v
		}
		if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", "application/json")
		}
		if status == 0 {
			status = 200
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(doc))
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *metadataHost) dialer(allowAll bool) *cimdDialer {
	_, port, _ := net.SplitHostPort(h.srv.Listener.Addr().String())
	d := &cimdDialer{lookup: func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}, port: port}
	if allowAll {
		d.allow = func(netip.Addr) bool { return true }
	}
	pool := h.srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	d.roots = pool
	return d
}

func (h *metadataHost) set(path, doc string, header http.Header, status int) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.docs[path], h.headers[path], h.statuses[path] = doc, header, status
	return "https://example.com" + path
}

func metadataDoc(id string, redirects ...string) string {
	if len(redirects) == 0 {
		redirects = []string{"http://localhost/callback", "http://127.0.0.1/callback"}
	}
	b, _ := json.Marshal(map[string]any{"client_id": id, "client_name": "Metadata app", "client_uri": "https://example.com", "redirect_uris": redirects, "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}, "token_endpoint_auth_method": "none"})
	return string(b)
}

func TestMetadataURLPolicy(t *testing.T) {
	c := Config{CIMDTrustedPrefixes: []string{"https://claude.ai/oauth/"}}
	for raw, want := range map[string]bool{
		"https://claude.ai/oauth/claude-code-client-metadata": true,
		"https://claude.ai/oauth/mcp-oauth-client-metadata":   true,
		"https://claude.ai/api/organizations/x/metadata":      false,
		"https://claude.ai/oauthx/metadata":                   false,
		"http://claude.ai/oauth/metadata":                     false,
		"https://user@claude.ai/oauth/metadata":               false,
		"https://claude.ai:443/oauth/metadata":                false,
		"https://claude.ai/oauth/metadata?x=1":                false,
		"https://claude.ai/oauth/metadata#frag":               false,
		"https://claude.ai/":                                  false,
		"https://claude.ai":                                   false,
		"https://claude.ai/oauth/../metadata":                 false,
		"https://claude.ai/oauth/./metadata":                  false,
		"https://claude.ai/oauth/%2e%2e/metadata":             false,
		"https://CLAUDE.ai/oauth/metadata":                    false,
		"https://evil.claude.ai/oauth/metadata":               false,
		"https://claude.ai.evil.example/oauth/metadata":       false,
		"https://169.254.169.254/latest/meta-data":            false,
		"https://claude.ai/" + strings.Repeat("a", 300):       false,
	} {
		if got := c.trustsMetadataURL(raw); got != want {
			t.Errorf("%s: trusted=%v, want %v", raw, got, want)
		}
	}
	if (Config{}).trustsMetadataURL("https://claude.ai/oauth/claude-code-client-metadata") {
		t.Fatal("empty trust list must disable metadata documents")
	}
	if _, err := ParseConfig("https://patchmon.example", strings.Repeat("s", 32), "", ""); err != nil {
		t.Fatal(err)
	}
	c, err := ParseConfig("https://patchmon.example", strings.Repeat("s", 32), "", " https://claude.ai/oauth/, https://example.com/clients/ ")
	if err != nil || strings.Join(c.CIMDTrustedPrefixes, ",") != "https://claude.ai/oauth/,https://example.com/clients/" {
		t.Fatalf("trusted prefixes %v %v", c.CIMDTrustedPrefixes, err)
	}
	for _, bad := range []string{"claude.ai", "https://claude.ai", "http://claude.ai/oauth/", "https://CLAUDE.ai/oauth/", "https://claude.ai:443/oauth/", "https://user@claude.ai/oauth/", "https://claude.ai/oauth/?x=1/", "https://claude.ai/a/../oauth/", "https://claude.ai/%2e/", "https://127.0.0.1/oauth/", "https://*.claude.ai/oauth/"} {
		if _, err := ParseConfig("https://patchmon.example", strings.Repeat("s", 32), "", bad); err == nil {
			t.Errorf("accepted trusted prefix %q", bad)
		}
	}
	if _, err := ParseConfig("https://patchmon.example", strings.Repeat("s", 32), `[{"client_id":"https://claude.ai/x","client_name":"x","redirect_uris":["https://claude.ai/cb"]}]`, ""); err == nil {
		t.Fatal("accepted a registered client whose ID is an HTTPS URL")
	}
}

func TestParseClientMetadata(t *testing.T) {
	id := "https://claude.ai/oauth/claude-code-client-metadata"
	base := func() map[string]any {
		return map[string]any{"client_id": id, "client_name": "Claude Code", "redirect_uris": []string{"http://localhost/callback", "http://127.0.0.1/callback"}, "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}, "token_endpoint_auth_method": "none"}
	}
	encode := func(m map[string]any) []byte { b, _ := json.Marshal(m); return b }
	c, err := parseClientMetadata(id, encode(base()))
	if err != nil || c.Name != "Claude Code" || len(c.RedirectURIs) != 2 {
		t.Fatalf("valid document refused: %v %+v", err, c)
	}
	withJWT := base()
	withJWT["grant_types"] = []string{"authorization_code", "refresh_token", "urn:ietf:params:oauth:grant-type:jwt-bearer"}
	if _, err := parseClientMetadata(id, encode(withJWT)); err != nil {
		t.Fatalf("extra grant type refused: %v", err)
	}
	for name, mutate := range map[string]func(map[string]any){
		"client_id differs":    func(m map[string]any) { m["client_id"] = id + "/other" },
		"client_id normalised": func(m map[string]any) { m["client_id"] = "https://CLAUDE.ai/oauth/claude-code-client-metadata" },
		"client secret":        func(m map[string]any) { m["client_secret"] = "s" },
		"secret expiry":        func(m map[string]any) { m["client_secret_expires_at"] = 0 },
		"secret auth method":   func(m map[string]any) { m["token_endpoint_auth_method"] = "client_secret_basic" },
		"jwt auth method":      func(m map[string]any) { m["token_endpoint_auth_method"] = "private_key_jwt" },
		"secret methods list": func(m map[string]any) {
			m["token_endpoint_auth_methods_supported"] = []string{"none", "client_secret_post"}
		},
		"no name":             func(m map[string]any) { delete(m, "client_name") },
		"blank name":          func(m map[string]any) { m["client_name"] = "   " },
		"long name":           func(m map[string]any) { m["client_name"] = strings.Repeat("n", 101) },
		"control in name":     func(m map[string]any) { m["client_name"] = "Claude\u202eedoC" },
		"no redirects":        func(m map[string]any) { delete(m, "redirect_uris") },
		"http redirect":       func(m map[string]any) { m["redirect_uris"] = []string{"http://evil.example/callback"} },
		"redirect with query": func(m map[string]any) { m["redirect_uris"] = []string{"https://claude.ai/cb?x=1"} },
		"duplicate redirects": func(m map[string]any) { m["redirect_uris"] = []string{"https://claude.ai/cb", "https://claude.ai/cb"} },
		"too many redirects": func(m map[string]any) {
			m["redirect_uris"] = strings.Split(strings.Repeat("https://claude.ai/cb,", 11), ",")[:11]
		},
		"no code grant":         func(m map[string]any) { m["grant_types"] = []string{"client_credentials"} },
		"no code response type": func(m map[string]any) { m["response_types"] = []string{"token"} },
	} {
		m := base()
		mutate(m)
		if _, err := parseClientMetadata(id, encode(m)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for _, body := range []string{"[]", "null", `{"client_id":` + `"` + id + `"} {}`, "not json"} {
		if _, err := parseClientMetadata(id, []byte(body)); err == nil {
			t.Errorf("accepted body %q", body)
		}
	}
}

func TestMetadataCacheTTL(t *testing.T) {
	for header, want := range map[string]time.Duration{
		"":                           cimdMinTTL,
		"max-age=60":                 cimdMinTTL,
		"public, max-age=3600":       time.Hour,
		"max-age=999999999":          cimdMaxTTL,
		"max-age=3600, no-store":     cimdMinTTL,
		"no-cache":                   cimdMinTTL,
		"max-age=abc":                cimdMinTTL,
		"max-age=86400, s-maxage=10": cimdMaxTTL,
	} {
		if got := cacheTTL(header); got != want {
			t.Errorf("%q: %v, want %v", header, got, want)
		}
	}
}

func TestMetadataFetchPolicy(t *testing.T) {
	f := newFixture(t)
	h := newMetadataHost(t)
	f.s.cimd = h.dialer(true)
	ctx := context.Background()
	good := h.set("/good", "", nil, 0)
	h.set("/good", metadataDoc(good), http.Header{"Cache-Control": {"max-age=7200"}}, 0)
	c, ttl, err := f.s.fetchClientMetadata(ctx, good)
	if err != nil || c.Name != "Metadata app" || ttl != 2*time.Hour {
		t.Fatalf("fetch: %v %+v %v", err, c, ttl)
	}
	for name, tc := range map[string]struct {
		setup func() string
		kind  cimdKind
	}{
		"redirect": {func() string {
			return h.set("/redirect", "", http.Header{"Location": {good}}, http.StatusFound)
		}, cimdTransient},
		"oversize": {func() string {
			id := "https://example.com/oversize"
			return h.set("/oversize", metadataDoc(id)[:10]+strings.Repeat(" ", cimdMaxBytes)+metadataDoc(id)[10:], nil, 0)
		}, cimdTransient},
		"content type": {func() string {
			id := "https://example.com/html"
			return h.set("/html", metadataDoc(id), http.Header{"Content-Type": {"text/html"}}, 0)
		}, cimdTransient},
		"not json":     {func() string { return h.set("/notjson", "<html>challenge</html>", nil, 0) }, cimdTransient},
		"unauthorised": {func() string { return h.set("/401", "", nil, http.StatusUnauthorized) }, cimdTransient},
		"forbidden": {func() string {
			return h.set("/403", "<html>blocked</html>", http.Header{"Content-Type": {"text/html"}}, http.StatusForbidden)
		}, cimdTransient},
		"timeout":         {func() string { return h.set("/408", "", nil, http.StatusRequestTimeout) }, cimdTransient},
		"rate limited":    {func() string { return h.set("/429", "", nil, http.StatusTooManyRequests) }, cimdTransient},
		"unavailable":     {func() string { return h.set("/503", "", nil, http.StatusServiceUnavailable) }, cimdTransient},
		"not found":       {func() string { return h.set("/missing", "{}", nil, http.StatusNotFound) }, cimdGone},
		"gone":            {func() string { return h.set("/gone", "{}", nil, http.StatusGone) }, cimdGone},
		"wrong client_id": {func() string { return h.set("/mismatch", metadataDoc("https://example.com/other"), nil, 0) }, cimdTransient},
		"error body":      {func() string { return h.set("/error", `{"error":"temporarily unavailable"}`, nil, 0) }, cimdTransient},
		"custom scheme": {func() string {
			id := "https://example.com/scheme"
			return h.set("/scheme", metadataDoc(id, "claude://callback"), nil, 0)
		}, cimdRejected},
		"auth method": {func() string {
			id := "https://example.com/basic"
			return h.set("/basic", strings.Replace(metadataDoc(id), `"none"`, `"client_secret_basic"`, 1), nil, 0)
		}, cimdInvalid},
		"client secret": {func() string {
			id := "https://example.com/secret"
			return h.set("/secret", strings.Replace(metadataDoc(id), `"client_name"`, `"client_secret":"x","client_name"`, 1), nil, 0)
		}, cimdInvalid},
	} {
		_, _, err := f.s.fetchClientMetadata(ctx, tc.setup())
		if err == nil || cimdErrorKind(err) != tc.kind {
			t.Errorf("%s: err=%v kind=%v, want %v", name, err, cimdErrorKind(err), tc.kind)
		}
	}
	before := h.hits.Load()
	for _, addr := range []string{"127.0.0.1", "10.0.0.5", "169.254.169.254", "::1", "fd00:ec2::254", "100.64.1.1", "::ffff:192.168.1.1"} {
		f.s.cimd = h.dialer(false)
		f.s.cimd.lookup = func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr(addr)}, nil
		}
		if _, _, err := f.s.fetchClientMetadata(ctx, good); err == nil || !isTransient(err) {
			t.Errorf("%s: fetched from a non-public address or revocable: %v", addr, err)
		}
	}
	f.s.cimd = h.dialer(false)
	f.s.cimd.lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.215.14"), netip.MustParseAddr("127.0.0.1")}, nil
	}
	if _, _, err := f.s.fetchClientMetadata(ctx, good); err == nil {
		t.Error("fetched when one resolved address is private")
	}
	if h.hits.Load() != before {
		t.Fatal("a blocked address reached the metadata server")
	}
	if _, _, err := f.s.fetchClientMetadata(ctx, "https://example.com/"); err == nil {
		t.Fatal("fetched an invalid metadata URL")
	}
}

func (f *fixture) metadataQuery(id, redirect string) url.Values {
	q := f.authorizeQuery()
	q.Set("client_id", id)
	q.Set("redirect_uri", redirect)
	return q
}

func TestMetadataClientAuthorizationFlow(t *testing.T) {
	f := newFixture(t)
	h := newMetadataHost(t)
	f.s.cimd = h.dialer(true)
	path := "/" + uuid.NewString() + "/client"
	id := h.set(path, "", nil, 0)
	h.set(path, metadataDoc(id), http.Header{"Cache-Control": {"max-age=3600"}}, 0)
	q := f.metadataQuery(id, "http://localhost:43123/callback")
	out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil)
	body := out.Body.String()
	if out.Code != 200 || !strings.Contains(body, "Metadata app") || !strings.Contains(body, "<code>"+id+"</code>") || strings.Contains(body, "published by") || !strings.Contains(body, "Warning:") || !strings.Contains(body, "localhost:3000") {
		t.Fatalf("consent: %d %s", out.Code, body)
	}
	var source string
	var expires time.Time
	if err := f.db.RawQueryRow(context.Background(), `SELECT source, metadata_expires_at FROM mcp_oauth_clients WHERE id=$1`, id).Scan(&source, &expires); err != nil {
		t.Fatal(err)
	}
	if source != "metadata_document" || time.Until(expires) < 59*time.Minute || time.Until(expires) > 61*time.Minute {
		t.Fatalf("cache row: %s %v", source, expires)
	}
	code := f.code(q)
	form := url.Values{"client_id": {id}, "redirect_uri": {q.Get("redirect_uri")}, "grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {strings.Repeat("v", 43)}, "resource": {f.s.config.Issuer + Endpoint}}
	req := httptest.NewRequest("POST", "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	f.s.Token(rec, req)
	var tok tokenPair
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &tok) != nil {
		t.Fatalf("token: %d %s", rec.Code, rec.Body.String())
	}
	if out := f.call(tok.Access, "list_hosts"); out.Code != 200 {
		t.Fatalf("metadata client token: %d", out.Code)
	}
	hits := h.hits.Load()
	f.browser("GET", "/oauth/authorize?"+q.Encode(), nil)
	if h.hits.Load() != hits {
		t.Fatal("cached metadata refetched before expiry")
	}

	if _, err := f.db.Exec(context.Background(), `UPDATE mcp_oauth_clients SET enabled=false, metadata_expires_at=now()-interval '1 minute' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil); out.Code != 400 {
		t.Fatalf("disabled metadata client accepted: %d", out.Code)
	}
	if out := f.call(tok.Access, "list_hosts"); out.Code != 401 {
		t.Fatalf("disabled metadata client token accepted: %d", out.Code)
	}
	var enabled bool
	if err := f.db.RawQueryRow(context.Background(), `SELECT enabled FROM mcp_oauth_clients WHERE id=$1`, id).Scan(&enabled); err != nil || enabled {
		t.Fatal("refetch re-enabled a disabled client")
	}
	if h.hits.Load() != hits {
		t.Fatal("a disabled client was refetched")
	}
}

func TestMetadataClientRefetchAndTransientFailure(t *testing.T) {
	f := newFixture(t)
	h := newMetadataHost(t)
	f.s.cimd = h.dialer(true)
	path := "/" + uuid.NewString() + "/client"
	id := h.set(path, "", nil, 0)
	h.set(path, metadataDoc(id), nil, 0)
	q := f.metadataQuery(id, "http://127.0.0.1:43123/callback")
	if out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil); out.Code != 200 {
		t.Fatalf("consent %d", out.Code)
	}
	expire := func() {
		if _, err := f.db.Exec(context.Background(), `UPDATE mcp_oauth_clients SET metadata_expires_at=now()-interval '1 minute' WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
		f.s.cimdCache.forget()
	}
	expire()
	h.set(path, "", nil, http.StatusServiceUnavailable)
	if out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil); out.Code != 200 {
		t.Fatalf("transient failure discarded the cached client: %d", out.Code)
	}
	f.s.cimdCache.forget()
	h.set(path, metadataDoc(id, "https://example.com/new-callback"), nil, 0)
	if out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil); out.Code != 400 {
		t.Fatalf("refetched metadata not applied: %d", out.Code)
	}
	expire()
	f.s.cimdCache.forget()
	h.set(path, metadataDoc("https://example.com/someone-else"), nil, 0)
	q.Set("redirect_uri", "https://example.com/new-callback")
	if out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil); out.Code != 200 {
		t.Fatalf("a response for another client_id discarded the cached document: %d", out.Code)
	}
}

func TestMetadataClientConcurrentFirstUse(t *testing.T) {
	f := newFixture(t)
	h := newMetadataHost(t)
	f.s.cimd = h.dialer(true)
	path := "/" + uuid.NewString() + "/client"
	id := h.set(path, "", nil, 0)
	h.set(path, metadataDoc(id), nil, 0)
	q := f.metadataQuery(id, "http://127.0.0.1:43123/callback")
	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		wg.Add(1)
		go func() { defer wg.Done(); codes[i] = f.browser("GET", "/oauth/authorize?"+q.Encode(), nil).Code }()
	}
	wg.Wait()
	for _, c := range codes {
		if c != 200 {
			t.Fatalf("concurrent first use: %v", codes)
		}
	}
}

func TestMetadataClientTrustPolicy(t *testing.T) {
	f := newFixture(t)
	h := newMetadataHost(t)
	f.s.cimd = h.dialer(true)
	path := "/" + uuid.NewString() + "/client"
	id := h.set(path, "", nil, 0)
	h.set(path, metadataDoc(id), nil, 0)
	f.s.config.CIMDTrustedPrefixes = []string{"https://claude.ai/oauth/"}
	q := f.metadataQuery(id, "http://127.0.0.1:43123/callback")
	if out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil); out.Code != 400 || h.hits.Load() != 0 {
		t.Fatalf("untrusted metadata host: %d hits=%d", out.Code, h.hits.Load())
	}
	f.s.config.CIMDTrustedPrefixes = nil
	if out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil); out.Code != 400 || h.hits.Load() != 0 {
		t.Fatalf("metadata documents not disabled: %d", out.Code)
	}
	rec := httptest.NewRecorder()
	f.s.Metadata(rec, httptest.NewRequest("GET", "/.well-known/oauth-authorization-server", nil))
	if !strings.Contains(rec.Body.String(), `"client_id_metadata_document_supported":false`) {
		t.Fatal(rec.Body.String())
	}
	f.s.config.CIMDTrustedPrefixes = []string{"https://example.com/"}
	registered := "https://example.com/" + uuid.NewString()
	if _, err := f.db.Exec(context.Background(), `INSERT INTO mcp_oauth_clients (id, name, redirect_uris) VALUES ($1, 'Registered app', '["http://127.0.0.1/callback"]')`, registered); err != nil {
		t.Fatal(err)
	}
	out := f.browser("GET", "/oauth/authorize?"+f.metadataQuery(registered, "http://127.0.0.1:43123/callback").Encode(), nil)
	if out.Code != 200 || !strings.Contains(out.Body.String(), "Registered app") || h.hits.Load() != 0 {
		t.Fatalf("registered HTTPS client ID: %d hits=%d", out.Code, h.hits.Load())
	}
	var source string
	if err := f.db.RawQueryRow(context.Background(), `SELECT source FROM mcp_oauth_clients WHERE id=$1`, registered).Scan(&source); err != nil || source != "database" {
		t.Fatalf("registered client overwritten: %s %v", source, err)
	}
}

func TestUnauthenticatedEndpointsNeverFetchMetadata(t *testing.T) {
	f := newFixture(t)
	h := newMetadataHost(t)
	f.s.cimd = h.dialer(true)
	path := "/" + uuid.NewString() + "/client"
	id := h.set(path, "", nil, 0)
	h.set(path, metadataDoc(id), nil, 0)
	for _, form := range []url.Values{
		{"client_id": {id}, "grant_type": {"refresh_token"}, "refresh_token": {"ory_rt_x.y"}},
		{"client_id": {id}, "grant_type": {"authorization_code"}, "code": {"ory_ac_x.y"}, "code_verifier": {strings.Repeat("v", 43)}, "redirect_uri": {"http://127.0.0.1/callback"}, "resource": {f.s.config.Issuer + Endpoint}},
	} {
		req := httptest.NewRequest("POST", "/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		f.s.Token(rec, req)
		if rec.Code == 200 {
			t.Fatal("unknown metadata client redeemed a token")
		}
	}
	req := httptest.NewRequest("POST", "/oauth/revoke", strings.NewReader(url.Values{"client_id": {id}, "token": {"ory_at_x.y"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	f.s.Revoke(httptest.NewRecorder(), req)
	if h.hits.Load() != 0 {
		t.Fatalf("unauthenticated endpoint fetched client metadata %d times", h.hits.Load())
	}
}
