package workspace

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
)

func TestTheAddressCheck(t *testing.T) {
	r := newRig(t, rigOptions{})
	c := r.api.checks
	viaServer := c.probe
	start := func() answer {
		t.Helper()
		return r.want(r.as("root", http.MethodPost, "/address-checks", map[string]string{"address": acmeHost}), http.StatusOK, "")
	}
	open := func(link, host string) *httptest.ResponseRecorder {
		t.Helper()
		return r.send(host, "", http.MethodGet, strings.TrimPrefix(link, "https://"+acmeHost), nil)
	}
	c.probe = func(context.Context, string) (string, error) {
		return "", &net.OpError{Op: "dial", Err: errors.New("no route")}
	}
	k := start().Check
	if k.State != "waiting" || k.Problem != problemConnect || k.Message == "" || !strings.HasPrefix(k.Link, "https://"+acmeHost+engine.AddressCheckPath) {
		t.Fatalf("behind a router: %+v", k)
	}
	get := func(id string) answer {
		t.Helper()
		return r.want(r.as("root", http.MethodGet, "/address-checks/"+id, nil), http.StatusOK, "")
	}
	for _, host := range []string{"", mainHost, "beta.example.test"} {
		if rec := open(k.Link, host); rec.Code != http.StatusMisdirectedRequest {
			t.Errorf("reached as %q: %d", host, rec.Code)
		}
		if got := get(k.ID).Check; got.State != "waiting" {
			t.Errorf("reached as %q: %+v", host, got)
		}
	}
	if rec := open(k.Link, acmeHost); rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Errorf("opened in a browser: %d %v", rec.Code, rec.Header())
	}
	if got := get(k.ID).Check; got.State != "passed" || got.Problem != "" {
		t.Errorf("after the browser: %+v", got)
	}
	open(k.Link, mainHost)
	if got := get(k.ID).Check; got.State != "passed" {
		t.Errorf("a passed check was taken back: %+v", got)
	}

	c.probe = viaServer
	if got := start().Check; got.State != "passed" || got.Problem != "" {
		t.Errorf("reached by the server itself: %+v", got)
	}
	c.probe = func(context.Context, string) (string, error) { return "<html>another site</html>", nil }
	if got := start().Check; got.State != "waiting" || got.Problem != problemWrongServer {
		t.Errorf("another server answers: %+v", got)
	}
	for name, proxy := range map[string]struct {
		does     func(*http.Request)
		finished bool
	}{
		"keeps the name to itself":              {func(req *http.Request) { req.Header.Set("X-Forwarded-Host", mainHost) }, false},
		"drops the visitor's header":            {func(req *http.Request) { req.Header.Del("X-Forwarded-Host") }, true},
		"lets the visitor's header through":     {func(*http.Request) {}, false},
		"the same, and hides the name":          {func(req *http.Request) { req.Host = "patchmon:3000" }, false},
		"adds the name to the visitor's header": {func(req *http.Request) { req.Header.Set("X-Forwarded-Host", forgedName+", "+acmeHost) }, true},
	} {
		c.probe = r.through(proxy.does)
		got := start().Check
		if proxy.finished {
			if got.State != "passed" {
				t.Errorf("a proxy that %s: %+v", name, got)
			}
			continue
		}
		if got.State != "waiting" || got.Problem != problemWrongHost || !strings.Contains(got.Message, "X-Forwarded-Host") {
			t.Errorf("a proxy that %s: %+v", name, got)
		}
		if name == "keeps the name to itself" {
			continue
		}
		if rec := open(got.Link, acmeHost); rec.Code != http.StatusMisdirectedRequest {
			t.Errorf("a browser behind a proxy that %s: %d", name, rec.Code)
		}
		if after := get(got.ID).Check; after.State != "waiting" || after.Problem != problemWrongHost {
			t.Errorf("a browser changed the answer about a proxy that %s: %+v", name, after)
		}
		r.want(r.as("root", http.MethodPost, "", createBody("Acme Ltd", acmeHost, got.ID)), http.StatusConflict, "check_missing")
	}

	for name, rec := range map[string]*httptest.ResponseRecorder{
		"unknown token": r.send(acmeHost, "", http.MethodGet, engine.AddressCheckPath+"x", nil),
		"no token":      r.send(acmeHost, "", http.MethodGet, engine.AddressCheckPath, nil),
	} {
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	if rec := r.send(acmeHost, "", http.MethodPost, strings.TrimPrefix(k.Link, "https://"+acmeHost), nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", rec.Code)
	}
	c.now = func() time.Time { return time.Now().Add(checkLifetime) }
	r.want(r.as("root", http.MethodGet, "/address-checks/"+k.ID, nil), http.StatusNotFound, "check_not_found")
	if rec := open(k.Link, acmeHost); rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "address check") {
		t.Errorf("after its time, like any other path: %d %s", rec.Code, rec.Body)
	}
}

func TestChecksAreLimited(t *testing.T) {
	c := newChecks()
	first := c.add(acmeHost)
	for range checksKept {
		c.add(acmeHost)
	}
	if _, ok := c.get(first.ID); ok || len(c.list) != checksKept {
		t.Errorf("%d checks kept", len(c.list))
	}
}

func TestWhyTheServerCouldNotOpenTheAddress(t *testing.T) {
	for want, err := range map[string]error{
		problemDNS:         &net.DNSError{IsNotFound: true},
		problemBlocked:     netguard.ErrBlockedAddress,
		problemCertificate: &tls.CertificateVerificationError{Err: errors.New("expired")},
		problemConnect:     context.DeadlineExceeded,
	} {
		if got := classify(err); got != want {
			t.Errorf("%v: %s, want %s", err, got, want)
		}
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer srv.Close()
	if _, err := probe(context.Background(), srv.URL); classify(err) != problemBlocked {
		t.Errorf("an address on the server itself: %v", err)
	}
}

func TestFirstPasswordsMeetEveryRule(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		p, err := randomPassword(passwordLength)
		if err != nil || len(p) != passwordLength || seen[p] || strings.ContainsAny(p, "0O1lI \"'") {
			t.Fatalf("%q %v", p, err)
		}
		for _, kind := range []string{"ABCDEFGHJKLMNPQRSTUVWXYZ", "abcdefghijkmnpqrstuvwxyz", "23456789", "-+=.:"} {
			if !strings.ContainsAny(p, kind) {
				t.Errorf("%q has none of %s", p, kind)
			}
		}
		seen[p] = true
	}
}

func TestRoomForWorkspaces(t *testing.T) {
	for _, tc := range []struct{ allowed, main, each, want int }{{97, 35, 5, 10}, {397, 35, 5, 70}, {40, 35, 5, 0}, {97, 35, 10, 5}} {
		if got := roomFor(tc.allowed, tc.main, tc.each); got != tc.want {
			t.Errorf("%+v: %d", tc, got)
		}
	}
}
