package netguard

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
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
			if got := errors.Is(ValidateOutboundHost(tc.addr), ErrBlockedAddress); got != want {
				t.Errorf("block private %v: ValidateOutboundHost(%s) blocked = %v, want %v", on, tc.addr, got, want)
			}
			address := net.JoinHostPort(tc.addr, "25")
			if got := Dialer(time.Second).Control("tcp", address, nil) != nil; got != want {
				t.Errorf("block private %v: Dialer(%s) blocked = %v, want %v", on, tc.addr, got, want)
			}
			if got := DeploymentDialer(time.Second).Control("tcp", address, nil) != nil; got != (on && tc.whenPublic) {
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
	resp, err := DeploymentClient().Get(srv.URL)
	if err != nil {
		t.Fatalf("default: %v", err)
	}
	_ = resp.Body.Close()
	deploymentTransport.CloseIdleConnections()
	blockPrivateFor(t)
	if resp, err := DeploymentClient().Get(srv.URL); !errors.Is(err, ErrBlockedAddress) {
		if err == nil {
			_ = resp.Body.Close()
		}
		t.Fatalf("got %v, want ErrBlockedAddress", err)
	}
}
