package netguard

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"
)

func blockPrivateFor(t *testing.T) {
	t.Helper()
	SetBlockPrivate(true)
	t.Cleanup(func() { SetBlockPrivate(false) })
}

func TestPrivateAddresses(t *testing.T) {
	cases := []struct {
		addr       string
		blocked    bool
		whenPublic bool
	}{
		{"10.0.0.5", false, true},
		{"172.16.3.4", false, true},
		{"192.168.1.10", false, true},
		{"100.64.0.9", false, true},
		{"fd00::1", false, true},
		{"::ffff:10.0.0.5", false, true},
		{"64:ff9b::a00:5", false, true},
		{"64:ff9b::5db8:d822", false, false},
		{"93.184.216.34", false, false},
		{"2606:2800:220:1:248:1893:25c8:1946", false, false},
		{"127.0.0.1", true, true},
		{"169.254.169.254", true, true},
		{"64:ff9b::a9fe:a9fe", true, true},
		{"64:ff9b:1::a00:5", true, true},
		{"100.100.100.200", true, true},
		{"::ffff:100.100.100.200", true, true},
		{"192.0.0.192", true, true},
		{"fe80::1", true, true},
		{"fd00:ec2::254", true, true},
		{"0.0.0.0", true, true},
	}
	for _, on := range []bool{false, true} {
		SetBlockPrivate(on)
		for _, tc := range cases {
			want := tc.blocked
			if on {
				want = tc.whenPublic
			}
			if got := errors.Is(ValidateOutboundHost(context.Background(), tc.addr), ErrBlockedAddress); got != want {
				t.Errorf("block private %v: ValidateOutboundHost(%s) blocked = %v, want %v", on, tc.addr, got, want)
			}
			address := net.JoinHostPort(tc.addr, "25")
			if got := Dialer(time.Second).Control("tcp", address, nil) != nil; got != want {
				t.Errorf("block private %v: Dialer(%s) blocked = %v, want %v", on, tc.addr, got, want)
			}
			if got := DeploymentDialer(context.Background(), time.Second).Control("tcp", address, nil) != nil; got != (want && (on || tc.addr != "127.0.0.1")) {
				t.Errorf("block private %v: DeploymentDialer(%s) blocked = %v", on, tc.addr, got)
			}
		}
	}
	SetBlockPrivate(false)
}

func TestOperatorClientMayReachPrivateAddresses(t *testing.T) {
	blockPrivateFor(t)
	control := dialer(time.Second, ipBlocked).Control
	if err := control("tcp", "10.0.0.5:443", nil); err != nil {
		t.Fatalf("private address refused: %v", err)
	}
	if err := control("tcp", "127.0.0.1:443", nil); err == nil {
		t.Fatal("loopback allowed")
	}
}

func TestDialerChecksTheConnectTimeAddress(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	if _, err := Dialer(time.Second).DialContext(context.Background(), "tcp", net.JoinHostPort("localhost", port)); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("got %v, want ErrBlockedAddress", err)
	}
}

func TestDeploymentClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer srv.Close()
	resp, err := DeploymentClient(context.Background()).Get(srv.URL)
	if err != nil {
		t.Fatalf("default: %v", err)
	}
	_ = resp.Body.Close()
	deploymentTransport.CloseIdleConnections()
	blockPrivateFor(t)
	if resp, err := DeploymentClient(context.Background()).Get(srv.URL); !errors.Is(err, ErrBlockedAddress) {
		if err == nil {
			_ = resp.Body.Close()
		}
		t.Fatalf("got %v, want ErrBlockedAddress", err)
	}
}

func TestProxiedRequestsCheckTheDestination(t *testing.T) {
	hits := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits++; w.WriteHeader(http.StatusNoContent) }))
	defer proxy.Close()
	pu, _ := url.Parse(proxy.URL)
	get := func(raw string, refuse ...func(net.IP) bool) error {
		tr := newTransport(time.Second, refuse...)
		tr.Proxy = http.ProxyURL(pu)
		tr.DialContext = (&net.Dialer{}).DialContext
		defer tr.CloseIdleConnections()
		resp, err := (&http.Client{Transport: tr}).Get(raw)
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}
	for _, target := range []string{"http://127.0.0.1/x", "http://169.254.169.254/x", "http://metadata.google.internal/x"} {
		if err := get(target, ipBlocked, privateBlocked); !errors.Is(err, ErrBlockedAddress) {
			t.Errorf("%s: got %v, want ErrBlockedAddress", target, err)
		}
	}
	if hits != 0 {
		t.Fatalf("%d refused requests reached the proxy", hits)
	}
	if err := get("http://10.0.0.5/x", ipBlocked, privateBlocked); err != nil || hits != 1 {
		t.Fatalf("private destination by default: %v, %d hits", err, hits)
	}
	blockPrivateFor(t)
	if err := get("http://10.0.0.5/x", ipBlocked, privateBlocked); !errors.Is(err, ErrBlockedAddress) || hits != 1 {
		t.Fatalf("private destination with the switch on: %v, %d hits", err, hits)
	}
}

func TestMailRelayOnTheServerItself(t *testing.T) {
	t.Cleanup(func() { Configure(false, true) })
	check := func(name, addr string, port int, want error) {
		t.Helper()
		if err := ValidateMailServer(context.Background(), addr, port); err != want {
			t.Errorf("%s: ValidateMailServer(%s, %d) = %v, want %v", name, addr, port, err, want)
		}
		if err := MailDialer(context.Background(), time.Second).Control("tcp", net.JoinHostPort(addr, strconv.Itoa(port)), nil); err != want {
			t.Errorf("%s: MailDialer(%s, %d) = %v, want %v", name, addr, port, err, want)
		}
	}
	for _, mode := range []struct {
		name                string
		block, multi, opens bool
	}{
		{"self-hosted", false, false, true},
		{"multi-context with an explicit false", false, true, false},
		{"private addresses refused", true, false, false},
		{"multi-context", true, true, false},
	} {
		Configure(mode.block, mode.multi)
		onMail, onOther := ErrBlockedAddress, ErrBlockedAddress
		if mode.opens {
			onMail, onOther = nil, ErrMailPort
		}
		for _, addr := range []string{"127.0.0.1", "127.8.9.10", "::1", "::ffff:127.0.0.1"} {
			for _, port := range []int{25, 465, 587, 2525} {
				check(mode.name, addr, port, onMail)
			}
			for _, port := range []int{22, 5432, 6379, 0} {
				check(mode.name, addr, port, onOther)
			}
			if err := Dialer(time.Second).Control("tcp", net.JoinHostPort(addr, "25"), nil); !errors.Is(err, ErrBlockedAddress) {
				t.Errorf("%s: a webhook may reach %s:25", mode.name, addr)
			}
		}
		for _, addr := range []string{"0.0.0.0", "::", "169.254.169.254", "fe80::1", "fd00:ec2::254", "64:ff9b::7f00:1", "64:ff9b:1::7f00:1"} {
			check(mode.name, addr, 25, ErrBlockedAddress)
		}
	}
	if !errors.Is(ErrMailPort, ErrBlockedAddress) {
		t.Error("ErrMailPort must count as a blocked address")
	}
	Configure(false, false)
	if err := ValidateMailServer(context.Background(), "localhost", 25); err != nil {
		t.Errorf("localhost:25: %v", err)
	}
	if err := ValidateMailServer(context.Background(), "localhost", 5432); err != ErrMailPort {
		t.Errorf("localhost:5432: %v", err)
	}
}
