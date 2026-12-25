package mailer

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestAnEndlessReplyIsCutOff(t *testing.T) {
	const serverStops, tooMuch = 64 << 20, 32 << 20
	cert := selfSignedTLS(t)
	withSkipVerify(t, func() {
		for name, first := range map[string]string{
			"one line":   "220 " + strings.Repeat("x", 4096),
			"many lines": strings.Repeat("220-"+strings.Repeat("x", 60)+"\r\n", 64),
		} {
			for _, mode := range []TLSMode{TLSModeNone, TLSModeTLS, TLSModeAuto} {
				var sent atomic.Int64
				addr := listener(t, func(c net.Conn) {
					defer func() { _ = c.Close() }()
					w := c
					if mode == TLSModeTLS {
						w = tls.Server(c, cert)
					}
					chunk := []byte(first)
					for sent.Load() < serverStops {
						_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
						n, err := w.Write(chunk)
						sent.Add(int64(n))
						if err != nil {
							return
						}
						if name == "one line" {
							chunk = chunk[:0]
							chunk = append(chunk, strings.Repeat("x", 4096)...)
						}
					}
				})
				cfg := testConfig(t, addr, mode)
				cfg.DialTimeout, cfg.SendTimeout = time.Second, time.Second
				start := time.Now()
				err := Send(context.Background(), cfg, testMessage)
				if err == nil {
					t.Fatalf("%s %s: sent", name, mode)
				}
				if mode != TLSModeAuto && !errors.Is(err, errServerBytes) {
					t.Errorf("%s %s: got %.200v", name, mode, err)
				}
				if n := sent.Load(); n > tooMuch || time.Since(start) > 5*time.Second {
					t.Errorf("%s %s: took %d bytes in %s", name, mode, n, time.Since(start))
				}
				if got := utf8.RuneCountInString(PublicError(err).Error()); got > maxPublicRunes+20 {
					t.Errorf("%s %s: %d characters shown", name, mode, got)
				}
			}
		}
	})
}

func TestALongReplyIsShortened(t *testing.T) {
	line := "550-5.7.1 " + strings.Repeat("é", 100) + "\r\n"
	addr := dropsAfter(t, "RCPT", func(c net.Conn) {
		_, _ = c.Write([]byte(strings.Repeat(line, 20) + "550 5.7.1 end\r\n"))
		_, _ = c.Read(make([]byte, 1))
	})
	err := Send(context.Background(), testConfig(t, addr, TLSModeNone), testMessage)
	if err == nil || !strings.Contains(err.Error(), "5.7.1 end") {
		t.Fatalf("the whole reply was not read: %.200v", err)
	}
	got := PublicError(err).Error()
	reason, ok := strings.CutPrefix(got, "smtp send: 550 ")
	if !ok || !strings.Contains(reason, "é") || !strings.HasSuffix(reason, "…") || !utf8.ValidString(got) || utf8.RuneCountInString(got) != len("smtp send: ")+maxPublicRunes+1 {
		t.Fatalf("%d characters: %q", utf8.RuneCountInString(got), got)
	}
	if again := StoredError(got); again != got {
		t.Errorf("changes when read back: %q", again)
	}
	if old := StoredError(err.Error()); old != got {
		t.Errorf("a stored row shows %q, want %q", old, got)
	}
	if bare := StoredError("550 " + strings.Repeat("é", 2000)); utf8.RuneCountInString(bare) != maxPublicRunes+1 || !utf8.ValidString(bare) {
		t.Errorf("a row without a stage shows %d characters", utf8.RuneCountInString(bare))
	}
}
