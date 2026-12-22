// Package accountlinktest stands in for the client portal's account link API.
package accountlinktest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const apiPath = "/api/patchmon/v1"

const billingAnswer = `{"card":{"brand":"visa","last4":"4242","exp_month":4,"exp_year":2028,"status":"active"},"direct_debit":false,"plan":{"name":"PatchMon Cloud","renews_on":"2027-03-01","cycle":"annual"},"invoices":[{"id":"1042","number":"INV-1042","status":"issued","issue_date":"2026-12-01","due_date":"2026-12-31","currency":"GBP","amount":12000,"mixed":false,"balance":12000}],"page":1,"per_page":20,"total":3}`

type grant struct {
	client, current, previous, access string
	ended                             bool
}

type Portal struct {
	t          testing.TB
	srv        *httptest.Server
	mu         sync.Mutex
	calls      map[string]int
	secrets    map[string]string
	grants     map[string]*grant
	n          int
	expiresIn  int
	fail       map[string]string
	failStatus map[string]int
	failTimes  map[string]int
	hang       map[string]chan struct{}
	metaBody   string
	slow       func(*http.Request) bool
	retryAfter int
	scope      string
}

func New(t testing.TB) *Portal {
	p := &Portal{t: t, calls: map[string]int{}, secrets: map[string]string{}, grants: map[string]*grant{}, expiresIn: 600, scope: "plan billing",
		fail: map[string]string{}, failStatus: map[string]int{}, failTimes: map[string]int{}, hang: map[string]chan struct{}{},
		metaBody: `{"enabled":true,"issuer":"x","contract":1,"scopes":["plan","billing"],"self_hosted":false,"screens":[]}`}
	p.srv = httptest.NewServer(p)
	t.Cleanup(p.srv.Close)
	return p
}

// Refuse makes the next times calls to path answer with status and an error code; times < 0 means always.
func (p *Portal) Refuse(path string, status int, code string, times int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fail[path], p.failStatus[path], p.failTimes[path] = code, status, times
}

func (p *Portal) Hold(path string) (release func()) {
	ch := make(chan struct{})
	p.mu.Lock()
	p.hang[path] = ch
	p.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			p.mu.Lock()
			delete(p.hang, path)
			p.mu.Unlock()
			close(ch)
		})
	}
}

func (p *Portal) Count(path string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls[path]
}

func (p *Portal) Total() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for k, v := range p.calls {
		if k != "/meta" {
			n += v
		}
	}
	return n
}

func (p *Portal) Ended(grantID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	g := p.grants[grantID]
	return g != nil && g.ended
}

func (p *Portal) EndGrants() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, g := range p.grants {
		g.ended = true
	}
}

func (p *Portal) ForgetServers() {
	p.mu.Lock()
	defer p.mu.Unlock()
	clear(p.secrets)
}

// AddGrant adds a live grant for the client that holds sameClientAs.
func (p *Portal) AddGrant(id, sameClientAs, access, refresh string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.grants[id] = &grant{client: p.grants[sameClientAs].client, access: access, current: refresh}
}

func (p *Portal) SetMeta(body string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.metaBody = body
}

// Stall makes the calls that match wait until the caller gives up.
func (p *Portal) Stall(match func(*http.Request) bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.slow = match
}

// AskToWait puts retry_after in every refusal.
func (p *Portal) AskToWait(seconds int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.retryAfter = seconds
}

// GrantScope sets the scope of every token answer from now on.
func (p *Portal) GrantScope(scope string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.scope = scope
}

// AccessToken is the token a grant holds now.
func (p *Portal) AccessToken(grantID string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.grants[grantID].access
}

func (p *Portal) URL() string { return p.srv.URL }

func (p *Portal) Client() *http.Client { return p.srv.Client() }

func (p *Portal) LiveGrants() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, g := range p.grants {
		if !g.ended {
			n++
		}
	}
	return n
}

func refuseWith(w http.ResponseWriter, status int, code, reason string) {
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"error":%q,"error_description":"for engineers","reason":%q}`, code, reason)
}

func (p *Portal) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, apiPath)
	_ = r.ParseForm()
	var body map[string]string
	if r.Header.Get("Content-Type") == "application/json" {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	p.mu.Lock()
	p.calls[path]++
	hang, slow := p.hang[path], p.slow
	p.mu.Unlock()
	if slow != nil && slow(r) {
		<-r.Context().Done()
		return
	}
	if hang != nil {
		select {
		case <-hang:
		case <-r.Context().Done():
			return
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failTimes[path] != 0 {
		p.failTimes[path]--
		w.WriteHeader(p.failStatus[path])
		_, _ = fmt.Fprintf(w, `{"error":%q,"error_description":"for engineers","retry_after":%d}`, p.fail[path], p.retryAfter)
		return
	}
	switch path {
	case "/meta":
		_, _ = w.Write([]byte(p.metaBody))
		return
	case "/servers":
		p.n++
		id := fmt.Sprintf("pml_%d", p.n)
		p.secrets[id] = fmt.Sprintf("pmls1_%d", p.n)
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, `{"client_id":%q,"client_secret":%q,"status":"active","deployment":"cloud","company":"Company %s","proof_due_at":"2030-01-01T00:00:00Z"}`,
			id, p.secrets[id], strings.TrimPrefix(body["proof"], "pmip1_"))
		return
	case "/billing":
		access := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		for _, g := range p.grants {
			if g.access == access && !g.ended {
				_, _ = w.Write([]byte(billingAnswer))
				return
			}
		}
		refuseWith(w, http.StatusUnauthorized, "invalid_token", "")
		return
	}
	id, secret, _ := r.BasicAuth()
	if id == "" || p.secrets[id] != secret {
		refuseWith(w, http.StatusUnauthorized, "invalid_client", "")
		return
	}
	switch path {
	case "/server", "/server/prove":
		_, _ = w.Write([]byte(`{"status":"active","deployment":"cloud","company":"Example Ltd","proof_due_at":"2030-01-01T00:00:00Z"}`))
	case "/oauth/revoke":
		for _, g := range p.grants {
			if g.client == id && (g.current == r.Form.Get("token") || g.previous == r.Form.Get("token")) {
				g.ended = true
			}
		}
	case "/oauth/token":
		p.token(w, r, id)
	default:
		p.t.Errorf("unexpected call %s", path)
	}
}

func (p *Portal) token(w http.ResponseWriter, r *http.Request, client string) {
	var g *grant
	var grantID string
	if r.Form.Get("grant_type") == "urn:patchmon:grant-type:portal-assertion" {
		p.n++
		grantID = fmt.Sprintf("gr_%d", p.n)
		g = &grant{client: client}
		p.grants[grantID] = g
	} else {
		sent := r.Form.Get("refresh_token")
		for k, v := range p.grants {
			if v.client == client && !v.ended && (v.current == sent || v.previous == sent) {
				g, grantID = v, k
			}
		}
		if g == nil {
			refuseWith(w, http.StatusBadRequest, "invalid_grant", "revoked")
			return
		}
		g.previous = sent
	}
	p.n++
	g.current, g.access = fmt.Sprintf("pmlr1_%d", p.n), fmt.Sprintf("pmla1_%d", p.n)
	_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":%d,"refresh_token":%q,"refresh_expires_in":5184000,"scope":%q,"grant_id":%q,"account":{"contact":{"email":"ana@example.com"}}}`,
		g.access, p.expiresIn, g.current, p.scope, grantID)
}
