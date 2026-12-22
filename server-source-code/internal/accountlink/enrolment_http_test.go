package accountlink_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink/accountlinktest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type joiners struct {
	people
	s *site
}

func (j joiners) GetByID(ctx context.Context, id string) (*models.User, error) {
	if u := j.s.joiners[id]; u != nil {
		v := *u
		return &v, nil
	}
	return j.people.GetByID(ctx, id)
}

const rightCode = accountlinktest.RightCode

func newJoinSite(t *testing.T) *site {
	s := newSite(t)
	s.Joining()
	s.joiners = map[string]*models.User{}
	s.joiner("sam", store.EmailSetByAdmin)
	s.joiner("kim", store.EmailSetBySelf)
	s.joiner("old", "")
	return s
}

func (s *site) joiner(id, setBy string) *models.User {
	first, last := strings.ToUpper(id[:1])+id[1:], "Lee"
	u := &models.User{ID: id, Email: id + "@example.com", Role: "user", IsActive: true, FirstName: &first, LastName: &last}
	if setBy != "" {
		u.EmailSetBy = &setBy
	}
	s.joiners[id] = u
	return u
}

func (b *browser) post(host, user, path, body string) *httptest.ResponseRecorder {
	return b.do(host, user, http.MethodPost, path, strings.NewReader(body))
}

func (b *browser) ask(host, user string) {
	b.s.t.Helper()
	if rec := b.post(host, user, "/enrolment", ""); rec.Code != http.StatusAccepted {
		b.s.t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
}

func (b *browser) enter(host, user, code string) *httptest.ResponseRecorder {
	return b.post(host, user, "/enrolment/confirm", `{"code":"`+code+`"}`)
}

func (b *browser) join(host, user string) {
	b.s.t.Helper()
	b.ask(host, user)
	b.expect("right code", b.enter(host, user, rightCode), 200, `"status":"linked"`)
}

func (b *browser) expect(what string, rec *httptest.ResponseRecorder, status int, parts ...string) {
	b.s.t.Helper()
	if rec.Code != status {
		b.s.t.Errorf("%s: %d %s, want %d", what, rec.Code, rec.Body, status)
		return
	}
	for _, v := range parts {
		if !strings.Contains(rec.Body.String(), v) {
			b.s.t.Errorf("%s: %s does not have %s", what, rec.Body, v)
		}
	}
}

func (b *browser) tickets(what, host, user string, status int, part string) {
	b.s.t.Helper()
	b.expect(what, b.do(host, user, http.MethodGet, "/tickets", nil), status, part)
}

func (b *browser) status(host, user string) (me struct {
	Status    string   `json:"status"`
	Browser   string   `json:"browser"`
	Scopes    []string `json:"scopes"`
	CanEnrol  *bool    `json:"can_enrol"`
	Enrolment *struct {
		Status    string    `json:"status"`
		ExpiresAt time.Time `json:"expires_at"`
	} `json:"enrolment"`
}) {
	b.s.t.Helper()
	rec := b.do(host, user, http.MethodGet, "/status", nil)
	var v struct {
		Me json.RawMessage `json:"me"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &v) != nil || json.Unmarshal(v.Me, &me) != nil {
		b.s.t.Fatalf("status: %d %s", rec.Code, rec.Body)
	}
	return me
}

func (s *site) enrolmentStates() string {
	var out []string
	for _, e := range s.Portal.Enrolments() {
		out = append(out, e.Status)
	}
	return strings.Join(out, " ")
}

func (s *site) work(ctx context.Context) {
	s.t.Helper()
	if err := s.Service.Outbox(ctx); err != nil {
		s.t.Fatal(err)
	}
}

func TestARightCodeLinksForTicketsOnly(t *testing.T) {
	s := newJoinSite(t)
	b, stranger := s.browser(), s.browser()
	b.join(hostA, "sam")
	b.tickets("tickets", hostA, "sam", 200, "T-2652-0007")
	b.billing("billing", hostA, "sam", 409, "insufficient_scope")
	stranger.tickets("another browser", hostA, "sam", 403, "browser_unknown")
	me := b.status(hostA, "sam")
	if me.Status != "linked" || me.Browser != "known" || !slices.Equal(me.Scopes, []string{"plan", "tickets"}) || me.CanEnrol == nil || *me.CanEnrol || me.Enrolment != nil {
		t.Errorf("status: %+v", me)
	}
	if e := s.Portal.Enrolments()[0]; e.Email != "sam@example.com" || e.First != "Sam" || e.Last != "Lee" || e.Origin != "admin" || e.User != "sam" {
		t.Errorf("sent: %+v", e)
	}
	b.expect("start again", b.post(hostA, "sam", "/enrolment", ""), 409, "already_linked")
	for _, event := range []string{"support_enrolment_started", "support_enrolment_confirmed", "account_link_user_linked"} {
		if !strings.Contains(s.Audits(s.A), event) {
			t.Errorf("no audit event %s", event)
		}
	}
}

func TestACodeNeverGivesMoreThanTickets(t *testing.T) {
	s := newJoinSite(t)
	s.Portal.GrantScope("plan billing tickets portal_link")
	b := s.browser()
	b.join(hostA, "sam")
	b.billing("billing", hostA, "sam", 409, "insufficient_scope")
	s.Advance(20 * time.Minute)
	b.tickets("after a refresh", hostA, "sam", 200, "T-2652-0007")
	b.billing("billing after a refresh", hostA, "sam", 409, "insufficient_scope")
	if n := s.Portal.Count("/billing"); n != 0 {
		t.Errorf("%d billing calls", n)
	}
	if got := b.status(hostA, "sam").Scopes; !slices.Equal(got, []string{"plan", "tickets"}) {
		t.Errorf("scopes %v", got)
	}
}

func TestACodeWithoutTicketsLinksNobody(t *testing.T) {
	s := newJoinSite(t)
	s.Portal.GrantScope("plan billing")
	b := s.browser()
	b.ask(hostA, "sam")
	b.expect("confirm", b.enter(hostA, "sam", rightCode), 503, "temporarily_unavailable")
	if b.status(hostA, "sam").Status == "linked" || s.Portal.LiveGrants() != 0 {
		t.Error("linked")
	}
}

func TestANewBrowserOfALinkedPerson(t *testing.T) {
	s := newJoinSite(t)
	laptop, phone := s.browser(), s.browser()
	laptop.join(hostA, "sam")
	if me := phone.status(hostA, "sam"); me.Status != "linked" || me.Browser != "unknown" || me.CanEnrol == nil || !*me.CanEnrol {
		t.Errorf("phone: %+v", me)
	}
	phone.ask(hostA, "sam")
	if me := phone.status(hostA, "sam"); me.Status != "linked" || me.Enrolment == nil || me.Enrolment.Status != "enrolling" {
		t.Errorf("phone, code sent: %+v", me)
	}
	release := s.Portal.Hold("/tickets")
	slow := make(chan *httptest.ResponseRecorder, 1)
	go func() { slow <- laptop.do(hostA, "sam", http.MethodGet, "/tickets?state=all", nil) }()
	waitFor(t, "the ticket call", func() bool { return s.Portal.Count("/tickets") > 0 })
	phone.expect("confirm", phone.enter(hostA, "sam", rightCode), 200, "linked")
	release()
	laptop.expect("a request with the old token", accountlinktest.Receive(t, "tickets", slow), 200, "T-2652-0007")
	laptop.tickets("laptop", hostA, "sam", 200, "T-2652-0007")
	phone.tickets("phone", hostA, "sam", 200, "T-2652-0007")
	if n := s.Portal.LiveGrants(); n != 1 {
		t.Errorf("%d live grants", n)
	}
	s.Advance(accountlink.BrowserProofFor + time.Hour)
	laptop.tickets("after 180 days", hostA, "sam", 403, "browser_unknown")
	laptop.join(hostA, "sam")
	laptop.tickets("a new code", hostA, "sam", 200, "T-2652-0007")
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out: %s", what)
}

func TestWrongCodes(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	b.expect("no enrolment", b.enter(hostA, "sam", rightCode), 410, `"reason":"used"`)
	b.ask(hostA, "sam")
	for _, bad := range []string{"", "12345", "1234567", "12345a", "１２３４５６"} {
		b.expect("not a code", b.enter(hostA, "sam", bad), 400, "invalid_request")
	}
	if n := s.Portal.Count("/enrolments/confirm"); n != 0 {
		t.Errorf("%d calls for things that are no code", n)
	}
	for i := range 4 {
		b.expect(fmt.Sprint("try ", i+1), b.enter(hostA, "sam", "000000"), 410, `"reason":"wrong_code"`)
	}
	b.expect("try 5", b.enter(hostA, "sam", "000000"), 410, `"reason":"too_many_tries"`)
	b.expect("the right one, too late", b.enter(hostA, "sam", rightCode), 410, `"reason":"too_many_tries"`)
	b.expect("resend", b.post(hostA, "sam", "/enrolment/resend", ""), 202, `"status":"enrolling"`)
	b.expect("new code", b.enter(hostA, "sam", rightCode), 200, "linked")
	if states := s.enrolmentStates(); states != "confirmed" {
		t.Errorf("enrolments: %s", states)
	}
}

func TestTheOwnerDecides(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	for user, origin := range map[string]string{"kim": "self", "old": "unknown"} {
		b.ask(hostA, user)
		b.expect(user, b.enter(hostA, user, rightCode), 202, `"status":"awaiting_owner"`, `"expires_at"`)
		if me := b.status(hostA, user); me.Status != "awaiting_owner" || me.CanEnrol == nil || !*me.CanEnrol || me.Enrolment == nil || time.Until(me.Enrolment.ExpiresAt) < 13*24*time.Hour {
			t.Errorf("%s: %+v", user, me)
		}
		if all := s.Portal.Enrolments(); all[len(all)-1].Origin != origin {
			t.Errorf("%s: origin %s", user, all[len(all)-1].Origin)
		}
		b.expect("code again", b.enter(hostA, user, rightCode), 410, `"reason":"used"`)
		b.tickets(user, hostA, user, 409, "not_linked")
	}
	s.Portal.Approve("kim", "kim@example.com")
	b.expect("resend starts again", b.post(hostA, "kim", "/enrolment/resend", ""), 202, "enrolling")
	b.expect("approved", b.enter(hostA, "kim", rightCode), 200, "linked")
	b.tickets("approved", hostA, "kim", 200, "T-2652-0007")

	s.Advance(15 * 24 * time.Hour)
	if me := b.status(hostA, "old"); me.Status != "none" || me.Enrolment != nil {
		t.Errorf("an owner who never answered: %+v", me)
	}
}

func TestARefusalEndsTheEnrolmentOrKeepsIt(t *testing.T) {
	refused := func(reason string) string {
		return fmt.Sprintf(`{"error":"access_denied","error_description":"x","reason":%s,"fields":null,"retry_after":null}`, reason)
	}
	for reason, kept := range map[string]bool{`"joins_closed"`: true, `"declined"`: false, `"full_contact"`: false, `null`: false} {
		s := newJoinSite(t)
		b := s.browser()
		b.ask(hostA, "sam")
		s.Portal.RefuseWith("/enrolments/confirm", 403, refused(reason), 1)
		b.expect(reason, b.enter(hostA, "sam", rightCode), 403, `"code":"access_denied"`, `"reason":`+reason, `"error":"You`)
		if got := b.status(hostA, "sam").Status == "enrolling"; got != kept {
			t.Errorf("%s: kept %v", reason, got)
		}
		s.Portal.RefuseWith("/enrolments", 403, refused(reason), 1)
		b.expect(reason+" at the start", b.post(hostA, "kim", "/enrolment", ""), 403, `"reason":`+reason)
	}
}

func TestDeclinedWhileWaiting(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	b.ask(hostA, "kim")
	b.expect("waiting", b.enter(hostA, "kim", rightCode), 202, "awaiting_owner")
	s.Portal.RefuseWith("/enrolments", 403, `{"error":"access_denied","reason":"declined"}`, 1)
	b.expect("declined", b.post(hostA, "kim", "/enrolment", ""), 403, `"reason":"declined"`, "declined this request")
	if me := b.status(hostA, "kim"); me.Status != "none" {
		t.Errorf("%+v", me)
	}
}

func TestAWaitKeepsTheCode(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	b.ask(hostA, "sam")
	for code, status := range map[string]int{"rate_limited": 429, "temporarily_unavailable": 503, "cover_unknown": 503} {
		s.Portal.RefuseWith("/enrolments/confirm", status, `{"error":"`+code+`","retry_after":3600}`, 1)
		rec := b.enter(hostA, "sam", rightCode)
		b.expect(code, rec, status, `"code":"`+code+`"`, `"retry_after":3600`, `"code_expires_at":"`)
		if rec.Header().Get("Retry-After") != "3600" {
			t.Errorf("%s: Retry-After %q", code, rec.Header().Get("Retry-After"))
		}
	}
	s.Portal.RefuseWith("/enrolments/confirm", 403, `{"error":"support_not_included"}`, 1)
	b.expect("no support", b.enter(hostA, "sam", rightCode), 403, "support_not_included")
	b.expect("the same code", b.enter(hostA, "sam", rightCode), 200, "linked")
}

func TestARefusedNameIsLeftOutOnce(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	bad := func(field string) string {
		return `{"error":"validation_failed","reason":null,"fields":{"` + field + `":["No."]}}`
	}
	s.Portal.RefuseWith("/enrolments", 422, bad("last_name"), 1)
	b.ask(hostA, "sam")
	if e := s.Portal.Enrolments()[0]; e.First != "Sam" || e.Last != "" {
		t.Errorf("sent %+v", e)
	}
	calls := s.Portal.Count("/enrolments")
	s.Portal.RefuseWith("/enrolments", 422, bad("last_name"), 5)
	b.expect("refused for good", b.post(hostA, "kim", "/enrolment", ""), 503, "temporarily_unavailable")
	if n := s.Portal.Count("/enrolments") - calls; n != 2 {
		t.Errorf("%d calls", n)
	}
	s.Portal.RefuseWith("/enrolments", 422, bad("email"), 1)
	b.expect("email", b.post(hostA, "kim", "/enrolment", ""), 422, "email_unusable")
	calls = s.Portal.Count("/enrolments")
	s.joiner("discord", store.EmailSetBySelf).Email = "discord_77@Discord.Local"
	b.expect("made-up email", b.post(hostA, "discord", "/enrolment", ""), 422, "email_unusable")
	if s.Portal.Count("/enrolments") != calls {
		t.Error("the portal was asked about a made-up email")
	}
}

func TestAChangedAccountWithdrawsTheEnrolment(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	b.ask(hostA, "kim")
	b.expect("waiting", b.enter(hostA, "kim", rightCode), 202, "awaiting_owner")
	b.ask(hostA, "kim")
	if got := s.enrolmentStates(); got != "awaiting_owner code_sent" {
		t.Fatalf("enrolments: %s", got)
	}
	s.Portal.ForgetServers()
	b.ask(hostA, "sam")
	s.AccountChanged(s.A, "kim")
	s.work(s.A)
	if got := s.enrolmentStates(); got != "ended ended code_sent" {
		t.Errorf("after the change: %s", got)
	}
	if me := b.status(hostA, "kim"); me.Status != "none" {
		t.Errorf("%+v", me)
	}
}

func TestAnOldCredentialsEnrolmentStartsAgain(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	b.ask(hostA, "sam")
	s.Portal.ForgetServers()
	b.expect("confirm", b.enter(hostA, "sam", rightCode), 410, `"reason":"used"`)
	b.ask(hostA, "kim")
	s.Advance(25 * time.Hour)
	s.Portal.ForgetServers()
	b.expect("resend", b.post(hostA, "kim", "/enrolment/resend", ""), 202, "enrolling")
	if n := len(s.Portal.Enrolments()); n != 3 {
		t.Errorf("%d enrolments", n)
	}
}

func TestTheAccountChangesWhileTheCodeIsChecked(t *testing.T) {
	s := newJoinSite(t)
	for user, status := range map[string]int{"sam": 200, "kim": 202} {
		b := s.browser()
		b.ask(hostA, user)
		release := s.Portal.Hold("/enrolments/confirm")
		seen := s.Portal.Count("/enrolments/confirm")
		got := make(chan *httptest.ResponseRecorder, 1)
		go func() { got <- b.enter(hostA, user, rightCode) }()
		waitFor(t, "the confirm call", func() bool { return s.Portal.Count("/enrolments/confirm") > seen })
		s.AccountChanged(s.A, user)
		release()
		b.expect(fmt.Sprint(user, " instead of ", status), accountlinktest.Receive(t, "confirm", got), 409, "account_changed")
		if me := b.status(hostA, user); me.Status != "none" {
			t.Errorf("%s: %+v", user, me)
		}
		if s.Portal.LiveGrants() != 0 {
			t.Errorf("%s: the grant lives", user)
		}
	}
	s.work(s.A)
	if got := s.enrolmentStates(); strings.Contains(got, "awaiting_owner") {
		t.Errorf("still waiting: %s", got)
	}
}

func TestSavingFailsAfterARightCode(t *testing.T) {
	for _, revokeFails := range []bool{false, true} {
		s := newJoinSite(t)
		b := s.browser()
		b.ask(hostA, "sam")
		s.FailSaves(s.A, errors.New("disk full"))
		if revokeFails {
			s.Portal.RefuseWith("/oauth/revoke", 503, `{"error":"temporarily_unavailable"}`, 1)
		}
		b.expect("confirm", b.enter(hostA, "sam", rightCode), 503, "temporarily_unavailable")
		if len(b.cookies[hostA]) != 0 {
			t.Error("the browser got a cookie")
		}
		s.FailSaves(s.A, nil)
		s.work(s.A)
		if n := s.Portal.LiveGrants(); n != 0 {
			t.Errorf("revoke fails %v: %d live grants", revokeFails, n)
		}
		b.expect("again", b.enter(hostA, "sam", rightCode), 410, `"reason":"used"`)
		b.join(hostA, "sam")
	}
}

func TestTwoCodesAtOnce(t *testing.T) {
	s := newJoinSite(t)
	s.browser().ask(hostA, "sam")
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = s.browser().enter(hostA, "sam", rightCode).Code
		}()
	}
	accountlinktest.Wait(t, "both confirms", &wg)
	slices.Sort(codes)
	if !slices.Equal(codes, []int{200, 410}) || s.Portal.LiveGrants() != 1 {
		t.Errorf("%v, %d live grants", codes, s.Portal.LiveGrants())
	}
}

func TestSomebodyWhoConnectsMeanwhileKeepsThatLink(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	b.ask(hostA, "sam")
	b.connect(hostA, "sam", "contact:9")
	if me := b.status(hostA, "sam"); me.Status != "linked" || me.Enrolment != nil {
		t.Errorf("%+v", me)
	}
	b.expect("confirm", b.enter(hostA, "sam", rightCode), 200, `"status":"linked"`)
	b.billing("billing", hostA, "sam", 200, "INV-1042")
	if s.Portal.Count("/enrolments/confirm") != 0 {
		t.Error("the code went to the portal")
	}
	s.work(s.A)
	if got := s.enrolmentStates(); got != "ended" {
		t.Errorf("enrolments: %s", got)
	}
}

func TestConnectingAfterACode(t *testing.T) {
	s := newJoinSite(t)
	b, other := s.browser(), s.browser()
	b.join(hostA, "sam")
	other.join(hostA, "sam")
	b.connect(hostA, "sam", "contact:9")
	b.billing("billing", hostA, "sam", 200, "INV-1042")
	other.tickets("a browser that only had a code", hostA, "sam", 403, "browser_unknown")
	needed, err := s.Service.NeedsLink(s.A, "sam", accountlink.Uses{Support: true})
	if err != nil || needed {
		t.Errorf("linked through the portal: %v %v", needed, err)
	}
	b.join(hostB, "sam")
	if needed, err = s.Service.NeedsLink(s.B, "sam", accountlink.Uses{Support: true}); err != nil || !needed {
		t.Errorf("a portal sign-in after a code: %v %v", needed, err)
	}
}

func TestEnrolmentsOfTwoContexts(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	b.ask(hostA, "sam")
	b.expect("the code of another workspace", b.enter(hostB, "sam", rightCode), 410, `"reason":"used"`)
	if me := b.status(hostB, "sam"); me.Status != "none" || me.Enrolment != nil {
		t.Errorf("%+v", me)
	}
	b.ask(hostB, "sam")
	b.expect("in A", b.enter(hostA, "sam", rightCode), 200, "linked")
	b.tickets("in A", hostA, "sam", 200, "T-2652-0007")
	b.tickets("in B", hostB, "sam", 409, "not_linked")
	s.AccountChanged(s.A, "sam")
	b.expect("in B", b.enter(hostB, "sam", rightCode), 200, "linked")
	b.tickets("in B", hostB, "sam", 200, "T-2652-0007")
	b.cookies[hostA] = b.cookies[hostB]
	b.tickets("B's cookie in A", hostA, "sam", 409, "not_linked")
}

func TestJoiningSwitchedOff(t *testing.T) {
	s := newSite(t)
	b := s.browser()
	for _, path := range []string{"/enrolment", "/enrolment/resend", "/enrolment/confirm"} {
		b.expect(path, b.post(hostA, "ana", path, `{"code":"123456"}`), 404, "not_found")
	}
	if body := b.do(hostA, "ana", http.MethodGet, "/status", nil).Body.String(); strings.Contains(body, "enrol") {
		t.Errorf("status: %s", body)
	}
	s.Joining()
	b.expect("own domain", b.post(ownDomain, "ana", "/enrolment", ""), 403, "other_address")
	if body := b.do(ownDomain, "ana", http.MethodGet, "/status", nil).Body.String(); strings.Contains(body, "enrol") {
		t.Errorf("status on an own domain: %s", body)
	}
}

func TestCodesAreNeverKept(t *testing.T) {
	s := newJoinSite(t)
	var logs bytes.Buffer
	s.LogTo(&logs)
	b := s.browser()
	b.ask(hostA, "sam")
	b.enter(hostA, "sam", "975319")
	s.Portal.RefuseWith("/enrolments/confirm", 500, "oops", 1)
	b.enter(hostA, "sam", rightCode)
	b.enter(hostA, "sam", rightCode)
	kept := logs.String() + s.Audits(s.A) + s.Redis()
	if !strings.Contains(kept, "wrong_code") {
		t.Error("a wrong code is not audited")
	}
	for _, code := range []string{rightCode, "975319"} {
		if strings.Contains(kept, code) {
			t.Errorf("%s is kept", code)
		}
	}
}

func TestFirstTicketExamples(t *testing.T) {
	declined := `{"error":"access_denied","reason":"declined"}`
	start := func(b *browser) *httptest.ResponseRecorder { return b.post(hostA, "sam", "/enrolment", "") }
	status := func(b *browser) *httptest.ResponseRecorder {
		return b.do(hostA, "sam", http.MethodGet, "/status", nil)
	}
	confirm := func(status int, body string) func(b *browser) *httptest.ResponseRecorder {
		return func(b *browser) *httptest.ResponseRecorder {
			b.ask(hostA, "sam")
			if body != "" {
				b.s.Portal.RefuseWith("/enrolments/confirm", status, body, 1)
			}
			return b.enter(hostA, "sam", rightCode)
		}
	}
	wait := func(b *browser) *httptest.ResponseRecorder {
		b.s.joiner("sam", store.EmailSetBySelf)
		b.ask(hostA, "sam")
		return b.enter(hostA, "sam", rightCode)
	}
	for name, tc := range map[string]struct {
		do     func(b *browser) *httptest.ResponseRecorder
		status int
	}{
		"status-none":           {status, 200},
		"status-enrolling":      {func(b *browser) *httptest.ResponseRecorder { b.ask(hostA, "sam"); return status(b) }, 200},
		"status-awaiting-owner": {func(b *browser) *httptest.ResponseRecorder { wait(b); return status(b) }, 200},
		"status-linked":         {func(b *browser) *httptest.ResponseRecorder { b.join(hostA, "sam"); return status(b) }, 200},
		"status-new-browser":    {func(b *browser) *httptest.ResponseRecorder { b.s.browser().join(hostA, "sam"); return status(b) }, 200},
		"start":                 {start, 202},
		"resend": {func(b *browser) *httptest.ResponseRecorder {
			b.ask(hostA, "sam")
			return b.post(hostA, "sam", "/enrolment/resend", "")
		}, 202},
		"confirm-linked":  {confirm(0, ""), 200},
		"confirm-waiting": {wait, 202},
		"error-wrong-code": {func(b *browser) *httptest.ResponseRecorder {
			b.ask(hostA, "sam")
			return b.enter(hostA, "sam", "000000")
		}, 410},
		"error-too-many-tries":       {confirm(410, `{"error":"code_invalid","reason":"too_many_tries"}`), 410},
		"error-expired":              {confirm(410, `{"error":"code_invalid","reason":"expired"}`), 410},
		"error-used":                 {confirm(410, `{"error":"code_invalid","reason":"used"}`), 410},
		"error-joins-closed":         {confirm(403, `{"error":"access_denied","reason":"joins_closed"}`), 403},
		"error-declined":             {confirm(403, declined), 403},
		"error-full-contact":         {confirm(403, `{"error":"access_denied","reason":"full_contact"}`), 403},
		"error-not-allowed":          {confirm(403, `{"error":"access_denied","reason":null}`), 403},
		"error-support-not-included": {confirm(403, `{"error":"support_not_included"}`), 403},
		"error-rate-limited":         {confirm(429, `{"error":"rate_limited","retry_after":3600}`), 429},
		"error-try-later":            {confirm(503, `{"error":"temporarily_unavailable","retry_after":900}`), 503},
		"error-cover-unknown":        {confirm(503, `{"error":"cover_unknown"}`), 503},
		"error-email-unusable": {func(b *browser) *httptest.ResponseRecorder {
			b.s.joiners["sam"].Email = "discord_7@discord.local"
			return start(b)
		}, 422},
		"error-already-linked": {func(b *browser) *httptest.ResponseRecorder { b.join(hostA, "sam"); return start(b) }, 409},
		"error-account-changed": {func(b *browser) *httptest.ResponseRecorder {
			b.ask(hostA, "sam")
			b.s.FailSaves(b.s.A, store.ErrAccountLinkUserChanged)
			return b.enter(hostA, "sam", rightCode)
		}, 409},
		"error-session-ended": {func(b *browser) *httptest.ResponseRecorder {
			b.ask(hostA, "sam")
			b.s.FailSaves(b.s.A, store.ErrAccountLinkSession)
			return b.enter(hostA, "sam", rightCode)
		}, 401},
		"error-user-changed":  {func(b *browser) *httptest.ResponseRecorder { b.pageOf = "kim"; return start(b) }, 409},
		"error-other-address": {func(b *browser) *httptest.ResponseRecorder { return b.post(ownDomain, "sam", "/enrolment", "") }, 403},
	} {
		s := newJoinSite(t)
		rec := tc.do(s.browser())
		if rec.Code != tc.status {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
			continue
		}
		var got any
		if err := json.Unmarshal([]byte(strings.ReplaceAll(rec.Body.String(), s.Portal.URL(), "https://portal.example.com")), &got); err != nil {
			t.Fatal(err)
		}
		fixTimes(got)
		file := filepath.Join("..", "handler", "testdata", "first-ticket", name+".json")
		if os.Getenv("UPDATE_EXAMPLES") != "" {
			b, _ := json.MarshalIndent(got, "", "\t")
			if err := os.WriteFile(file, append(b, '\n'), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		raw, err := os.ReadFile(file)
		var want any
		if err == nil {
			err = json.Unmarshal(raw, &want)
		}
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(want)
		if err != nil || !bytes.Equal(a, b) {
			t.Errorf("%s: %v\n%s\nwant\n%s", name, err, a, b)
		}
	}
}

// fixTimes gives every time in an answer one value per meaning, so that the examples stay the same.
func fixTimes(v any) {
	switch v := v.(type) {
	case map[string]any:
		for k, inner := range v {
			at, err := time.Parse(time.RFC3339, fmt.Sprint(inner))
			switch {
			case err != nil:
				fixTimes(inner)
			case k == "browser_until":
				v[k] = "2027-06-20T10:00:00Z"
			case time.Until(at) > time.Hour:
				v[k] = "2027-01-05T10:00:00Z"
			default:
				v[k] = "2026-12-22T10:15:00Z"
			}
		}
	case []any:
		for _, inner := range v {
			fixTimes(inner)
		}
	}
}

func TestARequestOfAnotherUsersPageDoesNothing(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	b.ask(hostA, "sam")
	calls, audits := s.Portal.Total(), s.Audits(s.A)
	b.pageOf = "kim"
	for _, path := range []string{"/enrolment", "/enrolment/resend", "/enrolment/confirm"} {
		for range 6 {
			b.expect(path, b.do(hostA, "sam", http.MethodPost, path, unread{t}), 409, `"code":"user_changed"`)
		}
	}
	b.pageOf = "not a user id"
	b.expect("malformed", b.do(hostA, "sam", http.MethodPost, "/enrolment/confirm", unread{t}), 400, "invalid_request")
	if s.Portal.Total() != calls || s.Audits(s.A) != audits {
		t.Errorf("%d calls to the portal, audits %s", s.Portal.Total()-calls, s.Audits(s.A))
	}
	b.pageOf = ""
	for range 4 {
		b.expect("tries left", b.enter(hostA, "sam", "000000"), 410, "wrong_code")
	}
	b.expect("the fifth try", b.enter(hostA, "sam", rightCode), 200, "linked")
}
