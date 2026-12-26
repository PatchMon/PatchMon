package mailer

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
)

// dropsAfter answers like a mail server until it gets command, then runs end.
func dropsAfter(t *testing.T, command string, end func(net.Conn)) string {
	return listener(t, func(c net.Conn) {
		defer func() { _ = c.Close() }()
		r := bufio.NewReader(c)
		reply := "220 mail.example ESMTP"
		for {
			if _, err := c.Write([]byte(reply + "\r\n")); err != nil {
				return
			}
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			switch {
			case strings.HasPrefix(line, command):
				end(c)
				return
			case strings.HasPrefix(line, "EHLO"):
				reply = "250-mail.example\r\n250-STARTTLS\r\n250 AUTH PLAIN"
			default:
				reply = "250 OK"
			}
		}
	})
}

func TestPublicErrorAfterTheGreeting(t *testing.T) {
	reset := func(c net.Conn) { _ = c.(*net.TCPConn).SetLinger(0) }
	silent := func(net.Conn) { time.Sleep(700 * time.Millisecond) }
	say := func(s string) func(net.Conn) {
		return func(c net.Conn) { _, _ = c.Write([]byte(s + "\r\n")) }
	}
	for _, c := range []struct {
		name, command string
		mode          TLSMode
		end           func(net.Conn)
		want          string
	}{
		{"STARTTLS reset", "STARTTLS", TLSModeStartTLS, reset, "smtp starttls: " + msgBroken},
		{"STARTTLS then no TLS", "STARTTLS", TLSModeAuto, say("220 go\r\nnot tls at all"), "smtp starttls: " + msgBroken},
		{"AUTH reset", "AUTH", TLSModeNone, reset, "smtp auth: " + msgBroken},
		{"AUTH refused", "AUTH", TLSModeNone, say("535 5.7.8 no"), `smtp auth: 535 "5.7.8 no"`},
		{"MAIL reset", "MAIL", TLSModeNone, reset, "smtp send: " + msgBroken},
		{"RCPT silent", "RCPT", TLSModeNone, silent, "smtp send: " + msgBroken},
		{"RCPT closed", "RCPT", TLSModeNone, func(net.Conn) {}, "smtp send: " + msgBroken},
		{"RCPT refused", "RCPT", TLSModeNone, say("550 no such user"), `smtp send: 550 "no such user"`},
	} {
		cfg := testConfig(t, dropsAfter(t, c.command, c.end), c.mode)
		cfg.AllowInsecureAuth = true
		if c.command == "AUTH" {
			cfg.Username, cfg.Password = "u", "p"
		}
		err := Send(context.Background(), cfg, testMessage)
		if err == nil {
			t.Errorf("%s: sent", c.name)
			continue
		}
		if got := PublicError(err).Error(); got != c.want {
			t.Errorf("%s: %q, want %q (raw %v)", c.name, got, c.want, err)
		}
	}
}

func TestPublicErrorPassesOnlyRepliesAndOwnTexts(t *testing.T) {
	reply := &textproto.Error{Code: 535, Msg: "5.7.8 no"}
	for _, c := range []struct {
		err  error
		want string
	}{
		{reply, reply.Error()},
		{errors.New("server does not advertise STARTTLS"), "server does not advertise STARTTLS"},
		{errors.New("535 mail.internal is not a reply"), msgBroken},
		{errors.New("smtp: server doesn't support AUTH"), msgBroken},
		{textproto.ProtocolError("short response: mail.internal"), msgBroken},
		{errors.New("something new at mail.internal"), msgBroken},
	} {
		for _, stage := range []Stage{StageStartTLS, StageAuth, StageSend} {
			if got := (&SendError{Stage: stage, Err: c.err}).PublicMessage(); got != c.want {
				t.Errorf("%s %v: %q, want %q", stage, c.err, got, c.want)
			}
		}
	}
}

func TestPublicErrorNamesTheCertificateFault(t *testing.T) {
	defer func(prev func(*tls.Config)) { testTLSOverride = prev }(testTLSOverride)
	srv := newFakeServer(t, true, false)
	leaf, err := x509.ParseCertificate(srv.tlsConfig.Certificates[0].Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	trusted := x509.NewCertPool()
	trusted.AddCert(leaf)
	for want, set := range map[string]func(*tls.Config){
		msgCertAuthority: func(c *tls.Config) { c.RootCAs = x509.NewCertPool() },
		msgCertName:      func(c *tls.Config) { c.RootCAs, c.ServerName = trusted, "mail.internal" },
		msgCertExpired: func(c *tls.Config) {
			c.RootCAs, c.Time = trusted, func() time.Time { return time.Now().Add(48 * time.Hour) }
		},
	} {
		testTLSOverride = set
		err := Send(context.Background(), testConfig(t, srv.addr, TLSModeStartTLS), testMessage)
		if err == nil {
			t.Fatalf("sent despite %q", want)
		}
		if got := PublicError(err).Error(); got != "smtp starttls: "+want {
			t.Errorf("got %q, want %q (raw %v)", got, want, err)
		}
	}
}

func TestStoredError(t *testing.T) {
	const noMail = "smtp dial: " + msgNoMail
	for in, want := range map[string]string{
		"smtp dial: dial tcp 10.0.0.9:25: connect: connection refused":                        noMail,
		`smtp dial: short response: "SSH-2.0-OpenSSH_9.6"`:                                    noMail,
		"smtp dial: " + netguard.ErrMailPort.Error():                                          "smtp dial: " + netguard.ErrMailPort.Error(),
		"smtp send: read tcp 127.0.0.1:63814->10.0.0.9:25: read: connection reset by peer":    "smtp send: " + msgBroken,
		"smtp send: write tcp 127.0.0.1:63814->10.0.0.9:25: use of closed network connection": "smtp send: " + msgBroken,
		"smtp auth: EOF": "smtp auth: " + msgBroken,
		"smtp starttls: remote error: tls: handshake failure":                                                                                     "smtp starttls: " + msgBroken,
		"smtp starttls: server does not advertise STARTTLS":                                                                                       "smtp starttls: server does not advertise STARTTLS",
		"smtp auth: 535 5.7.8 bad":                                                                                                                "smtp auth: 535 5.7.8 bad",
		"smtp auth: unencrypted connection":                                                                                                       "smtp auth: unencrypted connection",
		"smtp auth: server offers no supported AUTH mechanism (offered: NTLM; supported: PLAIN, LOGIN)":                                           "smtp auth: server offers no supported AUTH mechanism (offered: NTLM; supported: PLAIN, LOGIN)",
		"smtp validate: port 99999 out of range":                                                                                                  "smtp validate: port 99999 out of range",
		"smtp starttls: tls: failed to verify certificate: x509: certificate signed by unknown authority":                                         "smtp starttls: " + msgCertAuthority,
		"smtp starttls: tls: failed to verify certificate: x509: certificate is valid for a.internal, not mail.example":                           "smtp starttls: " + msgCertName,
		"smtp starttls: tls: failed to verify certificate: x509: cannot validate certificate for 10.0.0.9 because it doesn't contain any IP SANs": "smtp starttls: " + msgCertName,
		"smtp starttls: x509: certificate has expired or is not yet valid: current time 2026-12-25T00:00:00Z is after 2026-01-01T00:00:00Z":       "smtp starttls: " + msgCertExpired,
		"smtp starttls: x509: failed to load system roots and no roots provided; open /etc/ssl/cert.pem: no such file or directory":               "smtp starttls: " + msgCertInvalid,
		"dial tcp: lookup mail.internal on 127.0.0.11:53: no such host":                                                                           noMail,
		"read tcp 172.18.0.4:55428->10.0.0.9:25: i/o timeout":                                                                                     noMail,
		"EOF":                            noMail,
		`short response: "HTTP/1.1 400"`: noMail,
		"tls: first record does not look like a TLS handshake": noMail,
		"remote error: tls: unrecognized name":                 noMail,
		"535 5.7.8 authentication failed":                      "535 5.7.8 authentication failed",
		"send: read tcp":                                       "send: read tcp",
		"webhook status 404":                                   "webhook status 404",
	} {
		got := StoredError(in)
		if got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
		if again := StoredError(got); again != got {
			t.Errorf("%q changes when read twice: %q", got, again)
		}
	}
	blocked := PublicError(&SendError{Stage: StageDial, Err: netguard.ErrBlockedAddress}).Error()
	if got := StoredError(blocked); got != blocked {
		t.Errorf("got %q", got)
	}
}
