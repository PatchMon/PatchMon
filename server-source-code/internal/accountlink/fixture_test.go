package accountlink

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink/accountlinktest"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	hostA = "a.example.test"
	hostB = "b.example.test"
)

var bothUses = Uses{Billing: true, Support: true}

type memContext struct {
	server  store.AccountLinkServer
	links   map[string]*store.AccountLinkUser
	joins   map[string]*memJoin
	outbox  []store.AccountLinkRevocation
	audits  []store.AuditEntry
	nextID  int64
	errCode string
	saveErr error
	purged  int
	retryAt time.Time
}

type memStore struct {
	mu         sync.Mutex
	ctxs       map[string]*memContext
	beforeCode func(context.Context)
	duringSave func()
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
		moved := c.server.PortalOrigin != reg.PortalOrigin
		c.server = store.AccountLinkServer{Revision: rev + 1, Status: store.AccountLinkActive, ClientID: reg.ClientID, ClientSecretEnc: reg.ClientSecretEnc,
			PortalOrigin: reg.PortalOrigin, Company: reg.Company, ClusterID: reg.ClusterID}
		for _, l := range c.links {
			if moved || l.ClientID != reg.ClientID {
				l.Status, l.AccountLinkTokens = store.AccountLinkReconnect, store.AccountLinkTokens{}
			}
		}
		c.outbox = slices.DeleteFunc(c.outbox, func(r store.AccountLinkRevocation) bool { return moved || r.EnrolmentID == "" })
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
		if s.Status != store.AccountLinkCopied && s.ClientID == "" && current != "" {
			s.ClusterID = current
		}
		if s.Status != store.AccountLinkCopied && current != "" && s.ClusterID != "" && s.ClusterID != current {
			s.Status, s.ClientID, s.ClientSecretEnc = store.AccountLinkCopied, "", ""
			clear(c.links)
			c.outbox = nil
			c.audits = append(c.audits, audit)
		}
		copied = s.Status == store.AccountLinkCopied
		return nil
	})
	return
}

func (m *memStore) MoveCluster(ctx context.Context, from, current string, audit store.AuditEntry) (moved bool, err error) {
	err = m.with(ctx, func(c *memContext) error {
		if c.saveErr != nil {
			return c.saveErr
		}
		if c.server.ClusterID != from || from == current {
			return nil
		}
		c.server = store.AccountLinkServer{Revision: c.server.Revision + 1, Status: store.AccountLinkNone, PortalOrigin: c.server.PortalOrigin, ClusterID: current}
		clear(c.links)
		c.outbox = nil
		c.audits = append(c.audits, audit)
		moved = true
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

func (m *memStore) SaveLink(ctx context.Context, l store.AccountLinkUser, _ store.AccountLinkExpect, audit store.AuditEntry) (key string, err error) {
	err = m.with(ctx, func(c *memContext) error {
		if c.saveErr != nil {
			return c.saveErr
		}
		if old := c.links[l.UserID]; old != nil && old.ContactSubject != "" && old.ContactSubject == l.ContactSubject {
			l.BrowserKey = old.BrowserKey
		}
		l.Status, key = store.AccountLinkLinked, l.BrowserKey
		c.links[l.UserID] = &l
		c.audits = append(c.audits, audit)
		return nil
	})
	return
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

func (m *memStore) SetScopes(ctx context.Context, userID, grantID string, held, scopes []string) error {
	return m.with(ctx, func(c *memContext) error {
		if l := c.links[userID]; l != nil && l.GrantID == grantID && l.Status == store.AccountLinkLinked && slices.Equal(l.Scopes, held) {
			l.Scopes = scopes
		}
		return nil
	})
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

func (m *memStore) RetryRevocation(ctx context.Context, id int64, next time.Time) error {
	return m.with(ctx, func(c *memContext) error {
		c.retryAt = next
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

type fixture struct {
	t       *testing.T
	s       *Service
	st      *memStore
	lic     *fakeLicence
	portal  *accountlinktest.Portal
	redis   *miniredis.Miniredis
	a, b    context.Context
	advance func(time.Duration)
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = rdb.Close() })
	f := &fixture{t: t, portal: accountlinktest.New(t), redis: mr, lic: &fakeLicence{cluster: "111"}, st: &memStore{ctxs: map[string]*memContext{}}}
	for _, h := range []string{hostA, hostB} {
		f.st.ctxs[h] = &memContext{server: store.AccountLinkServer{Status: store.AccountLinkNone}, links: map[string]*store.AccountLinkUser{}, joins: map[string]*memJoin{}}
	}
	f.s = f.process(rdb)
	var mu sync.Mutex
	start, offset := time.Now(), time.Duration(0)
	f.s.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return start.Add(offset) }
	f.advance = func(d time.Duration) { mu.Lock(); offset += d; mu.Unlock(); mr.FastForward(d) }
	f.a = hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: hostA, Slug: "a"})
	f.b = hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: hostB, Slug: "b"})
	return f
}

func (f *fixture) process(rdb *redis.Client) *Service {
	return NewService(Config{Enabled: true, MultiContext: true, HandoffReady: true, PortalOrigin: f.portal.URL(), ProductVersion: "2.2.0", HTTP: f.portal.Client(), Contexts: func() int { return 2 }},
		f.st, f.lic, f.st, testEnc(f.t, strings.Repeat("k", 40)), &hostctx.RedisResolver{Default: rdb}, nil)
}

const testContact = "contact:1"

// proof is the cookie of a browser that is known for the user's link, or "" without one.
func (f *fixture) proof(ctx context.Context, userID string) string {
	f.t.Helper()
	l := f.row(ctx, userID)
	if l == nil {
		return ""
	}
	v, err := f.s.proveBrowser(ctx, userID, l.ContactSubject, l.BrowserKey)
	if err != nil {
		f.t.Fatal(err)
	}
	return v
}

// who is the user in a browser that is known for the link as it is now.
func (f *fixture) who(ctx context.Context, userID string) Person {
	f.t.Helper()
	if l := f.row(ctx, userID); l != nil {
		return personOf(*l)
	}
	return Person{UserID: userID, BrowserKey: "none"}
}

func (f *fixture) status(ctx context.Context, v Viewer) (Status, error) {
	v.Browser = f.proof(ctx, v.UserID)
	return f.s.Status(ctx, v)
}

func (f *fixture) link(ctx context.Context, userID string) {
	f.t.Helper()
	if err := f.s.Link(ctx, LinkRequest{UserID: userID, Uses: bothUses, SessionID: "s", Email: "u@example.com", Contact: testContact, Assertion: "jwt"}); err != nil {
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
