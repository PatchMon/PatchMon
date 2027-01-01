package license

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func answering(status int, contentType, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/health" {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		w.Header().Set("Content-Type", contentType)
		if status == http.StatusFound {
			w.Header().Set("Location", "/blocked")
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func TestClientReachTellsTheAnswersApart(t *testing.T) {
	cases := []struct {
		name    string
		handler http.HandlerFunc
		want    ReachState
	}{
		{"healthy", answering(200, "application/json", `{"status":"ok"}`), ReachOK},
		{"rate limited", answering(429, "application/problem+json", `{"code":"rate_limited","status":429}`), ReachOK},
		{"service unavailable", answering(503, "application/problem+json", `{"code":"service_unavailable","status":503}`), ReachFailing},
		{"bad gateway page", answering(502, "text/html", `<html></html>`), ReachFailing},
		{"block page", answering(200, "text/html", `<html>Blocked</html>`), ReachNoAnswer},
		{"refused by a filter", answering(403, "text/html", `<html>Blocked</html>`), ReachNoAnswer},
		{"redirected to a sign-in page", answering(302, "text/html", ""), ReachNoAnswer},
		{"some other JSON", answering(200, "application/json", `{"hello":"world"}`), ReachNoAnswer},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(c.handler)
			defer srv.Close()
			got, err := newClient(Config{ServerURL: srv.URL, allowLocalHTTP: true}).reach(context.Background())
			if got != c.want || (err == nil) != (c.want == ReachOK) {
				t.Fatalf("got %s %v, want %s", got, err, c.want)
			}
		})
	}
}

func TestClientReachWithoutAnAnswer(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer slow.Close()
	defer close(release)
	selfSigned := httptest.NewTLSServer(answering(200, "application/json", `{"status":"ok"}`))
	defer selfSigned.Close()
	noName := &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.DNSError{Err: "no such host", Name: "licence.example.test", IsNotFound: true}
	}}}
	cases := []struct {
		name string
		url  string
		http *http.Client
		wait time.Duration
		want ReachState
	}{
		{"nothing listens", gone.URL, nil, 30 * time.Second, ReachNoAnswer},
		{"times out", slow.URL, nil, 200 * time.Millisecond, ReachNoAnswer},
		{"name not found", "https://licence.example.test", noName, 30 * time.Second, ReachNoAnswer},
		{"certificate not trusted", selfSigned.URL, nil, 30 * time.Second, ReachUntrusted},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cl := newClient(Config{ServerURL: c.url, allowLocalHTTP: true})
			if c.http != nil {
				cl.http = c.http
			}
			ctx, cancel := context.WithTimeout(context.Background(), c.wait)
			defer cancel()
			if got, err := cl.reach(ctx); got != c.want || err == nil {
				t.Fatalf("got %s %v, want %s", got, err, c.want)
			}
		})
	}
}

func TestClientReachTellsAWrongClockFromAnUntrustedCertificate(t *testing.T) {
	srv := httptest.NewTLSServer(answering(200, "application/json", `{"status":"ok"}`))
	defer srv.Close()
	valid := srv.Certificate()
	for name, c := range map[string]struct {
		now  time.Time
		want ReachState
	}{
		"right clock": {valid.NotBefore.Add(time.Hour), ReachOK},
		"clock ahead": {valid.NotAfter.Add(time.Hour), ReachClock},
		"clock slow":  {valid.NotBefore.Add(-time.Hour), ReachClock},
	} {
		cl := newClient(Config{ServerURL: srv.URL, allowLocalHTTP: true})
		cl.http = srv.Client()
		cl.http.Transport.(*http.Transport).TLSClientConfig.Time = func() time.Time { return c.now }
		cl.http.CloseIdleConnections()
		if got, err := cl.reach(context.Background()); got != c.want || (err == nil) != (c.want == ReachOK) {
			t.Errorf("%s: got %s %v, want %s", name, got, err, c.want)
		}
	}
}

func reachService(t *testing.T, cfg Config) (*Service, context.Context) {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	kr, _ := testKey(t)
	return NewService(store.NewLicenseStore(d), kr, nil, cfg, nil), hostctx.WithDB(context.Background(), d)
}

func TestReachWithoutAskingTheNetwork(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	defer srv.Close()
	cases := []struct {
		name string
		cfg  Config
		want ReachState
	}{
		{"off", Config{ServerURL: srv.URL, allowLocalHTTP: true}, ReachOff},
		{"off with a bad address", Config{ServerURL: "http://127.0.0.1:9"}, ReachOff},
		{"not https", Config{ServerURL: srv.URL, Online: true}, ReachBadAddress},
		{"no host", Config{ServerURL: "https://", Online: true}, ReachBadAddress},
	}
	for _, c := range cases {
		svc, ctx := reachService(t, c.cfg)
		if got, err := svc.Reach(ctx); err != nil || got != c.want {
			t.Errorf("%s: got %s %v, want %s", c.name, got, err, c.want)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("%d calls to a server that must not be contacted", calls.Load())
	}
}

func TestReachIsSharedAndKeptForAShortTime(t *testing.T) {
	var calls atomic.Int32
	var down atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		time.Sleep(50 * time.Millisecond)
		if down.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()
	svc, ctx := reachService(t, Config{ServerURL: srv.URL, Online: true, allowLocalHTTP: true})
	now := time.Now()
	svc.now = func() time.Time { return now }
	expect := func(want ReachState, wantCalls int32) {
		t.Helper()
		if got, err := svc.Reach(ctx); err != nil || got != want || calls.Load() != wantCalls {
			t.Fatalf("got %s %v after %d calls, want %s after %d", got, err, calls.Load(), want, wantCalls)
		}
	}

	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if got, err := svc.Reach(ctx); err != nil || got != ReachOK {
				t.Errorf("together: got %s %v", got, err)
			}
		})
	}
	wg.Wait()
	expect(ReachOK, 1)

	down.Store(true)
	now = now.Add(reachOKFor - time.Second)
	expect(ReachOK, 1)
	now = now.Add(2 * time.Second)
	expect(ReachFailing, 2)
	down.Store(false)
	now = now.Add(reachProblemFor - time.Second)
	expect(ReachFailing, 2)
	now = now.Add(2 * time.Second)
	expect(ReachOK, 3)
	now = now.Add(-time.Hour)
	expect(ReachOK, 4)
}

func TestReachGivesUpAfterItsOwnTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	svc, ctx := reachService(t, Config{ServerURL: srv.URL, Online: true, allowLocalHTTP: true})
	svc.reachTimeout = 100 * time.Millisecond
	start := time.Now()
	if got, err := svc.Reach(ctx); err != nil || got != ReachNoAnswer {
		t.Fatalf("got %s %v", got, err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("took %s", took)
	}
}

func TestPatchMonCloudIsNotAskedToReachTheService(t *testing.T) {
	for name, cfg := range map[string]Config{"admin mode": {AdminMode: true}, "contexts": {MultiContext: true}} {
		cfg.ServerURL, cfg.Online = "https://licence.example.test", true
		svc, ctx := reachService(t, cfg)
		var fe *FlowError
		if _, err := svc.Reach(ctx); !errors.As(err, &fe) || fe.Status != http.StatusForbidden || fe.Code != "license_managed" {
			t.Errorf("%s: got %v", name, err)
		}
		st, err := svc.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.Services != nil || st.OfflineFiles {
			t.Errorf("%s: status names services %v, offline files %v", name, st.Services, st.OfflineFiles)
		}
	}
}

func TestStatusNamesTheAddressesToOpen(t *testing.T) {
	at := func(scheme, host, port string) *ServiceAddress {
		return &ServiceAddress{Scheme: scheme, Host: host, Port: port}
	}
	cases := []struct {
		url, cveURL  string
		licence, cve *ServiceAddress
	}{
		{DefaultServerURL, "https://cve.example.test", at("https", "license.verify.patchmon.cloud", "443"), at("https", "cve.example.test", "443")},
		{"https://licence.example.test:8443", "http://cve.example.test:8080", at("https", "licence.example.test", "8443"), at("http", "cve.example.test", "8080")},
		{"http://127.0.0.1:9", "not an address", at("https", "license.verify.patchmon.cloud", "443"), nil},
		{"https://user:secret@licence.example.test/base", "https://user:secret@cve.example.test/x", at("https", "licence.example.test", "443"), at("https", "cve.example.test", "443")},
	}
	t.Cleanup(func() { RegisterCVEService(nil) })
	for _, c := range cases {
		RegisterCVEService(func() string { return c.cveURL })
		svc, ctx := reachService(t, Config{ServerURL: c.url, Online: true})
		st, err := svc.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if want := (&StatusServices{Licence: c.licence, CVE: c.cve}); !reflect.DeepEqual(st.Services, want) {
			t.Errorf("%s, %s: got %+v %+v", c.url, c.cveURL, st.Services.Licence, st.Services.CVE)
		}
	}
	RegisterCVEService(nil)
	if got := (Config{ServerURL: DefaultServerURL}).services(); got.CVE != nil {
		t.Errorf("without CVE scanning: got %+v", got.CVE)
	}
}

func TestOfflineFilesFollowTheCompiledKeyring(t *testing.T) {
	compiled, err := CompiledKeyring()
	if err != nil {
		t.Fatal(err)
	}
	hasOffline := slices.ContainsFunc(productionKeys, func(k licfmt.Key) bool { return k.Class == licfmt.ClassOffline })
	if !devBuild && offlineFiles(compiled) != hasOffline {
		t.Errorf("compiled keyring: offline files %v, holds an offline key %v", offlineFiles(compiled), hasOffline)
	}
	key := productionKeys[0].PublicKey
	for class, want := range map[licfmt.Class]bool{licfmt.ClassOnline: false, licfmt.ClassOffline: true, licfmt.ClassDev: true} {
		kr, err := licfmt.NewKeyring(licfmt.Key{Kid: "unit-1", Class: class, PublicKey: key})
		if err != nil {
			t.Fatal(err)
		}
		if got := offlineFiles(kr); got != want {
			t.Errorf("%s key: got %v, want %v", class, got, want)
		}
	}
	svc, ctx := reachService(t, Config{ServerURL: DefaultServerURL, Online: true})
	st, err := svc.Status(ctx)
	if err != nil || !st.OfflineFiles {
		t.Fatalf("status with an offline key: %+v %v", st, err)
	}
}

func TestReachAnswerHoldsNoErrorText(t *testing.T) {
	svc, ctx := reachService(t, Config{ServerURL: "https://licence.example.test", Online: true})
	svc.client.http = &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("internal detail 10.1.2.3")
	}}}
	state, err := svc.Reach(ctx)
	if err != nil || state != ReachNoAnswer || strings.Contains(string(state), "10.1.2.3") {
		t.Fatalf("got %q %v", state, err)
	}
}
