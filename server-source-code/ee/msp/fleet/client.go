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
	"strconv"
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
	roots *x509.CertPool
	dial  func(ctx context.Context, network, address string) (net.Conn, error)
}

type homeClient struct{ net network }

func (c homeClient) http() *http.Client {
	dial := c.net.dial
	if dial == nil {
		dial = netguard.Dialer(callTimeout).DialContext
	}
	return &http.Client{
		Timeout: callTimeout,
		Transport: &http.Transport{
			Proxy:                  nil,
			DialContext:            dial,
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
