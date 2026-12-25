package fleet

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
	"strconv"
	"syscall"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
)

const (
	callTimeout = 10 * time.Second
	homeAPI     = "/api/v1"
)

var (
	errHomeRefused     = errors.New("fleet: the home refused the request")
	errHomeUnreachable = errors.New("fleet: the home is not reachable")
)

type homeBusyError struct{ after time.Duration }

func (e *homeBusyError) Error() string { return "fleet: the home asked to wait" }

type network struct {
	roots  *x509.CertPool
	lookup func(ctx context.Context, host string) ([]netip.Addr, error)
	dialTo func(host string, port string) (string, bool)
}

type homeClient struct {
	net   network
	allow func(netip.Addr) bool
}

func (c homeClient) dial(ctx context.Context, netw, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, netguard.ErrBlockedAddress
	}
	lookup := c.net.lookup
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	addrs, err := lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, errors.New("no addresses")
	}
	for _, a := range addrs {
		if !c.allow(a) {
			return nil, netguard.ErrBlockedAddress
		}
	}
	dialer := &net.Dialer{Timeout: callTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || !c.allow(ap.Addr()) {
			return netguard.ErrBlockedAddress
		}
		return nil
	}}
	if c.net.dialTo != nil {
		if to, ok := c.net.dialTo(host, port); ok {
			return (&net.Dialer{Timeout: callTimeout}).DialContext(ctx, netw, to)
		}
	}
	var last error
	for _, a := range addrs {
		conn, err := dialer.DialContext(ctx, netw, net.JoinHostPort(a.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		last = err
	}
	return nil, last
}

func (c homeClient) http() *http.Client {
	return &http.Client{
		Timeout: callTimeout,
		Transport: &http.Transport{
			Proxy:                  nil,
			DialContext:            c.dial,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: c.net.roots},
			TLSHandshakeTimeout:    callTimeout,
			ResponseHeaderTimeout:  callTimeout,
			MaxResponseHeaderBytes: 16 << 10,
			DisableKeepAlives:      true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func unreachable(why string, args ...any) error {
	return fmt.Errorf("%w: "+why, append([]any{errHomeUnreachable}, args...)...)
}

func (c homeClient) post(ctx context.Context, host, path, token string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+host+homeAPI+path, bytes.NewReader(body))
	if err != nil {
		return unreachable("bad address")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "PatchMon/"+config.DefaultVersion)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return unreachable("%v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusTooManyRequests {
		secs, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return &homeBusyError{after: min(max(time.Duration(min(max(secs, 0), 86400))*time.Second, minReportEvery), maxReportEvery)}
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusForbidden {
		return unreachable("HTTP %d", resp.StatusCode)
	}
	if mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		return unreachable("HTTP %d without JSON", resp.StatusCode)
	}
	answer, err := io.ReadAll(io.LimitReader(resp.Body, answerLimit+1))
	if err != nil || len(answer) > answerLimit {
		return unreachable("unreadable answer")
	}
	if resp.StatusCode == http.StatusForbidden {
		var refusal struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(answer, &refusal) == nil && refusal.Code == codeRefusedByHome {
			return errHomeRefused
		}
		return unreachable("HTTP 403 from something else")
	}
	if json.Unmarshal(answer, out) != nil {
		return unreachable("answer is not the expected JSON")
	}
	return nil
}
