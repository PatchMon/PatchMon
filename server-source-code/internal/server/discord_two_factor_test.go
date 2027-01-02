package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const pendingTfaCookie = "patchmon_pending_tfa"

func (b *browser) verifyDiscord(code string, remember bool) *httptest.ResponseRecorder {
	b.r.t.Helper()
	return b.do(http.MethodPost, "/api/v1/auth/verify-tfa", map[string]any{"token": code, "remember_me": remember})
}

func (r *signInRig) wantCodeStep(id string, rec *httptest.ResponseRecorder) string {
	r.t.Helper()
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusFound || loc != "/login?tfa=discord" {
		r.t.Fatalf("%d %q, want the code step", rec.Code, loc)
	}
	ticket := ""
	for _, c := range rec.Result().Cookies() {
		switch c.Name {
		case "token", "refresh_token":
			r.t.Errorf("a %s cookie came before the code", c.Name)
		case pendingTfaCookie:
			ticket = c.Value
			if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/api/v1/auth/verify-tfa" || c.MaxAge != 300 {
				r.t.Errorf("cookie %+v", c)
			}
		}
	}
	if ticket == "" || strings.Contains(rec.Header().Get("Location")+rec.Body.String(), ticket) {
		r.t.Errorf("ticket %q, body %q", ticket, rec.Body)
	}
	if r.live(id) != "0" || r.value(`SELECT last_login::text FROM users WHERE id = $1`, id) != "" {
		r.t.Error("a session or a login was recorded before the code")
	}
	return ticket
}

func TestDiscordSignInAsksForTheTwoFactorCode(t *testing.T) {
	for name, o := range map[string]signInRigOptions{"contexts": {contexts: true, link: "off"}, "self-hosted": {link: "off"}} {
		t.Run(name, func(t *testing.T) {
			r := newSignInRig(t, o)
			id := r.account(account{name: "disc", twoFactor: true, discord: "77"})
			b := r.browser("d1")
			signIn := func() *httptest.ResponseRecorder { return b.discord("77", "disc@example.test") }

			r.wantCodeStep(id, signIn())
			if rec := b.do(http.MethodGet, "/api/v1/auth/profile", nil); rec.Code != http.StatusUnauthorized {
				t.Errorf("profile before the code: %d", rec.Code)
			}
			r.wantOut("wrong code", id, 401, b.verifyDiscord("000000", false))
			if b.cookies[pendingTfaCookie] != nil {
				t.Error("the cookie outlives its ticket")
			}
			r.wantOut("right code on a used ticket", id, 401, b.verifyDiscord(r.code(), false))

			spent := r.wantCodeStep(id, signIn())
			rec := b.verifyDiscord(r.code(), true)
			r.wantIn("app code, remembered", id, "1", rec)
			if b.cookies[pendingTfaCookie] != nil {
				t.Error("the cookie outlives the sign-in")
			}
			if days := r.sessions(id); !strings.Contains(days, "days=30") {
				t.Errorf("remembered session: %s", days)
			}
			other := r.browser("d2")
			other.cookies[pendingTfaCookie] = &http.Cookie{Name: pendingTfaCookie, Value: spent}
			r.wantOut("replayed ticket", id, 401, other.verifyDiscord(pathsBackup, false))

			rec = signIn()
			r.wantIn("trusted device", id, "1", rec)
			if loc := rec.Header().Get("Location"); loc != "/?discord=success" {
				t.Errorf("trusted device goes to %q", loc)
			}

			b = r.browser("d3")
			b.discord("77", "disc@example.test")
			r.wantIn("backup code", id, "2", b.verifyDiscord(pathsBackup, false))
			b = r.browser("d4")
			b.discord("77", "disc@example.test")
			r.wantOut("backup code a second time", id, 401, b.verifyDiscord(pathsBackup, false))
		})
	}
}

func TestDiscordTwoFactorTicket(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	id := r.account(account{name: "disc", twoFactor: true, discord: "77"})
	fresh := func() *browser {
		r.mr.FlushAll()
		r.exec(`UPDATE user_sessions SET is_revoked = true`)
		r.exec(`UPDATE users SET last_login = NULL`)
		return r.browser("d1")
	}
	out := func(what string, rec *httptest.ResponseRecorder) {
		t.Helper()
		if isSignedIn(rec) || rec.Code != http.StatusUnauthorized || r.live(id) != "0" {
			t.Errorf("%s: %d %s, %s live sessions", what, rec.Code, rec.Body, r.live(id))
		}
	}

	b := fresh()
	r.wantCodeStep(id, b.discord("77", "disc@example.test"))
	r.mr.FastForward(5*time.Minute + time.Second)
	out("expired", b.verifyDiscord(r.code(), false))

	out("no ticket", fresh().verifyDiscord(r.code(), false))

	b = fresh()
	ticket := r.wantCodeStep(id, b.discord("77", "disc@example.test"))
	out("sent in the body", r.browser("d2").do(http.MethodPost, "/api/v1/auth/verify-tfa", map[string]any{"token": r.code(), "tfa_ticket": ticket}))

	b = fresh()
	b.cookies[pendingTfaCookie] = &http.Cookie{Name: pendingTfaCookie, Value: jsonField(t, b.login("disc", pathsPassword), "tfaTicket")}
	out("a password ticket in the cookie", b.verifyDiscord(r.code(), false))

	b = fresh()
	first := r.wantCodeStep(id, b.discord("77", "disc@example.test"))
	if second := r.wantCodeStep(id, b.discord("77", "disc@example.test")); second == first {
		t.Error("two tabs share a ticket")
	}
	if rec := b.verifyDiscord(r.code(), false); !isSignedIn(rec) {
		t.Errorf("the newest of two tabs: %d %s", rec.Code, rec.Body)
	}
	r.exec(`UPDATE user_sessions SET is_revoked = true`)
	out("the other tab", b.verifyDiscord(pathsBackup, false))

	b = fresh()
	b.discord("77", "disc@example.test")
	if rec := b.verify(b.login("disc", pathsPassword), r.code(), false); !isSignedIn(rec) {
		t.Errorf("a password sign-in after an unfinished Discord one: %d %s", rec.Code, rec.Body)
	}

	b = fresh()
	for range 5 {
		b.discord("77", "disc@example.test")
		b.verifyDiscord("000000", false)
	}
	b.discord("77", "disc@example.test")
	if rec := b.verifyDiscord(r.code(), false); isSignedIn(rec) || rec.Code != http.StatusTooManyRequests {
		t.Errorf("after too many wrong codes: %d %s", rec.Code, rec.Body)
	}
}

func TestDiscordTwoFactorTicketFromAnotherOrigin(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	id := r.account(account{name: "disc", twoFactor: true, discord: "77"})
	b := r.browser("d1")
	r.wantCodeStep(id, b.discord("77", "disc@example.test"))
	for _, header := range []string{"Origin", "Referer"} {
		b.headers = map[string]string{header: "https://other.example.test"}
		rec := b.verifyDiscord(r.code(), false)
		if rec.Code != http.StatusForbidden || jsonField(t, rec, "code") != "origin_mismatch" || len(rec.Result().Cookies()) != 0 || r.live(id) != "0" {
			t.Errorf("%s: %d %s %v", header, rec.Code, rec.Body, rec.Result().Cookies())
		}
	}
	b.headers = map[string]string{"Origin": "https://" + pathsHost}
	r.wantIn("the same ticket from the right origin", id, "1", b.verifyDiscord(r.code(), false))

	r.mr.FlushAll()
	b = r.browser("d2")
	b.headers = map[string]string{"Origin": "https://other.example.test"}
	if rec := b.verify(b.login("disc", pathsPassword), r.code(), false); !isSignedIn(rec) {
		t.Errorf("password sign-in has no origin check: %d %s", rec.Code, rec.Body)
	}
}

func TestDiscordTwoFactorTicketCookieOnHTTPS(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	id := r.account(account{name: "disc", twoFactor: true, discord: "77"})
	b := r.browser("d1")
	b.headers = map[string]string{"X-Forwarded-Proto": "https"}
	const name = "__Host-" + pendingTfaCookie
	rec := b.discord("77", "disc@example.test")
	var real *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == pendingTfaCookie {
			t.Error("the unprefixed cookie is set on https")
		}
		if c.Name == name {
			real = c
		}
	}
	if real == nil || !real.Secure || !real.HttpOnly || real.Path != "/" || real.Domain != "" || real.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie %+v", real)
	}
	verify := func(cookies ...*http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/verify-tfa", strings.NewReader(`{"token":"`+r.code()+`"}`))
		req.Header.Set("X-Forwarded-Host", pathsHost)
		req.Header.Set("X-Forwarded-Proto", "https")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, req)
		return rec
	}
	planted := &http.Cookie{Name: pendingTfaCookie, Value: strings.Repeat("a", 64)}
	r.wantOut("a planted cookie alone", id, 401, verify(planted))
	rec = verify(planted, &http.Cookie{Name: name, Value: real.Value})
	r.wantIn("a planted cookie ahead of the real one", id, "1", rec)
	cleared := false
	for _, c := range rec.Result().Cookies() {
		cleared = cleared || (c.Name == name && c.MaxAge < 0 && c.Path == "/" && c.Secure)
	}
	if !cleared {
		t.Errorf("the cookie is not cleared: %v", rec.Result().Cookies())
	}
}

func TestDiscordTwoFactorKeepsTheReturnAddress(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	r.account(account{name: "disc", twoFactor: true, discord: "77"})
	for to, want := range map[string]string{
		"/oauth/authorize?client_id=x&state=a%26b": "/oauth/authorize?client_id=x&state=a%26b",
		"https://evil.example/oauth/authorize?":    "",
		"//evil.example":                           "",
	} {
		b := r.browser("d1")
		r.discord.as("77", "disc@example.test")
		rec := b.do(http.MethodGet, "/api/v1/auth/discord/callback?code=c&state="+url.QueryEscape(b.provider("/api/v1/auth/discord/login?return_to="+url.QueryEscape(to))), nil)
		loc, err := url.Parse(rec.Header().Get("Location"))
		if err != nil || loc.Host != "" || loc.Path != "/login" || loc.Query().Get("tfa") != "discord" || loc.Query().Get("return_to") != want {
			t.Errorf("%s: %q %v", to, rec.Header().Get("Location"), err)
		}
	}
}

func TestDiscordSignInKeepsThePendingTwoFactorSetUp(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	id := r.account(account{name: "disc", discord: "77", set: "tfa_enrolment_required = true"})
	b := r.browser("d1")
	r.wantIn("Discord with 2FA set-up pending", id, "1", b.discord("77", "disc@example.test"))
	if rec := b.do(http.MethodGet, "/api/v1/hosts", nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "TFA_ENROLMENT_REQUIRED") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}
