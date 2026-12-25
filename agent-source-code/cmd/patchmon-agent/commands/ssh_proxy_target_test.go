package commands

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestOwnTargets(t *testing.T) {
	t.Parallel()

	own, err := ownAddresses()
	if err != nil {
		t.Fatal(err)
	}
	var iface netip.Addr
	for a := range own {
		if !a.IsLoopback() && !a.IsLinkLocalUnicast() {
			iface = a
			break
		}
	}
	addr := netip.MustParseAddr
	tests := []struct {
		name    string
		answers []netip.Addr
		want    []netip.Addr
	}{
		{"loopback v4", []netip.Addr{addr("127.0.0.1")}, []netip.Addr{addr("127.0.0.1")}},
		{"debian host name", []netip.Addr{addr("127.0.1.1")}, []netip.Addr{addr("127.0.1.1")}},
		{"loopback v6", []netip.Addr{addr("::1")}, []netip.Addr{addr("::1")}},
		{"mapped loopback", []netip.Addr{addr("::ffff:127.0.0.1")}, []netip.Addr{addr("127.0.0.1")}},
		{"another machine", []netip.Addr{addr("192.0.2.10")}, nil},
		{"public address behind NAT", []netip.Addr{addr("203.0.113.9")}, nil},
		{"unspecified", []netip.Addr{addr("0.0.0.0")}, nil},
		{"own among others", []netip.Addr{addr("192.0.2.10"), addr("127.0.0.1")}, []netip.Addr{addr("127.0.0.1")}},
	}
	if iface.IsValid() {
		tests = append(tests, struct {
			name    string
			answers []netip.Addr
			want    []netip.Addr
		}{"interface address", []netip.Addr{iface}, []netip.Addr{iface}})
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ownTargets(context.Background(), "name", func(context.Context, string, string) ([]netip.Addr, error) { return tc.answers, nil })
			if len(tc.want) == 0 {
				if !errors.Is(err, errNotOwnAddress) {
					t.Fatalf("got %v, %v; want errNotOwnAddress", got, err)
				}
				return
			}
			if err != nil || len(got) != len(tc.want) || got[0] != tc.want[0] {
				t.Fatalf("got %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestDialOwnSSHRefusesAnotherMachine(t *testing.T) {
	t.Parallel()
	start := time.Now()
	_, err := dialOwnSSH("192.0.2.10", 22, &ssh.ClientConfig{HostKeyCallback: ssh.FixedHostKey(agentTestPublicKey(t))})
	if !errors.Is(err, errNotOwnAddress) {
		t.Fatalf("got %v, want errNotOwnAddress", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("the target was dialled before it was refused")
	}
}

func TestDialOwnSSHReachesLocalhost(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	accepted := make(chan struct{})
	go func() {
		if c, err := ln.Accept(); err == nil {
			close(accepted)
			_ = c.Close()
		}
	}()
	_, err = dialOwnSSH("localhost", ln.Addr().(*net.TCPAddr).Port, &ssh.ClientConfig{HostKeyCallback: ssh.FixedHostKey(agentTestPublicKey(t))})
	if err == nil || errors.Is(err, errNotOwnAddress) {
		t.Fatalf("got %v, want a handshake error", err)
	}
	select {
	case <-accepted:
	case <-time.After(5 * time.Second):
		t.Fatal("localhost was not dialled")
	}
}
