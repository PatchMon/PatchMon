package mcpserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/ory/fosite"
)

const jwtBearer = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"

func b64url(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func rsaJWK(primeBytes int) string {
	return `{"kty":"RSA","n":"` + b64url(bytes.Repeat([]byte{0xc3}, 16)) + `","e":"AQAB","d":"Aw","p":"` + b64url(bytes.Repeat([]byte{0xa5}, primeBytes)) + `","q":"BQ"}`
}

func assertionSamples() map[string]string {
	return map[string]string{
		"compact":  b64url([]byte(`{"alg":"RS256","jwk":`+rsaJWK(8900)+`}`)) + ".e30.AA",
		"jws json": `{"payload":"e30","protected":"` + b64url([]byte(`{"alg":"RS256"}`)) + `","signature":"AA","header":{"jwk":` + rsaJWK(11600) + `}}`,
	}
}

type nilDB struct{ calls atomic.Int64 }

func (n *nilDB) DB(context.Context) *database.DB {
	n.calls.Add(1)
	return nil
}

func newOfflineServer(t *testing.T) (*Server, *nilDB) {
	t.Helper()
	db := &nilDB{}
	s, err := New(Config{Issuer: "http://localhost:3000", Secret: []byte(strings.Repeat("s", 32)), Clients: []Client{{ID: "test", Name: "Test app", RedirectURIs: []string{"http://127.0.0.1:8089/callback"}}}, CIMDTrustedPrefixes: []string{"https://example.com/"}}, db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return s, db
}

func assertionForm(s *Server, path, assertion string) url.Values {
	form := url.Values{"client_id": {"test"}, "client_assertion_type": {jwtBearer}, "client_assertion": {assertion}}
	if path == "/oauth/revoke" {
		form.Set("token", "ory_at_x.y")
		return form
	}
	form.Set("grant_type", "authorization_code")
	form.Set("code", "ory_ac_x.y")
	form.Set("code_verifier", strings.Repeat("v", 43))
	form.Set("redirect_uri", "http://127.0.0.1:8089/callback")
	form.Set("resource", s.config.Issuer+Endpoint)
	return form
}

func tokenHandler(s *Server, path string) http.HandlerFunc {
	if path == "/oauth/revoke" {
		return s.Revoke
	}
	return s.Token
}

func formRequest(path, contentType string, form url.Values) *http.Request {
	req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return req
}

func multipartRequest(t *testing.T, path string, form url.Values) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for key, values := range form {
		for _, v := range values {
			if err := mw.WriteField(key, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func refusedContentTypes(t *testing.T, path string, form url.Values) map[string]*http.Request {
	t.Helper()
	flat := map[string]string{}
	for k := range form {
		flat[k] = form.Get(k)
	}
	body, err := json.Marshal(flat)
	if err != nil {
		t.Fatal(err)
	}
	jsonReq := httptest.NewRequest("POST", path, bytes.NewReader(body))
	jsonReq.Header.Set("Content-Type", "application/json")
	return map[string]*http.Request{
		"multipart":       multipartRequest(t, path, form),
		"json":            jsonReq,
		"text":            formRequest(path, "text/plain", form),
		"no content type": formRequest(path, "", form),
		"malformed":       formRequest(path, "application/x-www-form-urlencoded; charset", form),
	}
}

func within(t *testing.T, limit time.Duration, run func()) {
	t.Helper()
	done := make(chan struct{})
	var panicked any
	go func() {
		defer close(done)
		defer func() { panicked = recover() }()
		run()
	}()
	select {
	case <-done:
		if panicked != nil {
			t.Fatalf("panicked: %v", panicked)
		}
	case <-time.After(limit):
		t.Fatalf("still running after %v", limit)
	}
}

type clientLookups struct {
	fosite.Storage
	n atomic.Int64
}

func (c *clientLookups) GetClient(ctx context.Context, id string) (fosite.Client, error) {
	c.n.Add(1)
	return c.Storage.GetClient(ctx, id)
}

func countingProvider(s *Server, req *http.Request) (*fosite.Fosite, *clientLookups) {
	fp := s.provider(s.storage(req)).(*fosite.Fosite)
	lookups := &clientLookups{Storage: fp.Store}
	fp.Store = lookups
	return fp, lookups
}

func TestRefuseClientAssertionsSkipsDefaultStrategy(t *testing.T) {
	var calls atomic.Int64
	strategy := refuseClientAssertions(func(context.Context, *http.Request, url.Values) (fosite.Client, error) {
		calls.Add(1)
		return &fosite.DefaultClient{ID: "test", Public: true}, nil
	})
	for name, tc := range map[string]struct {
		query string
		form  url.Values
	}{
		"assertion and type": {"", url.Values{"client_assertion_type": {jwtBearer}, "client_assertion": {"x"}}},
		"assertion only":     {"", url.Values{"client_assertion": {"x"}}},
		"empty assertion":    {"", url.Values{"client_assertion": {""}}},
		"other type":         {"", url.Values{"client_assertion_type": {"urn:example:other"}}},
		"in query":           {"?client_assertion_type=" + url.QueryEscape(jwtBearer) + "&client_assertion=x", url.Values{}},
	} {
		form := url.Values{"client_id": {"test"}}
		for k, v := range tc.form {
			form[k] = v
		}
		client, err := strategy(context.Background(), httptest.NewRequest("POST", "/oauth/token"+tc.query, nil), form)
		if client != nil || !errors.Is(err, fosite.ErrInvalidClient) {
			t.Fatalf("%s: client %v, error %v", name, client, err)
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("default strategy ran %d times for client assertions", n)
	}
	client, err := strategy(context.Background(), httptest.NewRequest("POST", "/oauth/token", nil), url.Values{"client_id": {"test"}})
	if err != nil || client == nil || calls.Load() != 1 {
		t.Fatalf("public client: %v %v, %d calls", client, err, calls.Load())
	}
}

func TestProviderRefusesClientAssertionsBeforeClientLookup(t *testing.T) {
	s, _ := newOfflineServer(t)
	for name, assertion := range assertionSamples() {
		for _, path := range []string{"/oauth/token", "/oauth/revoke"} {
			form := assertionForm(s, path, assertion)
			for encoding, req := range map[string]*http.Request{
				"form":      formRequest(path, "application/x-www-form-urlencoded", form),
				"multipart": multipartRequest(t, path, form),
			} {
				fp, lookups := countingProvider(s, req)
				var err error
				within(t, time.Second, func() {
					if path == "/oauth/token" {
						_, err = fp.NewAccessRequest(req.Context(), req, &fosite.DefaultSession{})
					} else {
						err = fp.NewRevocationRequest(req.Context(), req)
					}
				})
				if !errors.Is(err, fosite.ErrInvalidClient) || !strings.Contains(fosite.ErrorToRFC6749Error(err).HintField, "client assertions") {
					t.Fatalf("%s %s %s: %v", path, name, encoding, err)
				}
				if n := lookups.n.Load(); n != 0 {
					t.Fatalf("%s %s %s: %d client lookups", path, name, encoding, n)
				}
			}
		}
	}
	plain := url.Values{"client_id": {"test"}, "token": {"ory_at_x.y"}}
	req := formRequest("/oauth/revoke?client_assertion_type="+url.QueryEscape(jwtBearer)+"&client_assertion=x", "application/x-www-form-urlencoded", plain)
	fp, lookups := countingProvider(s, req)
	var err error
	within(t, time.Second, func() { err = fp.NewRevocationRequest(req.Context(), req) })
	if !errors.Is(err, fosite.ErrInvalidClient) || lookups.n.Load() != 0 {
		t.Fatalf("assertion in query: %v, %d client lookups", err, lookups.n.Load())
	}
	req = formRequest("/oauth/revoke", "application/x-www-form-urlencoded", plain)
	if err := req.ParseForm(); err != nil {
		t.Fatal(err)
	}
	fp, lookups = countingProvider(s, req)
	if client, err := fp.AuthenticateClient(req.Context(), req, req.PostForm); err != nil || client.GetID() != "test" || lookups.n.Load() != 1 {
		t.Fatalf("public client: %v, %d client lookups", err, lookups.n.Load())
	}
}

func TestTokenEndpointsRefuseClientAssertions(t *testing.T) {
	s, db := newOfflineServer(t)
	for name, assertion := range assertionSamples() {
		for _, path := range []string{"/oauth/token", "/oauth/revoke"} {
			form := assertionForm(s, path, assertion)
			if n := len(form.Encode()); n > 16384 {
				t.Fatalf("%s %s: %d-byte body does not fit the request cap", path, name, n)
			}
			for encoding, want := range map[string]string{"form": "invalid_client", "multipart": "invalid_request"} {
				req := formRequest(path, "application/x-www-form-urlencoded", form)
				if encoding == "multipart" {
					req = multipartRequest(t, path, form)
				}
				rec := httptest.NewRecorder()
				within(t, time.Second, func() { tokenHandler(s, path)(rec, req) })
				if rec.Code != 400 || decodeJSON(t, rec)["error"] != want {
					t.Fatalf("%s %s %s: %d %s", path, name, encoding, rec.Code, rec.Body.String())
				}
			}
		}
	}
	query := "?client_assertion_type=" + url.QueryEscape(jwtBearer) + "&client_assertion=" + assertionSamples()["compact"]
	for path, want := range map[string]string{"/oauth/revoke": "invalid_client", "/oauth/token": "invalid_request"} {
		plain := assertionForm(s, path, "")
		plain.Del("client_assertion_type")
		plain.Del("client_assertion")
		rec := httptest.NewRecorder()
		within(t, time.Second, func() {
			tokenHandler(s, path)(rec, formRequest(path+query, "application/x-www-form-urlencoded", plain))
		})
		if rec.Code != 400 || decodeJSON(t, rec)["error"] != want {
			t.Fatalf("%s assertion in query: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if n := db.calls.Load(); n != 0 {
		t.Fatalf("client assertions reached storage %d times", n)
	}
}

func TestTokenEndpointsRefuseOtherContentTypes(t *testing.T) {
	s, db := newOfflineServer(t)
	for _, tc := range []struct {
		path string
		form url.Values
	}{
		{"/oauth/token", url.Values{"client_id": {"test"}, "grant_type": {"refresh_token"}, "refresh_token": {"ory_rt_x.y"}, "resource": {s.config.Issuer + Endpoint}}},
		{"/oauth/revoke", url.Values{"client_id": {"test"}, "token": {"ory_at_x.y"}, "token_type_hint": {"access_token"}}},
		{"/oauth/revoke", url.Values{"client_id": {"test"}, "token": {strings.Repeat("a", 2000)}}},
	} {
		for kind, req := range refusedContentTypes(t, tc.path, tc.form) {
			rec := httptest.NewRecorder()
			within(t, time.Second, func() { tokenHandler(s, tc.path)(rec, req) })
			if rec.Code != 400 || decodeJSON(t, rec)["error"] != "invalid_request" {
				t.Fatalf("%s %s: %d %s", tc.path, kind, rec.Code, rec.Body.String())
			}
		}
	}
	if n := db.calls.Load(); n != 0 {
		t.Fatalf("refused content types reached storage %d times", n)
	}
}

func TestAuthorizeRefusesRequestObjects(t *testing.T) {
	s, _ := newOfflineServer(t)
	for _, tc := range []struct{ param, value, want string }{
		{"request", assertionSamples()["compact"], "request_not_supported"},
		{"request", "", "request_not_supported"},
		{"request_uri", "https://203.0.113.1/request.jwt", "request_uri_not_supported"},
		{"request_uri", "urn:ietf:params:oauth:request_uri:abc", "request_uri_not_supported"},
	} {
		for _, clientID := range []string{"test", "https://example.com/client"} {
			for _, scope := range []string{HostsRead, "openid " + HostsRead} {
				q := url.Values{"client_id": {clientID}, "redirect_uri": {"http://127.0.0.1:8089/callback"}, "response_type": {"code"}, "scope": {scope}, "state": {strings.Repeat("state", 8)}, "resource": {s.config.Issuer + Endpoint}, "code_challenge": {strings.Repeat("c", 43)}, "code_challenge_method": {"S256"}}
				q.Set(tc.param, tc.value)
				req := httptest.NewRequest("GET", "/oauth/authorize?"+q.Encode(), nil)
				ctx := context.WithValue(req.Context(), middleware.UserIDKey, "user")
				ctx = context.WithValue(ctx, middleware.SessionIDKey, "session")
				rec := httptest.NewRecorder()
				within(t, time.Second, func() { s.Authorize(rec, req.WithContext(ctx)) })
				if rec.Code != 400 || decodeJSON(t, rec)["error"] != tc.want {
					t.Fatalf("%s=%.40q client %s scope %q: %d %s", tc.param, tc.value, clientID, scope, rec.Code, rec.Body.String())
				}
			}
		}
	}
}

func TestTokenEndpointsRequireFormEncoding(t *testing.T) {
	f := newFixture(t)
	pair := f.pair()
	refresh := url.Values{"client_id": {"test"}, "grant_type": {"refresh_token"}, "refresh_token": {pair.Refresh}, "resource": {f.s.config.Issuer + Endpoint}}
	revoke := url.Values{"client_id": {"test"}, "token": {pair.Access}, "token_type_hint": {"access_token"}}
	counter := &countingDB{inner: f.s.db}
	f.s.db = counter
	for path, form := range map[string]url.Values{"/oauth/token": refresh, "/oauth/revoke": revoke} {
		for kind, req := range refusedContentTypes(t, path, form) {
			rec := httptest.NewRecorder()
			tokenHandler(f.s, path)(rec, req)
			if rec.Code != 400 || decodeJSON(t, rec)["error"] != "invalid_request" {
				t.Fatalf("%s %s: %d %s", path, kind, rec.Code, rec.Body.String())
			}
		}
	}
	if n := counter.calls.Load(); n != 0 {
		t.Fatalf("refused content types reached storage %d times", n)
	}
	rec := httptest.NewRecorder()
	f.s.Token(rec, formRequest("/oauth/token", "application/x-www-form-urlencoded; charset=UTF-8", refresh))
	var next tokenPair
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &next) != nil || next.Access == "" {
		t.Fatalf("form-encoded refresh with charset: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	f.s.Revoke(rec, formRequest("/oauth/revoke", "Application/X-WWW-Form-Urlencoded; charset=utf-8", url.Values{"client_id": {"test"}, "token": {next.Access}, "token_type_hint": {"access_token"}}))
	if rec.Code != 200 {
		t.Fatalf("form-encoded revoke with charset: %d %s", rec.Code, rec.Body.String())
	}
	if out := f.call(next.Access, "list_hosts"); out.Code != 401 {
		t.Fatalf("revoked token still accepted: %d", out.Code)
	}
}
