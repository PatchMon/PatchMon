package commands

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"golang.org/x/net/http/httpproxy"
)

// http.ProxyFromEnvironment reads the environment once per process, so the test
// re-reads it on every request through the same parser the standard library uses.
func proxyFromLiveEnvironment(req *http.Request) (*url.URL, error) {
	return httpproxy.FromEnvironment().ProxyFunc()(req.URL)
}

func TestVersionCheckClientHonoursEnvironmentProxy(t *testing.T) {
	const (
		proxiedHost = "patchmon.example.test"
		directHost  = "direct.example.test"
	)

	var proxyHits, originHits atomic.Int32
	var proxiedFor atomic.Value
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		proxiedFor.Store(r.URL.String())
		_, _ = w.Write([]byte(`{}`))
	}))
	defer proxy.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		originHits.Add(1)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer origin.Close()

	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", directHost)
	t.Setenv("REQUEST_METHOD", "")

	hc := newVersionCheckClient(false, proxyFromLiveEnvironment)
	transport, ok := hc.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport is %T, want *http.Transport", hc.Transport)
	}
	defer transport.CloseIdleConnections()
	// Neither test host resolves; only a direct dial to directHost is redirected to the origin.
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == directHost+":80" {
			addr = origin.Listener.Addr().String()
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}

	get := func(target string) {
		t.Helper()
		resp, err := hc.Get(target)
		if err != nil {
			t.Fatalf("GET %s: %v", target, err)
		}
		if err := resp.Body.Close(); err != nil {
			t.Fatalf("close body: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: status %d", target, resp.StatusCode)
		}
	}

	proxiedURL := "http://" + proxiedHost + "/api/v1/hosts/agent/version"
	get(proxiedURL)
	if proxyHits.Load() != 1 || originHits.Load() != 0 {
		t.Fatalf("with HTTP_PROXY set: proxy hits = %d, origin hits = %d, want 1 and 0", proxyHits.Load(), originHits.Load())
	}
	if got, _ := proxiedFor.Load().(string); got != proxiedURL {
		t.Fatalf("proxy was asked for %q, want %q", got, proxiedURL)
	}

	get("http://" + directHost + "/api/v1/hosts/agent/version")
	if proxyHits.Load() != 1 || originHits.Load() != 1 {
		t.Fatalf("for a NO_PROXY host: proxy hits = %d, origin hits = %d, want 1 and 1", proxyHits.Load(), originHits.Load())
	}
}

func TestVersionCheckClientKeepsTLSAndTimeoutSettings(t *testing.T) {
	for _, skipVerify := range []bool{false, true} {
		hc := newVersionCheckClient(skipVerify, http.ProxyFromEnvironment)
		if hc.Timeout != versionCheckTimeout {
			t.Fatalf("skipVerify=%v: timeout = %v, want %v", skipVerify, hc.Timeout, versionCheckTimeout)
		}
		transport, ok := hc.Transport.(*http.Transport)
		if !ok {
			t.Fatalf("skipVerify=%v: transport is %T, want *http.Transport", skipVerify, hc.Transport)
		}
		if transport.Proxy == nil {
			t.Fatalf("skipVerify=%v: transport has no proxy function", skipVerify)
		}
		insecure := transport.TLSClientConfig != nil && transport.TLSClientConfig.InsecureSkipVerify
		if insecure != skipVerify {
			t.Fatalf("skipVerify=%v: InsecureSkipVerify = %v", skipVerify, insecure)
		}
	}
}
