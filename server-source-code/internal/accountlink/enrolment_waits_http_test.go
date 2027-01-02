package accountlink_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (b *browser) shows(what, user, status string) {
	b.s.t.Helper()
	if me := b.status(hostA, user); me.Status != status || (me.Enrolment != nil) != (status != "none") || me.CanEnrol == nil || !*me.CanEnrol {
		b.s.t.Errorf("%s: %+v, want %s", what, me, status)
	}
}

func (b *browser) wait(user string) {
	b.s.t.Helper()
	b.ask(hostA, user)
	b.expect("right code", b.enter(hostA, user, rightCode), 202, "awaiting_owner")
}

// nothingIsWithdrawnUntilTheAccountChanges checks that the owner can still decide, and that a change of the account withdraws everything that is open.
func (s *site) nothingIsWithdrawnUntilTheAccountChanges(user, states string) {
	s.t.Helper()
	s.work(s.A)
	if got := s.enrolmentStates(); got != states {
		s.t.Errorf("enrolments: %s, want %s", got, states)
	}
	s.AccountChanged(s.A, user)
	s.work(s.A)
	if got := s.enrolmentStates(); strings.Contains(got, "awaiting_owner") || strings.Contains(got, "code_sent") {
		s.t.Errorf("after the account changed: %s", got)
	}
}

func TestALostAnswerDoesNotCancelTheWait(t *testing.T) {
	for _, earlier := range []bool{false, true} {
		s := newJoinSite(t)
		b := s.browser()
		if earlier {
			b.wait("kim")
		}
		b.ask(hostA, "kim")
		s.Portal.LoseConfirms(1)
		b.expect("lost", b.enter(hostA, "kim", rightCode), 503, "temporarily_unavailable")
		b.expect("the same code", b.enter(hostA, "kim", rightCode), 410, `"reason":"used"`)
		b.shows("nobody knows", "kim", "none")
		want := "awaiting_owner"
		if earlier {
			want = "ended awaiting_owner"
		}
		s.nothingIsWithdrawnUntilTheAccountChanges("kim", want)
	}
}

func TestAnAnswerThatWasNotSavedDoesNotCancelTheWait(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	b.ask(hostA, "kim")
	s.FailSaves(s.A, errors.New("disk full"))
	b.expect("not saved", b.enter(hostA, "kim", rightCode), 503, "temporarily_unavailable")
	s.FailSaves(s.A, nil)
	b.expect("the same code", b.enter(hostA, "kim", rightCode), 410, `"reason":"used"`)
	b.shows("nobody knows", "kim", "none")
	s.nothingIsWithdrawnUntilTheAccountChanges("kim", "awaiting_owner")
}

func TestStartingAgainAfterALostAnswer(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	b.ask(hostA, "kim")
	s.Portal.LoseConfirms(1)
	b.expect("lost", b.enter(hostA, "kim", rightCode), 503, "temporarily_unavailable")
	b.ask(hostA, "kim")
	b.shows("a new code", "kim", "enrolling")
	s.nothingIsWithdrawnUntilTheAccountChanges("kim", "awaiting_owner code_sent")
}

func TestAnotherServerLinkWhileWaiting(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	b.wait("kim")
	b.ask(hostA, "kim")
	s.Portal.ForgetServers()
	b.expect("a code of the old link", b.enter(hostA, "kim", rightCode), 410, `"reason":"used"`)
	b.shows("still waiting", "kim", "awaiting_owner")
	b.expect("no code step is open", b.enter(hostA, "kim", rightCode), 410, `"reason":"used"`)
	s.nothingIsWithdrawnUntilTheAccountChanges("kim", "awaiting_owner code_sent")
}

func TestASecondCodeThatEndedWhileWaiting(t *testing.T) {
	const used, refused = `{"error":"code_invalid","reason":"used"}`, `{"error":"access_denied","reason":null}`
	for body, status := range map[string]int{used: 410, refused: 403} {
		s := newJoinSite(t)
		b := s.browser()
		b.wait("kim")
		b.ask(hostA, "kim")
		s.Portal.RefuseWith("/enrolments/confirm", status, body, 1)
		b.expect("second code", b.enter(hostA, "kim", rightCode), status)
		b.shows("still waiting", "kim", "awaiting_owner")
		s.nothingIsWithdrawnUntilTheAccountChanges("kim", "awaiting_owner code_sent")
	}
}

func TestADefiniteNoWithdrawsEverything(t *testing.T) {
	for _, reason := range []string{"declined", "full_contact"} {
		s := newJoinSite(t)
		b := s.browser()
		b.wait("kim")
		b.ask(hostA, "kim")
		s.Portal.RefuseWith("/enrolments/confirm", 403, `{"error":"access_denied","reason":"`+reason+`"}`, 1)
		b.expect(reason, b.enter(hostA, "kim", rightCode), 403, reason)
		b.shows(reason, "kim", "none")
		s.work(s.A)
		if got := s.enrolmentStates(); got != "ended ended" {
			t.Errorf("%s: %s", reason, got)
		}
	}
}

func TestAnUnusedSecondCodeLeavesTheWaitVisible(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	b.wait("kim")
	b.ask(hostA, "kim")
	b.shows("a new code", "kim", "enrolling")
	s.Advance(25 * time.Hour)
	b.shows("a day later", "kim", "awaiting_owner")
	s.Advance(14 * 24 * time.Hour)
	b.shows("two weeks later", "kim", "none")
}

func TestNoCodeGoesOutWhileWaiting(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	b.wait("kim")
	calls := s.Portal.Total()
	b.expect("a code while waiting", b.enter(hostA, "kim", rightCode), 410, `"reason":"used"`)
	if s.Portal.Total() != calls {
		t.Error("the portal was asked")
	}
	b.shows("still waiting", "kim", "awaiting_owner")
}

func TestAStartThatCannotBeSavedIsWithdrawn(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	s.FailSaves(s.A, store.ErrAccountLinkUserChanged)
	b.expect("start", b.post(hostA, "sam", "/enrolment", ""), 409, "account_changed")
	s.work(s.A)
	if got := s.enrolmentStates(); got != "ended" {
		t.Errorf("enrolments: %s", got)
	}
}

func TestEnrolmentsAreHiddenWithoutSupport(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	b.wait("kim")
	for _, support := range []bool{true, false} {
		st, err := s.Service.Status(s.A, accountlink.Viewer{UserID: "kim", Uses: accountlink.Uses{Billing: true, Support: support}})
		if err != nil || (st.Me.Enrolment != nil) != support || (st.Me.CanEnrol != nil) != support || (st.Me.Status == "awaiting_owner") != support {
			t.Errorf("support %v: %+v, %v", support, st.Me, err)
		}
	}
}

func TestTheAccountChangesBeforeTheCodeIsSent(t *testing.T) {
	s := newJoinSite(t)
	b := s.browser()
	b.ask(hostA, "kim")
	s.BeforeCode(func(ctx context.Context) { s.AccountChanged(ctx, "kim") })
	b.expect("confirm", b.enter(hostA, "kim", rightCode), 409, "account_changed")
	if n := s.Portal.Count("/enrolments/confirm"); n != 0 {
		t.Errorf("%d calls", n)
	}
}
