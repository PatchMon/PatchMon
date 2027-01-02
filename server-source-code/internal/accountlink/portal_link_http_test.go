package accountlink_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink/accountlinktest"
)

const withLinks = `{"enabled":true,"contract":1,"scopes":["plan","billing","tickets","portal_link"],"screens":["payment_methods","invoices","invoice","add_packs","support_plans","raise_request","ticket"]}`

var withHome = strings.Replace(withLinks, `"ticket"]`, `"ticket","home"]`, 1)

func newLinkSite(t *testing.T) *site {
	t.Helper()
	s := newSite(t)
	s.LogTo(&s.logs)
	s.SwitchPortalLinks(true)
	s.Portal.SetMeta(withLinks)
	return s
}

func (b *browser) open(host, user, body string) *httptest.ResponseRecorder {
	return b.do(host, user, http.MethodPost, "/portal-link", strings.NewReader(body))
}

func wantRefusal(t *testing.T, what string, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status || !strings.Contains(rec.Body.String(), `"code":"`+code+`"`) || strings.Contains(rec.Body.String(), "pmlo1_") {
		t.Errorf("%s: %d %s, want %d %s", what, rec.Code, rec.Body, status, code)
	}
}

func TestPortalLinkOpensEveryScreen(t *testing.T) {
	s := newLinkSite(t)
	b := s.browser()
	b.connect(hostA, "ana", "contact:1")
	seen := map[string]bool{}
	bodies := []string{`{"screen":"payment_methods"}`, `{"screen":"invoices","ref":""}`, `{"screen":"invoice","ref":"1042"}`, `{"screen":"add_packs"}`,
		`{"screen":"support_plans"}`, `{"screen":"raise_request"}`, `{"screen":"ticket","ref":"T-2652-0007"}`}
	for _, body := range bodies {
		rec := b.open(hostA, "ana", body)
		var out map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK || len(out) != 1 {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
		if !strings.HasPrefix(out["url"], s.Portal.URL()+"/patchmon/link/open#pmlo1_") || seen[out["url"]] || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %s, %v", body, rec.Body, rec.Header())
		}
		seen[out["url"]] = true
	}
	want := []map[string]string{{"screen": "payment_methods"}, {"screen": "invoices"}, {"screen": "invoice", "ref": "1042"}, {"screen": "add_packs"},
		{"screen": "support_plans"}, {"screen": "raise_request"}, {"screen": "ticket", "ref": "T-2652-0007"}}
	if got := s.Portal.LinksAsked(); len(got) != len(want) {
		t.Errorf("asked %v", got)
	} else {
		for i := range want {
			if len(got[i]) != len(want[i]) || got[i]["screen"] != want[i]["screen"] || got[i]["ref"] != want[i]["ref"] {
				t.Errorf("asked %v, want %v", got[i], want[i])
			}
		}
	}
	audits := s.Audits(s.A)
	if strings.Count(audits, "account_link_portal_opened") != len(bodies) || strings.Contains(audits, "1042") || strings.Contains(audits, "T-2652-0007") {
		t.Errorf("audits %s", audits)
	}
	for where, text := range map[string]string{"log": s.logs.String(), "audit row": audits, "Redis": s.RedisDump()} {
		if strings.Contains(text, "pmlo1_") {
			t.Errorf("the address is in the %s", where)
		}
	}
}

func TestPortalHomeOpensOnlyWhereThePortalHasIt(t *testing.T) {
	const home = `{"screen":"home"}`
	for name, may := range map[string]allowed{"billing and support": {}, "billing only": {noSupport: true}, "support only": {noBilling: true}} {
		t.Run(name, func(t *testing.T) {
			s := newLinkSite(t)
			s.may = may
			b, stranger := s.browser(), s.browser()
			b.connect(hostA, "ana", "contact:1")
			says := func() bool {
				return strings.Contains(b.do(hostA, "ana", http.MethodGet, "/status", nil).Body.String(), `"portal_home":true`)
			}
			if says() {
				t.Error("an old portal: the status offers the start page")
			}
			wantRefusal(t, "an old portal", b.open(hostA, "ana", home), http.StatusNotFound, "not_found")
			if n := s.Portal.Count("/portal-links"); n != 0 {
				t.Errorf("an old portal was asked %d times", n)
			}

			s.Portal.SetMeta(withHome)
			s.Refresh()
			if !says() {
				t.Error("a new portal: the status does not offer the start page")
			}
			rec := b.open(hostA, "ana", home)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "/patchmon/link/open#pmlo1_") {
				t.Fatalf("a new portal: %d %s", rec.Code, rec.Body)
			}
			if got := s.Portal.LinksAsked(); len(got) != 1 || len(got[0]) != 1 || got[0]["screen"] != "home" {
				t.Errorf("asked %v", got)
			}
			wantRefusal(t, "another browser", stranger.open(hostA, "ana", home), http.StatusForbidden, "browser_unknown")
			s.may = allowed{noBilling: true, noSupport: true}
			wantRefusal(t, "neither permission", b.open(hostA, "ana", home), http.StatusForbidden, "forbidden")
			if n := s.Portal.Count("/portal-links"); n != 1 {
				t.Errorf("%d calls to the portal", n)
			}
			s.may = may

			s.SwitchPortalLinks(false)
			if says() {
				t.Error("switched off here: the status offers the start page")
			}
		})
	}
}

func TestPortalLinkRequestsAreChecked(t *testing.T) {
	s := newLinkSite(t)
	b := s.browser()
	b.connect(hostA, "ana", "contact:1")
	for _, body := range []string{``, `[]`, `{}`, `{"screen":"start"}`, `{"screen":"home","ref":"1"}`, `{"screen":"https://evil.example"}`, `{"screen":"payment_methods","ref":"1"}`, `{"screen":"invoice"}`,
		`{"screen":"invoice","ref":"0"}`, `{"screen":"invoice","ref":"1/../2"}`, `{"screen":"ticket"}`, `{"screen":"ticket","ref":"T-1"}`, `{"screen":"ticket","ref":"T-2652-0007\n"}`,
		`{"screen":"payment_methods","user_id":"bob"}`, `{"screen":"payment_methods","user":"ana"}`, `{"screen":"payment_methods"}{"screen":"invoices"}`,
		`{"screen":"payment_methods"}` + strings.Repeat(" ", 1100), strings.Repeat(" ", 1100) + `{"screen":"payment_methods"}`,
		`{"screen":"payment_methods","ref":"` + strings.Repeat("x", 2000) + `"}`} {
		wantRefusal(t, body, b.open(hostA, "ana", body), http.StatusBadRequest, "invalid_request")
	}
	s.may.noBilling = true
	for _, screen := range []string{`"payment_methods"`, `"invoices"`, `"invoice","ref":"1"`, `"add_packs"`, `"support_plans"`} {
		wantRefusal(t, "no billing", b.open(hostA, "ana", `{"screen":`+screen+`}`), http.StatusForbidden, "forbidden")
	}
	s.may = allowed{noSupport: true}
	for _, screen := range []string{`"raise_request"`, `"ticket","ref":"T-2652-0007"`} {
		wantRefusal(t, "no support", b.open(hostA, "ana", `{"screen":`+screen+`}`), http.StatusForbidden, "forbidden")
	}
	if n := s.Portal.Count("/portal-links"); n != 0 {
		t.Errorf("%d calls to the portal", n)
	}
}

func TestPortalLinkNeedsTheKnownBrowser(t *testing.T) {
	const body = `{"screen":"payment_methods"}`
	s := newLinkSite(t)
	laptop, stranger := s.browser(), s.browser()
	wantRefusal(t, "not linked", laptop.open(hostA, "ana", body), http.StatusConflict, "not_linked")
	laptop.connect(hostA, "ana", "contact:1")
	for host, code := range map[string]string{hostA: "browser_unknown", ownDomain: "other_address"} {
		wantRefusal(t, host, stranger.do(host, "ana", http.MethodPost, "/portal-link", unread{t}), http.StatusForbidden, code)
	}
	other := s.browser()
	other.connect(hostB, "ana", "contact:1")
	laptop.cookies[hostB] = laptop.cookies[hostA]
	wantRefusal(t, "A's cookie in B", laptop.open(hostB, "ana", body), http.StatusForbidden, "browser_unknown")
	if n := s.Portal.Count("/portal-links"); n != 0 {
		t.Errorf("%d calls to the portal", n)
	}

	s.between = func() { stranger.connect(hostA, "ana", "contact:2") }
	wantRefusal(t, "another person connected first", laptop.open(hostA, "ana", body), http.StatusForbidden, "browser_unknown")
	if n := s.Portal.Count("/portal-links"); n != 0 {
		t.Errorf("%d calls with somebody else's link", n)
	}
}

func TestPortalLinkNeedsTheUserWhoClicked(t *testing.T) {
	s := newLinkSite(t)
	b := s.browser()
	b.connect(hostA, "ana", "contact:1")
	b.connect(hostA, "bob", "contact:2")
	for name, tc := range map[string]struct {
		expected []string
		status   int
		code     string
	}{
		"somebody else": {[]string{"bob"}, http.StatusConflict, "user_changed"},
		"nobody":        {nil, http.StatusBadRequest, "invalid_request"},
		"two":           {[]string{"ana", "bob"}, http.StatusBadRequest, "invalid_request"},
	} {
		r := httptest.NewRequest(http.MethodPost, "/portal-link", unread{t})
		r.Header.Set("X-Forwarded-Host", hostA)
		r.Header.Set("X-User", "ana")
		for _, v := range tc.expected {
			r.Header.Add("X-Expected-User", v)
		}
		for _, c := range b.cookies[hostA] {
			r.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		s.h.ServeHTTP(rec, r)
		wantRefusal(t, name, rec, tc.status, tc.code)
	}
	if n := s.Portal.Count("/portal-links"); n != 0 {
		t.Errorf("%d calls to the portal", n)
	}
}

func TestPortalLinkThatArrivesAfterAnotherPersonConnected(t *testing.T) {
	s := newLinkSite(t)
	first, second := s.browser(), s.browser()
	first.connect(hostA, "ana", "contact:1")
	s.after = func() { second.connect(hostA, "ana", "contact:2") }
	wantRefusal(t, "late", first.open(hostA, "ana", `{"screen":"payment_methods"}`), http.StatusForbidden, "browser_unknown")
	if strings.Contains(s.Audits(s.A), "portal_opened") {
		t.Error("audited as opened")
	}
}

func TestPortalLinkAddressMustBeThePortals(t *testing.T) {
	s := newLinkSite(t)
	b := s.browser()
	b.connect(hostA, "ana", "contact:1")
	token := "pmlo1_" + strings.Repeat("a", 43)
	origin := s.Portal.URL()
	for _, address := range []string{token, "#" + token, "/patchmon/link/open#" + token, "https://evil.example/patchmon/link/open#" + token, origin + ".evil.example/patchmon/link/open#" + token, origin + "@evil.example/patchmon/link/open#" + token,
		origin + "/patchmon/link/open?x=1#" + token, origin + "/patchmon/link/open/../../x#" + token, origin + "/patchmon/link/opens#" + token, origin + "//patchmon/link/open#" + token,
		origin + "/patchmon/link/open#pmla1_" + token, origin + "/patchmon/link/open#pmlo1_", origin + "/patchmon/link/open#" + token + "a", origin + "/patchmon/link/open#" + token[:len(token)-1], origin + "/patchmon/link/open#" + token + "\n", origin + "/patchmon/link/open#" + token + " x",
		" " + origin + "/patchmon/link/open#" + token, strings.ToUpper(origin) + "/patchmon/link/open#" + token, "javascript:alert(1)//" + token} {
		s.Portal.SetLinkAddress(address)
		wantRefusal(t, address, b.open(hostA, "ana", `{"screen":"payment_methods"}`), http.StatusServiceUnavailable, "temporarily_unavailable")
	}
	if text := s.logs.String() + s.Audits(s.A); strings.Contains(text, "pmlo1_") || strings.Contains(text, "evil.example") || strings.Contains(text, "portal_opened") {
		t.Errorf("a refused address was written down: %s", text)
	}
	s.Portal.SetLinkAddress("")
	if rec := b.open(hostA, "ana", `{"screen":"payment_methods"}`); rec.Code != http.StatusOK {
		t.Errorf("a good address: %d %s", rec.Code, rec.Body)
	}
}

func TestPortalLinksSwitchedOff(t *testing.T) {
	s := newLinkSite(t)
	s.SwitchPortalLinks(false)
	b := s.browser()
	b.connect(hostA, "ana", "contact:1")
	if got := s.Scopes(s.A, "ana"); got != "plan billing tickets" {
		t.Errorf("asked for %q", got)
	}
	wantRefusal(t, "off", b.open(hostA, "ana", `{"screen":"payment_methods"}`), http.StatusNotFound, "not_found")
	off := b.do(hostA, "ana", http.MethodGet, "/status", nil).Body.String()
	s.SwitchPortalLinks(true)
	b.connect(hostA, "ana", "contact:1")
	if got := s.Scopes(s.A, "ana"); got != "plan billing tickets portal_link" {
		t.Fatalf("scopes %q", got)
	}
	s.SwitchPortalLinks(false)
	if again := b.do(hostA, "ana", http.MethodGet, "/status", nil).Body.String(); strings.Contains(again, "portal_link") || len(again) != len(off) {
		t.Errorf("status after switching off again\n%s\nwas\n%s", again, off)
	}
}

func TestPortalLinkScopeIsNeverAReasonToConnect(t *testing.T) {
	s := newSite(t)
	laptop, phone := s.browser(), s.browser()
	laptop.connect(hostA, "ana", "contact:1")
	s.LogTo(&s.logs)
	s.SwitchPortalLinks(true)
	s.Portal.SetMeta(withLinks)
	s.Refresh()
	status := func(b *browser) string { return b.do(hostA, "ana", http.MethodGet, "/status", nil).Body.String() }
	if body := status(laptop); !strings.Contains(body, `"scopes":["plan","billing","tickets"],"missing":[],"can_connect":false`) || !strings.Contains(body, `"available":["billing","tickets"]`) {
		t.Errorf("linked before: %s", body)
	}
	if body := status(phone); !strings.Contains(body, `"missing":[],"can_connect":true,"browser":"unknown","available":["billing","tickets"]`) {
		t.Errorf("unknown browser: %s", body)
	}
	wantRefusal(t, "without the scope", laptop.open(hostA, "ana", `{"screen":"payment_methods"}`), http.StatusConflict, "insufficient_scope")
	if n := s.Portal.Count("/portal-links"); n != 0 {
		t.Errorf("%d calls without the scope", n)
	}
	phone.connect(hostA, "ana", "contact:1")
	for name, b := range map[string]*browser{"phone": phone, "laptop": laptop} {
		if rec := b.open(hostA, "ana", `{"screen":"invoices"}`); rec.Code != http.StatusOK {
			t.Errorf("%s after the next Connect: %d %s", name, rec.Code, rec.Body)
		}
	}
	if body := status(laptop); !strings.Contains(body, `"scopes":["plan","billing","tickets","portal_link"],"missing":[],"can_connect":false`) {
		t.Errorf("after: %s", body)
	}
}

func TestPortalSignInAddsThePortalLinkScope(t *testing.T) {
	uses := accountlink.Uses{Billing: true, Support: true}
	s := newSite(t)
	s.browser().connect(hostA, "ana", "contact:1")
	needs := func(want bool) {
		t.Helper()
		if got, err := s.Service.NeedsLink(s.A, "ana", uses); err != nil || got != want {
			t.Errorf("needs a link %v, want %v, %v", got, want, err)
		}
	}
	s.Portal.SetMeta(withLinks)
	s.Refresh()
	needs(false)
	s.SwitchPortalLinks(true)
	needs(true)
	if err := s.Service.Link(s.A, accountlink.LinkRequest{UserID: "ana", Contact: "contact:1", Uses: uses, Assertion: "jwt"}); err != nil {
		t.Fatal(err)
	}
	needs(false)
	if got := s.Scopes(s.A, "ana"); got != "plan billing tickets portal_link" {
		t.Errorf("scopes %q", got)
	}
	s.Portal.SetMeta(`{"enabled":true,"contract":1,"scopes":["portal_link"],"screens":["invoices"]}`)
	s.Refresh()
	if got, err := s.Service.NeedsLink(s.A, "bob", uses); err != nil || got {
		t.Errorf("a link for nothing but portal links: %v %v", got, err)
	}
}

func TestConnectSucceedsWithoutThePortalLinkScopeWhileThePortalIsAway(t *testing.T) {
	s := newSite(t)
	laptop, phone := s.browser(), s.browser()
	laptop.connect(hostA, "ana", "contact:1")
	s.SwitchPortalLinks(true)
	s.Portal.SetMeta(withLinks)
	s.Refresh()
	s.Portal.Refuse("/oauth/token", http.StatusServiceUnavailable, "temporarily_unavailable", -1)
	for name, b := range map[string]*browser{"known browser": laptop, "unknown browser": phone} {
		b.connect(hostA, "ana", "contact:1")
		b.billing(name, hostA, "ana", http.StatusOK, "INV-1042")
	}
}

func TestPortalLinkLimitLeavesBillingAlone(t *testing.T) {
	s := newLinkSite(t)
	b := s.browser()
	b.connect(hostA, "ana", "contact:1")
	s.Portal.AskToWait(1800)
	s.Portal.Refuse("/portal-links", http.StatusTooManyRequests, "rate_limited", 1)
	for range 2 {
		rec := b.open(hostA, "ana", `{"screen":"payment_methods"}`)
		wantRefusal(t, "limited", rec, http.StatusTooManyRequests, "rate_limited")
	}
	if n := s.Portal.Count("/portal-links"); n != 1 {
		t.Errorf("asked %d times", n)
	}
	b.billing("billing", hostA, "ana", http.StatusOK, "INV-1042")
}

func TestFailingPortalLinksLeaveBillingAndTicketsAlone(t *testing.T) {
	const body = `{"screen":"payment_methods"}`
	s := newLinkSite(t)
	b, other := s.browser(), s.browser()
	b.connect(hostA, "ana", "contact:1")
	other.connect(hostB, "ana", "contact:1")
	s.Portal.Refuse("/portal-links", http.StatusInternalServerError, "server_error", -1)
	for range 8 {
		wantRefusal(t, "broken", b.open(hostA, "ana", body), http.StatusServiceUnavailable, "temporarily_unavailable")
	}
	if n := s.Portal.Count("/portal-links"); n != 5 {
		t.Errorf("asked %d times, want 5 and then a pause", n)
	}
	b.billing("billing", hostA, "ana", http.StatusOK, "INV-1042")
	if rec := b.do(hostA, "ana", http.MethodGet, "/tickets", nil); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"stale":true`) {
		t.Errorf("tickets: %d %s", rec.Code, rec.Body)
	}
	if s.Portal.Count("/billing") != 1 || s.Portal.Count("/tickets") != 1 {
		t.Errorf("billing asked %d times, tickets %d", s.Portal.Count("/billing"), s.Portal.Count("/tickets"))
	}
	s.Portal.Refuse("/portal-links", http.StatusInternalServerError, "server_error", 0)
	if rec := other.open(hostB, "ana", body); rec.Code != http.StatusOK {
		t.Errorf("another context: %d %s", rec.Code, rec.Body)
	}
}

func TestPortalLinksAreNotAskedForWhileThePortalIsDown(t *testing.T) {
	s := newLinkSite(t)
	b := s.browser()
	b.connect(hostA, "ana", "contact:1")
	s.Portal.Refuse("/billing", http.StatusInternalServerError, "server_error", -1)
	for range 6 {
		b.billing("broken", hostA, "ana", http.StatusServiceUnavailable, "temporarily_unavailable")
	}
	wantRefusal(t, "down", b.open(hostA, "ana", `{"screen":"payment_methods"}`), http.StatusServiceUnavailable, "temporarily_unavailable")
	if n := s.Portal.Count("/portal-links"); n != 0 {
		t.Errorf("asked %d times", n)
	}
}

func TestALimitOnTheWholeGrantStopsPortalLinksToo(t *testing.T) {
	s := newLinkSite(t)
	b := s.browser()
	b.connect(hostA, "ana", "contact:1")
	s.Portal.AskToWait(60)
	s.Portal.Refuse("/billing", http.StatusTooManyRequests, "rate_limited", 1)
	b.billing("billing", hostA, "ana", http.StatusTooManyRequests, "rate_limited")
	wantRefusal(t, "held back", b.open(hostA, "ana", `{"screen":"payment_methods"}`), http.StatusTooManyRequests, "rate_limited")
	if n := s.Portal.Count("/portal-links"); n != 0 {
		t.Errorf("%d calls to the portal", n)
	}
}

func TestPortalLinkRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		code   string
		want   int
		shown  string
	}{
		"no billing role": {403, "billing_role_required", 403, "billing_role_required"},
		"not theirs":      {404, "not_found", 404, "not_found"},
		"switched off":    {403, "access_denied", 403, "access_denied"},
		"link disabled":   {503, "link_disabled", 409, "portal_off"},
		"broken":          {500, "server_error", 503, "temporarily_unavailable"},
		"scope withdrawn": {403, "insufficient_scope", 409, "insufficient_scope"},
	} {
		s := newLinkSite(t)
		b := s.browser()
		b.connect(hostA, "ana", "contact:1")
		s.Portal.Refuse("/portal-links", tc.status, tc.code, -1)
		wantRefusal(t, name, b.open(hostA, "ana", `{"screen":"invoice","ref":"7"}`), tc.want, tc.shown)
		if tc.code == "insufficient_scope" && s.Scopes(s.A, "ana") != "plan billing tickets" {
			t.Errorf("scopes %q", s.Scopes(s.A, "ana"))
		}
	}
}

func TestPortalLinksAreNeverShared(t *testing.T) {
	s := newLinkSite(t)
	b := s.browser()
	b.connect(hostA, "ana", "contact:1")
	who := s.Who(s.A, "ana")
	release := s.Portal.Hold("/portal-links")
	defer release()
	done := make(chan string, 2)
	for range 2 {
		go func() {
			v, _ := s.Service.PortalLink(s.A, who, "payment_methods", "")
			done <- v
		}()
	}
	eventually(t, "two calls", func() bool { return s.Portal.Count("/portal-links") == 2 })
	release()
	if first, second := accountlinktest.Receive(t, "first", done), accountlinktest.Receive(t, "second", done); first == "" || second == "" {
		t.Errorf("addresses %q %q", first, second)
	}
}

func TestPortalLinkExamples(t *testing.T) {
	s := newLinkSite(t)
	b := s.browser()
	b.connect(hostA, "ana", "contact:1")
	s.Portal.SetLinkAddress(s.Portal.URL() + "/patchmon/link/open#pmlo1_" + strings.Repeat("A", 43))
	examples := map[string]*httptest.ResponseRecorder{
		"portal-link": b.open(hostA, "ana", `{"screen":"payment_methods"}`),
		"status":      b.do(hostA, "ana", http.MethodGet, "/status", nil),
	}
	s.Portal.Refuse("/portal-links", 403, "insufficient_scope", 1)
	examples["error-insufficient-scope"] = b.open(hostA, "ana", `{"screen":"payment_methods"}`)
	names := make([]string, 0, len(examples))
	for name := range examples {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		got := strings.ReplaceAll(strings.TrimSpace(examples[name].Body.String()), s.Portal.URL(), "https://portal.example.com")
		if i := strings.Index(got, `"browser_until":"`); i >= 0 {
			i += len(`"browser_until":"`)
			got = got[:i] + "2027-06-20T10:00:00Z" + got[i+len("2027-06-20T10:00:00Z"):]
		}
		var want bytes.Buffer
		raw, err := os.ReadFile(filepath.Join("..", "handler", "testdata", "portal-links", name+".json"))
		if err == nil {
			err = json.Compact(&want, raw)
		}
		if err != nil || got != want.String() {
			t.Errorf("%s: %v\n=== %s\n%s\n===", name, err, name, got)
		}
	}
}

func TestPortalScreensNeedTheirPermission(t *testing.T) {
	for name, uses := range map[string]accountlink.Uses{"payment_methods": {Billing: true}, "raise_request": {Support: true}} {
		screen, ok := accountlink.PortalScreenFor(name, "")
		if !ok || !screen.Allows(uses) || screen.Allows(accountlink.Uses{Billing: !uses.Billing, Support: !uses.Support}) || screen.Allows(accountlink.Uses{}) {
			t.Errorf("%s: %+v", name, screen)
		}
	}
}
