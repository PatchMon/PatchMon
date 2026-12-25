package notifications

import (
	"errors"
	"net/url"
	"regexp"

	"github.com/PatchMon/PatchMon/server-source-code/internal/mailer"
	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
)

// Texts stored in the delivery log for a webhook or ntfy request that got no HTTP answer.
const (
	DeliveryUnreachable = "The destination could not be reached. The server log has the details."
	DeliveryBlocked     = "PatchMon does not connect to this destination's address."
)

// DeliveryError is a request that got no HTTP answer. Error is safe to store where users read it;
// Detail is for the server log only.
type DeliveryError struct{ err error }

// NewDeliveryError wraps an error from building or sending a request.
func NewDeliveryError(err error) *DeliveryError { return &DeliveryError{err: err} }

func (e *DeliveryError) Error() string {
	if errors.Is(e.err, netguard.ErrBlockedAddress) {
		return DeliveryBlocked
	}
	return DeliveryUnreachable
}

func (e *DeliveryError) Unwrap() error { return e.err }

// Detail names the cause with every URL cut down to its scheme and host.
func (e *DeliveryError) Detail() string {
	cause := e.err
	var ue *url.Error
	host := ""
	if errors.As(cause, &ue) {
		cause = ue.Err
		if u, err := url.Parse(ue.URL); err == nil && u.Host != "" {
			host = u.Hostname() + ": "
		}
	}
	return host + redactURLs(cause.Error())
}

// ErrorDetail is what the server log should say about err.
func ErrorDetail(err error) string {
	var de *DeliveryError
	if errors.As(err, &de) {
		return de.Detail()
	}
	return redactURLs(err.Error())
}

var (
	urlRe          = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*)://[^\s"'<>]*`)
	urlHostRe      = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://(?:[^/?#@\s]*@)?([^/?#@\s\\]+)`)
	storedURLError = regexp.MustCompile(`(?i)^(get|post|put|head|parse) "`)
	// Email errors from 2.0, which had no "smtp" prefix.
	storedMailError = regexp.MustCompile(`^((dial|read|write) tcp|tls: |x509: |(remote|local) error: tls: |EOF$|(short|unexpected multi-line) response: |invalid response code: )`)
)

func redactURLs(s string) string {
	return urlRe.ReplaceAllStringFunc(s, func(u string) string {
		scheme := urlRe.FindStringSubmatch(u)[1]
		if m := urlHostRe.FindStringSubmatch(u); m != nil {
			return scheme + "://" + m[1]
		}
		return scheme + "://"
	})
}

// StoredDeliveryError cleans an error_message saved by an earlier release, which held the raw
// network error.
func StoredDeliveryError(s *string) *string {
	if s == nil {
		return nil
	}
	out := mailer.StoredError(redactURLs(*s))
	if storedURLError.MatchString(*s) || storedMailError.MatchString(*s) {
		out = DeliveryUnreachable
	}
	return &out
}
