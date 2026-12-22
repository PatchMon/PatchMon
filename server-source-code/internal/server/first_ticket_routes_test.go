package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var joiningRoutes = []string{"/api/v1/support/enrolment", "/api/v1/support/enrolment/resend", "/api/v1/support/enrolment/confirm"}

func TestJoiningRoutePermissions(t *testing.T) {
	t.Setenv("ACCOUNT_LINK_JOINING", "on")
	m, host := accountLinkRouter(t, "on")
	if _, err := m.d.Exec(context.Background(), `UPDATE role_permissions SET can_use_support = false WHERE role = 'user'`); err != nil {
		t.Fatal(err)
	}
	_, user := m.user("user")
	id, admin := m.user("superadmin")
	in := map[string]string{"X-Forwarded-Host": host}
	for _, path := range append(joiningRoutes, "/api/v1/auth/admin/users/"+id+"/confirm-email") {
		for what, tc := range map[string]struct {
			token   string
			headers map[string]string
			want    int
		}{
			"signed out":          {"", in, http.StatusUnauthorized},
			"no permission":       {user, in, http.StatusForbidden},
			"no registry entry":   {admin, nil, http.StatusNotFound},
			"from another origin": {admin, map[string]string{"X-Forwarded-Host": host, "Origin": "https://evil.example"}, http.StatusForbidden},
		} {
			if rec := m.do(http.MethodPost, path, tc.token, `{"code":"123456"}`, tc.headers); rec.Code != tc.want {
				t.Errorf("%s, %s: %d %s, want %d", path, what, rec.Code, rec.Body, tc.want)
			}
		}
	}
	for _, path := range joiningRoutes {
		for range 30 {
			if rec := m.do(http.MethodPost, path, admin, `{}`, in); rec.Code != http.StatusBadRequest {
				t.Fatalf("%s without the expected user: %d %s", path, rec.Code, rec.Body)
			}
		}
	}
	own := map[string]string{"X-Forwarded-Host": host, "X-Expected-User": id}
	for i := range 6 {
		rec := m.do(http.MethodPost, joiningRoutes[i%2], admin, `{}`, own)
		if limited := rec.Code == http.StatusTooManyRequests; limited != (i == 5) {
			t.Errorf("email %d: %d %s", i+1, rec.Code, rec.Body)
		}
	}
}

func TestJoiningRoutesWhileOff(t *testing.T) {
	for link, joining := range map[string]string{"on": "off", "off": "on"} {
		t.Setenv("ACCOUNT_LINK_JOINING", joining)
		m, host := accountLinkRouter(t, link)
		_, admin := m.user("superadmin")
		id, _ := m.user("user")
		if _, err := m.d.Exec(context.Background(), `UPDATE users SET email_set_by = NULL`); err != nil {
			t.Fatal(err)
		}
		in := map[string]string{"X-Forwarded-Host": host}
		for _, path := range append(joiningRoutes, "/api/v1/auth/admin/users/"+id+"/confirm-email") {
			if rec := m.do(http.MethodPost, path, admin, `{"code":"123456"}`, in); rec.Code != http.StatusNotFound {
				t.Errorf("link %s, joining %s, %s: %d %s", link, joining, path, rec.Code, rec.Body)
			}
		}
		for _, path := range []string{"/api/v1/auth/admin/users", "/api/v1/account-link/status"} {
			if rec := m.do(http.MethodGet, path, admin, "", in); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "email_confirmable") || strings.Contains(rec.Body.String(), "enrol") {
				t.Errorf("link %s, joining %s, %s: %d %s", link, joining, path, rec.Code, rec.Body)
			}
		}
	}
}

func TestAnAdministratorConfirmsAnEmail(t *testing.T) {
	t.Setenv("ACCOUNT_LINK_JOINING", "on")
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "on", portal: true})
	const older = "email_set_by = NULL"
	keeper := r.account(account{name: "keeper", role: "superadmin", set: older})
	r.account(account{name: "admin", role: "admin"})
	peer := r.account(account{name: "peer", role: "admin", set: older})
	b := r.browser("d1")
	if rec := b.login("admin", pathsPassword); !isSignedIn(rec) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	confirm := func(id, email string) *httptest.ResponseRecorder {
		return b.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/confirm-email", map[string]any{"email": email})
	}
	setBy := func(id string) string { return r.value(`SELECT email_set_by FROM users WHERE id = $1`, id) }

	techie := r.account(account{name: "techie", set: older})
	if n := strings.Count(b.do(http.MethodGet, "/api/v1/auth/admin/users", nil).Body.String(), `"email_confirmable":true`); n != 1 {
		t.Errorf("%d users to confirm, want 1", n)
	}
	for name, tc := range map[string]struct {
		id, email string
		want      int
	}{
		"a superadmin":    {keeper, "keeper@example.test", http.StatusForbidden},
		"an equal":        {peer, "peer@example.test", http.StatusForbidden},
		"another address": {techie, "other@example.test", http.StatusConflict},
	} {
		if rec := confirm(tc.id, tc.email); rec.Code != tc.want || setBy(tc.id) != "" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if rec := confirm(techie, "techie@example.test"); rec.Code != http.StatusOK || setBy(techie) != "admin" {
		t.Errorf("%d %s, set by %q", rec.Code, rec.Body, setBy(techie))
	}
	if rec := confirm(techie, "techie@example.test"); rec.Code != http.StatusConflict {
		t.Errorf("twice: %d %s", rec.Code, rec.Body)
	}
	if n := r.value(`SELECT COUNT(*)::text FROM account_link_users`) + r.value(`SELECT COUNT(*)::text FROM audit_logs WHERE event = 'user_email_confirmed' AND success`); n != "01" {
		t.Errorf("links and audit rows: %s", n)
	}

	for what, sql := range map[string]string{
		"demoted":    `UPDATE users SET role = 'user' WHERE id = $1`,
		"signed out": `UPDATE user_sessions SET is_revoked = true WHERE user_id = $1`,
	} {
		name := strings.ReplaceAll(what, " ", "")
		id, caller := r.account(account{name: "target" + name, set: older}), r.account(account{name: "caller" + name, role: "admin"})
		b = r.browser("d-" + name)
		if rec := b.login("caller"+name, pathsPassword); !isSignedIn(rec) {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		rec := r.during(caller, sql, nil, func() *httptest.ResponseRecorder { return confirm(id, "target"+name+"@example.test") })
		if rec.Code != http.StatusConflict || setBy(id) != "" {
			t.Errorf("%s meanwhile: %d %s, set by %q", what, rec.Code, rec.Body, setBy(id))
		}
	}
}
