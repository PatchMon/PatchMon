package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func (b *browser) setupAdmin(name string) *httptest.ResponseRecorder {
	b.r.t.Helper()
	return b.do(http.MethodPost, "/api/v1/auth/setup-admin", map[string]any{"firstName": "Ana", "lastName": "Ruiz", "username": name, "email": name + "@example.test", "password": pathsPassword})
}

func (r *signInRig) from(host string) *browser {
	b := r.browser("d1")
	b.host = ""
	if host != "(none)" {
		b.headers = map[string]string{"X-Forwarded-Host": host}
	}
	return b
}

func (r *signInRig) wantUsers(what, want string) {
	r.t.Helper()
	if got := r.value(`SELECT COALESCE((SELECT string_agg(role, ',' ORDER BY role) FROM users), '')||'/'||(SELECT COUNT(*) FROM install_state)`); got != want {
		r.t.Errorf("%s: users and latch %q, want %q", what, got, want)
	}
}

func TestOnlyThePortalOwnerSetsUpAContext(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, portal: true, link: "off"})
	for host, code := range map[string]int{"(none)": 403, "": 403, " ": 403, "unknown.example.test": 503, pathsHost: 403, pathsAlias: 403} {
		rec := r.from(host).setupAdmin("intruder")
		if rec.Code != code || isSignedIn(rec) {
			t.Errorf("set-up from host %q: %d %s", host, rec.Code, rec.Body)
		}
		r.wantUsers("set-up from host "+host, "/0")
	}
	for _, host := range []string{"(none)", "", pathsHost} {
		rec := r.from(host).sso("first-sub", "first@example.test")
		if isSignedIn(rec) || !strings.HasPrefix(rec.Header().Get("Location"), "/login?error=") {
			t.Errorf("first SSO sign-in from host %q: %d %s", host, rec.Code, rec.Header().Get("Location"))
		}
		if said, _ := url.QueryUnescape(rec.Header().Get("Location")); host == pathsHost && !strings.Contains(said, "set up through the client portal") {
			t.Errorf("first SSO sign-in does not say what to do: %s", said)
		}
		r.wantUsers("first SSO sign-in from host "+host, "/0")
	}
	if rec := r.browser("d1").portal("contact:2", "colleague@example.test", false); isSignedIn(rec) {
		t.Errorf("a colleague before the owner: %d %s", rec.Code, rec.Body)
	}
	r.wantUsers("a colleague before the owner", "/0")
	if rec := r.browser("d1").portal("contact:1", "owner@example.test", true); !isSignedIn(rec) {
		t.Errorf("the owner: %d %s", rec.Code, rec.Body)
	}
	r.wantUsers("the owner", "superadmin/1")
	if rec := r.browser("d2").sso("first-sub", "first@example.test"); !isSignedIn(rec) {
		t.Errorf("SSO sign-in after set-up: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	r.wantUsers("SSO sign-in after set-up", "superadmin,user/1")
}

func TestARegistryWithoutTheHandoffStillNeedsAContext(t *testing.T) {
	for door, create := range map[string]func(b *browser) *httptest.ResponseRecorder{
		"set-up": func(b *browser) *httptest.ResponseRecorder { return b.setupAdmin("first") },
		"SSO":    func(b *browser) *httptest.ResponseRecorder { return b.sso("first-sub", "first@example.test") },
	} {
		t.Run(door, func(t *testing.T) {
			r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
			for _, host := range []string{"(none)", ""} {
				if rec := create(r.from(host)); isSignedIn(rec) {
					t.Errorf("host %q: %d %s", host, rec.Code, rec.Body)
				}
				r.wantUsers("host "+host, "/0")
			}
			if rec := create(r.browser("d1")); !isSignedIn(rec) {
				t.Errorf("registered context: %d %s", rec.Code, rec.Body)
			}
			r.wantUsers("registered context", "superadmin/1")
		})
	}
}

func TestSelfHostedFirstSetUpIsOpenToTheFirstVisitor(t *testing.T) {
	for _, portal := range []bool{false, true} {
		for _, host := range []string{"(none)", "", "example.com"} {
			for door, create := range map[string]func(b *browser) *httptest.ResponseRecorder{
				"set-up": func(b *browser) *httptest.ResponseRecorder { return b.setupAdmin("first") },
				"SSO":    func(b *browser) *httptest.ResponseRecorder { return b.sso("first-sub", "first@example.test") },
			} {
				t.Run(door+" from "+host, func(t *testing.T) {
					r := newSignInRig(t, signInRigOptions{portal: portal, link: "off"})
					if rec := create(r.from(host)); !isSignedIn(rec) {
						t.Errorf("portal variables %v: %d %s %s", portal, rec.Code, rec.Header().Get("Location"), rec.Body)
					}
					r.wantUsers("first visitor", "superadmin/1")
					if rec := r.from(host).setupAdmin("second"); rec.Code != http.StatusBadRequest {
						t.Errorf("second set-up: %d %s", rec.Code, rec.Body)
					}
				})
			}
		}
	}
}
