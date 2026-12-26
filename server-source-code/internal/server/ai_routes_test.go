package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

type aiProviderStub func(*http.Request) (*http.Response, error)

func (f aiProviderStub) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

var aiCalls = []struct{ path, body string }{
	{"/api/v1/ai/test", ""},
	{"/api/v1/ai/assist", `{"question":"why?"}`},
	{"/api/v1/ai/complete", `{"input":"systemctl rest"}`},
}

func aiRig(t *testing.T) (*signInRig, map[string]*browser) {
	t.Helper()
	r := newSignInRig(t, signInRigOptions{contexts: true})
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	key, err := enc.Encrypt("the-key")
	if err != nil {
		t.Fatal(err)
	}
	r.exec(`UPDATE settings SET ai_enabled = true, ai_provider = 'openai', ai_api_key = $1`, key)
	perms, browsers := store.NewPermissionsStore(r.d), map[string]*browser{"signed out": r.browser("d0")}
	for role, p := range map[string]models.RolePermission{
		"ai_none": {CanViewDashboard: true}, "ai_viewer": {CanViewHosts: true}, "ai_settings": {CanManageSettings: true},
	} {
		p.ID, p.Role = uuid.NewString(), role
		if err := perms.UpsertRole(context.Background(), &p); err != nil {
			t.Fatal(err)
		}
		_, browsers[role] = r.signedIn(account{name: role, role: role, cost: bcrypt.MinCost})
	}
	return r, browsers
}

func (r *signInRig) generalHits() int {
	n := 0
	for _, k := range r.mr.Keys() {
		if strings.Contains(k, "ratelimit:general:") {
			v, _ := r.mr.Get(k)
			i, _ := strconv.Atoi(v)
			n += i
		}
	}
	return n
}

func TestAICallsKeepTheirChecks(t *testing.T) {
	t.Setenv("JSON_BODY_LIMIT", "2kb")
	t.Setenv("ENABLE_HSTS", "true")
	r, browsers := aiRig(t)
	prev := http.DefaultTransport
	defer func() { http.DefaultTransport = prev }()
	http.DefaultTransport = aiProviderStub(func(q *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Request: q,
			Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"systemctl restart"}}]}`))}, nil
	})
	for who, want := range map[string][3]int{
		"signed out": {401, 401, 401}, "ai_none": {403, 403, 403}, "ai_viewer": {403, 200, 200}, "ai_settings": {200, 403, 403},
	} {
		for i, c := range aiCalls {
			before := r.generalHits()
			rec := browsers[who].send(c.path, c.body)
			if rec.Code != want[i] {
				t.Errorf("%s, %s: %d %s, want %d", who, c.path, rec.Code, rec.Body, want[i])
			}
			if got := r.generalHits() - before; got != 1 {
				t.Errorf("%s, %s: counted %d times by the rate limit", who, c.path, got)
			}
			if rec.Header().Get("Strict-Transport-Security") == "" {
				t.Errorf("%s, %s: no HSTS header", who, c.path)
			}
		}
	}
	if rec := browsers["ai_viewer"].send("/api/v1/ai/assist", `{"question":"`+strings.Repeat("x", 3000)+`"}`); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Invalid request body") {
		t.Errorf("a body over the limit: %d %s", rec.Code, rec.Body)
	}
}

func TestAICallsReadSmallBodies(t *testing.T) {
	_, browsers := aiRig(t)
	for _, c := range aiCalls[1:] {
		browsers["ai_viewer"].readsAtMost(c.path, 256<<10)
	}
}

func (b *browser) send(path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	b.r.h.ServeHTTP(rec, b.request(context.Background(), path, body))
	return rec
}

func (b *browser) request(ctx context.Context, url, body string) *http.Request {
	b.r.t.Helper()
	var send io.Reader
	if body != "" {
		send = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, send)
	if err != nil {
		b.r.t.Fatal(err)
	}
	req.RemoteAddr = "198.51.100.9:40000"
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) Firefox/140.0")
	req.Header.Set("X-Forwarded-Host", b.host)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Device-ID", b.device)
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	return req
}

func TestAICallsOutlastTheAPITimeoutAndEndWhenTheUserLeaves(t *testing.T) {
	r, browsers := aiRig(t)
	prevTimeout := apiTimeout
	defer func() { apiTimeout = prevTimeout }()
	apiTimeout = 50 * time.Millisecond
	short := newSignInRig(t, signInRigOptions{contexts: true, d: r.d})
	srv := httptest.NewServer(short.h)
	defer srv.Close()
	r.exec(`UPDATE role_permissions SET can_manage_settings = true WHERE role = 'ai_viewer'`)

	var logs bytes.Buffer
	prevLog, prevTransport := slog.Default(), http.DefaultTransport
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer func() { slog.SetDefault(prevLog); http.DefaultTransport = prevTransport }()
	user := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	for _, c := range aiCalls {
		started, ended := make(chan struct{}), make(chan error, 1)
		http.DefaultTransport = aiProviderStub(func(q *http.Request) (*http.Response, error) {
			close(started)
			select {
			case <-q.Context().Done():
			case <-time.After(5 * time.Second):
			}
			ended <- q.Context().Err()
			return nil, errors.New("connection refused")
		})
		ctx, leave := context.WithCancel(t.Context())
		answered := make(chan struct{})
		go func() {
			defer close(answered)
			if resp, err := user.Do(browsers["ai_viewer"].request(ctx, srv.URL+c.path, c.body)); err == nil {
				b, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				t.Errorf("%s: answered %d %s", c.path, resp.StatusCode, b)
			}
		}()
		select {
		case <-started:
		case <-answered:
			t.Fatalf("%s: the provider was not called", c.path)
		}
		select {
		case err := <-ended:
			t.Fatalf("%s: ended before the user left: %v", c.path, err)
		case <-time.After(5 * apiTimeout):
		}
		leave()
		select {
		case err := <-ended:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("%s: %v", c.path, err)
			}
		case <-time.After(2 * time.Second):
			t.Errorf("%s: still running after the user left", c.path)
		}
		<-answered
	}
	srv.Close()
	if l := logs.String(); !strings.Contains(l, "AI provider call failed\" context="+pathsHost+" provider=OpenAI") {
		t.Errorf("the log does not name the context: %s", l)
	}
}
