package accountlink

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink/accountlinktest"
)

const (
	TestHostA = hostA
	TestHostB = hostB
)

// TestFixture opens the in-memory fixture to tests that go through the HTTP handlers.
type TestFixture struct {
	read string
	*fixture
	Service *Service
	Portal  *accountlinktest.Portal
	A, B    context.Context
}

func NewTestFixture(t *testing.T) *TestFixture {
	f := newTicketFixture(t)
	return &TestFixture{read: f.now().Format(time.RFC3339), fixture: f, Service: f.s, Portal: f.portal, A: f.a, B: f.b}
}

func (f *TestFixture) Connect(ctx context.Context, userID string) { f.link(ctx, userID) }

// Proof is the cookie of a browser that is known for the user.
func (f *TestFixture) Proof(ctx context.Context, userID string) *http.Cookie {
	return &http.Cookie{Name: BrowserCookieName(ctx, userID), Value: f.proof(ctx, userID)}
}

func (f *TestFixture) Who(ctx context.Context, userID string) Person { return f.who(ctx, userID) }

func (f *TestFixture) SwitchPortalLinks(on bool) { f.s.cfg.PortalLinks = on }

func (f *TestFixture) Scopes(ctx context.Context, userID string) string {
	return strings.Join(f.row(ctx, userID).Scopes, " ")
}

// Refresh makes the next question to the portal ask what it offers.
func (f *TestFixture) Refresh() { f.s.recheckMeta(); f.s.meta.known = false }

func (f *TestFixture) RedisDump() string { return f.redis.Dump() }

func (f *TestFixture) Advance(d time.Duration) { f.advance(d) }

func (f *TestFixture) Audits(ctx context.Context) string {
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	b, _ := json.Marshal(f.st.at(ctx).audits)
	return string(b)
}

func (f *TestFixture) LogTo(w io.Writer) {
	f.s.log = slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func (f *TestFixture) TransferTimes(idle, whole time.Duration) {
	f.s.transferIdle, f.s.transferLimit = idle, whole
}

func (f *TestFixture) SlotsInUse() int {
	f.s.slots.mu.Lock()
	defer f.s.slots.mu.Unlock()
	return f.s.slots.total
}

func (f *TestFixture) Recorder() interface {
	Auditor
} {
	return f.st
}

func CoverTime(f *TestFixture) string { return f.read }
