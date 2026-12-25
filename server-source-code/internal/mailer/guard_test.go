package mailer

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
)

func TestMain(m *testing.M) {
	newDialer = func(d time.Duration) *net.Dialer { return &net.Dialer{Timeout: d} }
	os.Exit(m.Run())
}

func testConfig(t *testing.T, addr string, mode TLSMode) Config {
	t.Helper()
	host, port := hostPort(t, addr)
	return Config{Host: host, Port: port, From: "a@example.com", TLSMode: mode, DialTimeout: 300 * time.Millisecond, SendTimeout: 300 * time.Millisecond}
}

var testMessage = Message{To: "b@example.com", Subject: "x", HTMLBody: "x"}

func TestSendUsesTheOutboundGuard(t *testing.T) {
	prev := newDialer
	newDialer = netguard.Dialer
	defer func() { newDialer = prev }()
	srv := newFakeServer(t, true, false)
	for _, mode := range []TLSMode{TLSModeNone, TLSModeStartTLS, TLSModeTLS, TLSModeAuto} {
		for _, host := range []string{"127.0.0.1", "localhost", "169.254.169.254"} {
			cfg := testConfig(t, srv.addr, mode)
			cfg.Host = host
			err := Send(context.Background(), cfg, testMessage)
			if !errors.Is(err, netguard.ErrBlockedAddress) {
				t.Errorf("%s %s: got %v, want ErrBlockedAddress", mode, host, err)
			}
		}
	}
}

func listener(t *testing.T, serve func(net.Conn)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(c)
		}
	}()
	return ln.Addr().String()
}

func TestPublicMessageIsTheSameForAnythingThatIsNotAMailServer(t *testing.T) {
	closed := func() string {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()
		return ln.Addr().String()
	}()
	targets := map[string]string{
		"closed port": closed,
		"ssh banner":  listener(t, func(c net.Conn) { _, _ = c.Write([]byte("SSH-2.0-secret-banner\r\n")); _ = c.Close() }),
		"silent":      listener(t, func(net.Conn) {}),
		"tls service": newFakeServer(t, false, true).addr,
	}
	for name, addr := range targets {
		for _, mode := range []TLSMode{TLSModeNone, TLSModeStartTLS, TLSModeTLS, TLSModeAuto} {
			start := time.Now()
			err := Send(context.Background(), testConfig(t, addr, mode), testMessage)
			var se *SendError
			if !errors.As(err, &se) {
				t.Fatalf("%s %s: got %v", name, mode, err)
			}
			if se.PublicMessage() != msgNoMail {
				t.Errorf("%s %s: %q", name, mode, se.PublicMessage())
			}
			if got := PublicError(err).Error(); strings.Contains(got, "secret-banner") || strings.Contains(got, "refused") {
				t.Errorf("%s %s: PublicError = %q", name, mode, got)
			}
			if time.Since(start) > 3*time.Second {
				t.Errorf("%s %s: took %s", name, mode, time.Since(start))
			}
		}
	}
}

func TestPublicMessageKeepsAMailServersAnswer(t *testing.T) {
	srv := newFakeServer(t, false, false)
	err := Send(context.Background(), testConfig(t, srv.addr, TLSModeStartTLS), testMessage)
	if got := PublicError(err).Error(); !strings.Contains(got, "does not advertise STARTTLS") {
		t.Fatalf("got %q", got)
	}
}
