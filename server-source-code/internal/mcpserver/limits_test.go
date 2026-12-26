package mcpserver

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ory/fosite"
	fjwt "github.com/ory/fosite/token/jwt"
)

const clientAssertionJWT = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"

type nextProbe struct {
	calls atomic.Int32
	form  url.Values
}

func (p *nextProbe) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.calls.Add(1)
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			_ = r.ParseMultipartForm(maxOAuthBody)
		} else {
			_ = r.ParseForm()
		}
		p.form = r.Form
		w.WriteHeader(http.StatusOK)
	})
}

type countingReader struct {
	r     io.Reader
	reads atomic.Int32
}

func (c *countingReader) Read(p []byte) (int, error) {
	c.reads.Add(1)
	return c.r.Read(p)
}

func seg(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

func compactJWS(header, payload string) string {
	return seg(header) + "." + seg(payload) + "." + seg("signature")
}

func nesting(n int) string { return strings.Repeat("[", n) + strings.Repeat("]", n) }

const smallJWK = `{"kty":"EC","crv":"P-256","x":"f83OJ3D2xF1Bg8vub9tLe1gHMzV76e8Tus9uPHvRVEU","y":"x_FEzRu9m36HLN_tue659LNpXW6pCyStikYjKIWI5a0"}`

func tokenForm(extra url.Values) url.Values {
	form := url.Values{
		"client_id":     {"https://app.example.com/oauth/client.json"},
		"grant_type":    {"authorization_code"},
		"code":          {"ory_ac_" + strings.Repeat("a", 43) + "." + strings.Repeat("b", 43)},
		"code_verifier": {strings.Repeat("v", 64)},
		"redirect_uri":  {"http://127.0.0.1:8089/callback"},
		"resource":      {"https://ctx.example.com/mcp"},
	}
	for k, v := range extra {
		form[k] = v
	}
	return form
}

func postForm(h http.Handler, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestBoundOAuthInputPassesOAuthRequests(t *testing.T) {
	authorize := url.Values{
		"response_type":         {"code"},
		"client_id":             {"test"},
		"redirect_uri":          {"http://127.0.0.1:8089/callback"},
		"scope":                 {"hosts:read offline_access"},
		"code_challenge":        {strings.Repeat("c", 43)},
		"code_challenge_method": {"S256"},
		"resource":              {"https://ctx.example.com/mcp"},
	}
	for name, state := range map[string]string{
		"opaque":               "xyz",
		"shallow JSON":         `{"return":"/hosts","n":[1,[2]]}`,
		"JWT":                  compactJWS(`{"alg":"HS256"}`, `{"sub":"x","nonce":"y"}`),
		"depth at the limit":   nesting(maxOAuthJSONDepth),
		"brackets in a string": `"` + strings.Repeat("[", 200) + `"`,
		"many shallow arrays":  "[" + strings.Repeat("[1],", 40) + "]",
		"key names as values":  `{"use":"jwk","b":"epk"}`,
	} {
		t.Run("authorize/"+name, func(t *testing.T) {
			p := &nextProbe{}
			q := url.Values{}
			for k, v := range authorize {
				q[k] = v
			}
			q.Set("state", state)
			rec := httptest.NewRecorder()
			BoundOAuthInput(p.handler()).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil))
			if rec.Code != http.StatusOK || p.calls.Load() != 1 || p.form.Get("state") != state {
				t.Fatalf("got %d, calls %d, state %q", rec.Code, p.calls.Load(), p.form.Get("state"))
			}
		})
	}
	for name, form := range map[string]url.Values{
		"code exchange": tokenForm(nil),
		"refresh":       {"client_id": {"test"}, "grant_type": {"refresh_token"}, "refresh_token": {"ory_rt_abc.def"}},
		"revoke":        {"client_id": {"test"}, "token": {"ory_at_abc.def"}, "token_type_hint": {"access_token"}},
		"consent":       {"consent": {strings.Repeat("k", 43)}},
	} {
		t.Run(name, func(t *testing.T) {
			p := &nextProbe{}
			rec := postForm(BoundOAuthInput(p.handler()), form)
			if rec.Code != http.StatusOK || p.calls.Load() != 1 || p.form.Encode() != form.Encode() {
				t.Fatalf("got %d, calls %d, handler saw %q", rec.Code, p.calls.Load(), p.form.Encode())
			}
		})
	}
}

func TestBoundOAuthInputRefusesOversizeBody(t *testing.T) {
	limit := "a=" + strings.Repeat("x", maxOAuthBody-2)
	p := &nextProbe{}
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(limit))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	BoundOAuthInput(p.handler()).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || len(p.form.Get("a")) != maxOAuthBody-2 {
		t.Fatalf("body at the limit: %d", rec.Code)
	}

	over := limit + "x"
	declared := &countingReader{r: strings.NewReader(over)}
	req = httptest.NewRequest(http.MethodPost, "/oauth/token", declared)
	req.ContentLength = int64(len(over))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	p = &nextProbe{}
	BoundOAuthInput(p.handler()).ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge || declared.reads.Load() != 0 || p.calls.Load() != 0 {
		t.Fatalf("declared oversize: %d, reads %d, calls %d", rec.Code, declared.reads.Load(), p.calls.Load())
	}

	req = httptest.NewRequest(http.MethodPost, "/oauth/revoke", io.MultiReader(strings.NewReader(over)))
	req.ContentLength = -1
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	BoundOAuthInput(p.handler()).ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge || p.calls.Load() != 0 {
		t.Fatalf("chunked oversize: %d, calls %d", rec.Code, p.calls.Load())
	}
}

func TestBoundOAuthInputRefusesDeepJSON(t *testing.T) {
	deep := nesting(maxOAuthJSONDepth + 1)
	for name, value := range map[string]string{
		"array":          deep,
		"object":         `{"a":` + nesting(maxOAuthJSONDepth) + `}`,
		"leading space":  " \n\t" + deep,
		"spread spaces":  strings.Join(strings.Split(deep, ""), " "),
		"unclosed":       strings.Repeat("{\"a\":", maxOAuthJSONDepth+1),
		"after a string": `["]",` + deep + `]`,
		"escaped quote":  `["\"",` + deep + `]`,
	} {
		t.Run(name, func(t *testing.T) {
			p := &nextProbe{}
			if rec := postForm(BoundOAuthInput(p.handler()), tokenForm(url.Values{"state": {value}})); rec.Code != http.StatusBadRequest || p.calls.Load() != 0 {
				t.Fatalf("form: %d, calls %d", rec.Code, p.calls.Load())
			}
			rec := httptest.NewRecorder()
			BoundOAuthInput(p.handler()).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/oauth/authorize?state="+url.QueryEscape(value), nil))
			if rec.Code != http.StatusBadRequest || p.calls.Load() != 0 {
				t.Fatalf("query: %d, calls %d", rec.Code, p.calls.Load())
			}
		})
	}
}

func TestBoundOAuthInputRefusesDeepJOSESegments(t *testing.T) {
	deep := nesting(maxOAuthJSONDepth + 1)
	for name, value := range map[string]string{
		"payload":              compactJWS(`{"alg":"RS256"}`, `{"sub":`+deep+`}`),
		"header":               compactJWS(`{"alg":"RS256","x":`+deep+`}`, `{}`),
		"padded segments":      seg(`{"alg":"RS256"}`) + "==." + seg(`{"a":`+deep+`}`) + "==." + seg("s") + "==",
		"JWE header":           seg(`{"alg":"RSA-OAEP","enc":"A128GCM","x":`+deep+`}`) + ".AA.AA.AA.AA",
		"JSON payload":         `{"payload":"` + seg(`{"a":`+deep+`}`) + `","protected":"` + seg(`{"alg":"RS256"}`) + `","signature":"AA"}`,
		"JSON protected":       `{"payload":"e30","protected":"` + seg(`{"alg":"RS256","x":`+deep+`}`) + `","signature":"AA"}`,
		"client assertion JWT": compactJWS(`{"alg":"RS256"}`, `{"iss":"test","sub":"test","x":`+deep+`}`),
	} {
		t.Run(name, func(t *testing.T) {
			p := &nextProbe{}
			rec := postForm(BoundOAuthInput(p.handler()), tokenForm(url.Values{"client_assertion_type": {clientAssertionJWT}, "client_assertion": {value}}))
			if rec.Code != http.StatusBadRequest || p.calls.Load() != 0 {
				t.Fatalf("got %d, calls %d", rec.Code, p.calls.Load())
			}
		})
	}
}

func TestBoundOAuthInputRefusesEmbeddedKeys(t *testing.T) {
	refused := map[string]string{
		"compact jwk":         compactJWS(`{"alg":"ES256","jwk":`+smallJWK+`}`, `{"sub":"test"}`),
		"compact epk":         compactJWS(`{"alg":"ES256","epk":`+smallJWK+`}`, `{"sub":"test"}`),
		"escaped member":      compactJWS(`{"alg":"ES256","\u006awk":`+smallJWK+`}`, `{"sub":"test"}`),
		"overflowing number":  compactJWS(`{"alg":"RS256","n":1e400,"jwk":`+smallJWK+`}`, `{"sub":"test"}`),
		"JSON protected":      `{"payload":"e30","protected":"` + seg(`{"alg":"ES256","jwk":`+smallJWK+`}`) + `","signature":"AA"}`,
		"JSON header":         `{"payload":"e30","protected":"` + seg(`{"alg":"ES256"}`) + `","header":{"jwk":` + smallJWK + `},"signature":"AA"}`,
		"JSON signatures":     `{"payload":"e30","signatures":[{"protected":"` + seg(`{"alg":"ES256","jwk":`+smallJWK+`}`) + `","signature":"AA"}]}`,
		"JSON after spaces":   " \n" + `{"payload":"e30","protected":"` + seg(`{"alg":"ES256"}`) + `","header":{"jwk":` + smallJWK + `},"signature":"AA"}`,
		"duplicate header":    `{"payload":"e30","protected":"` + seg(`{"alg":"ES256"}`) + `","header":{"jwk":` + smallJWK + `},"header":{},"signature":"AA"}`,
		"duplicate later":     `{"payload":"e30","protected":"` + seg(`{"alg":"ES256"}`) + `","header":{},"header":{"jwk":` + smallJWK + `},"signature":"AA"}`,
		"key after an array":  compactJWS(`{"alg":"ES256","crit":["b64"],"jwk":`+smallJWK+`}`, `{"sub":"test"}`),
		"key after an object": `{"payload":"e30","protected":"` + seg(`{"alg":"ES256"}`) + `","header":{"x":{},"jwk":` + smallJWK + `},"signature":"AA"}`,
	}
	for name, value := range refused {
		for _, field := range []string{"client_assertion", "state", "redirect_uri", "resource"} {
			t.Run(name+"/"+field, func(t *testing.T) {
				p := &nextProbe{}
				rec := postForm(BoundOAuthInput(p.handler()), tokenForm(url.Values{field: {value}}))
				if rec.Code != http.StatusBadRequest || p.calls.Load() != 0 {
					t.Fatalf("got %d, calls %d", rec.Code, p.calls.Load())
				}
			})
		}
	}
	p := &nextProbe{}
	control := compactJWS(`{"alg":"ES256","kid":"k1"}`, `{"sub":"test"}`)
	if rec := postForm(BoundOAuthInput(p.handler()), tokenForm(url.Values{"client_assertion_type": {clientAssertionJWT}, "client_assertion": {control}})); rec.Code != http.StatusOK || p.calls.Load() != 1 {
		t.Fatalf("assertion without an embedded key: %d, calls %d", rec.Code, p.calls.Load())
	}
}

func TestBoundOAuthInputInspectsMultipartBodies(t *testing.T) {
	build := func(fields map[string]string) (*bytes.Buffer, string) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for k, v := range fields {
			_ = mw.WriteField(k, v)
		}
		_ = mw.Close()
		return &buf, mw.FormDataContentType()
	}
	keyed := compactJWS(`{"alg":"ES256","jwk":`+smallJWK+`}`, `{"sub":"test"}`)
	body, ct := build(map[string]string{"client_id": "test", "token": "ory_at_a.b", "client_assertion_type": clientAssertionJWT, "client_assertion": keyed})
	req := httptest.NewRequest(http.MethodPost, "/oauth/revoke", body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	p := &nextProbe{}
	BoundOAuthInput(p.handler()).ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || p.calls.Load() != 0 {
		t.Fatalf("multipart assertion: %d, calls %d", rec.Code, p.calls.Load())
	}

	body, ct = build(map[string]string{"client_id": "test", "token": "ory_at_a.b"})
	req = httptest.NewRequest(http.MethodPost, "/oauth/revoke", body)
	req.Header.Set("Content-Type", ct)
	rec = httptest.NewRecorder()
	BoundOAuthInput(p.handler()).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || p.calls.Load() != 1 || p.form.Get("token") != "ory_at_a.b" {
		t.Fatalf("multipart control: %d, calls %d, token %q", rec.Code, p.calls.Load(), p.form.Get("token"))
	}
}

type assertionOnlyStore struct{ fosite.Storage }

func (assertionOnlyStore) GetClient(context.Context, string) (fosite.Client, error) {
	return nil, fosite.ErrNotFound
}

func largeRSAClientAssertion(t *testing.T, bits int) string {
	t.Helper()
	odd := func(n int) *big.Int {
		x, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), uint(n)))
		if err != nil {
			t.Fatal(err)
		}
		x.SetBit(x, n-1, 1)
		return x.SetBit(x, 0, 1)
	}
	enc := func(x *big.Int) string { return base64.RawURLEncoding.EncodeToString(x.Bytes()) }
	one := big.NewInt(1)
	var p, q, d *big.Int
	for d == nil {
		p, q = odd(bits/2), odd(bits/2)
		phi := new(big.Int).Mul(new(big.Int).Sub(p, one), new(big.Int).Sub(q, one))
		d = new(big.Int).ModInverse(big.NewInt(65537), phi)
	}
	header, err := json.Marshal(map[string]any{"alg": "RS256", "jwk": map[string]string{"kty": "RSA", "n": enc(new(big.Int).Mul(p, q)), "e": "AQAB", "d": enc(d), "p": enc(p), "q": enc(q)}})
	if err != nil {
		t.Fatal(err)
	}
	return compactJWS(string(header), `{"iss":"test","sub":"test","aud":"https://ctx.example.com/oauth/token","jti":"1","exp":4102444800}`)
}

func TestClientAssertionWithLargeRSAKeyNeverReachesFosite(t *testing.T) {
	form := tokenForm(url.Values{"client_id": {"test"}, "client_assertion_type": {clientAssertionJWT}, "client_assertion": {largeRSAClientAssertion(t, 16384)}})
	if n := len(form.Encode()); n > maxOAuthBody {
		t.Fatalf("form is %d bytes, so the size cap alone would refuse it", n)
	}
	f := &fosite.Fosite{Store: assertionOnlyStore{}, Config: &fosite.Config{}}
	var calls atomic.Int32
	strategy := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = r.ParseForm()
		if _, err := f.DefaultClientAuthenticationStrategy(r.Context(), r, r.PostForm); err != nil {
			w.WriteHeader(http.StatusUnauthorized)
		}
	})

	start := time.Now()
	if rec := postForm(strategy, form); rec.Code != http.StatusUnauthorized || calls.Load() != 1 {
		t.Fatalf("control: the assertion did not reach fosite: %d, calls %d", rec.Code, calls.Load())
	}
	t.Logf("fosite and go-jose took %v on the assertion", time.Since(start))

	start = time.Now()
	if rec := postForm(BoundOAuthInput(strategy), form); rec.Code != http.StatusBadRequest || calls.Load() != 1 {
		t.Fatalf("assertion with an embedded RSA key: %d, calls %d", rec.Code, calls.Load())
	}
	t.Logf("BoundOAuthInput refused it in %v", time.Since(start))

	state := tokenForm(url.Values{"state": {largeRSAClientAssertion(t, 16384)}})
	p := &nextProbe{}
	if rec := postForm(BoundOAuthInput(p.handler()), state); rec.Code != http.StatusBadRequest || p.calls.Load() != 0 {
		t.Fatalf("embedded RSA key outside client_assertion: %d, calls %d", rec.Code, p.calls.Load())
	}
}

func TestBoundOAuthInputRefusesBeforeTheTokenHandler(t *testing.T) {
	s := &Server{log: slog.Default()}
	keyed := compactJWS(`{"alg":"ES256","jwk":`+smallJWK+`}`, `{"sub":"test"}`)
	form := tokenForm(url.Values{"client_assertion_type": {clientAssertionJWT}, "client_assertion": {keyed}})
	if rec := postForm(http.HandlerFunc(s.Token), form); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"invalid_client"`) {
		t.Fatalf("handler alone: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postForm(BoundOAuthInput(http.HandlerFunc(s.Token)), form); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"invalid_request"`) {
		t.Fatalf("middleware first: %d %s", rec.Code, rec.Body.String())
	}
}

func TestBoundOAuthInputRefusesLongQueriesBeforeParsing(t *testing.T) {
	p := &nextProbe{}
	h := BoundOAuthInput(p.handler())
	long := httptest.NewRequest(http.MethodGet, "/oauth/authorize?state="+strings.Repeat("%41", 64<<10/3), nil)
	const runs = 20
	codes := map[int]int{}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range runs {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, long)
		codes[rec.Code]++
	}
	runtime.ReadMemStats(&after)
	perRequest := (after.TotalAlloc - before.TotalAlloc) / runs
	if codes[http.StatusBadRequest] != runs || p.calls.Load() != 0 || perRequest > 8<<10 {
		t.Fatalf("64 KiB query: codes %v, calls %d, %d bytes allocated per request", codes, p.calls.Load(), perRequest)
	}
	t.Logf("64 KiB query refused with %d bytes allocated per request", perRequest)
	over := httptest.NewRecorder()
	h.ServeHTTP(over, httptest.NewRequest(http.MethodGet, "/oauth/authorize?state="+strings.Repeat("x", maxAuthorizeQuery-len("state=")+1), nil))
	if over.Code != http.StatusBadRequest || p.calls.Load() != 0 || over.Header().Get("X-Frame-Options") != "DENY" || !strings.HasPrefix(over.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("query one byte over the cap: %d, calls %d, headers %v", over.Code, p.calls.Load(), over.Header())
	}
	atCap := "state=" + strings.Repeat("x", maxAuthorizeQuery-len("state="))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+atCap, nil))
	if rec.Code != http.StatusOK || p.calls.Load() != 1 {
		t.Fatalf("query at the cap: %d, calls %d", rec.Code, p.calls.Load())
	}
}

func TestBoundOAuthInputRefusesUnparseableInput(t *testing.T) {
	for name, req := range map[string]*http.Request{
		"bad escape in body":      httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader("client_id=test&state=%zz")),
		"semicolon in query":      httptest.NewRequest(http.MethodGet, "/oauth/authorize?client_id=test;state=x", nil),
		"broken multipart body":   httptest.NewRequest(http.MethodPost, "/oauth/revoke", strings.NewReader("--x\r\nno headers")),
		"bad escape in the query": httptest.NewRequest(http.MethodGet, "/oauth/authorize?state=%zz", nil),
	} {
		t.Run(name, func(t *testing.T) {
			switch {
			case strings.Contains(name, "multipart"):
				req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
			case req.Method == http.MethodPost:
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
			p := &nextProbe{}
			rec := httptest.NewRecorder()
			BoundOAuthInput(p.handler()).ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest || p.calls.Load() != 0 {
				t.Fatalf("got %d, calls %d", rec.Code, p.calls.Load())
			}
		})
	}
}

func TestGoJoseRejectsDuplicateMembers(t *testing.T) {
	protected := seg(`{"alg":"ES256"}`)
	var ve *fjwt.ValidationError
	for _, dup := range []string{
		`{"payload":"e30","protected":"` + protected + `","header":{"jwk":` + smallJWK + `},"header":{},"signature":"AA"}`,
		seg(`{"alg":"ES256","kid":"a","kid":"b"}`) + ".e30.AA",
	} {
		_, err := fjwt.ParseWithClaims(dup, fjwt.MapClaims{}, nil)
		if !errors.As(err, &ve) || ve.Errors&fjwt.ValidationErrorMalformed == 0 {
			t.Fatalf("go-jose no longer refuses duplicate members, so BoundOAuthInput's token walk is the only layer: %v", err)
		}
	}
	control := `{"payload":"e30","protected":"` + protected + `","header":{"kid":"a"},"signature":"AA"}`
	if _, err := fjwt.ParseWithClaims(control, fjwt.MapClaims{}, nil); !errors.As(err, &ve) || ve.Errors&fjwt.ValidationErrorMalformed != 0 {
		t.Fatalf("control should parse and fail only verification: %v", err)
	}
}

func TestKeyNamesGoJoseReadsAreRefused(t *testing.T) {
	names := []string{
		`\u006awk`, `j\u0077k`, `jw\u006B`, `\u006a\u0077\u006b`,
		`jw\u212a`, "jw\u212a", `\u004awk`, "jwk ", `jwk\u0000`, "\xffjwk", "j\xffwk", "jwk2", `\\u006awk`,
	}
	for i := range 8 {
		name := []byte("jwk")
		for bit := range name {
			if i&(1<<bit) != 0 {
				name[bit] -= 'a' - 'A'
			}
		}
		names = append(names, string(name))
	}
	read := 0
	for _, name := range names {
		header := `{"alg":"ES256","` + name + `":{"kty":"invalid"}}`
		_, err := fjwt.ParseWithClaims(compactJWS(header, `{"sub":"test"}`), fjwt.MapClaims{}, nil)
		var ve *fjwt.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("%q: %v", name, err)
		}
		goJoseReads := ve.Errors&fjwt.ValidationErrorMalformed != 0
		if goJoseReads {
			read++
		}
		if refused := !boundedValue(compactJWS(header, `{"sub":"test"}`)); refused != goJoseReads {
			t.Errorf("%q: refused %v, go-jose reads it as a key %v", name, refused, goJoseReads)
		}
		walked := `{"z":"\\",` + header[1:]
		if short, full := boundedDocument([]byte(header), false), boundedDocument([]byte(walked), false); short != full {
			t.Errorf("%q: accepted %v without the token walk, %v with it", name, short, full)
		}
	}
	if read != 5 {
		t.Errorf("go-jose read %d of the names as jwk, want the plain name and the four escaped ones", read)
	}
}

func TestBoundedValueCostOfManyEncodedStrings(t *testing.T) {
	var sb strings.Builder
	sb.WriteString(`{"k":[`)
	for sb.Len() < maxOAuthBody-8 {
		sb.WriteString(`"MQ",`)
	}
	sb.WriteString(`"MQ"]}`)
	value := sb.String()
	const runs = 5
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	for range runs {
		if !boundedValue(value) {
			t.Fatal("refused a document with no key and no depth")
		}
	}
	elapsed := time.Since(start) / runs
	runtime.ReadMemStats(&after)
	perValue := (after.TotalAlloc - before.TotalAlloc) / runs
	t.Logf("%d-byte value: %v and %d bytes allocated per check", len(value), elapsed, perValue)
	if perValue > 2<<20 {
		t.Fatalf("%d bytes allocated per check", perValue)
	}
}

func TestGateRefusesBeforeBoundOAuthInputReadsBody(t *testing.T) {
	multi := &Server{log: slog.Default()}
	multi.SetMultiContext(true)
	multi.SetLicence(func(context.Context) bool { return true })
	unlicensed := &Server{log: slog.Default()}
	for name, s := range map[string]*Server{"multi-context without a resolved context": multi, "unlicensed": unlicensed} {
		t.Run(name, func(t *testing.T) {
			body := &countingReader{r: strings.NewReader(tokenForm(nil).Encode())}
			req := httptest.NewRequest(http.MethodPost, "/oauth/token", body)
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			p := &nextProbe{}
			s.Gate(BoundOAuthInput(p.handler())).ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound || body.reads.Load() != 0 || p.calls.Load() != 0 {
				t.Fatalf("got %d, body reads %d, calls %d", rec.Code, body.reads.Load(), p.calls.Load())
			}
		})
	}
}

func (f *fixture) send(token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	out := httptest.NewRecorder()
	f.s.MCP(out, req)
	return out
}

func listHosts(arguments string) string {
	return `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_hosts","arguments":` + arguments + `}}`
}

func repeated(item string, n int) string {
	return "[" + strings.Repeat(item+",", n-1) + item + "]"
}

func TestCallsHaveALimit(t *testing.T) {
	f := newPatchFixture(t)
	const tooLarge, tooMany, tooDeep = "the server accepts at most 64 KB per call", "it holds more than 1,000 values", "it is nested more than 100 levels deep"
	for name, c := range map[string]struct {
		body, says string
		id         any
	}{
		"a long text":      {listHosts(`{"search":"` + strings.Repeat("x", maxCallBody) + `"}`), tooLarge, 1.0},
		"an ID after that": {`{"method":"tools/call","params":{"name":"` + strings.Repeat("x", maxCallBody) + `"},"id":1}`, tooLarge, nil},
		"many objects":     {listHosts(`{"a":` + repeated(`{"":0}`, 500) + `}`), tooMany, 1.0},
		"many lists":       {listHosts(`{"a":` + repeated(`[]`, 1000) + `}`), tooMany, 1.0},
		"a batch":          {repeated(listHosts(`{}`), 200), tooMany, nil},
		"nesting":          {listHosts(strings.Repeat("[", 100) + strings.Repeat("]", 100)), tooDeep, 1.0},
	} {
		out := f.send(f.token, c.body)
		var answer struct {
			Version string `json:"jsonrpc"`
			ID      any    `json:"id"`
			Error   struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(out.Body.Bytes(), &answer); err != nil || out.Code != http.StatusRequestEntityTooLarge || out.Header().Get("Content-Type") != "application/json" {
			t.Errorf("%s: %d %.200s (%v)", name, out.Code, out.Body, err)
		}
		if answer.Version != "2.0" || answer.ID != c.id || answer.Error.Code != -32600 || answer.Error.Message != "The request is too large: "+c.says {
			t.Errorf("%s: %.200s", name, out.Body)
		}
	}

	names := make([]string, 100)
	for i := range names {
		names[i] = strings.Repeat("é", 120) + strconv.Itoa(i)
	}
	if out := f.callWithArgs(f.token, "preview_selected_updates", map[string]any{"host_id": f.host, "package_names": names}); out.Code != http.StatusOK || !strings.Contains(out.Body.String(), `"result"`) {
		t.Errorf("a preview of 100 packages: %d %.200s", out.Code, out.Body)
	}
	if out := f.send(f.token, `[`+listHosts(`{}`)+`,`+strings.Replace(listHosts(`{"limit":1}`), `"id":1`, `"id":2`, 1)+`]`); out.Code != http.StatusOK || strings.Count(out.Body.String(), `"structuredContent"`) != 2 {
		t.Errorf("a batch of two: %d %.200s", out.Code, out.Body)
	}
}

func TestAClientShowsWhyACallWasRefused(t *testing.T) {
	f := newFixture(t)
	srv := httptest.NewServer(http.HandlerFunc(f.s.MCP))
	defer srv.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: srv.URL, HTTPClient: &http.Client{Transport: bearerTransport{f.token(f.authorizeQuery())}}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	for says, arguments := range map[string]map[string]any{
		"Request Entity Too Large":                                  {"search": strings.Repeat("x", maxCallBody)},
		"The request is too large: it holds more than 1,000 values": {"a": make([]int, 1000)},
	} {
		if _, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_hosts", Arguments: arguments}); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("the client says %v, want %q", err, says)
		}
	}
	if result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_hosts", Arguments: map[string]any{"limit": 1}}); err != nil || result.IsError {
		t.Errorf("the next call: %v %+v", err, result)
	}
}

func TestACallTakesLittleMemory(t *testing.T) {
	f := newFixture(t)
	token := f.token(f.authorizeQuery())
	allocated := func(body string) int64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		f.send(token, body)
		runtime.ReadMemStats(&after)
		return int64(after.TotalAlloc - before.TotalAlloc)
	}
	allocated(listHosts(`{}`))
	normal := allocated(listHosts(`{}`))
	padding := strings.Repeat("x", 60<<10)
	for name, c := range map[string]struct {
		body string
		max  int64
	}{
		"small objects":     {listHosts(`{"b":"` + padding + `","a":` + repeated(`{"":0}`, 495) + `}`), 4 << 20},
		"empty lists":       {listHosts(`{"b":"` + padding + `","a":` + repeated(`[]`, 990) + `}`), 4 << 20},
		"1 MB of objects":   {listHosts(`{"a":` + repeated(`{"":0}`, 150_000) + `}`), 1 << 20},
		"64 KB of objects":  {listHosts(`{"a":` + repeated(`{"":0}`, 9_000) + `}`), 1 << 20},
		"1 MB in one text":  {listHosts(`{"search":"` + strings.Repeat("x", 1<<20) + `"}`), 1 << 20},
		"an ordinary batch": {`[` + listHosts(`{}`) + `]`, 1 << 20},
	} {
		got := allocated(c.body) - normal
		t.Logf("%s: %d KB more than the %d KB of a normal call", name, got>>10, normal>>10)
		if got > c.max {
			t.Errorf("%s: %d KB more than a normal call", name, got>>10)
		}
	}
}
