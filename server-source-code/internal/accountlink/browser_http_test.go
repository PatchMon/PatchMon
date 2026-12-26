package accountlink_test

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink/accountlinktest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/portalhandoff"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	ownDomain  = "patch.customer.test"
	testIssuer = "https://portal.example.test"
)

type people struct{}

func (people) GetByID(_ context.Context, id string) (*models.User, error) {
	return &models.User{ID: id, Email: id + "@example.com", Role: "admin", IsActive: true}, nil
}
func (people) GetByPortalSubject(context.Context, string) (*models.User, error) {
	return nil, pgx.ErrNoRows
}
func (people) EmailHeldByAnother(context.Context, string, string) (bool, error) { return false, nil }
func (people) GetAuthState(context.Context, string, string) (*store.SessionAuthState, error) {
	return &store.SessionAuthState{}, nil
}

type allowed struct{ noBilling, noSupport bool }

func (a *allowed) GetByRole(context.Context, string) (*models.RolePermission, error) {
	return &models.RolePermission{CanManageBilling: !a.noBilling, CanUseSupport: !a.noSupport}, nil
}

// site is the account link behind the real context middleware, with real assertions and no database.
type site struct {
	*accountlink.TestFixture
	t    *testing.T
	h    http.Handler
	priv ed25519.PrivateKey
	may  allowed
	logs syncBuffer
	// joiners are the users whose email says who set it; everybody else is one of people.
	joiners map[string]*models.User
	// between runs once, right after a browser was accepted.
	between func()
	// after runs once, right after the service has answered.
	after func()
}

type raced struct {
	*accountlink.Service
	s *site
}

func (r raced) CheckBrowser(ctx context.Context, userID, cookie string) (accountlink.Person, error) {
	who, err := r.Service.CheckBrowser(ctx, userID, cookie)
	if fn := r.s.between; fn != nil && err == nil {
		r.s.between = nil
		fn()
	}
	return who, err
}

func (r raced) answered() {
	if fn := r.s.after; fn != nil {
		r.s.after = nil
		fn()
	}
}

func (r raced) Billing(ctx context.Context, who accountlink.Person, page int) (*accountlink.BillingView, error) {
	v, err := r.Service.Billing(ctx, who, page)
	r.answered()
	return v, err
}

func (r raced) Tickets(ctx context.Context, who accountlink.Person, q accountlink.TicketQuery) (*accountlink.TicketList, error) {
	v, err := r.Service.Tickets(ctx, who, q)
	r.answered()
	return v, err
}

func (r raced) Ticket(ctx context.Context, who accountlink.Person, reference string) (*accountlink.TicketDetail, error) {
	v, err := r.Service.Ticket(ctx, who, reference)
	r.answered()
	return v, err
}

func (r raced) Attachment(t *accountlink.Transfer, who accountlink.Person, reference, id string) (*accountlink.Attachment, error) {
	v, err := r.Service.Attachment(t, who, reference, id)
	r.answered()
	return v, err
}

func (r raced) PortalLink(ctx context.Context, who accountlink.Person, screen, ref string) (string, error) {
	v, err := r.Service.PortalLink(ctx, who, screen, ref)
	r.answered()
	return v, err
}

func newSite(t *testing.T) *site {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	s := &site{TestFixture: accountlink.NewTestFixture(t), t: t, priv: priv}
	s.serve(s.Service, pub, rdb)
	return s
}

func (s *site) serve(links *accountlink.Service, pub ed25519.PublicKey, rdb *redis.Client) {
	states := store.NewPortalHandoffStore(&hostctx.RedisResolver{Default: rdb})
	cfg := &config.Config{PortalHandoffPublicKeys: "k1=" + base64.RawURLEncoding.EncodeToString(pub), PortalHandoffIssuer: testIssuer, PortalHandoffURL: testIssuer + "/patchmon/handoff"}
	portal := handler.NewPortalHandoffHandler(cfg, nil, states, nil, nil, nil, &handler.AuthHandler{}, nil)
	h := handler.NewAccountLinkHandler(raced{links, s}, portal, states, joiners{s: s}, people{}, &s.may, s.Recorder(), true, slog.New(slog.NewTextHandler(&s.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	reg := hostctxtest.Registry(s.t, &hostctx.Entry{ID: "1", Slug: "a", Host: accountlink.TestHostA, DatabaseURL: "test", Aliases: []string{ownDomain}},
		&hostctx.Entry{ID: "2", Slug: "b", Host: accountlink.TestHostB, DatabaseURL: "test"})
	r := chi.NewRouter()
	r.Use(hostctx.Middleware(reg, hostctxtest.PoolCache(reg, map[string]*database.DB{accountlink.TestHostA: {}, accountlink.TestHostB: {}}), nil, nil, nil, ""))
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), middleware.UserIDKey, r.Header.Get("X-User"))
			ctx = context.WithValue(ctx, middleware.UserRoleKey, "admin")
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, middleware.SessionIDKey, "s-"+r.Header.Get("X-User"))))
		})
	})
	r.Get("/status", h.Status)
	r.Post("/start", h.CloudStart)
	r.Post("/complete", h.CloudComplete)
	r.Get("/billing", h.Billing)
	r.With(h.RequirePortalLinks).Post("/portal-link", h.PortalLink)
	r.With(h.RequireJoining, h.RequireExpectedUser).Post("/enrolment", h.StartEnrolment)
	r.With(h.RequireJoining, h.RequireExpectedUser).Post("/enrolment/resend", h.ResendCode)
	r.With(h.RequireJoining, h.RequireExpectedUser).Post("/enrolment/confirm", h.ConfirmEnrolment)
	r.Get("/cover", h.SupportCover)
	r.Get("/tickets", h.Tickets)
	r.Get("/tickets/{reference}", h.Ticket)
	r.Post("/tickets", h.CreateTicket)
	r.Post("/tickets/{reference}/replies", h.ReplyToTicket)
	r.Get("/tickets/{reference}/attachments/{id}", h.TicketAttachment)
	s.h = r
}

// browser keeps cookies per host, as a real one does with host-only cookies.
type browser struct {
	// pageOf is the user the open page belongs to, when somebody else is signed in by now.
	pageOf  string
	s       *site
	cookies map[string]map[string]*http.Cookie
}

func (s *site) browser() *browser {
	return &browser{s: s, cookies: map[string]map[string]*http.Cookie{}}
}

func (b *browser) do(host, user, method, path string, body io.Reader) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, body)
	r.Header.Set("X-Forwarded-Host", host)
	r.Header.Set("X-User", user)
	r.Header.Set("X-Expected-User", cmp.Or(b.pageOf, user))
	r.Header.Set("Idempotency-Key", idemKey)
	r.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	for _, c := range b.cookies[host] {
		r.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	b.s.h.ServeHTTP(rec, r)
	for _, c := range rec.Result().Cookies() {
		if b.cookies[host] == nil {
			b.cookies[host] = map[string]*http.Cookie{}
		}
		if c.MaxAge < 0 {
			delete(b.cookies[host], c.Name)
		} else {
			b.cookies[host][c.Name] = c
		}
	}
	return rec
}

func (b *browser) attempt(host string) *http.Cookie {
	b.s.t.Helper()
	for name, c := range b.cookies[host] {
		if strings.HasPrefix(name, "pm_account_link_state_") {
			return c
		}
	}
	b.s.t.Fatal("no attempt cookie")
	return nil
}

func (b *browser) assertion(host, user, contact string) string {
	b.s.t.Helper()
	rec := b.do(host, user, http.MethodPost, "/start", strings.NewReader(`{"return_path":"/settings/billing"}`))
	var out struct{ URL string }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		b.s.t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	target, err := url.Parse(out.URL)
	if err != nil {
		b.s.t.Fatal(err)
	}
	slug, now := "a", time.Now().Unix()
	if host == accountlink.TestHostB {
		slug = "b"
	}
	part := func(v any) string {
		raw, err := json.Marshal(v)
		if err != nil {
			b.s.t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	input := part(map[string]string{"alg": portalhandoff.Algorithm, "kid": "k1", "typ": portalhandoff.TokenType}) + "." +
		part(portalhandoff.Claims{Issuer: testIssuer, Audience: slug, Subject: contact, Email: user + "@example.com", GivenName: "Ana", FamilyName: "Ruiz",
			Nonce: target.Query().Get("state"), ID: "jti-" + uuid.NewString(), IssuedAt: now, Expiry: now + 60})
	return input + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(b.s.priv, []byte(input)))
}

func (b *browser) complete(host, user, assertion string) *httptest.ResponseRecorder {
	return b.do(host, user, http.MethodPost, "/complete", strings.NewReader(`{"assertion":"`+assertion+`"}`))
}

func (b *browser) connect(host, user, contact string) {
	b.s.t.Helper()
	if rec := b.complete(host, user, b.assertion(host, user, contact)); rec.Code != http.StatusOK {
		b.s.t.Fatalf("complete: %d %s", rec.Code, rec.Body)
	}
}

func (b *browser) billing(what, host, user string, status int, code string) {
	b.s.t.Helper()
	rec := b.do(host, user, http.MethodGet, "/billing", nil)
	if rec.Code != status || !strings.Contains(rec.Body.String(), code) {
		b.s.t.Errorf("%s: %d %s, want %d %s", what, rec.Code, rec.Body, status, code)
	}
}

const hostA, hostB = accountlink.TestHostA, accountlink.TestHostB

type unread struct{ t *testing.T }

func (u unread) Read([]byte) (int, error) {
	u.t.Error("the body was read")
	return 0, io.EOF
}

var personRoutes = []struct{ method, path string }{
	{http.MethodGet, "/billing"}, {http.MethodGet, "/tickets"}, {http.MethodGet, "/tickets/T-2652-0007"}, {http.MethodPost, "/tickets"},
	{http.MethodPost, "/tickets/T-2652-0007/replies"}, {http.MethodGet, "/tickets/T-2652-0007/attachments/77"},
}

func TestAnotherBrowserSeesNothing(t *testing.T) {
	s := newSite(t)
	laptop, stranger := s.browser(), s.browser()
	laptop.connect(hostA, "ana", "contact:1")
	for _, path := range []string{"/billing", "/tickets"} {
		if rec := laptop.do(hostA, "ana", http.MethodGet, path, nil); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	calls := s.Portal.Total()
	for host, code := range map[string]string{hostA: "browser_unknown", ownDomain: "other_address"} {
		for _, b := range []*browser{stranger, {s: s, cookies: map[string]map[string]*http.Cookie{ownDomain: laptop.cookies[hostA]}}} {
			for _, rt := range personRoutes {
				rec := b.do(host, "ana", rt.method, rt.path, unread{t})
				if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"`+code+`"`) {
					t.Errorf("%s %s %s: %d %s", host, rt.method, rt.path, rec.Code, rec.Body)
				}
			}
		}
	}
	if n := s.Portal.Total() - calls; n != 0 {
		t.Errorf("%d calls to the portal", n)
	}
	for _, host := range []string{hostA, ownDomain} {
		body := strings.Replace(stranger.do(host, "ana", http.MethodGet, "/status", nil).Body.String(), `"available":["billing","tickets"]`, "", 1)
		for _, personal := range []string{"ana@", "Ruiz", "contact:1", `"plan"`, `"billing"`, `"tickets"`} {
			if strings.Contains(body, personal) {
				t.Errorf("status on %s shows %s: %s", host, personal, body)
			}
		}
	}
	if len(stranger.cookies) != 0 {
		t.Errorf("cookies set: %v", stranger.cookies)
	}
}

func TestASecondBrowserLeavesTheFirstKnown(t *testing.T) {
	s := newSite(t)
	laptop, phone := s.browser(), s.browser()
	laptop.connect(hostA, "ana", "contact:1")
	exchanges := s.Portal.Count("/oauth/token")
	assertion := phone.assertion(hostA, "ana", "contact:1")
	state := *phone.attempt(hostA)
	if rec := phone.complete(hostA, "ana", assertion); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if s.Portal.Count("/oauth/token") != exchanges || s.Portal.LiveGrants() != 1 {
		t.Error("marking a browser touched the tokens")
	}
	laptop.billing("laptop", hostA, "ana", 200, "INV-1042")
	phone.billing("phone", hostA, "ana", 200, "INV-1042")

	thief := s.browser()
	thief.cookies[hostA] = map[string]*http.Cookie{state.Name: &state}
	if rec := thief.complete(hostA, "ana", assertion); rec.Code != http.StatusBadRequest {
		t.Errorf("a used assertion: %d %s", rec.Code, rec.Body)
	}
	thief.billing("replay", hostA, "ana", 403, "browser_unknown")
}

func TestTwoUsersInOneBrowser(t *testing.T) {
	s := newSite(t)
	b := s.browser()
	b.connect(hostA, "ana", "contact:1")
	b.billing("bob before connecting", hostA, "bob", 409, "not_linked")
	b.connect(hostA, "bob", "contact:2")
	b.billing("ana", hostA, "ana", 200, "INV-1042")
	b.billing("bob", hostA, "bob", 200, "INV-1042")
	b.connect(hostA, "bob", "contact:3")
	b.billing("ana after bob changed contact", hostA, "ana", 200, "INV-1042")
}

func TestABrowserIsKnownInOneContextOnly(t *testing.T) {
	s := newSite(t)
	b, other := s.browser(), s.browser()
	b.connect(hostA, "ana", "contact:1")
	other.connect(hostB, "ana", "contact:1")
	b.cookies[hostB] = b.cookies[hostA]
	b.billing("A's cookie in B", hostB, "ana", 403, "browser_unknown")
	b.billing("A's cookie in A", hostA, "ana", 200, "INV-1042")
}

type meAnswer struct {
	Me struct {
		Status     string   `json:"status"`
		As         *string  `json:"as"`
		Missing    []string `json:"missing"`
		CanConnect bool     `json:"can_connect"`
		Browser    string   `json:"browser"`
	} `json:"me"`
}

func (b *browser) me(host, user string) (v meAnswer) {
	b.s.t.Helper()
	if err := json.Unmarshal(b.do(host, user, http.MethodGet, "/status", nil).Body.Bytes(), &v); err != nil {
		b.s.t.Fatal(err)
	}
	return v
}

func TestConnectRenewsAnEndedLinkFromAnUnknownBrowser(t *testing.T) {
	s := newSite(t)
	laptop, phone := s.browser(), s.browser()
	laptop.connect(hostA, "ana", "contact:1")
	s.Portal.EndGrants()
	laptop.billing("the grant ended", hostA, "ana", 409, "reconnect")
	if v := phone.me(hostA, "ana").Me; v.Status != "reconnect" || v.Browser != "unknown" || v.Missing == nil || len(v.Missing) != 0 || !v.CanConnect || v.As != nil {
		t.Errorf("before: %+v", v)
	}
	phone.billing("before", hostA, "ana", 403, "browser_unknown")
	phone.connect(hostA, "ana", "contact:1")
	if v := phone.me(hostA, "ana").Me; v.Status != "linked" || v.Browser != "known" {
		t.Errorf("after: %+v", v)
	}
	phone.billing("phone", hostA, "ana", 200, "INV-1042")
	laptop.billing("laptop", hostA, "ana", 200, "INV-1042")
}

func TestCoverNeedsNoProofAndNamesNobody(t *testing.T) {
	s := newSite(t)
	s.browser().connect(hostA, "ana", "contact:1")
	for _, host := range []string{hostA, ownDomain} {
		rec := s.browser().do(host, "ana", http.MethodGet, "/cover", nil)
		var got map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", host, rec.Code, rec.Body)
		}
		want := []string{"allowed", "as_of", "best_effort", "included", "joins_open", "over", "period_end", "period_start", "plan", "stale", "unknown", "unlimited", "used"}
		if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, want) {
			t.Errorf("%s: %v", host, keys)
		}
	}
}

const reply = "--x\r\nContent-Disposition: form-data; name=\"body\"\r\n\r\nHello\r\n"

const ticket = "--x\r\nContent-Disposition: form-data; name=\"subject\"\r\n\r\ns\r\n--x\r\nContent-Disposition: form-data; name=\"description\"\r\n\r\nd\r\n"

// hooked is a body that runs fn once first has been read.
type hooked struct {
	first, rest io.Reader
	fn          func()
}

func (h *hooked) Read(p []byte) (int, error) {
	if n, err := h.first.Read(p); n > 0 || err == nil {
		return n, nil
	}
	if h.fn != nil {
		h.fn()
		h.fn = nil
	}
	return h.rest.Read(p)
}

func TestARequestNeverGoesOnWithAnotherPersonsLink(t *testing.T) {
	whole := func(form string) func(func()) io.Reader {
		return func(func()) io.Reader { return strings.NewReader(form + "--x--\r\n") }
	}
	slow := func(form string) func(func()) io.Reader {
		return func(swap func()) io.Reader {
			return &hooked{first: strings.NewReader(form), rest: strings.NewReader("--x--\r\n"), fn: swap}
		}
	}
	for name, tc := range map[string]struct {
		method, path string
		body         func(swap func()) io.Reader
		whileReading bool
	}{
		"billing":                 {method: http.MethodGet, path: "/billing"},
		"ticket list":             {method: http.MethodGet, path: "/tickets"},
		"ticket":                  {method: http.MethodGet, path: "/tickets/T-2652-0007"},
		"download":                {method: http.MethodGet, path: "/tickets/T-2652-0007/attachments/77"},
		"new ticket":              {method: http.MethodPost, path: "/tickets", body: whole(ticket)},
		"reply":                   {method: http.MethodPost, path: "/tickets/T-2652-0007/replies", body: whole(reply)},
		"new ticket, still read":  {method: http.MethodPost, path: "/tickets", body: slow(ticket), whileReading: true},
		"reply, still being read": {method: http.MethodPost, path: "/tickets/T-2652-0007/replies", body: slow(reply), whileReading: true},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t)
			colleague, victim := s.browser(), s.browser()
			colleague.connect(hostA, "ana", "contact:9")
			calls := -1
			swap := func() {
				victim.connect(hostA, "ana", "contact:1")
				for _, path := range []string{"/billing", "/tickets"} {
					if rec := victim.do(hostA, "ana", http.MethodGet, path, nil); rec.Code != http.StatusOK {
						t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
					}
				}
				calls = s.Portal.Total()
			}
			var body io.Reader
			if tc.body != nil {
				body = tc.body(swap)
			}
			if !tc.whileReading {
				s.between = swap
			}
			rec := colleague.do(hostA, "ana", tc.method, tc.path, body)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"browser_unknown"`) {
				t.Errorf("%d %s", rec.Code, rec.Body)
			}
			if calls < 0 || s.Portal.Total() != calls || len(s.Portal.Uploads()) != 0 {
				t.Errorf("%d calls to the portal after the change, %d uploads", s.Portal.Total()-calls, len(s.Portal.Uploads()))
			}
			victim.billing("the victim", hostA, "ana", 200, "INV-1042")
		})
	}
}

func TestAnAnswerThatArrivesAfterAnotherPersonConnectedIsNotShown(t *testing.T) {
	for _, path := range []string{"/billing", "/tickets", "/tickets/T-2652-0007", "/tickets/T-2652-0007/attachments/77"} {
		t.Run(path, func(t *testing.T) {
			s := newSite(t)
			s.Portal.SetFile([]byte("secret"))
			colleague, victim := s.browser(), s.browser()
			colleague.connect(hostA, "ana", "contact:9")
			release := s.Portal.Hold(path)
			defer release()
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { done <- colleague.do(hostA, "ana", http.MethodGet, path, nil) }()
			eventually(t, "waiting", func() bool { return s.Portal.Count(path) == 1 })
			victim.connect(hostA, "ana", "contact:1")
			release()
			if rec := accountlinktest.Receive(t, "the colleague", done); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "browser_unknown") {
				t.Errorf("%d %s", rec.Code, rec.Body)
			}
			if rec := victim.do(hostA, "ana", http.MethodGet, path, nil); rec.Code != http.StatusOK || s.Portal.Count(path) != 2 {
				t.Errorf("the victim: %d, %d calls", rec.Code, s.Portal.Count(path))
			}
		})
	}
}

func TestAnAnswerIsNotWrittenOnceAnotherPersonHasConnected(t *testing.T) {
	for _, path := range []string{"/billing", "/tickets", "/tickets/T-2652-0007", "/tickets/T-2652-0007/attachments/77"} {
		t.Run(path, func(t *testing.T) {
			s := newSite(t)
			s.Portal.SetFile([]byte("secret"))
			colleague, victim := s.browser(), s.browser()
			colleague.connect(hostA, "ana", "contact:9")
			if rec := colleague.do(hostA, "ana", http.MethodGet, path, nil); rec.Code != http.StatusOK {
				t.Fatalf("before: %d %s", rec.Code, rec.Body)
			}
			ran := false
			s.after = func() { ran = true; victim.connect(hostA, "ana", "contact:1") }
			rec := colleague.do(hostA, "ana", http.MethodGet, path, nil)
			if !ran || rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"browser_unknown"`) {
				t.Errorf("connected %v, %d %s", ran, rec.Code, rec.Body)
			}
		})
	}
}

func TestNothingIsSetOrReadWhileOff(t *testing.T) {
	for name, cfg := range map[string]accountlink.Config{"switched off": {MultiContext: true, HandoffReady: true}, "self-hosted": {Enabled: true, HandoffReady: true}} {
		s := newSite(t)
		b := s.browser()
		b.connect(hostA, "ana", "contact:1")
		s.serve(accountlink.NewService(cfg, nil, nil, nil, nil, &hostctx.RedisResolver{}, nil), s.priv.Public().(ed25519.PublicKey), nil)
		rec := b.do(hostA, "ana", http.MethodGet, "/status", nil)
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "browser") || rec.Header().Get("Set-Cookie") != "" {
			t.Errorf("%s: %d %s %v", name, rec.Code, rec.Body, rec.Header())
		}
	}
}

func TestBrowserProofExamples(t *testing.T) {
	s := newSite(t)
	known, stranger, off, noTickets := s.browser(), s.browser(), newSite(t), newSite(t)
	noTickets.Portal.SetMeta(`{"enabled":true,"contract":1,"scopes":["plan","billing"]}`)
	noTickets.browser().connect(hostA, "ana", "contact:1")
	known.connect(hostA, "ana", "contact:1")
	off.serve(accountlink.NewService(accountlink.Config{MultiContext: true, HandoffReady: true, PortalOrigin: off.Portal.URL()}, nil, nil, nil, nil, &hostctx.RedisResolver{}, nil), off.priv.Public().(ed25519.PublicKey), nil)
	for name, tc := range map[string]struct {
		b                *browser
		host, user, path string
		status           int
	}{
		"status-known":                    {known, hostA, "ana", "/status", 200},
		"status-unknown":                  {stranger, hostA, "ana", "/status", 200},
		"status-unknown-billing-only":     {noTickets.browser(), hostA, "ana", "/status", 200},
		"status-other-address":            {stranger, ownDomain, "ana", "/status", 200},
		"status-other-address-not-linked": {stranger, ownDomain, "bob", "/status", 200},
		"status-not-linked":               {stranger, hostA, "bob", "/status", 200},
		"status-link-off":                 {off.browser(), hostA, "ana", "/status", 200},
		"error-browser-unknown":           {stranger, hostA, "ana", "/billing", 403},
		"error-other-address":             {stranger, ownDomain, "ana", "/billing", 403},
	} {
		rec := tc.b.do(tc.host, tc.user, http.MethodGet, tc.path, nil)
		raw := strings.ReplaceAll(rec.Body.String(), tc.b.s.Portal.URL(), "https://portal.example.com")
		var v struct {
			Me struct {
				Until *time.Time `json:"browser_until"`
			} `json:"me"`
		}
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Fatal(err)
		}
		if v.Me.Until != nil {
			if left := time.Until(*v.Me.Until); left > accountlink.BrowserProofFor || left < accountlink.BrowserProofFor-time.Minute {
				t.Errorf("%s: until %v", name, v.Me.Until)
			}
			raw = strings.Replace(raw, v.Me.Until.Format(time.RFC3339), "2027-06-20T10:00:00Z", 1)
		}
		var want bytes.Buffer
		example, err := os.ReadFile(filepath.Join("..", "handler", "testdata", "browser-proof", name+".json"))
		if err == nil {
			err = json.Compact(&want, example)
		}
		if got := strings.TrimSpace(raw); err != nil || rec.Code != tc.status || got != want.String() {
			t.Errorf("%s: %d, %v\n%s\nwant\n%s", name, rec.Code, err, got, want.String())
		}
	}
}
