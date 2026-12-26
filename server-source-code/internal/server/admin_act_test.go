package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// An administrator's action on a user counts only if they may still do it at the moment it is written.
func TestAdminActionsNeedAnAdministratorWhoStillIsOne(t *testing.T) {
	t.Setenv("PASSWORD_RATE_LIMIT_MAX", "1000")
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off", portal: true})
	r.account(account{name: "keeper", role: "superadmin"})
	n := 0
	for action, tc := range map[string]struct {
		target     account
		do         func(b *browser, target, tag string) *httptest.ResponseRecorder
		status     int
		superadmin bool
	}{
		"password reset": {account{}, func(b *browser, id, _ string) *httptest.ResponseRecorder {
			return b.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/reset-password", map[string]any{"newPassword": pathsNew})
		}, http.StatusOK, false},
		"2FA reset": {account{twoFactor: true}, func(b *browser, id, _ string) *httptest.ResponseRecorder {
			return b.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/reset-tfa", map[string]any{"password": pathsPassword, "newPassword": pathsNew})
		}, http.StatusOK, false},
		"SSO unlink": {account{sso: "sub-"}, func(b *browser, id, _ string) *httptest.ResponseRecorder {
			return b.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/unlink-oidc", nil)
		}, http.StatusOK, false},
		"Discord unlink": {account{discord: "7"}, func(b *browser, id, _ string) *httptest.ResponseRecorder {
			return b.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/unlink-discord", nil)
		}, http.StatusOK, false},
		"portal unlink": {account{portal: "contact:"}, func(b *browser, id, _ string) *httptest.ResponseRecorder {
			return b.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/unlink-portal", nil)
		}, http.StatusOK, true},
		"portal reopened": {account{set: "portal_relink_allowed_until = NOW() - interval '1 day', portal_relink_email = email"}, func(b *browser, id, _ string) *httptest.ResponseRecorder {
			return b.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/unlink-portal", nil)
		}, http.StatusOK, true},
		"new user": {account{}, func(b *browser, _, tag string) *httptest.ResponseRecorder {
			return b.do(http.MethodPost, "/api/v1/auth/admin/users", map[string]any{"username": "made" + tag, "email": "made" + tag + "@example.test", "password": pathsPassword, "role": "user"})
		}, http.StatusCreated, false},
		"edit": {account{}, func(b *browser, id, _ string) *httptest.ResponseRecorder {
			return b.do(http.MethodPut, "/api/v1/auth/admin/users/"+id, map[string]any{"is_active": false})
		}, http.StatusOK, false},
		"deletion": {account{}, func(b *browser, id, _ string) *httptest.ResponseRecorder {
			return b.do(http.MethodDelete, "/api/v1/auth/admin/users/"+id, nil)
		}, http.StatusOK, false},
	} {
		for when, ch := range map[string]struct {
			role, sql string
			onTarget  bool
			allowed   bool
		}{
			"superadmin demoted":     {"superadmin", `UPDATE users SET role = 'user' WHERE id = $1`, false, false},
			"superadmin deactivated": {"superadmin", `UPDATE users SET is_active = false WHERE id = $1`, false, false},
			"superadmin signed out":  {"superadmin", `UPDATE user_sessions SET is_revoked = true WHERE user_id = $1`, false, false},
			"admin's role loses it":  {"admin", `UPDATE role_permissions SET can_manage_users = ($1::text IS NULL) WHERE role = 'admin'`, false, false},
			"target promoted":        {"admin", `UPDATE users SET role = 'superadmin' WHERE id = $1`, true, false},
			"administrator renamed":  {"superadmin", `UPDATE users SET first_name = 'New' WHERE id = $1`, false, true},
		} {
			if (tc.superadmin && ch.role != "superadmin") || (ch.onTarget && action == "new user") {
				continue
			}
			n++
			tag := string(rune('a'+n/26)) + string(rune('a'+n%26))
			t.Run(action+", "+when, func(t *testing.T) {
				a := tc.target
				a.name = "target" + tag
				if a.sso != "" {
					a.sso += tag
				}
				if a.discord != "" {
					a.discord += tag
				}
				if a.portal != "" {
					a.portal += tag
				}
				id, caller := r.account(a), r.account(account{name: "caller" + tag, role: ch.role})
				b := r.browser("d" + tag)
				if rec := b.login("caller"+tag, pathsPassword); !isSignedIn(rec) {
					t.Fatalf("%d %s", rec.Code, rec.Body)
				}
				held, look := caller, `SELECT concat_ws(' ', password_hash, tfa_enabled, tfa_enrolment_required, password_change_required, oidc_sub, discord_id, portal_subject, portal_relink_allowed_until, is_active,
					(SELECT COUNT(*) FROM users WHERE username = 'made`+tag+`')) FROM users WHERE id = $1`
				if ch.onTarget {
					held = id
				}
				before := r.value(look, id)
				rec := r.during(held, ch.sql, nil, func() *httptest.ResponseRecorder { return tc.do(b, id, tag) })
				r.exec(`UPDATE role_permissions SET can_manage_users = true WHERE role = 'admin'`)
				if ch.allowed {
					if rec.Code != tc.status {
						t.Errorf("%d %s, want %d", rec.Code, rec.Body, tc.status)
					}
					return
				}
				if rec.Code != http.StatusConflict {
					t.Errorf("%d %s, want 409", rec.Code, rec.Body)
				}
				if r.value(`SELECT COUNT(*)::text FROM users WHERE id = $1`, id) != "1" || r.value(look, id) != before {
					t.Error("the action was carried out")
				}
			})
		}
	}
}

// Whichever of the two gets the user row first, the other administrator's password stands.
func TestAnAdministratorsOwnChangeDoesNotUndoAnotherAdministratorsReset(t *testing.T) {
	t.Setenv("PASSWORD_RATE_LIMIT_MAX", "1000")
	const given = "Set-By-An-Admin-9!"
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	_, keeper := r.signedIn(account{name: "keeper", role: "superadmin"})
	for _, role := range []string{"superadmin", "admin"} {
		for order, second := range map[string]int{"reset first": http.StatusUnauthorized, "own change first": http.StatusOK} {
			t.Run(role+", "+order, func(t *testing.T) {
				a := account{name: role + "-" + strings.Fields(order)[0], role: role}
				id, b := r.account(a), r.browser("d-"+a.name)
				if rec := b.login(a.name, pathsPassword); !isSignedIn(rec) {
					t.Fatalf("%d %s", rec.Code, rec.Body)
				}
				own := func(current string) func() *httptest.ResponseRecorder {
					return func() *httptest.ResponseRecorder {
						return b.do(http.MethodPut, "/api/v1/auth/change-password", map[string]any{"currentPassword": current, "newPassword": pathsNew})
					}
				}
				requests := []func() *httptest.ResponseRecorder{func() *httptest.ResponseRecorder {
					return keeper.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/reset-password", map[string]any{"newPassword": given})
				}, own(pathsPassword)}
				if order == "own change first" {
					slices.Reverse(requests)
				}
				one, two := r.inOrder(id, requests[0], requests[1])
				if one.Code != http.StatusOK || two.Code != second || r.live(id) != "0" {
					t.Errorf("%d %s, then %d %s, %s live sessions", one.Code, one.Body, two.Code, two.Body, r.live(id))
				}
				if rec := own(given)(); rec.Code != http.StatusUnauthorized {
					t.Errorf("again with the ended session: %d %s", rec.Code, rec.Body)
				}
				if rec := b.login(a.name, given); !isSignedIn(rec) {
					t.Fatalf("the new password: %d %s", rec.Code, rec.Body)
				}
				if rec := own(given)(); rec.Code != http.StatusOK {
					t.Errorf("signed in again: %d %s", rec.Code, rec.Body)
				}
			})
		}
	}
}

func TestCreatingAUserInARoleDeletedMeanwhileNamesTheRole(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	const gone = `DELETE FROM role_permissions WHERE role = $1`
	for name, tc := range map[string]struct{ caller, sql, want string }{
		"superadmin": {"superadmin", gone, "no longer exists"},
		"admin":      {"admin", gone, "no longer exists"},
		"signed out": {"superadmin", gone + `;UPDATE user_sessions SET is_revoked = true WHERE $1::text <> ''`, "sign in again"},
	} {
		t.Run(name, func(t *testing.T) {
			tag := strings.ReplaceAll(name, " ", "")
			role, made := "team_"+tag, "made"+tag
			r.exec(`INSERT INTO role_permissions (id, role, created_at, updated_at) VALUES ($1, $1, NOW(), NOW())`, role)
			r.account(account{name: "by" + tag, role: tc.caller})
			b := r.browser("d-" + tag)
			if rec := b.login("by"+tag, pathsPassword); !isSignedIn(rec) {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			rec := r.holding(`SELECT pg_advisory_xact_lock(7262616101) WHERE $1::text <> ''`, role, tc.sql, nil, func() *httptest.ResponseRecorder {
				return b.do(http.MethodPost, "/api/v1/auth/admin/users", map[string]any{"username": made, "email": made + "@example.test", "password": pathsPassword, "role": role})
			})
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), tc.want) || r.value(`SELECT COUNT(*)::text FROM users WHERE username = $1`, made) != "0" {
				t.Errorf("%d %s, want 409 with %q", rec.Code, rec.Body, tc.want)
			}
		})
	}
}

func TestRoleChangesNeedACallerWhoIsStillSignedIn(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	r.account(account{name: "keeper", role: "superadmin"})
	const row = `SELECT COALESCE((SELECT 'hosts '||can_view_hosts::text FROM role_permissions WHERE role = $1), 'none')`
	n := 0
	for action, tc := range map[string]struct {
		method, body, before, after string
	}{
		"created": {http.MethodPut, `{"can_view_hosts":true}`, "none", "hosts true"},
		"edited":  {http.MethodPut, `{"can_view_hosts":true}`, "hosts false", "hosts true"},
		"deleted": {http.MethodDelete, ``, "hosts false", "none"},
	} {
		for when, ch := range map[string]struct {
			sql     string
			allowed bool
		}{
			"signed out": {`UPDATE user_sessions SET is_revoked = true WHERE user_id = $1`, false},
			"demoted":    {`UPDATE users SET role = 'user' WHERE id = $1`, false},
			"renamed":    {`UPDATE users SET first_name = 'New' WHERE id = $1`, true},
		} {
			n++
			tag := string(rune('a' + n))
			t.Run(action+", caller "+when, func(t *testing.T) {
				role := "team_" + tag
				if tc.before != "none" {
					r.exec(`INSERT INTO role_permissions (id, role, can_view_hosts, created_at, updated_at) VALUES ($1, $1, false, NOW(), NOW())`, role)
				}
				caller, b := r.account(account{name: "caller" + tag, role: "superadmin"}), r.browser("d"+tag)
				if rec := b.login("caller"+tag, pathsPassword); !isSignedIn(rec) {
					t.Fatalf("%d %s", rec.Code, rec.Body)
				}
				var body any
				if tc.body != "" {
					body = json.RawMessage(tc.body)
				}
				rec := r.during(caller, ch.sql, nil, func() *httptest.ResponseRecorder {
					return b.do(tc.method, "/api/v1/permissions/roles/"+role, body)
				})
				status, want := http.StatusConflict, tc.before
				if ch.allowed {
					status, want = http.StatusOK, tc.after
				}
				if got := r.value(row, role); rec.Code != status || got != want {
					t.Errorf("%d %s, want %d; role is %q, want %q", rec.Code, rec.Body, status, got, want)
				}
			})
		}
	}
}

func TestAPasswordResetStopsWhenA2FAResetStartsMeanwhile(t *testing.T) {
	t.Setenv("PASSWORD_RATE_LIMIT_MAX", "1000")
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	r.account(account{name: "keeper", role: "superadmin"})
	id := r.account(account{name: "target", role: "admin"})
	r.account(account{name: "equal", role: "admin"})
	b := r.browser("d1")
	b.login("equal", pathsPassword)
	rec := r.during(id, `UPDATE users SET tfa_enrolment_required = true WHERE id = $1`, nil, func() *httptest.ResponseRecorder {
		return b.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/reset-password", map[string]any{"newPassword": pathsNew})
	})
	if rec.Code != http.StatusConflict || !isSignedIn(r.browser("d2").login("target", pathsPassword)) {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}
