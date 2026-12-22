package accountlink

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func stubClient(t *testing.T, h http.HandlerFunc) *client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return newClient(srv.URL, "2.2.0", srv.Client())
}

const (
	okToken    = `{"access_token":"pmla1_a","token_type":"Bearer","expires_in":600,"refresh_token":"pmlr1_r","refresh_expires_in":5184000,"scope":"plan billing","grant_id":"gr_1","account":{"contact":{"email":"ana@example.com"}},"new_field":1}`
	okRegister = `{"client_id":"pml_1","client_secret":"pmls1_s","status":"active","deployment":"cloud","company":"Example Ltd","approve_url":null,"proof_due_at":"2026-12-28T23:30:00Z","proof_serial":null}`
	okBilling  = `{"card":{"brand":"visa","last4":"4242","exp_month":4,"exp_year":2028,"status":"active"},"direct_debit":false,"plan":{"name":"PatchMon Cloud","renews_on":"2027-03-01","cycle":"annual"},"invoices":[{"id":"1042","number":"INV-1042","status":"issued","issue_date":"2026-12-01","due_date":"2026-12-31","currency":"GBP","amount":12000,"mixed":false,"balance":12000}],"page":1,"per_page":20,"total":3}`
)

func TestClientRequestsFollowTheContract(t *testing.T) {
	var got struct {
		method, path, auth, ctype string
		body                      []byte
	}
	answer := `{}`
	c := stubClient(t, func(w http.ResponseWriter, r *http.Request) {
		got.method, got.path, got.auth, got.ctype = r.Method, r.URL.RequestURI(), r.Header.Get("Authorization"), r.Header.Get("Content-Type")
		got.body, _ = io.ReadAll(r.Body)
		if r.Header.Get("User-Agent") != "PatchMon/2.2.0" {
			t.Errorf("User-Agent = %q", r.Header.Get("User-Agent"))
		}
		_, _ = w.Write([]byte(answer))
	})
	ctx, cred, basic := context.Background(), credential{"pml_1", "pmls1_s"}, "Basic cG1sXzE6cG1sczFfcw=="
	check := func(method, path, auth, ctype string) {
		t.Helper()
		if got.method != method || got.path != apiPath+path || got.auth != auth || got.ctype != ctype {
			t.Errorf("got %s %s auth=%q type=%q", got.method, got.path, got.auth, got.ctype)
		}
	}
	jsonBody := func(want map[string]string) {
		t.Helper()
		var in map[string]string
		if err := json.Unmarshal(got.body, &in); err != nil || len(in) != len(want) {
			t.Fatalf("body %s", got.body)
		}
		for k, v := range want {
			if in[k] != v {
				t.Errorf("%s = %q, want %q", k, in[k], v)
			}
		}
	}
	form := func(want url.Values) {
		t.Helper()
		if string(got.body) != want.Encode() {
			t.Errorf("form = %s", got.body)
		}
	}

	answer = `{"enabled":true,"issuer":"x","contract":1,"scopes":["plan","billing"],"self_hosted":false,"screens":[]}`
	if m, err := c.meta(ctx); err != nil || !m.Enabled || m.Contract != 1 || len(m.Scopes) != 2 {
		t.Errorf("meta %+v %v", m, err)
	}
	check("GET", "/meta", "", "")

	answer = okRegister
	if r, err := c.register(ctx, "pmip1_p", "https://a.example.test"); err != nil || r.ClientID != "pml_1" || r.ProofDueAt == nil {
		t.Errorf("register %v", err)
	}
	check("POST", "/servers", "", "application/json")
	jsonBody(map[string]string{"proof": "pmip1_p", "return_origin": "https://a.example.test", "product_version": "2.2.0"})

	answer = `{"status":"active","proof_due_at":"2026-12-28T23:30:00Z","proof_serial":null}`
	if _, err := c.prove(ctx, cred, "pmip1_p"); err != nil {
		t.Error(err)
	}
	check("POST", "/server/prove", basic, "application/json")
	jsonBody(map[string]string{"proof": "pmip1_p", "product_version": "2.2.0"})

	if s, err := c.server(ctx, cred); err != nil || s.Status != "active" {
		t.Errorf("server %+v %v", s, err)
	}
	check("GET", "/server", basic, "")

	answer = okToken
	if tk, err := c.exchange(ctx, cred, "jwt", "user-1"); err != nil || tk.Account.Contact.Email != "ana@example.com" {
		t.Errorf("exchange %v", err)
	}
	check("POST", "/oauth/token", basic, "application/x-www-form-urlencoded")
	form(url.Values{"grant_type": {"urn:patchmon:grant-type:portal-assertion"}, "assertion": {"jwt"}, "user_ref": {"user-1"}})
	if _, err := c.refresh(ctx, cred, "pmlr1_r"); err != nil {
		t.Error(err)
	}
	form(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"pmlr1_r"}})

	answer = ``
	if err := c.revoke(ctx, cred, "pmlr1_r"); err != nil {
		t.Error(err)
	}
	check("POST", "/oauth/revoke", basic, "application/x-www-form-urlencoded")
	form(url.Values{"token": {"pmlr1_r"}})

	answer = okBilling
	if b, err := c.billing(ctx, "pmla1_a", 2); err != nil || b.Total != 3 || b.Invoices[0].Amount != 12000 || b.Card.Last4 != "4242" {
		t.Errorf("billing %+v %v", b, err)
	}
	check("GET", "/billing?page=2", "Bearer pmla1_a", "")
}

func TestClientErrors(t *testing.T) {
	status, body, header := 0, "", ""
	c := stubClient(t, func(w http.ResponseWriter, _ *http.Request) {
		if header != "" {
			w.Header().Set("Retry-After", header)
		}
		if status >= 300 && status < 400 {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
	for name, tc := range map[string]struct {
		status       int
		body, header string
		code, reason string
		retry        time.Duration
		unavailable  bool
	}{
		"grant ended":    {400, `{"error":"invalid_grant","error_description":"secret text","reason":"revoked"}`, "", "invalid_grant", "revoked", 0, false},
		"rate limited":   {429, `{"error":"rate_limited","retry_after":30}`, "", "rate_limited", "", 30 * time.Second, false},
		"header":         {429, `{"error":"rate_limited"}`, "45", "rate_limited", "", 45 * time.Second, false},
		"disabled":       {503, `{"error":"link_disabled"}`, "", "link_disabled", "", 0, false},
		"busy":           {503, `{"error":"temporarily_unavailable","retry_after":5}`, "", "temporarily_unavailable", "", 5 * time.Second, false},
		"proxy 502":      {502, `<html>`, "", "", "", 0, true},
		"redirect":       {302, ``, "", "invalid_answer", "", 0, false},
		"not JSON":       {200, `<html>`, "", "invalid_answer", "", 0, false},
		"missing tokens": {200, `{"access_token":"x"}`, "", "invalid_answer", "", 0, false},
		"too large":      {200, strings.Repeat(" ", maxResponseBytes+1), "", "invalid_answer", "", 0, false},
		"odd code":       {400, `{"error":"<script>"}`, "", "invalid_answer", "", 0, false},
	} {
		status, body, header = tc.status, tc.body, tc.header
		_, err := c.refresh(context.Background(), credential{"i", "s"}, "r")
		if tc.unavailable {
			if !errors.Is(err, ErrUnavailable) {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		var ae *APIError
		if !errors.As(err, &ae) || ae.Code != tc.code || ae.Reason != tc.reason || ae.RetryAfter != tc.retry {
			t.Errorf("%s: %#v", name, err)
		} else if strings.Contains(err.Error(), "secret text") {
			t.Errorf("%s: description in the error", name)
		}
	}
	status, body = 201, `{"client_id":"x","client_secret":"y","status":"pending"}`
	if _, err := c.register(context.Background(), "p", "o"); !hasCode(err, codeInvalidAnswer) {
		t.Errorf("a Cloud registration that is not active: %v", err)
	}
}

func TestBreaker(t *testing.T) {
	var calls atomic.Int32
	status, body := 502, ``
	c := stubClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
	now := time.Now()
	c.breaker.now = func() time.Time { return now }
	call := func() error { _, err := c.meta(context.Background()); return err }

	for range 4 {
		_ = call()
	}
	status, body = 503, `{"error":"temporarily_unavailable"}`
	_ = call()
	status = 502
	for range 5 {
		_ = call()
	}
	if calls.Load() != 10 {
		t.Fatalf("calls = %d, want 10: an answered 503 must reset the count", calls.Load())
	}
	if err := call(); !errors.Is(err, ErrUnavailable) || calls.Load() != 10 {
		t.Fatalf("open breaker let a call through: %v", err)
	}
	now = now.Add(breakerPause)
	_ = call()
	_ = call()
	if calls.Load() != 11 {
		t.Fatalf("calls = %d, want one probe after the pause", calls.Load())
	}
	now = now.Add(breakerPause)
	status, body = 200, `{"enabled":true}`
	for range 3 {
		if err := call(); err != nil {
			t.Fatal(err)
		}
	}
	status, body = 400, `{"error":"invalid_grant"}`
	for range 20 {
		_ = call()
	}
	if calls.Load() != 34 {
		t.Errorf("calls = %d: refusals opened the breaker", calls.Load())
	}
}

func TestBreakerIgnoresCancelledCalls(t *testing.T) {
	release := make(chan struct{})
	c := stubClient(t, func(w http.ResponseWriter, _ *http.Request) { <-release })
	defer close(release)
	for range 10 {
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(5*time.Millisecond, cancel)
		if _, err := c.meta(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	}
	if !c.breaker.allow() {
		t.Error("cancelled calls opened the breaker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	if _, err := c.meta(ctx); !errors.Is(err, ErrUnavailable) || c.breaker.failures != 1 {
		t.Errorf("a timeout must count: %v, failures %d", err, c.breaker.failures)
	}
}
