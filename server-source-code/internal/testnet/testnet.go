// Package testnet keeps test binaries away from real services. Only tests import it.
package testnet

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

var current atomic.Pointer[http.RoundTripper]

type transport struct{ local *http.Transport }

func (t *transport) RoundTrip(r *http.Request) (*http.Response, error) {
	return Current().RoundTrip(r)
}

func (t *transport) CloseIdleConnections() { t.local.CloseIdleConnections() }

// Local refuses every name that the hosts file does not know, and every other address than this machine for clients
// that use http.DefaultTransport. Call it from TestMain, before anything runs.
func Local() {
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		_ = os.Unsetenv(k)
	}
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, fmt.Errorf("testnet: tests look up no names")
	}}
	d := &net.Dialer{Timeout: 10 * time.Second}
	local := &http.Transport{ForceAttemptHTTP2: true, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if ip := net.ParseIP(host); err != nil || (host != "localhost" && !ip.IsLoopback()) {
			return nil, fmt.Errorf("testnet: tests do not call %s", addr)
		}
		return d.DialContext(ctx, network, addr)
	}}
	var rt http.RoundTripper = local
	current.Store(&rt)
	http.DefaultTransport = &transport{local: local}
}

// Main is the TestMain of a package without a database.
func Main(m *testing.M) int {
	Local()
	return m.Run()
}

// Current is what http.DefaultTransport does now.
func Current() http.RoundTripper { return *current.Load() }

// Stub answers for http.DefaultTransport until restore. Unlike setting that variable, it is safe while a request runs in the background.
func Stub(rt http.RoundTripper) (restore func()) {
	before := current.Swap(&rt)
	return func() { current.Store(before) }
}

// Pin replaces the host name in a URL by its address, for a database that is needed after Local.
func Pin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.Hostname() == "localhost" || net.ParseIP(u.Hostname()) != nil {
		return raw
	}
	ips, err := net.LookupHost(u.Hostname())
	if err != nil || len(ips) == 0 {
		return raw
	}
	port := u.Port()
	if port == "" {
		port = "5432"
	}
	u.Host = net.JoinHostPort(ips[0], port)
	return u.String()
}
