package mcpserver

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
)

const (
	cimdMaxBytes     = 32 << 10
	cimdTimeout      = 5 * time.Second
	cimdMinTTL       = 5 * time.Minute
	cimdMaxTTL       = 24 * time.Hour
	cimdMaxStale     = 7 * 24 * time.Hour
	cimdMaxIDLen     = 255
	cimdMaxNameRunes = 100
	cimdMaxRedirects = 10
	cimdMaxURILength = 512
)

type cimdKind int

const (
	cimdTransient cimdKind = iota
	cimdGone
	cimdRejected
	cimdInvalid
)

type cimdError struct {
	kind   cimdKind
	err    error
	public string
}

func (e *cimdError) Error() string { return e.err.Error() }
func (e *cimdError) Unwrap() error { return e.err }

func transient(err error) error {
	return &cimdError{kind: cimdTransient, err: err, public: networkFailure(err)}
}

func classified(kind cimdKind, format string, a ...any) error {
	err := fmt.Errorf(format, a...)
	return &cimdError{kind: kind, err: err, public: err.Error()}
}

func transientf(format string, a ...any) error { return classified(cimdTransient, format, a...) }

func gone(format string, a ...any) error {
	return classified(cimdGone, format, a...)
}

func rejected(format string, a ...any) error {
	return classified(cimdRejected, format, a...)
}

func invalid(format string, a ...any) error {
	return classified(cimdInvalid, format, a...)
}

func cimdErrorKind(err error) cimdKind {
	var e *cimdError
	if errors.As(err, &e) {
		return e.kind
	}
	return cimdTransient
}

func isTransient(err error) bool { return err != nil && cimdErrorKind(err) == cimdTransient }

func isInvalid(err error) bool { return err != nil && cimdErrorKind(err) == cimdInvalid }

func isRejected(err error) bool { return err != nil && cimdErrorKind(err) == cimdRejected }

// networkFailure names a failure without the addresses and host names its error text holds.
func networkFailure(err error) string {
	var dnsErr *net.DNSError
	var netErr net.Error
	var certErr *tls.CertificateVerificationError
	switch {
	case errors.As(err, &dnsErr):
		return "DNS lookup failed"
	case errors.As(err, &certErr):
		return "TLS certificate not accepted"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "connection timed out"
	}
	return "connection failed"
}

const metadataDetailSeparator = " | "

func metadataFailureDetail(err error) string {
	public := "connection failed"
	if e := (*cimdError)(nil); errors.As(err, &e) {
		public = e.public
	}
	if raw := err.Error(); raw != public {
		return public + metadataDetailSeparator + clean(raw, capValue)
	}
	return public
}

func publicMetadataDetail(detail string) string {
	public, _, _ := strings.Cut(detail, metadataDetailSeparator)
	return public
}

type cimdDialer struct {
	lookup func(ctx context.Context, host string) ([]netip.Addr, error)
	allow  func(netip.Addr) bool
	port   string
	roots  *x509.CertPool
}

func (d *cimdDialer) dial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, netguard.ErrBlockedAddress
	}
	lookup, allow := d.lookup, d.allow
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	if allow == nil {
		allow = netguard.IsPublicAddr
	}
	if d.port != "" {
		port = d.port
	}
	addrs, err := lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, errors.New("no addresses")
	}
	for _, a := range addrs {
		if !allow(a) {
			return nil, netguard.ErrBlockedAddress
		}
	}
	dialer := &net.Dialer{Timeout: cimdTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || !allow(ap.Addr()) {
			return netguard.ErrBlockedAddress
		}
		return nil
	}}
	var last error
	for _, a := range addrs {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(a.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		last = err
	}
	return nil, last
}

func (d *cimdDialer) client() *http.Client {
	return &http.Client{
		Timeout: cimdTimeout,
		Transport: &http.Transport{
			Proxy:                  nil,
			DialContext:            d.dial,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: d.roots},
			TLSHandshakeTimeout:    cimdTimeout,
			ResponseHeaderTimeout:  cimdTimeout,
			MaxResponseHeaderBytes: 16 << 10,
			DisableKeepAlives:      true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func isMetadataClientID(id string) bool { return strings.HasPrefix(id, "https://") }

func (c Config) trustsMetadataURL(raw string) bool {
	if _, ok := parseMetadataURL(raw); !ok {
		return false
	}
	for _, entry := range c.CIMDTrustedPrefixes {
		if raw == entry || (strings.HasSuffix(entry, "/") && strings.HasPrefix(raw, entry)) {
			return true
		}
	}
	return false
}

func validMetadataPrefix(entry string) bool {
	if !strings.HasSuffix(entry, "/") {
		_, ok := parseMetadataURL(entry)
		return ok
	}
	u, ok := parseURLParts(entry)
	return ok && strings.HasPrefix(u.Path, "/")
}

func parseMetadataURL(raw string) (*url.URL, bool) {
	u, ok := parseURLParts(raw)
	if !ok || u.Path == "" || u.Path == "/" || !strings.HasPrefix(u.Path, "/") {
		return nil, false
	}
	return u, true
}

func parseURLParts(raw string) (*url.URL, bool) {
	if len(raw) > cimdMaxIDLen || !strings.HasPrefix(raw, "https://") || strings.ContainsAny(raw, "#?%\\") {
		return nil, false
	}
	for _, r := range raw {
		if r <= ' ' || r >= 0x7f {
			return nil, false
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Port() != "" || strings.Contains(u.Host, ":") || !validHostname(u.Host) {
		return nil, false
	}
	for _, segment := range strings.Split(strings.TrimPrefix(u.Path, "/"), "/") {
		if segment == "." || segment == ".." {
			return nil, false
		}
	}
	return u, true
}

type clientMetadataDocument struct {
	ClientID                string          `json:"client_id"`
	ClientName              string          `json:"client_name"`
	RedirectURIs            []string        `json:"redirect_uris"`
	GrantTypes              []string        `json:"grant_types"`
	ResponseTypes           []string        `json:"response_types"`
	TokenEndpointAuthMethod *string         `json:"token_endpoint_auth_method"`
	TokenEndpointAuthMeths  []string        `json:"token_endpoint_auth_methods_supported"`
	ClientSecret            json.RawMessage `json:"client_secret"`
	ClientSecretExpiresAt   json.RawMessage `json:"client_secret_expires_at"`
}

func parseClientMetadata(id string, body []byte) (Client, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	var doc clientMetadataDocument
	if err := dec.Decode(&doc); err != nil {
		return Client{}, transientf("client metadata is not a JSON object")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Client{}, transientf("client metadata has trailing content")
	}
	if doc.ClientID != id {
		return Client{}, transientf("the response is not the metadata document for this client_id")
	}
	if len(doc.ClientSecret) > 0 {
		var secret string
		if json.Unmarshal(doc.ClientSecret, &secret) == nil && secret != "" {
			return Client{}, invalid("client metadata asserts a client secret")
		}
		return Client{}, rejected("client metadata has a client_secret field that is not a secret")
	}
	if len(doc.ClientSecretExpiresAt) > 0 {
		return Client{}, rejected("client metadata has client_secret_expires_at")
	}
	if m := doc.TokenEndpointAuthMethod; m != nil && *m != "none" {
		switch *m {
		case "client_secret_basic", "client_secret_post", "client_secret_jwt":
			return Client{}, invalid("client metadata asserts a secret-based token_endpoint_auth_method")
		}
		return Client{}, rejected("only public clients (token_endpoint_auth_method none) are supported")
	}
	for _, m := range doc.TokenEndpointAuthMeths {
		if m != "none" {
			return Client{}, rejected("only public clients (token_endpoint_auth_method none) are supported")
		}
	}
	if len(doc.GrantTypes) > 0 && !slices.Contains(doc.GrantTypes, "authorization_code") {
		return Client{}, rejected("client metadata does not allow the authorization_code grant")
	}
	if len(doc.ResponseTypes) > 0 && !slices.Contains(doc.ResponseTypes, "code") {
		return Client{}, rejected("client metadata does not allow the code response type")
	}
	name := strings.TrimSpace(doc.ClientName)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > cimdMaxNameRunes {
		return Client{}, rejected("client_name is required and limited to %d characters", cimdMaxNameRunes)
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return Client{}, rejected("client_name contains control characters")
		}
	}
	if len(doc.RedirectURIs) == 0 || len(doc.RedirectURIs) > cimdMaxRedirects {
		return Client{}, rejected("client metadata must list 1 to %d redirect_uris", cimdMaxRedirects)
	}
	seen := map[string]bool{}
	for _, uri := range doc.RedirectURIs {
		if len(uri) > cimdMaxURILength || seen[uri] || !validURL(uri, true) {
			return Client{}, rejected("client metadata has an invalid redirect URI")
		}
		seen[uri] = true
	}
	return Client{ID: id, Name: name, RedirectURIs: doc.RedirectURIs}, nil
}

func jsonMediaType(mediaType string) bool {
	return mediaType == "application/json" || (strings.HasPrefix(mediaType, "application/") && strings.HasSuffix(mediaType, "+json"))
}

func cacheTTL(header string) time.Duration {
	ttl := cimdMinTTL
	for _, directive := range strings.Split(header, ",") {
		directive = strings.ToLower(strings.TrimSpace(directive))
		if directive == "no-store" || directive == "no-cache" {
			return cimdMinTTL
		}
		if v, ok := strings.CutPrefix(directive, "max-age="); ok {
			if n, err := strconv.ParseInt(strings.Trim(v, `"`), 10, 64); err == nil && n >= 0 {
				ttl = time.Duration(min(n, int64(cimdMaxTTL/time.Second))) * time.Second
			}
		}
	}
	return min(max(ttl, cimdMinTTL), cimdMaxTTL)
}

func (s *Server) fetchClientMetadata(ctx context.Context, id string) (Client, time.Duration, error) {
	if _, ok := parseMetadataURL(id); !ok {
		return Client{}, 0, gone("invalid client metadata URL")
	}
	ctx, cancel := context.WithTimeout(ctx, cimdTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, id, nil)
	if err != nil {
		return Client{}, 0, gone("invalid client metadata URL")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "PatchMon-MCP")
	resp, err := s.cimd.client().Do(req)
	if err != nil {
		if errors.Is(err, netguard.ErrBlockedAddress) {
			return Client{}, 0, transientf("client metadata host is not a public address")
		}
		return Client{}, 0, transient(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return Client{}, 0, gone("client metadata returned HTTP %d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return Client{}, 0, transientf("client metadata returned HTTP %d", resp.StatusCode)
	}
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || !jsonMediaType(mediaType) {
		return Client{}, 0, transientf("client metadata is not served as JSON")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, cimdMaxBytes+1))
	if err != nil {
		return Client{}, 0, transient(err)
	}
	if len(body) > cimdMaxBytes {
		return Client{}, 0, transientf("client metadata exceeds %d bytes", cimdMaxBytes)
	}
	c, err := parseClientMetadata(id, body)
	if err != nil {
		return Client{}, 0, err
	}
	return c, cacheTTL(resp.Header.Get("Cache-Control")), nil
}
