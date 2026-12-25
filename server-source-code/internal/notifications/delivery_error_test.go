package notifications

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/mailer"
	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
)

const secretURL = "https://hooks.example.com/services/T0/B0/s3cr3t?token=s3cr3t"

func TestDeliveryErrorKeepsTheURLOutOfEverything(t *testing.T) {
	parseErr := &url.Error{Op: "parse", URL: secretURL, Err: errors.New("net/url: invalid control character in URL")}
	for name, err := range map[string]error{
		"dial":     &url.Error{Op: "Post", URL: secretURL, Err: errors.New("dial tcp 10.0.0.9:443: connect: connection refused")},
		"answer":   &url.Error{Op: "Post", URL: secretURL, Err: errors.New(`malformed HTTP response "s3cr3t"`)},
		"redirect": &url.Error{Op: "Post", URL: secretURL, Err: fmt.Errorf("invalid url: %w", parseErr)},
		"parse":    parseErr,
	} {
		de := NewDeliveryError(err)
		if de.Error() != DeliveryUnreachable {
			t.Errorf("%s: Error = %q", name, de.Error())
		}
		if name != "answer" && strings.Contains(de.Detail(), "s3cr3t") {
			t.Errorf("%s: Detail = %q", name, de.Detail())
		}
	}
	blocked := NewDeliveryError(&url.Error{Op: "Post", URL: secretURL, Err: netguard.ErrBlockedAddress})
	if blocked.Error() != DeliveryBlocked || !strings.HasPrefix(blocked.Detail(), "hooks.example.com: ") {
		t.Errorf("blocked: %q, %q", blocked.Error(), blocked.Detail())
	}
}

func mailError(stage mailer.Stage, err error) string {
	return mailer.PublicError(&mailer.SendError{Stage: stage, Err: err}).Error()
}

func TestStoredDeliveryError(t *testing.T) {
	noMail := mailError(mailer.StageDial, errors.New("x"))
	blocked := mailError(mailer.StageDial, netguard.ErrBlockedAddress)
	mailPort := mailError(mailer.StageDial, netguard.ErrMailPort)
	for in, want := range map[string]string{
		noMail:   noMail,
		blocked:  blocked,
		mailPort: mailPort,
		"smtp dial: dial tcp 10.0.0.9:25: connect: connection refused": noMail,
		`smtp dial: short response: "SSH-2.0-OpenSSH_9.6"`:             noMail,
		"smtp dial: EOF": noMail,
		"smtp starttls: server does not advertise STARTTLS":                            "smtp starttls: server does not advertise STARTTLS",
		"dial tcp 10.0.0.9:25: connect: connection refused":                            DeliveryUnreachable,
		"dial tcp: lookup mail.internal on 127.0.0.11:53: no such host":                DeliveryUnreachable,
		"read tcp 172.18.0.4:55428->10.0.0.9:25: read: connection reset by peer":       DeliveryUnreachable,
		"write tcp 172.18.0.4:55428->10.0.0.9:25: write: broken pipe":                  DeliveryUnreachable,
		`short response: "HTTP/1.1 400 Bad Request"`:                                   DeliveryUnreachable,
		`invalid response code: "HTTP-1"`:                                              DeliveryUnreachable,
		"EOF":                                                                          DeliveryUnreachable,
		"tls: first record does not look like a TLS handshake":                         DeliveryUnreachable,
		"tls: failed to verify certificate: x509: certificate is valid for a.internal": DeliveryUnreachable,
		"x509: certificate signed by unknown authority":                                DeliveryUnreachable,
		"remote error: tls: unrecognized name":                                         DeliveryUnreachable,
		"535 5.7.8 authentication failed":                                              "535 5.7.8 authentication failed",
		"email smtp_host, from, and to are required":                                   "email smtp_host, from, and to are required",
		`Post "` + secretURL + `": dial tcp: lookup hooks.example.com: no such host`:   DeliveryUnreachable,
		`parse "https://h/s3cr3t\x7f": net/url: invalid control character in URL`:      DeliveryUnreachable,
		"redirected to " + secretURL + " and failed":                                   "redirected to https://hooks.example.com and failed",
		"see https://user:s3cr3t@h.example/x":                                          "see https://h.example",
		"webhook status 404":                                                           "webhook status 404",
		"smtp auth: 535 bad":                                                           "smtp auth: 535 bad",
	} {
		if got := StoredDeliveryError(&in); *got != want {
			t.Errorf("%q: got %q, want %q", in, *got, want)
		}
	}
	if StoredDeliveryError(nil) != nil {
		t.Error("nil must stay nil")
	}
}
