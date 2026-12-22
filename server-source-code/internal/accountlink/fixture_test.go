package accountlink

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	hostA = "a.example.test"
	hostB = "b.example.test"
)

type memContext struct {
	server  store.AccountLinkServer
	links   map[string]*store.AccountLinkUser
	outbox  []store.AccountLinkRevocation
	audits  []store.AuditEntry
	nextID  int64
	errCode string
	saveErr error
	purged  int
}

type memStore struct {
	mu   sync.Mutex
	ctxs map[string]*memContext
}

func (m *memStore) at(ctx context.Context) *memContext {
	h := hostctx.TenantHostKey(ctx)
	c := m.ctxs[h]
	if c == nil {
		panic("store used without a context: " + h)
	}
	return c
}

func (m *memStore) with(ctx context.Context, fn func(*memContext) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return fn(m.at(ctx))
}

func (m *memStore) Server(ctx context.Context) (out *store.AccountLinkServer, err error) {
	err = m.with(ctx, func(c *memContext) error { v := c.server; out = &v; return nil })
	return
}

func (m *memStore) SaveRegistration(ctx context.Context, rev int64, reg store.AccountLinkRegistration, audit store.AuditEntry) error {
	return m.with(ctx, func(c *memContext) error {
		if c.server.Revision != rev || c.server.Status == store.AccountLinkCopied {
			return store.ErrAccountLinkChanged
		}
		c.server = store.AccountLinkServer{Revision: rev + 1, Status: store.AccountLinkActive, ClientID: reg.ClientID, ClientSecretEnc: reg.ClientSecretEnc,
			Company: reg.Company, ClusterID: reg.ClusterID, ProofDueAt: reg.ProofDueAt}
		for _, l := range c.links {
			if l.ClientID != reg.ClientID {
				l.Status, l.AccountLinkTokens = store.AccountLinkReconnect, store.AccountLinkTokens{}
			}
		}
		c.outbox = nil
		c.audits = append(c.audits, audit)
		return nil
	})
}

func (m *memStore) RecordServerOK(ctx context.Context, id, company string, due *time.Time) error {
	return m.with(ctx, func(c *memContext) error { c.errCode = ""; return nil })
}

func (m *memStore) RecordServerError(ctx context.Context, code string) error {
	return m.with(ctx, func(c *memContext) error { c.errCode = code; return nil })
}

func (m *memStore) SetServerReconnect(ctx context.Context, id, code string, audit store.AuditEntry) error {
	return m.with(ctx, func(c *memContext) error {
		if c.server.Status == store.AccountLinkActive && c.server.ClientID == id {
			c.server.Status, c.server.ClientSecretEnc = store.AccountLinkReconnect, ""
			c.server.Revision++
			c.audits = append(c.audits, audit)
		}
		return nil
	})
}

func (m *memStore) CheckCluster(ctx context.Context, current string, audit store.AuditEntry) (copied bool, err error) {
	err = m.with(ctx, func(c *memContext) error {
		s := &c.server
		if s.Status != store.AccountLinkCopied && current != "" && s.ClusterID != "" && s.ClusterID != current {
			s.Status, s.ClientSecretEnc = store.AccountLinkCopied, ""
			clear(c.links)
			c.outbox = nil
			c.audits = append(c.audits, audit)
		}
		copied = s.Status == store.AccountLinkCopied
		return nil
	})
	return
}

func (m *memStore) Link(ctx context.Context, userID string) (out *store.AccountLinkUser, err error) {
	err = m.with(ctx, func(c *memContext) error {
		if l := c.links[userID]; l != nil {
			v := *l
			out = &v
		}
		return nil
	})
	return
}

func (m *memStore) SaveLink(ctx context.Context, l store.AccountLinkUser, _ store.AccountLinkExpect, audit store.AuditEntry) error {
	return m.with(ctx, func(c *memContext) error {
		if c.saveErr != nil {
			return c.saveErr
		}
		l.Status = store.AccountLinkLinked
		c.links[l.UserID] = &l
		c.audits = append(c.audits, audit)
		return nil
	})
}

func (m *memStore) SaveRefresh(ctx context.Context, userID, grantID, sent string, t store.AccountLinkTokens) (ok bool, err error) {
	err = m.with(ctx, func(c *memContext) error {
		if c.saveErr != nil {
			return c.saveErr
		}
		if l := c.links[userID]; l != nil && l.GrantID == grantID && l.RefreshTokenEnc == sent && l.Status == store.AccountLinkLinked {
			l.AccountLinkTokens, ok = t, true
		}
		return nil
	})
	return
}

func (m *memStore) SetLinkReconnect(ctx context.Context, userID, grantID string, audit store.AuditEntry) error {
	return m.with(ctx, func(c *memContext) error {
		if l := c.links[userID]; l != nil && l.GrantID == grantID && l.Status == store.AccountLinkLinked {
			l.Status, l.AccountLinkTokens = store.AccountLinkReconnect, store.AccountLinkTokens{}
			c.audits = append(c.audits, audit)
		}
		return nil
	})
}

func (m *memStore) queue(c *memContext, clientID, userID, token string) {
	c.nextID++
	c.outbox = append(c.outbox, store.AccountLinkRevocation{ID: c.nextID, ClientID: clientID, UserID: userID, TokenEnc: token, CreatedAt: time.Now()})
}

func (m *memStore) DeleteLink(ctx context.Context, userID string) error {
	return m.with(ctx, func(c *memContext) error {
		if l := c.links[userID]; l != nil && l.RefreshTokenEnc != "" {
			m.queue(c, l.ClientID, userID, l.RefreshTokenEnc)
		}
		delete(c.links, userID)
		return nil
	})
}

func (m *memStore) QueueRevocation(ctx context.Context, clientID, userID, token string) error {
	return m.with(ctx, func(c *memContext) error { m.queue(c, clientID, userID, token); return nil })
}

func (m *memStore) DueRevocations(ctx context.Context, limit int32) (out []store.AccountLinkRevocation, err error) {
	err = m.with(ctx, func(c *memContext) error {
		out = append(out, c.outbox[:min(len(c.outbox), int(limit))]...)
		return nil
	})
	return
}

func (m *memStore) RetryRevocation(ctx context.Context, id int64, _ time.Time) error {
	return m.with(ctx, func(c *memContext) error {
		for i := range c.outbox {
			if c.outbox[i].ID == id {
				c.outbox[i].Attempts++
			}
		}
		return nil
	})
}

func (m *memStore) DropRevocation(ctx context.Context, id int64) error {
	return m.with(ctx, func(c *memContext) error {
		for i := range c.outbox {
			if c.outbox[i].ID == id {
				c.outbox = append(c.outbox[:i:i], c.outbox[i+1:]...)
				break
			}
		}
		return nil
	})
}

func (m *memStore) Purge(ctx context.Context, _ time.Time) error {
	return m.with(ctx, func(c *memContext) error { c.purged++; return nil })
}

func (m *memStore) Record(ctx context.Context, e store.AuditEntry) error {
	return m.with(ctx, func(c *memContext) error { c.audits = append(c.audits, e); return nil })
}

type fakeLicence struct {
	mu      sync.Mutex
	blocked string
	cluster string
	err     error
	hang    chan struct{}
	proofs  int
}

func (f *fakeLicence) ProofBlocked(context.Context) (string, error) { return f.blocked, nil }
func (f *fakeLicence) InstallID(ctx context.Context) (string, error) {
	return "install-" + hostctx.TenantHostKey(ctx), nil
}
func (f *fakeLicence) ClusterIdentifier(context.Context) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cluster
}

func (f *fakeLicence) asked() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.proofs
}

func (f *fakeLicence) InstallProof(ctx context.Context) (string, error) {
	f.mu.Lock()
	f.proofs++
	err, hang := f.err, f.hang
	f.mu.Unlock()
	if hang != nil {
		select {
		case <-hang:
		case <-ctx.Done():
			return "", license.ErrProofUnavailable
		}
	}
	return "pmip1_" + hostctx.TenantHostKey(ctx), err
}

type portalGrant struct {
	client, current, previous, access string
	ended                             bool
}

type portalStub struct {
	t          *testing.T
	srv        *httptest.Server
	mu         sync.Mutex
	calls      map[string]int
	secrets    map[string]string
	grants     map[string]*portalGrant
	n          int
	expiresIn  int
	fail       map[string]string
	failStatus map[string]int
	failTimes  map[string]int
	hang       map[string]chan struct{}
	metaBody   string
}

func newPortalStub(t *testing.T) *portalStub {
	p := &portalStub{t: t, calls: map[string]int{}, secrets: map[string]string{}, grants: map[string]*portalGrant{}, expiresIn: 600,
		fail: map[string]string{}, failStatus: map[string]int{}, failTimes: map[string]int{}, hang: map[string]chan struct{}{},
		metaBody: `{"enabled":true,"issuer":"x","contract":1,"scopes":["plan","billing"],"self_hosted":false,"screens":[]}`}
	p.srv = httptest.NewServer(p)
	t.Cleanup(p.srv.Close)
	return p
}

// refuse makes the next times calls to path answer with status and an error code; times < 0 means always.
func (p *portalStub) refuse(path string, status int, code string, times int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fail[path], p.failStatus[path], p.failTimes[path] = code, status, times
}

func (p *portalStub) hold(path string) (release func()) {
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

func (p *portalStub) count(path string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls[path]
}

func (p *portalStub) total() int {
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

func (p *portalStub) grant(id string) portalGrant {
	p.mu.Lock()
	defer p.mu.Unlock()
	if g := p.grants[id]; g != nil {
		return *g
	}
	return portalGrant{}
}

func (p *portalStub) liveGrants() int {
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

func (p *portalStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, apiPath)
	_ = r.ParseForm()
	var body map[string]string
	if r.Header.Get("Content-Type") == "application/json" {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	p.mu.Lock()
	p.calls[path]++
	hang := p.hang[path]
	p.mu.Unlock()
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
		refuseWith(w, p.failStatus[path], p.fail[path], "")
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
				_, _ = w.Write([]byte(okBilling))
				return
			}
		}
		refuseWith(w, http.StatusUnauthorized, codeInvalidToken, "")
		return
	}
	id, secret, _ := r.BasicAuth()
	if id == "" || p.secrets[id] != secret {
		refuseWith(w, http.StatusUnauthorized, codeInvalidClient, "")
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

func (p *portalStub) token(w http.ResponseWriter, r *http.Request, client string) {
	var g *portalGrant
	var grantID string
	if r.Form.Get("grant_type") == grantAssertion {
		p.n++
		grantID = fmt.Sprintf("gr_%d", p.n)
		g = &portalGrant{client: client}
		p.grants[grantID] = g
	} else {
		sent := r.Form.Get("refresh_token")
		for k, v := range p.grants {
			if v.client == client && !v.ended && (v.current == sent || v.previous == sent) {
				g, grantID = v, k
			}
		}
		if g == nil {
			refuseWith(w, http.StatusBadRequest, codeInvalidGrant, "revoked")
			return
		}
		g.previous = sent
	}
	p.n++
	g.current, g.access = fmt.Sprintf("pmlr1_%d", p.n), fmt.Sprintf("pmla1_%d", p.n)
	_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":%d,"refresh_token":%q,"refresh_expires_in":5184000,"scope":"plan billing","grant_id":%q,"account":{"contact":{"email":"ana@example.com"}}}`,
		g.access, p.expiresIn, g.current, grantID)
}

type fixture struct {
	t       *testing.T
	s       *Service
	st      *memStore
	lic     *fakeLicence
	portal  *portalStub
	redis   *miniredis.Miniredis
	a, b    context.Context
	advance func(time.Duration)
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = rdb.Close() })
	f := &fixture{t: t, portal: newPortalStub(t), redis: mr, lic: &fakeLicence{cluster: "111"}, st: &memStore{ctxs: map[string]*memContext{}}}
	for _, h := range []string{hostA, hostB} {
		f.st.ctxs[h] = &memContext{server: store.AccountLinkServer{Status: store.AccountLinkNone}, links: map[string]*store.AccountLinkUser{}}
	}
	f.s = f.process(rdb)
	var mu sync.Mutex
	offset := time.Duration(0)
	f.s.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return time.Now().Add(offset) }
	f.advance = func(d time.Duration) { mu.Lock(); offset += d; mu.Unlock(); mr.FastForward(d) }
	f.a = hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: hostA, Slug: "a"})
	f.b = hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: hostB, Slug: "b"})
	return f
}

func (f *fixture) process(rdb *redis.Client) *Service {
	return NewService(Config{Enabled: true, MultiContext: true, HandoffReady: true, PortalOrigin: f.portal.srv.URL, ProductVersion: "2.2.0", HTTP: f.portal.srv.Client()},
		f.st, f.lic, f.st, testEnc(f.t, strings.Repeat("k", 40)), &hostctx.RedisResolver{Default: rdb}, nil)
}

func (f *fixture) link(ctx context.Context, userID string) {
	f.t.Helper()
	if err := f.s.Link(ctx, LinkRequest{UserID: userID, SessionID: "s", Email: "u@example.com", Assertion: "jwt"}); err != nil {
		f.t.Fatalf("link: %v", err)
	}
}

func (f *fixture) row(ctx context.Context, userID string) *store.AccountLinkUser {
	f.t.Helper()
	l, err := f.st.Link(ctx, userID)
	if err != nil {
		f.t.Fatal(err)
	}
	return l
}

func (f *fixture) auditCount(ctx context.Context, event string) int {
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	n := 0
	for _, e := range f.st.at(ctx).audits {
		if e.Event == event {
			n++
		}
	}
	return n
}

func (f *fixture) edit(ctx context.Context, fn func(*memContext)) {
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	fn(f.st.at(ctx))
}
