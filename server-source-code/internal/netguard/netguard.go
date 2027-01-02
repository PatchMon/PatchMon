// Package netguard validates and dials outbound destinations that a user can
// choose (webhooks, ntfy, SMTP, OIDC, direct SSH), so they cannot be pointed at
// cloud-metadata or loopback addresses. RFC-1918 and ULA ranges stay reachable
// so self-hosters can target internal receivers, unless SetBlockPrivate is on. A workspace is refused
// them always: the network around the server is its operator's.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

// ErrBlockedAddress is returned when a destination resolves to a denied address.
var ErrBlockedAddress = errors.New("destination address is not allowed")

// Provider metadata and platform addresses outside the link-local range.
var metadataAddrs = map[netip.Addr]bool{
	netip.MustParseAddr("fd00:ec2::254"):   true,
	netip.MustParseAddr("100.100.100.200"): true,
	netip.MustParseAddr("192.0.0.192"):     true,
}

// localNAT64Prefix can embed any IPv4 address in a layout only the operator knows.
var localNAT64Prefix = netip.MustParsePrefix("64:ff9b:1::/48")

var nat64Prefix = netip.MustParsePrefix("64:ff9b::/96")

var blockPrivate, loopbackMail atomic.Bool

// Configure sets the deployment's outbound rules, once at startup. A mail relay on loopback is
// reachable only from a server that has one context and does not refuse private addresses.
func Configure(blockPrivateAddresses, multiContext bool) {
	blockPrivate.Store(blockPrivateAddresses)
	loopbackMail.Store(!multiContext)
}

// SetBlockPrivate limits every user-chosen destination to public addresses.
func SetBlockPrivate(on bool) { blockPrivate.Store(on) }

// BlockPrivate reports whether private destinations are refused.
func BlockPrivate() bool { return blockPrivate.Load() }

// ValidateOutboundURL rejects URLs that are unsafe to fetch from the server:
// non-http(s) schemes, embedded userinfo, and hosts that resolve to loopback,
// link-local/cloud-metadata, or unspecified addresses. DNS resolution is
// best-effort; the guarded client re-checks the connect-time IP.
func ValidateOutboundURL(ctx context.Context, raw string) error {
	return validateURL(raw, ipBlocked, privateRule(ctx))
}

func validateURL(raw string, refuse ...func(net.IP) bool) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid url: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return fmt.Errorf("unsupported url scheme %q", u.Scheme)
	}
	if u.User != nil {
		return errors.New("url must not contain userinfo")
	}
	host := u.Hostname()
	if host == "" {
		return errors.New("url host missing")
	}
	return validateHost(host, refuse...)
}

// ValidateOutboundHost rejects a host name or IP literal that a guarded dial would refuse.
// DNS resolution is best-effort; the guarded dial re-checks the connect-time IP.
func ValidateOutboundHost(ctx context.Context, host string) error {
	return validateHost(host, ipBlocked, privateRule(ctx))
}

func validateHost(host string, refuse ...func(net.IP) bool) error {
	return validateHostWith(host, func(ip net.IP) error {
		if slices.ContainsFunc(refuse, func(f func(net.IP) bool) bool { return f(ip) }) {
			return ErrBlockedAddress
		}
		return nil
	})
}

func validateHostWith(host string, check func(net.IP) error) error {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if isBlockedHostname(host) {
		return ErrBlockedAddress
	}
	if ip := net.ParseIP(host); ip != nil {
		return check(ip)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil
	}
	for _, a := range ips {
		if err := check(a.IP); err != nil {
			return err
		}
	}
	return nil
}

func guard(refuse ...func(net.IP) bool) func(network, address string, _ syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return ErrBlockedAddress
		}
		host, _, _ = strings.Cut(host, "%")
		ip := net.ParseIP(host)
		if ip == nil {
			return ErrBlockedAddress
		}
		if slices.ContainsFunc(refuse, func(f func(net.IP) bool) bool { return f(ip) }) {
			return ErrBlockedAddress
		}
		return nil
	}
}

func dialer(timeout time.Duration, refuse ...func(net.IP) bool) *net.Dialer {
	return &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second, Control: guard(refuse...)}
}

// Dialer refuses, at connect time, every address a webhook may not reach. It knows only the deployment's own rule, so it is not for
// anything a workspace can choose.
func Dialer(timeout time.Duration) *net.Dialer { return dialer(timeout, ipBlocked, privateBlocked) }

var mailPorts = []int{25, 465, 587, 2525}

type mailPortError struct{}

func (mailPortError) Error() string {
	return "a mail relay on the PatchMon server itself must listen on port 25, 465, 587 or 2525; use the server's LAN address for any other port"
}

func (mailPortError) Is(target error) bool { return target == ErrBlockedAddress }

// ErrMailPort refuses a loopback mail relay on a port that is not a mail port. It is also an ErrBlockedAddress.
var ErrMailPort error = mailPortError{}

func checkMail(ip net.IP, port int, workspace bool) error {
	if workspace && notPublic(ip) {
		return ErrBlockedAddress
	}
	if ip.IsLoopback() && loopbackMail.Load() && !blockPrivate.Load() {
		if slices.Contains(mailPorts, port) {
			return nil
		}
		return ErrMailPort
	}
	if ipBlocked(ip) || privateBlocked(ip) {
		return ErrBlockedAddress
	}
	return nil
}

// MailDialer is Dialer for SMTP: it also reaches a relay on the server itself, see Configure.
func MailDialer(ctx context.Context, timeout time.Duration) *net.Dialer {
	workspace := inWorkspace(ctx)
	d := dialer(timeout)
	d.Control = func(_, address string, _ syscall.RawConn) error {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return ErrBlockedAddress
		}
		host, _, _ = strings.Cut(host, "%")
		ip := net.ParseIP(host)
		n, err := strconv.Atoi(port)
		if ip == nil || err != nil {
			return ErrBlockedAddress
		}
		return checkMail(ip, n, workspace)
	}
	return d
}

// ValidateMailServer rejects a mail server that MailDialer would refuse. DNS resolution is best-effort.
func ValidateMailServer(ctx context.Context, host string, port int) error {
	workspace := inWorkspace(ctx)
	return validateHostWith(host, func(ip net.IP) error { return checkMail(ip, port, workspace) })
}

// DeploymentDialer is Dialer with loopback allowed while SetBlockPrivate is off. It is for destinations
// that may be on the server itself in a self-hosted install: an OIDC provider, or direct SSH.
func DeploymentDialer(ctx context.Context, timeout time.Duration) *net.Dialer {
	return dialer(timeout, neverDialled, privateRule(ctx))
}

// The rules are checked when a connection opens, not when an idle one is used again, so workspaces have a pool of their own.
var (
	deploymentTransport = newTransport(30*time.Second, neverDialled, privateBlocked)
	workspaceTransport  = newTransport(30*time.Second, neverDialled, notPublic)
)

// DeploymentClient is an http.Client over DeploymentDialer; every call shares one connection pool, or that of the workspaces.
func DeploymentClient(ctx context.Context) *http.Client {
	if inWorkspace(ctx) {
		return &http.Client{Transport: workspaceTransport}
	}
	return &http.Client{Transport: deploymentTransport}
}

// proxyChecked checks the destination itself when a request goes through an outbound proxy, whose
// address is all the dialer sees. The proxy resolves the name itself, and its own rules apply.
type proxyChecked struct {
	*http.Transport
	refuse []func(net.IP) bool
}

func (t *proxyChecked) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.Proxy != nil {
		if p, err := t.Proxy(req); err == nil && p != nil {
			if err := validateURL(req.URL.String(), t.refuse...); err != nil {
				if req.Body != nil {
					_ = req.Body.Close()
				}
				return nil, err
			}
		}
	}
	return t.Transport.RoundTrip(req)
}

func newTransport(timeout time.Duration, refuse ...func(net.IP) bool) *proxyChecked {
	d := dialer(timeout, refuse...)
	return &proxyChecked{refuse: refuse, Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           d.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}}
}

// GuardedClient returns an http.Client that re-checks every resolved connect-time
// IP against the deny rules (defeating DNS rebinding) and re-validates each
// redirect hop.
func GuardedClient(ctx context.Context, timeout time.Duration) *http.Client {
	return guardedClient(timeout, ipBlocked, privateRule(ctx))
}

// OperatorClient is GuardedClient for a URL only the deployment's operator can set, which may
// be on a private address even when SetBlockPrivate is on.
func OperatorClient(timeout time.Duration) *http.Client {
	return guardedClient(timeout, ipBlocked)
}

func guardedClient(timeout time.Duration, refuse ...func(net.IP) bool) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: newTransport(10*time.Second, refuse...),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			return validateURL(req.URL.String(), refuse...)
		},
	}
}

func isBlockedHostname(host string) bool {
	return strings.EqualFold(strings.TrimSuffix(host, "."), "metadata.google.internal")
}

func ipBlocked(ip net.IP) bool {
	return neverDialled(ip) || effectiveIP(ip).IsLoopback()
}

// neverDialled holds the addresses refused for every destination, whatever the deployment.
func neverDialled(ip net.IP) bool {
	ip = effectiveIP(ip)
	addr, ok := netip.AddrFromSlice(ip)
	return !ok || metadataAddrs[addr] || localNAT64Prefix.Contains(addr) || ip.IsLinkLocalUnicast() || ip.IsUnspecified()
}

func privateBlocked(ip net.IP) bool { return blockPrivate.Load() && notPublic(ip) }

func notPublic(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(effectiveIP(ip))
	return !ok || !IsPublicAddr(addr)
}

func inWorkspace(ctx context.Context) bool { return hostctx.KindOf(ctx) == hostctx.KindWorkspace }

func privateRule(ctx context.Context) func(net.IP) bool {
	if inWorkspace(ctx) {
		return notPublic
	}
	return privateBlocked
}

// effectiveIP is the address a connection reaches: the IPv4 address inside a mapped or NAT64 one.
func effectiveIP(ip net.IP) net.IP {
	if v4 := ip.To4(); v4 != nil {
		return v4
	}
	if addr, ok := netip.AddrFromSlice(ip); ok && nat64Prefix.Contains(addr) {
		return ip[12:16]
	}
	return ip
}
