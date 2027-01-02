package handler

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type fakeLinks struct {
	enrolmentService
	mu       sync.Mutex
	off      bool
	reason   string
	server   string
	linkErr  error
	billErr  error
	needless bool
	hold     chan struct{}
	linked   []accountlink.LinkRequest
	viewed   int

	browserErr error
	proved     []string
	panics     bool
	stuck      bool
	newKey     string

	supportErr error
	query      accountlink.TicketQuery
	asked      []string
}

func (f *fakeLinks) Served(ctx context.Context) bool {
	return !f.off && hostctx.TenantHostKey(ctx) != ""
}
func (f *fakeLinks) Unavailable(context.Context) (string, error) { return f.reason, nil }
func (f *fakeLinks) Status(context.Context, accountlink.Viewer) (accountlink.Status, error) {
	return accountlink.Status{Server: accountlink.ServerStatus{Status: f.server}}, nil
}
func (f *fakeLinks) Billing(context.Context, accountlink.Person, int) (*accountlink.BillingView, error) {
	return &accountlink.BillingView{Billing: accountlink.Billing{Invoices: []accountlink.BillingInvoice{}, Page: 1}, AsOf: time.Unix(0, 0).UTC()}, f.billErr
}
func (f *fakeLinks) Cover(context.Context) (*accountlink.CoverView, error) {
	return &accountlink.CoverView{Unknown: true}, f.supportErr
}
func (f *fakeLinks) Tickets(_ context.Context, _ accountlink.Person, q accountlink.TicketQuery) (*accountlink.TicketList, error) {
	f.query = q
	return &accountlink.TicketList{Tickets: []accountlink.Ticket{}}, f.supportErr
}
func (f *fakeLinks) Ticket(_ context.Context, _ accountlink.Person, reference string) (*accountlink.TicketDetail, error) {
	f.asked = append(f.asked, reference)
	return &accountlink.TicketDetail{Messages: []accountlink.TicketMessage{}}, f.supportErr
}
func (f *fakeLinks) BeginTransfer(context.Context, string, func()) (*accountlink.Transfer, error) {
	return nil, accountlink.ErrUnavailable
}
func (f *fakeLinks) CreateTicket(*accountlink.Transfer, accountlink.Actor, string, *accountlink.Form) (*accountlink.CreatedTicket, error) {
	return nil, accountlink.ErrUnavailable
}
func (f *fakeLinks) ReplyToTicket(*accountlink.Transfer, accountlink.Actor, string, string, *accountlink.Form) (*accountlink.CreatedReply, error) {
	return nil, accountlink.ErrUnavailable
}
func (f *fakeLinks) Attachment(*accountlink.Transfer, accountlink.Person, string, string) (*accountlink.Attachment, error) {
	return nil, accountlink.ErrUnavailable
}
func (f *fakeLinks) RecordBillingViewed(context.Context, string, string, string) { f.viewed++ }
func (f *fakeLinks) NeedsLink(context.Context, string, accountlink.Uses) (bool, error) {
	return !f.needless, nil
}
func (f *fakeLinks) Link(ctx context.Context, req accountlink.LinkRequest) error {
	if f.hold != nil {
		<-f.hold
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.linked = append(f.linked, req)
	return f.linkErr
}

func (f *fakeLinks) PortalLinks(context.Context) bool { return false }
func (f *fakeLinks) PortalLink(context.Context, accountlink.Person, string, string) (string, error) {
	return "", accountlink.ErrUnavailable
}
func (f *fakeLinks) RecordPortalOpened(context.Context, accountlink.Actor, string) {}
func (f *fakeLinks) CheckBrowser(_ context.Context, userID, _ string) (accountlink.Person, error) {
	return accountlink.Person{UserID: userID, BrowserKey: "k"}, f.browserErr
}
func (f *fakeLinks) StillKnown(context.Context, accountlink.Person) error { return nil }
func (f *fakeLinks) Connect(ctx context.Context, req accountlink.LinkRequest, _ string) (string, error) {
	return "proof", f.Link(ctx, req)
}
func (f *fakeLinks) ProveAtSignIn(ctx context.Context, _, contact, _ string) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stuck {
		<-ctx.Done()
		return "", "", ctx.Err()
	}
	if f.panics {
		panic("broken")
	}
	f.proved = append(f.proved, contact)
	return "proof", f.newKey, f.browserErr
}

func (f *fakeLinks) calls() []accountlink.LinkRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]accountlink.LinkRequest(nil), f.linked...)
}

type fakePeople struct {
	users   map[string]*models.User
	pending *store.SessionAuthState
	billing bool
	support bool
	audits  []store.AuditEntry
}

func (f *fakePeople) GetByID(_ context.Context, id string) (*models.User, error) {
	if u := f.users[id]; u != nil {
		return u, nil
	}
	return nil, pgx.ErrNoRows
}

func (f *fakePeople) GetByPortalSubject(_ context.Context, sub string) (*models.User, error) {
	for _, u := range f.users {
		if u.PortalSubject != nil && *u.PortalSubject == sub {
			return u, nil
		}
	}
	return nil, pgx.ErrNoRows
}

func (f *fakePeople) EmailHeldByAnother(_ context.Context, id, email string) (bool, error) {
	for _, u := range f.users {
		if u.ID != id && store.PortalEmailsMatch(u.Email, email) {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakePeople) GetAuthState(context.Context, string, string) (*store.SessionAuthState, error) {
	return f.pending, nil
}

func (f *fakePeople) GetByRole(context.Context, string) (*models.RolePermission, error) {
	return &models.RolePermission{CanManageBilling: f.billing, CanUseSupport: f.support}, nil
}

func (f *fakePeople) Record(_ context.Context, e store.AuditEntry) error {
	f.audits = append(f.audits, e)
	return nil
}

type linkHandlerFixture struct {
	*portalFixture
	h      *AccountLinkHandler
	links  *fakeLinks
	people *fakePeople
}

func newLinkHandlerFixture(t *testing.T) *linkHandlerFixture {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	states := store.NewPortalHandoffStore(&hostctx.RedisResolver{Default: rdb})
	cfg := &config.Config{PortalHandoffPublicKeys: "k1=" + base64.RawURLEncoding.EncodeToString(pub), PortalHandoffIssuer: portalTestIssuer, PortalHandoffURL: portalTestURL}
	ph := NewPortalHandoffHandler(cfg, nil, states, nil, nil, nil, &AuthHandler{}, nil)
	sub := "contact:7"
	people := &fakePeople{billing: true, pending: &store.SessionAuthState{}, users: map[string]*models.User{
		"ana":   {ID: "ana", Email: "ana@example.com", IsActive: true},
		"bob":   {ID: "bob", Email: "bob@example.com", IsActive: false},
		"bound": {ID: "bound", Email: "bound@example.com", IsActive: true, PortalSubject: &sub},
	}}
	links := &fakeLinks{server: store.AccountLinkActive}
	f := &linkHandlerFixture{links: links, people: people, h: NewAccountLinkHandler(links, ph, states, people, people, people, people, true, nil)}
	f.portalFixture = &portalFixture{t: t, mr: mr, ph: ph, priv: priv, ctx: hostctx.WithEntry(context.Background(), &hostctx.Entry{Slug: portalTestSlug, Host: portalTestHost})}
	return f
}

func as(ctx context.Context, userID, sessionID string) context.Context {
	ctx = context.WithValue(ctx, middleware.UserIDKey, userID)
	ctx = context.WithValue(ctx, middleware.UserRoleKey, "admin")
	return context.WithValue(ctx, middleware.SessionIDKey, sessionID)
}

func (f *linkHandlerFixture) post(ctx context.Context, h http.HandlerFunc, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/account-link/cloud", strings.NewReader(body)).WithContext(ctx)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h(rec, r)
	return rec
}

func (f *linkHandlerFixture) start(ctx context.Context, body string) *http.Cookie {
	f.t.Helper()
	rec := f.post(ctx, f.h.CloudStart, body)
	if rec.Code != http.StatusOK {
		f.t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	var out map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out) != 1 {
		f.t.Fatalf("start body %s", rec.Body)
	}
	u, err := url.Parse(out["url"])
	if err != nil {
		f.t.Fatal(err)
	}
	c := rec.Result().Cookies()[0]
	if c.Name != accountLinkCookieName(c.Value) || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/api/v1/account-link/cloud" || c.MaxAge != 1200 {
		f.t.Errorf("cookie %+v", c)
	}
	if u.Scheme+"://"+u.Host+u.Path != portalTestURL || u.Query().Get("ctx") != portalTestSlug || u.Query().Get("state") != c.Value {
		f.t.Errorf("url %s", u)
	}
	return c
}

func (f *linkHandlerFixture) complete(ctx context.Context, c *http.Cookie, assertion string) *httptest.ResponseRecorder {
	return f.post(ctx, f.h.CloudComplete, `{"assertion":"`+assertion+`"}`, c)
}

func wantCode(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) map[string]any {
	t.Helper()
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != status || out["code"] != code || out["error"] == "" || out["error"] == nil {
		t.Errorf("got %d %s, want %d %s", rec.Code, rec.Body, status, code)
	}
	return out
}

func browserCookieIn(rec *httptest.ResponseRecorder, ctx context.Context, userID string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == accountlink.BrowserCookieName(ctx, userID) {
			return c
		}
	}
	return nil
}

const startBilling = `{"return_path":"/settings/billing","confirm_email":null}`

func TestCloudConnect(t *testing.T) {
	f := newLinkHandlerFixture(t)
	ana := as(f.ctx, "ana", "s1")
	c := f.start(ana, startBilling)
	assertion := f.sign(f.claims("contact:1", "ANA@example.com", c.Value))
	rec := f.complete(ana, c, assertion)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"return_path":"/settings/billing"}` {
		t.Fatalf("complete: %d %s", rec.Code, rec.Body)
	}
	got := f.links.calls()
	if len(got) != 1 || got[0].UserID != "ana" || got[0].SessionID != "s1" || got[0].Email != "ana@example.com" || got[0].Assertion != assertion || got[0].PortalSubject != nil {
		t.Errorf("link %+v", got)
	}
	if got[0].Contact != "contact:1" {
		t.Errorf("contact %q", got[0].Contact)
	}
	proof := browserCookieIn(rec, f.ctx, "ana")
	if proof == nil || len(rec.Result().Cookies()) != 2 {
		t.Fatalf("cookies %+v", rec.Result().Cookies())
	}
	if !strings.HasPrefix(proof.Name, "__Host-") || !proof.HttpOnly || !proof.Secure || proof.SameSite != http.SameSiteLaxMode || proof.Path != "/" || proof.Domain != "" || proof.MaxAge != 180*24*3600 {
		t.Errorf("cookie %+v", proof)
	}
	if other := accountlink.BrowserCookieName(f.ctx, "bob"); proof.Name == other {
		t.Error("two users share a cookie name")
	}
	wantCode(t, f.complete(ana, c, assertion), http.StatusBadRequest, "state_invalid")
	c2 := f.start(ana, startBilling)
	replay := f.claims("contact:1", "ana@example.com", c2.Value)
	f.complete(ana, c2, f.sign(replay))
	c3 := f.start(ana, startBilling)
	replay.Nonce = c3.Value
	wantCode(t, f.complete(ana, c3, f.sign(replay)), http.StatusBadRequest, "assertion_invalid")
}

func TestTwoConnectsDoNotDisturbEachOther(t *testing.T) {
	f := newLinkHandlerFixture(t)
	ana := as(f.ctx, "ana", "s1")
	first, second := f.start(ana, startBilling), f.start(ana, `{"return_path":"/settings/support"}`)
	if first.Name == second.Name {
		t.Fatal("both attempts use one cookie")
	}
	for _, step := range []struct {
		c    *http.Cookie
		path string
	}{{second, "/settings/support"}, {first, "/settings/billing"}} {
		assertion := f.sign(f.claims("contact:1", "ana@example.com", step.c.Value))
		rec := f.post(ana, f.h.CloudComplete, `{"assertion":"`+assertion+`"}`, first, second)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), step.path) {
			t.Fatalf("%s: %d %s", step.path, rec.Code, rec.Body)
		}
		for _, c := range rec.Result().Cookies() {
			if strings.HasPrefix(c.Name, accountLinkCookie) && (c.Name != step.c.Name || c.MaxAge >= 0 || c.Value != "") {
				t.Errorf("%s: cookie %+v", step.path, c)
			}
		}
	}
	if n := len(f.links.calls()); n != 2 {
		t.Errorf("%d links", n)
	}
}

func TestCloudCompleteLeavesOtherAttemptsAlone(t *testing.T) {
	f := newLinkHandlerFixture(t)
	ana := as(f.ctx, "ana", "s1")
	c := f.start(ana, startBilling)
	good := f.sign(f.claims("contact:1", "ana@example.com", c.Value))
	for name, assertion := range map[string]string{
		"not a token":        "x",
		"no nonce":           f.sign(f.claims("contact:1", "ana@example.com", "")),
		"a stranger's nonce": f.sign(f.claims("contact:1", "ana@example.com", generateState())),
	} {
		rec := f.complete(ana, c, assertion)
		wantCode(t, rec, http.StatusBadRequest, "state_invalid")
		if n := len(rec.Result().Cookies()); n != 0 {
			t.Errorf("%s: %d cookies", name, n)
		}
	}
	forged := *c
	forged.Value = generateState()
	wantCode(t, f.complete(ana, &forged, good), http.StatusBadRequest, "state_invalid")
	if rec := f.complete(ana, c, good); rec.Code != http.StatusOK {
		t.Errorf("the attempt was used up: %d %s", rec.Code, rec.Body)
	}
}

func TestCloudCompleteRefusesAnUnsignedAnswerWithTheRightNonce(t *testing.T) {
	f := newLinkHandlerFixture(t)
	ana := as(f.ctx, "ana", "s1")
	c := f.start(ana, startBilling)
	good := f.sign(f.claims("contact:1", "ana@example.com", c.Value))
	unsigned := good[:strings.LastIndex(good, ".")+1] + base64.RawURLEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))
	wantCode(t, f.complete(ana, c, unsigned), http.StatusBadRequest, "assertion_invalid")
	wantCode(t, f.complete(ana, c, good), http.StatusBadRequest, "state_invalid")
	if len(f.links.calls()) != 0 {
		t.Error("something was linked")
	}
}

func TestCloudCompleteIsTiedToUserAndSession(t *testing.T) {
	f := newLinkHandlerFixture(t)
	for name, other := range map[string]context.Context{"another user": as(f.ctx, "bound", "s1"), "another session": as(f.ctx, "ana", "s2")} {
		c := f.start(as(f.ctx, "ana", "s1"), startBilling)
		a := f.sign(f.claims("contact:1", "ana@example.com", c.Value))
		wantCode(t, f.complete(other, c, a), http.StatusBadRequest, "state_invalid")
		if rec := f.complete(as(f.ctx, "ana", "s1"), c, a); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: the state was still usable", name)
		}
	}
	if len(f.links.calls()) != 0 {
		t.Error("something was linked")
	}
	if len(f.people.audits) == 0 || f.people.audits[0].Event != accountlink.EventUserRefused {
		t.Errorf("audits %+v", f.people.audits)
	}
}

func TestSignInAndConnectAssertionsAreNotInterchangeable(t *testing.T) {
	f := newLinkHandlerFixture(t)
	ana := as(f.ctx, "ana", "s1")
	state := generateState()
	if err := f.h.states.CreateState(f.ctx, state, time.Minute); err != nil {
		t.Fatal(err)
	}
	signIn := f.sign(f.claims("contact:1", "ana@example.com", state))
	wantCode(t, f.complete(ana, &http.Cookie{Name: accountLinkCookieName(state), Value: state}, signIn), http.StatusBadRequest, "state_invalid")
	c := f.start(ana, startBilling)
	wantCode(t, f.complete(ana, c, signIn), http.StatusBadRequest, "state_invalid")
	c = f.start(ana, startBilling)
	if ok, err := f.h.states.ConsumeState(f.ctx, c.Value); ok || err != nil {
		t.Errorf("a connect state passed as a sign-in state: %v %v", ok, err)
	}
}

func TestCloudCompletePersonTable(t *testing.T) {
	for name, tc := range map[string]struct {
		user, sub, email, confirm string
		code                      string
	}{
		"own subject, email changed":      {"bound", "contact:7", "new@example.com", "", ""},
		"user bound to another subject":   {"bound", "contact:2", "bound@example.com", "", "different_person"},
		"subject of another user":         {"ana", "contact:7", "ana@example.com", "", "different_person"},
		"email of another user":           {"ana", "contact:2", "bound@example.com", "", "different_person"},
		"email of an inactive user":       {"ana", "contact:2", "BOB@example.com", "", "different_person"},
		"another user's email, confirmed": {"ana", "contact:2", "bob@example.com", "bob@example.com", "different_person"},
		"same email":                      {"ana", "contact:2", "Ana@example.com", "", ""},
		"unknown email":                   {"ana", "contact:2", "ana@work.example.com", "", "confirm_person"},
		"unknown email, confirmed":        {"ana", "contact:2", "ana@work.example.com", "Ana@work.example.com", ""},
		"other email confirmed":           {"ana", "contact:2", "ana@work.example.com", "x@example.com", "confirm_person"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkHandlerFixture(t)
			ctx := as(f.ctx, tc.user, "s1")
			body := startBilling
			if tc.confirm != "" {
				body = `{"return_path":"/settings/billing","confirm_email":"` + tc.confirm + `"}`
			}
			c := f.start(ctx, body)
			rec := f.complete(ctx, c, f.sign(f.claims(tc.sub, tc.email, c.Value)))
			if tc.code == "" {
				if rec.Code != http.StatusOK || len(f.links.calls()) != 1 {
					t.Errorf("%d %s", rec.Code, rec.Body)
				}
				return
			}
			out := wantCode(t, rec, http.StatusConflict, tc.code)
			if tc.code == "confirm_person" && out["email"] != tc.email {
				t.Errorf("email = %v", out["email"])
			}
			if len(f.links.calls()) != 0 {
				t.Error("linked")
			}
		})
	}
}

func TestCloudStartRefusals(t *testing.T) {
	f := newLinkHandlerFixture(t)
	ana := as(f.ctx, "ana", "s1")
	for _, body := range []string{``, `{}`, `{"return_path":"https://evil.example"}`, `{"return_path":"/settings/billing/"}`, `{"return_path":"//evil"}`,
		`{"return_path":"/settings/billing","confirm_email":"x"}`, `{"return_path":"/settings/billing","confirm_email":"A <a@example.com>"}`} {
		wantCode(t, f.post(ana, f.h.CloudStart, body), http.StatusBadRequest, "invalid_request")
	}
	wantCode(t, f.post(as(f.ctx, "ana", ""), f.h.CloudStart, startBilling), http.StatusUnauthorized, "session_ended")
	for _, reason := range []string{accountlink.ReasonWeakKey, accountlink.ReasonPortalOff, accountlink.ReasonNoLicence, accountlink.ReasonOfflineLicence} {
		f.links.reason = reason
		wantCode(t, f.post(ana, f.h.CloudStart, startBilling), http.StatusConflict, reason)
		wantCode(t, f.post(ana, f.h.CloudComplete, `{"assertion":"x"}`), http.StatusConflict, reason)
	}
	f.links.reason, f.links.server = "", store.AccountLinkCopied
	wantCode(t, f.post(ana, f.h.CloudStart, startBilling), http.StatusConflict, "copied")
	f.links.server = store.AccountLinkActive
	f.ph.cfg.Env = "production"
	wantCode(t, f.post(ana, f.h.CloudStart, startBilling), http.StatusConflict, accountlink.ReasonNeedsHTTPS)
}

func TestCloudStartOnACustomDomain(t *testing.T) {
	f := newLinkHandlerFixture(t)
	h := hostctx.Middleware(aliasRegistry(t), aliasPools(t), nil, nil, nil, "")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.h.CloudStart(w, r.WithContext(as(r.Context(), "ana", "s1")))
	}))
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(startBilling))
	r.Header.Set("X-Forwarded-Host", "patch.customer.test")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if out := wantCode(t, rec, http.StatusConflict, "use_primary_host"); out["address"] != "https://"+portalTestHost {
		t.Errorf("address = %v", out["address"])
	}
}

func TestStateOfOneContextIsUselessInAnother(t *testing.T) {
	f := newLinkHandlerFixture(t)
	c := f.start(as(f.ctx, "ana", "s1"), startBilling)
	other := hostctx.WithEntry(context.Background(), &hostctx.Entry{Slug: "other", Host: "other.example.test"})
	a := f.sign(f.claims("contact:1", "ana@example.com", c.Value))
	wantCode(t, f.complete(as(other, "ana", "s1"), c, a), http.StatusBadRequest, "state_invalid")
	co := f.post(as(other, "ana", "s1"), f.h.CloudStart, startBilling).Result().Cookies()[0]
	wantCode(t, f.complete(as(other, "ana", "s1"), co, f.sign(f.claims("contact:1", "ana@example.com", co.Value))), http.StatusBadRequest, "assertion_invalid")
}

func TestAccountLinkRoutesOutsideAContext(t *testing.T) {
	f := newLinkHandlerFixture(t)
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("reached the handler") })
	wantCode(t, f.post(as(context.Background(), "ana", "s1"), f.h.RequireServed(next).ServeHTTP, ""), http.StatusNotFound, "not_found")
	wantCode(t, f.post(as(context.Background(), "ana", "s1"), f.h.Status, ""), http.StatusNotFound, "not_found")
	f.links.off = true
	wantCode(t, f.post(as(f.ctx, "ana", "s1"), f.h.RequireServed(next).ServeHTTP, ""), http.StatusNotFound, "not_found")
	if rec := f.post(as(f.ctx, "ana", "s1"), f.h.Status, ""); rec.Code != http.StatusOK {
		t.Errorf("status while off: %d", rec.Code)
	}
}

func TestAccountLinkErrorCodes(t *testing.T) {
	f := newLinkHandlerFixture(t)
	ctx := as(f.ctx, "ana", "s1")
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{accountlink.ErrNotLinked, 409, "not_linked"},
		{accountlink.ErrReconnect, 409, "reconnect"},
		{accountlink.ErrNeedsScope, 409, "insufficient_scope"},
		{accountlink.ErrBillingRole, 403, "billing_role_required"},
		{accountlink.ErrDisabled, 409, "portal_off"},
		{accountlink.ErrCopied, 409, "copied"},
		{accountlink.ErrUnavailable, 503, "temporarily_unavailable"},
		{accountlink.ErrServerLink, 503, "temporarily_unavailable"},
		{&accountlink.APIError{Status: 429, Code: "rate_limited", RetryAfter: 30 * time.Second}, 429, "rate_limited"},
		{&accountlink.APIError{Status: 400, Code: "invalid_grant"}, 400, "assertion_invalid"},
		{&accountlink.APIError{Status: 403, Code: "access_denied"}, 403, "access_denied"},
		{store.ErrAccountLinkSession, 401, "session_ended"},
		{store.ErrAccountLinkUserChanged, 409, "different_person"},
		{errors.New("pgx: secret detail"), 503, "temporarily_unavailable"},
	} {
		f.links.billErr = tc.err
		rec := f.post(ctx, f.h.Billing, "")
		wantCode(t, rec, tc.status, tc.code)
		if strings.Contains(rec.Body.String(), "secret detail") {
			t.Error("internal error shown")
		}
	}
	f.links.billErr = nil
	for page, status := range map[string]int{"0": 400, "-1": 400, "x": 400, "101": 400, "100": 200} {
		rec := httptest.NewRecorder()
		f.h.Billing(rec, httptest.NewRequest(http.MethodGet, "/?page="+page, nil).WithContext(ctx))
		if rec.Code != status {
			t.Errorf("page %s: %d", page, rec.Code)
		}
	}
	f.links.viewed = 0
	rec := f.post(ctx, f.h.Billing, "")
	want := `{"card":null,"direct_debit":false,"plan":null,"invoices":[],"page":1,"per_page":0,"total":0,"as_of":"1970-01-01T00:00:00Z","stale":false}`
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != 200 || got != want || f.links.viewed != 1 {
		t.Errorf("%d %s, viewed %d", rec.Code, got, f.links.viewed)
	}
}

func TestAfterSignInNeverWaitsForThePortal(t *testing.T) {
	f := newLinkHandlerFixture(t)
	f.links.hold = make(chan struct{})
	r := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(f.ctx)
	start := time.Now()
	f.h.AfterSignIn(httptest.NewRecorder(), r, f.people.users["ana"], "s1", "contact:1", "jwt")
	if d := time.Since(start); d > time.Second {
		t.Errorf("waited %v", d)
	}
	close(f.links.hold)
	for deadline := time.Now().Add(5 * time.Second); len(f.links.calls()) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never linked")
		}
	}
	if got := f.links.calls()[0]; got.UserID != "ana" || got.SessionID != "s1" || got.Email != "ana@example.com" || got.Contact != "contact:1" {
		t.Errorf("link %+v", got)
	}
}

func TestSignInLinksOnlyAnUnrestrictedSession(t *testing.T) {
	for name, tc := range map[string]struct {
		edit          func(*linkHandlerFixture)
		known, linked bool
		without       bool
	}{
		"allowed":               {edit: func(*linkHandlerFixture) {}, known: true, linked: true},
		"2FA set-up pending":    {edit: func(f *linkHandlerFixture) { f.people.pending.TfaEnrolmentPending = true }},
		"password pending":      {edit: func(f *linkHandlerFixture) { f.people.pending.PasswordChangePending = true }},
		"no session":            {edit: func(f *linkHandlerFixture) { f.people.pending = nil }},
		"no billing permission": {edit: func(f *linkHandlerFixture) { f.people.billing = false }},
		"already linked":        {edit: func(f *linkHandlerFixture) { f.links.needless = true }, known: true},
		"proof hangs":           {edit: func(f *linkHandlerFixture) { f.links.stuck = true }, linked: true},
		"proof panics":          {edit: func(f *linkHandlerFixture) { f.links.panics = true }, linked: true},
		"proof fails":           {edit: func(f *linkHandlerFixture) { f.links.browserErr = errors.New("no database") }, linked: true},
		"confirmed, linked":     {edit: func(*linkHandlerFixture) {}, without: true, known: true},
		"confirmed, not linked": {edit: func(f *linkHandlerFixture) { f.links.newKey = "k" }, without: true},
		"switched off":          {edit: func(f *linkHandlerFixture) { f.links.off = true }},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkHandlerFixture(t)
			tc.edit(f)
			assertion := "jwt"
			if tc.without {
				assertion = ""
			}
			rec, start := httptest.NewRecorder(), time.Now()
			f.h.AfterSignIn(rec, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(f.ctx), f.people.users["ana"], "s1", "contact:1", assertion)
			if d := time.Since(start); d > time.Second {
				t.Errorf("the sign-in waited %v", d)
			}
			if got := browserCookieIn(rec, f.ctx, "ana") != nil; got != tc.known || (!tc.known && len(rec.Header()) != 0) {
				t.Errorf("known %v, headers %v", got, rec.Header())
			}
			if tc.linked {
				eventually(t, "linked", func() bool { return len(f.links.calls()) == 1 })
				return
			}
			time.Sleep(20 * time.Millisecond)
			if len(f.links.calls()) != 0 {
				t.Error("linked")
			}
		})
	}
	var none *AccountLinkHandler
	none.AfterSignIn(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil), nil, "s1", "contact:1", "jwt")
}

func TestANewLinkGetsTheKeyOfItsFirstBrowser(t *testing.T) {
	f := newLinkHandlerFixture(t)
	f.links.newKey = "chosen"
	f.h.AfterSignIn(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil).WithContext(f.ctx), f.people.users["ana"], "s1", "contact:1", "jwt")
	eventually(t, "linked", func() bool { return len(f.links.calls()) == 1 })
	if got := f.links.calls()[0]; got.BrowserKey != "chosen" {
		t.Errorf("link %+v", got)
	}
}

func TestSignInOnACustomDomainMarksNoBrowser(t *testing.T) {
	for host, want := range map[string]bool{portalTestHost: true, "patch.customer.test": false} {
		f := newLinkHandlerFixture(t)
		h := hostctx.Middleware(aliasRegistry(t), aliasPools(t), nil, nil, nil, "")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			f.h.AfterSignIn(w, r, f.people.users["ana"], "s1", "contact:1", "jwt")
		}))
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.Header.Set("X-Forwarded-Host", host)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if got := len(rec.Result().Cookies()) != 0; got != want {
			t.Errorf("%s: cookies %v", host, rec.Result().Cookies())
		}
		eventually(t, "linked", func() bool { return len(f.links.calls()) == 1 })
	}
}

func TestRefusedConnectProvesNoBrowser(t *testing.T) {
	f := newLinkHandlerFixture(t)
	f.links.linkErr = accountlink.ErrUnavailable
	ana := as(f.ctx, "ana", "s1")
	c := f.start(ana, startBilling)
	rec := f.complete(ana, c, f.sign(f.claims("contact:1", "ana@example.com", c.Value)))
	wantCode(t, rec, http.StatusServiceUnavailable, "temporarily_unavailable")
	if browserCookieIn(rec, f.ctx, "ana") != nil {
		t.Error("the browser was marked")
	}
}

func aliasRegistry(t *testing.T) *hostctx.Registry {
	return hostctxtest.Registry(t, &hostctx.Entry{ID: "1", Slug: portalTestSlug, Host: portalTestHost, DatabaseURL: "test", Aliases: []string{"patch.customer.test"}})
}

func aliasPools(t *testing.T) *hostctx.PoolCache {
	return hostctxtest.PoolCache(aliasRegistry(t), map[string]*database.DB{portalTestHost: {}})
}

func TestSupportErrorCodes(t *testing.T) {
	f := newLinkHandlerFixture(t)
	ctx := as(f.ctx, "ana", "s1")
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{accountlink.ErrNotLinked, 409, "not_linked"},
		{accountlink.ErrReconnect, 409, "reconnect"},
		{accountlink.ErrNeedsScope, 409, "insufficient_scope"},
		{accountlink.ErrCopied, 409, "copied"},
		{accountlink.ErrDisabled, 409, "portal_off"},
		{accountlink.ErrUnavailable, 503, "temporarily_unavailable"},
		{&accountlink.APIError{Status: 404, Code: "not_found"}, 404, "not_found"},
		{&accountlink.APIError{Status: 403, Code: "support_not_included"}, 403, "support_not_included"},
		{&accountlink.APIError{Status: 403, Code: "access_denied"}, 403, "access_denied"},
		{&accountlink.APIError{Status: 409, Code: "ticket_closed"}, 409, "ticket_closed"},
		{&accountlink.APIError{Status: 503, Code: "cover_unknown"}, 503, "cover_unknown"},
		{&accountlink.APIError{Status: 429, Code: "rate_limited", RetryAfter: time.Minute}, 429, "rate_limited"},
		{&accountlink.APIError{Status: 503, Code: "temporarily_unavailable", RetryAfter: time.Minute}, 503, "temporarily_unavailable"},
	} {
		f.links.supportErr = tc.err
		for _, h := range []http.HandlerFunc{f.h.SupportCover, f.h.Tickets} {
			out := wantCode(t, f.post(ctx, h, ""), tc.status, tc.code)
			var ae *accountlink.APIError
			if errors.As(tc.err, &ae) && ae.RetryAfter > 0 && out["retry_after"] != float64(60) {
				t.Errorf("%s: retry_after %v", tc.code, out["retry_after"])
			}
		}
	}
	f.links.supportErr, f.links.reason = nil, accountlink.ReasonPortalOff
	for _, h := range []http.HandlerFunc{f.h.SupportCover, f.h.Tickets} {
		wantCode(t, f.post(ctx, h, ""), http.StatusConflict, "portal_off")
	}
}

func TestTicketRequestsAreChecked(t *testing.T) {
	f := newLinkHandlerFixture(t)
	router := chi.NewRouter()
	router.Get("/support/tickets", f.h.Tickets)
	router.Get("/support/tickets/{reference}", f.h.Ticket)
	get := func(path string) int {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil).WithContext(as(f.ctx, "ana", "s1")))
		return rec.Code
	}
	for path, want := range map[string]int{
		"": 200, "?state=all&page=100&per_page=50": 200, "?state=closed": 400, "?page=0": 400, "?page=101": 400, "?per_page=51": 400, "?per_page=x": 400,
		"/T-2652-0007": 200, "/T-123456": 200, "/T-1": 404, "/..%2f..%2fbilling": 404, "/T-2652-0007%3fx=1": 404, "/T-2652-0007%2f..%2fbilling": 404, "/T%2D2652%2D0007x": 404,
	} {
		if got := get("/support/tickets" + path); got != want {
			t.Errorf("%s: %d, want %d", path, got, want)
		}
	}
	if len(f.links.asked) != 2 {
		t.Errorf("asked for %q", f.links.asked)
	}
}

func TestSupportOnlyUserConnects(t *testing.T) {
	f := newLinkHandlerFixture(t)
	f.people.billing, f.people.support = false, true
	ana := as(f.ctx, "ana", "s1")
	c := f.start(ana, `{"return_path":"/settings/support"}`)
	if rec := f.complete(ana, c, f.sign(f.claims("contact:1", "ana@example.com", c.Value))); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "/settings/support") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if err := f.h.linkAfterSignIn(f.ctx, f.people.users["ana"], accountlink.LinkRequest{UserID: "ana", SessionID: "s1"}); err != nil {
		t.Fatal(err)
	}
	for _, got := range f.links.calls() {
		if got.Uses != (accountlink.Uses{Support: true}) {
			t.Errorf("asked for %+v", got.Uses)
		}
	}
	if n := len(f.links.calls()); n != 2 {
		t.Errorf("links = %d", n)
	}
}
