package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestParallelLinkCodesStayWithinTheLimit(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	id := r.account(account{name: "owner", noPassword: true, twoFactor: true})
	b := r.browser("d1")
	r.wantOut("SSO needs the owner", id, 302, b.sso("sub-1", "owner@example.test"))
	post := func(code string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/oidc/link", strings.NewReader(`{"token":"`+code+`"}`))
		req.Header.Set("X-Forwarded-Host", pathsHost)
		for _, c := range b.cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, req)
		return rec
	}
	start := make(chan struct{})
	var invalid, refused atomic.Int32
	var wg sync.WaitGroup
	for range 60 {
		wg.Go(func() {
			<-start
			switch rec := post("000000"); {
			case rec.Code == http.StatusUnauthorized && strings.Contains(rec.Body.String(), "Invalid verification code"):
				invalid.Add(1)
			case rec.Code == http.StatusTooManyRequests && strings.Contains(rec.Body.String(), "Too many failed TFA attempts"):
				refused.Add(1)
			default:
				t.Errorf("%d %s", rec.Code, rec.Body)
			}
		})
	}
	close(start)
	wg.Wait()
	if invalid.Load() != 4 || refused.Load() != 56 {
		t.Errorf("%d answered as wrong and %d refused, want 4 and 56", invalid.Load(), refused.Load())
	}
	r.mr.FlushAll()
	b = r.browser("d2")
	b.sso("sub-1", "owner@example.test")
	if rec := post(r.code()); !isSignedIn(rec) {
		t.Errorf("a right code: %d %s", rec.Code, rec.Body)
	}
}
