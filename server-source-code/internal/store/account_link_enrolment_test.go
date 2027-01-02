package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func (f *linkFixture) expect() AccountLinkExpect {
	return AccountLinkExpect{SessionID: f.session, Email: f.user.Email, PortalSubject: f.user.PortalSubject}
}

func (f *linkFixture) enrol(id string) {
	f.t.Helper()
	if err := f.links.SaveEnrolment(context.Background(), AccountLinkEnrolment{UserID: f.user.ID, ClientID: "pml_one", EnrolmentID: id, ExpiresAt: time.Now().Add(15 * time.Minute)},
		f.expect(), AuditEntry{Event: "support_enrolment_started", Success: true}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *linkFixture) await(id string) {
	f.t.Helper()
	if ok, err := f.links.SetEnrolmentWaiting(context.Background(), f.user.ID, id, time.Now().Add(14*24*time.Hour)); err != nil || !ok {
		f.t.Fatalf("waiting: %v %v", ok, err)
	}
}

func (f *linkFixture) enrolment() string {
	f.t.Helper()
	e, err := f.links.Enrolment(context.Background(), f.user.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	if e == nil {
		if e, err = f.links.EarlierWait(context.Background(), f.user.ID); err != nil {
			f.t.Fatal(err)
		}
	}
	if e == nil {
		return ""
	}
	return e.EnrolmentID + " " + e.Status
}

func (f *linkFixture) withdrawn() string {
	f.t.Helper()
	var ids string
	if err := f.d.RawQueryRow(context.Background(), `SELECT COALESCE(string_agg(enrolment_id, ' ' ORDER BY enrolment_id), '') FROM account_link_outbox WHERE kind = 'enrolment'`).Scan(&ids); err != nil {
		f.t.Fatal(err)
	}
	return ids
}

func (f *linkFixture) saveEnrolled(id string) error {
	_, err := f.links.SaveEnrolledLink(context.Background(), AccountLinkUser{
		UserID: f.user.ID, ClientID: "pml_one", GrantID: "gr_2", ContactEmail: f.user.Email, ContactSubject: "enrolled:x", BrowserKey: "k",
		AccountLinkTokens: AccountLinkTokens{Scopes: []string{"plan", "tickets"}, AccessTokenEnc: "a", AccessExpiresAt: time.Now().Add(10 * time.Minute), RefreshTokenEnc: "r1", RefreshExpiresAt: time.Now().Add(time.Hour)},
	}, f.expect(), id, AuditEntry{Event: "account_link_user_linked", Success: true}, AuditEntry{Event: "support_enrolment_confirmed", Success: true})
	return err
}

func TestAccountChangesWithdrawTheEnrolment(t *testing.T) {
	for name, tc := range map[string]struct {
		sql  string
		ends bool
	}{
		"email changed":     {`UPDATE users SET email = 'new@example.com' WHERE id = $1`, true},
		"email letter case": {`UPDATE users SET email = UPPER(email) WHERE id = $1`, false},
		"deactivated":       {`UPDATE users SET is_active = false WHERE id = $1`, true},
		"deleted":           {`DELETE FROM users WHERE id = $1`, true},
		"new SSO sign-in":   {`UPDATE users SET oidc_sub = 'x' WHERE id = $1`, true},
		"renamed":           {`UPDATE users SET first_name = 'x' WHERE id = $1`, false},
		"email confirmed":   {`UPDATE users SET email_set_by = 'admin' WHERE id = $1`, false},
	} {
		f := newLinkFixture(t)
		f.enrol("enr_1")
		f.await("enr_1")
		f.enrol("enr_2")
		f.exec(tc.sql, f.user.ID)
		kept, queued := "enr_2 enrolling", ""
		if tc.ends {
			kept, queued = "", "enr_1 enr_2"
		}
		if f.enrolment() != kept || f.withdrawn() != queued {
			t.Errorf("%s: %q, withdrawn %q", name, f.enrolment(), f.withdrawn())
		}
	}
}

func TestSaveEnrolledLink(t *testing.T) {
	f := newLinkFixture(t)
	if err := f.saveEnrolled("enr_1"); !errors.Is(err, ErrAccountLinkUserChanged) || f.linked() {
		t.Errorf("without an enrolment: %v", err)
	}
	f.enrol("enr_1")
	if err := f.saveEnrolled("enr_0"); !errors.Is(err, ErrAccountLinkUserChanged) || f.linked() {
		t.Errorf("another enrolment: %v", err)
	}
	if err := f.saveEnrolled("enr_1"); err != nil || !f.linked() || f.enrolment() != "" || f.withdrawn() != "enr_1" {
		t.Errorf("%v, linked %v, enrolment %q, withdrawn %q", err, f.linked(), f.enrolment(), f.withdrawn())
	}
	if n := f.count(`SELECT COUNT(*) FROM account_link_users WHERE origin = 'enrolment' AND scopes = 'plan tickets'`); n != 1 {
		t.Error("the link does not say how it was made")
	}
	if n := f.count(`SELECT COUNT(*) FROM audit_logs WHERE event IN ('account_link_user_linked', 'support_enrolment_confirmed')`); n != 2 {
		t.Errorf("%d audit rows", n)
	}
	f.enrol("enr_2")
	f.await("enr_2")
	if err := f.saveEnrolled("enr_2"); !errors.Is(err, ErrAccountLinkUserChanged) {
		t.Errorf("an enrolment that waits for the owner: %v", err)
	}
	f.exec(`UPDATE user_sessions SET is_revoked = true WHERE id = $1`, f.session)
	if err := f.saveEnrolled("enr_2"); !errors.Is(err, ErrAccountLinkSession) {
		t.Errorf("after a reset: %v", err)
	}
}

func TestEnrolmentsOutliveTheServerLink(t *testing.T) {
	ctx := context.Background()
	f := newLinkFixture(t)
	f.enrol("enr_1")
	if err := f.links.QueueEnrolmentCancel(ctx, "pml_one", f.user.ID, "enr_0"); err != nil {
		t.Fatal(err)
	}
	if err := f.links.QueueRevocation(ctx, "pml_one", f.user.ID, "old"); err != nil {
		t.Fatal(err)
	}
	f.register("pml_two")
	if f.enrolment() != "enr_1 enrolling" || f.withdrawn() != "enr_0" || f.count(`SELECT COUNT(*) FROM account_link_outbox`) != 1 {
		t.Errorf("%q, withdrawn %q", f.enrolment(), f.withdrawn())
	}
	srv, err := f.links.Server(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.links.SaveRegistration(ctx, srv.Revision, AccountLinkRegistration{ClientID: "pml_3", ClientSecretEnc: "enc", PortalOrigin: "https://other.example.test", ClusterID: "111"}, AuditEntry{Event: "x"}); err != nil {
		t.Fatal(err)
	}
	if f.enrolment() != "" || f.withdrawn() != "" {
		t.Errorf("another portal: %q, withdrawn %q", f.enrolment(), f.withdrawn())
	}
}

func TestACopiedDatabaseForgetsEnrolmentsUnsent(t *testing.T) {
	f := newLinkFixture(t)
	f.enrol("enr_1")
	f.await("enr_1")
	f.enrol("enr_2")
	if copied, err := f.links.CheckCluster(context.Background(), "222", AuditEntry{Event: "x"}); err != nil || !copied {
		t.Fatalf("%v %v", copied, err)
	}
	if f.enrolment() != "" || f.withdrawn() != "" {
		t.Errorf("%q, withdrawn %q", f.enrolment(), f.withdrawn())
	}
}

func TestPurgeEndsEnrolmentsThatAreOver(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		prepare         func(*linkFixture)
		kept, withdrawn string
	}{
		"code just expired": {func(f *linkFixture) {
			f.enrol("enr_1")
			f.exec(`UPDATE account_link_enrolments SET expires_at = expires_at - interval '1 hour'`)
		}, "enr_1 enrolling", ""},
		"code never typed": {func(f *linkFixture) {
			f.enrol("enr_1")
			f.exec(`UPDATE account_link_enrolments SET expires_at = expires_at - interval '2 days'`)
		}, "", ""},
		"waiting": {func(f *linkFixture) { f.enrol("enr_1"); f.await("enr_1") }, "enr_1 awaiting_owner", ""},
		"owner never answered": {func(f *linkFixture) {
			f.enrol("enr_1")
			f.await("enr_1")
			f.exec(`UPDATE account_link_enrolments SET expires_at = expires_at - interval '15 days'`)
		}, "", "enr_1"},
		"new code never typed while waiting": {func(f *linkFixture) {
			f.enrol("enr_1")
			f.await("enr_1")
			f.enrol("enr_2")
			f.enrol("enr_3")
			f.exec(`UPDATE account_link_enrolments SET expires_at = expires_at - interval '2 days'`)
		}, "enr_1 awaiting_owner", ""},
		"support taken away": {func(f *linkFixture) {
			f.enrol("enr_1")
			f.await("enr_1")
			f.enrol("enr_2")
			f.exec(`UPDATE role_permissions SET can_use_support = false`)
		}, "", "enr_1 enr_2"},
		"a wait nobody heard about, two weeks later": {func(f *linkFixture) {
			f.enrol("enr_1")
			f.enrol("enr_2")
			f.exec(`UPDATE account_link_enrolment_waits SET open_until = open_until - interval '15 days'`)
		}, "enr_2 enrolling", ""},
	} {
		f := newLinkFixture(t)
		tc.prepare(f)
		if err := f.links.Purge(ctx, time.Now().Add(-time.Hour)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if f.enrolment() != tc.kept || f.withdrawn() != tc.withdrawn {
			t.Errorf("%s: %q, withdrawn %q", name, f.enrolment(), f.withdrawn())
		}
	}
}

func TestKeepEnrolmentWithdrawsNothingUntilTheAccountChanges(t *testing.T) {
	ctx := context.Background()
	for _, unresolved := range []bool{false, true} {
		f := newLinkFixture(t)
		f.enrol("enr_1")
		f.await("enr_1")
		for _, id := range []string{"enr_2", "enr_3"} {
			f.enrol(id)
			if ok, err := f.links.SetEnrolmentUnresolved(ctx, f.user.ID, id, unresolved); err != nil || !ok {
				t.Fatalf("%v %v", ok, err)
			}
			if err := f.links.KeepEnrolment(ctx, f.user.ID, id); err != nil {
				t.Fatal(err)
			}
		}
		want := "enr_1 awaiting_owner"
		if unresolved {
			want = ""
		}
		if f.enrolment() != want || f.withdrawn() != "" {
			t.Errorf("unresolved %v: %q, withdrawn %q", unresolved, f.enrolment(), f.withdrawn())
		}
		if err := f.links.Purge(ctx, time.Now().Add(-time.Hour)); err != nil || f.withdrawn() != "" {
			t.Errorf("the sweep withdrew %q, %v", f.withdrawn(), err)
		}
		f.exec(`DELETE FROM users WHERE id = $1`, f.user.ID)
		if got := f.withdrawn(); got != "enr_1 enr_2 enr_3" {
			t.Errorf("deleted: withdrawn %q", got)
		}
	}
}

func TestADecisionEndsEveryEarlierWait(t *testing.T) {
	ctx := context.Background()
	f := newLinkFixture(t)
	f.enrol("enr_1")
	f.await("enr_1")
	f.enrol("enr_2")
	f.await("enr_2")
	if n := f.count(`SELECT COUNT(*) FROM account_link_enrolment_waits`); n != 0 || f.enrolment() != "enr_2 awaiting_owner" || f.withdrawn() != "enr_1" {
		t.Errorf("%d waits, %q, withdrawn %q", n, f.enrolment(), f.withdrawn())
	}
	f.enrol("enr_3")
	if err := f.links.WithdrawEnrolments(ctx, f.user.ID); err != nil || f.enrolment() != "" || f.withdrawn() != "enr_1 enr_2 enr_3" {
		t.Errorf("%v, %q, withdrawn %q", err, f.enrolment(), f.withdrawn())
	}
	if ok, err := f.links.SetEnrolmentUnresolved(ctx, f.user.ID, "enr_3", true); err != nil || ok {
		t.Errorf("a withdrawn enrolment takes a code: %v %v", ok, err)
	}
}

func TestASuspectedWaitIsKeptForTwoWeeksFromNow(t *testing.T) {
	ctx := context.Background()
	keep := map[string]func(*linkFixture) error{
		"used":      func(f *linkFixture) error { return f.links.KeepEnrolment(ctx, f.user.ID, "enr_2") },
		"new start": func(f *linkFixture) error { f.enrol("enr_3"); return nil },
		"sweep":     func(f *linkFixture) error { return f.links.Purge(ctx, time.Now().Add(-time.Hour)) },
	}
	for name, end := range keep {
		f := newLinkFixture(t)
		f.enrol("enr_1")
		f.await("enr_1")
		f.exec(`UPDATE account_link_enrolments SET expires_at = expires_at - interval '4 days'`)
		f.enrol("enr_2")
		f.exec(`UPDATE account_link_enrolments SET expires_at = expires_at - interval '2 days'`)
		if err := end(f); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for id, days := range map[string]int{"enr_1": 10, "enr_2": 14} {
			if n := f.count(`SELECT COUNT(*) FROM account_link_enrolment_waits WHERE enrolment_id = $1
				AND abs(extract(epoch FROM open_until - (NOW() AT TIME ZONE 'UTC')) - $2::int * 86400) < 300`, id, days); n != 1 {
				t.Errorf("%s: %s is not kept for %d days", name, id, days)
			}
		}
	}
}
