package workspace

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
)

const (
	checkLifetime = 15 * time.Minute
	checksKept    = 50
	probeTimeout  = 10 * time.Second

	// forgedName is sent in X-Forwarded-Host. A proxy that lets it through would let every visitor choose the workspace.
	forgedName = "sent-by-a-visitor.invalid"
)

const (
	problemDNS         = "dns"
	problemConnect     = "connect"
	problemCertificate = "certificate"
	problemWrongServer = "wrong_server"
	problemWrongHost   = "wrong_host"
	problemBlocked     = "blocked"
)

var problemTexts = map[string]string{
	problemDNS:         "The name does not resolve from this server. Add a DNS record for it, or wait until it is known everywhere.",
	problemConnect:     "This server could not open the address by itself. That is normal behind some routers. Open the link in your browser to check it from there.",
	problemCertificate: "The address answers, but its certificate is not valid for this name. Agents would refuse it. Fix the certificate in your proxy, then check again.",
	problemWrongServer: "The address answers, but not from this PatchMon server. Point it to this server in your proxy, then check again.",
	problemWrongHost:   "The address reaches this server, but the proxy does not set its name itself. Let it always set the X-Forwarded-Host header to the name that was opened, also when a visitor sent one, then check again.",
	problemBlocked:     "This server may not open the address by itself. Open the link in your browser to check it from there.",
}

type addressCheck struct {
	ID, Address, token, proof string
	Passed, forged            bool
	Problem                   string
	Expires                   time.Time
}

func (c addressCheck) link() string {
	return "https://" + c.Address + engine.AddressCheckPath + c.token
}

// checks lives in memory: the request it waits for must reach this very process.
type checks struct {
	mu    sync.Mutex
	list  []*addressCheck
	now   func() time.Time
	probe func(ctx context.Context, link string) (string, error)
}

func newChecks() *checks { return &checks{now: time.Now, probe: probe} }

func (c *checks) add(address string) addressCheck {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expire()
	if len(c.list) >= checksKept {
		c.list = c.list[1:]
	}
	n := &addressCheck{ID: randomHex(16), Address: address, token: randomHex(32), proof: randomHex(32), Expires: c.now().Add(checkLifetime)}
	c.list = append(c.list, n)
	return *n
}

func (c *checks) open() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expire()
	return len(c.list) > 0
}

func (c *checks) expire() {
	kept := c.list[:0]
	for _, k := range c.list {
		if c.now().Before(k.Expires) {
			kept = append(kept, k)
		}
	}
	clear(c.list[len(kept):])
	c.list = kept
}

func (c *checks) find(match func(*addressCheck) bool, change func(*addressCheck)) (addressCheck, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expire()
	for _, k := range c.list {
		if match(k) {
			if change != nil {
				change(k)
			}
			return *k, true
		}
	}
	return addressCheck{}, false
}

func (c *checks) get(id string) (addressCheck, bool) {
	return c.find(func(k *addressCheck) bool { return k.ID == id }, nil)
}

func (c *checks) passed(id, address string) bool {
	k, ok := c.get(id)
	return ok && k.Passed && k.Address == address
}

func (c *checks) drop(id string) {
	_, _ = c.find(func(k *addressCheck) bool { return k.ID == id }, func(k *addressCheck) { k.Expires = time.Time{} })
}

// answer is reached without signing in, under every address of this server. Only the one-time token leads anywhere.
func (c *checks) answer(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	token := []byte(strings.TrimPrefix(r.URL.Path, engine.AddressCheckPath))
	here := false
	k, ok := c.find(func(k *addressCheck) bool { return subtle.ConstantTimeCompare([]byte(k.token), token) == 1 }, func(k *addressCheck) {
		name := engine.RequestAddress(r)
		if name == forgedName {
			k.forged, k.Passed = true, false
		}
		if here = name == k.Address && !k.forged; here {
			k.Passed, k.Problem = true, ""
		} else if !k.Passed {
			k.Problem = problemWrongHost
		}
	})
	switch {
	case !ok:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "This address check has ended. Start a new one in PatchMon.\n")
	case !here:
		w.WriteHeader(http.StatusMisdirectedRequest)
		_, _ = io.WriteString(w, problemTexts[problemWrongHost]+"\n")
	default:
		_, _ = fmt.Fprintf(w, "This address reaches PatchMon. You can close this page.\n%s\n", k.proof)
	}
}

// run opens the address from this server. When that fails, the same link in a browser can still pass the check.
func (c *checks) run(ctx context.Context, address string) addressCheck {
	k := c.add(address)
	body, err := c.probe(ctx, k.link())
	problem := ""
	switch {
	case err != nil:
		problem = classify(err)
	case !strings.Contains(body, k.proof):
		problem = problemWrongServer
	}
	k, _ = c.find(func(o *addressCheck) bool { return o.ID == k.ID }, func(o *addressCheck) {
		if !o.Passed && o.Problem == "" {
			o.Problem = problem
		}
	})
	return k
}

func classify(err error) string {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	switch {
	case errors.Is(err, netguard.ErrBlockedAddress):
		return problemBlocked
	case errors.As(err, &dns) && dns.IsNotFound:
		return problemDNS
	case errors.As(err, &cert):
		return problemCertificate
	}
	return problemConnect
}

func probeRequest(ctx context.Context, link string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err == nil {
		req.Header.Set("X-Forwarded-Host", forgedName)
	}
	return req, err
}

func probe(ctx context.Context, link string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := probeRequest(ctx, link)
	if err != nil {
		return "", err
	}
	client := netguard.GuardedClient(ctx, probeTimeout)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, 4096))
	return string(b), err
}
