package accountlink

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const exampleUser = "3f2c1d0e-0000-4000-8000-000000000001"

func TestPortalEnrolmentExamples(t *testing.T) {
	setBy := store.EmailSetByAdmin
	who := JoinRequest{UserID: exampleUser, Email: "sam@example.com", FirstName: "Sam", LastName: "Lee", EmailSetBy: &setBy}
	const id = "enr_01kd1a2b3c4d5e6f7g8h9j0kmn"
	sentAs := func(a startAnswer, err error) {
		t.Helper()
		if err != nil || a.EnrolmentID != id || a.ExpiresIn != 900 || a.SentTo != "s***@example.com" {
			t.Errorf("%+v, %v", a, err)
		}
	}
	for name, tc := range map[string]struct {
		path, request, response string
		status                  int
		call                    func(*client)
	}{
		"start": {"/enrolments", "enrolments.request", "enrolments.response", 202, func(c *client) {
			sentAs(c.startEnrolment(t.Context(), credential{}, who))
		}},
		"resend": {"/enrolments/" + id + "/resend", "enrolment-resend.request", "enrolments.response", 202, func(c *client) {
			sentAs(c.resendCode(t.Context(), credential{}, id, exampleUser))
		}},
		"confirm": {"/enrolments/" + id + "/confirm", "enrolment-confirm.request", "enrolment-confirm.response", 200, func(c *client) {
			a, err := c.confirmEnrolment(t.Context(), credential{}, id, exampleUser, "123456")
			if err != nil || a.Status != "" || !a.complete() || a.Scope != "plan tickets" || a.Account.Contact.Email != "sam@example.com" {
				t.Errorf("%+v, %v", a, err)
			}
		}},
		"waiting": {"/enrolments/" + id + "/confirm", "enrolment-confirm.request", "enrolment-confirm-waiting.response", 202, func(c *client) {
			a, err := c.confirmEnrolment(t.Context(), credential{}, id, exampleUser, "123456")
			if err != nil || a.Status != store.AccountLinkAwaitingOwner || time.Duration(a.ExpiresIn)*time.Second != 14*24*time.Hour {
				t.Errorf("%+v, %v", a, err)
			}
		}},
	} {
		var want map[string]any
		if err := json.Unmarshal(example(t, tc.request), &want); err != nil {
			t.Fatal(err)
		}
		// The portal accepts the locale and does not use it, so PatchMon leaves it out.
		delete(want, "locale")
		tc.call(stubClient(t, func(w http.ResponseWriter, r *http.Request) {
			var got map[string]any
			raw, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(raw, &got); err != nil || r.Method != http.MethodPost || r.URL.Path != apiPath+tc.path || !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %s %s %s, want %v", name, r.Method, r.URL.Path, raw, want)
			}
			w.WriteHeader(tc.status)
			_, _ = w.Write(example(t, tc.response))
		}))
	}
}

func TestPortalEnrolmentRefusalExamples(t *testing.T) {
	const confirm = "/enrolments/confirm"
	for name, tc := range map[string]struct {
		status       int
		code, reason string
		kept         bool
	}{
		"error-403-access-denied":               {403, codeAccessDenied, "", false},
		"error-403-declined":                    {403, codeAccessDenied, "declined", false},
		"error-403-full-contact":                {403, codeAccessDenied, "full_contact", false},
		"error-403-joins-closed":                {403, codeAccessDenied, "joins_closed", true},
		"error-410-code-invalid-expired":        {410, codeCodeInvalid, "expired", true},
		"error-410-code-invalid-too-many-tries": {410, codeCodeInvalid, "too_many_tries", true},
		"error-410-code-invalid-wrong-code":     {410, codeCodeInvalid, "wrong_code", true},
		"error-410-code-invalid-used":           {410, codeCodeInvalid, "used", false},
		"error-404-not-found":                   {404, codeCodeInvalid, "used", false},
		"error-429-rate-limited":                {429, codeRateLimited, "", true},
		"error-503-cover-unknown":               {503, codeCoverUnknown, "", true},
		"error-503-temporarily-unavailable":     {503, codeTemporarilyUnavail, "", true},
		"error-403-support-not-included":        {403, "support_not_included", "", true},
	} {
		f := newTicketFixture(t)
		f.s.cfg.Joining = true
		who := JoinRequest{UserID: "sam", SessionID: "s", Email: "sam@example.com"}
		if _, err := f.s.StartEnrolment(f.a, who); err != nil {
			t.Fatal(err)
		}
		f.portal.RefuseWith(confirm, tc.status, string(example(t, name)), 1)
		_, err := f.s.ConfirmEnrolment(f.a, who, "123456")
		var ae *APIError
		if !errors.As(err, &ae) || ae.Code != tc.code || ae.Reason != tc.reason {
			t.Errorf("%s: %#v", name, err)
		}
		e, err := f.st.Enrolment(f.a, "sam")
		if err != nil || (e != nil) != tc.kept {
			t.Errorf("%s: kept %v, %v", name, e != nil, err)
		}
	}
}
