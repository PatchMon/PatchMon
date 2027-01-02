package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

func TestRateLimitPerUser(t *testing.T) {
	client, _ := newRateLimitRedis(t)
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	h := RateLimitPerUser(&hostctx.RedisResolver{Default: client}, "reset-tfa", 2, time.Minute)(ok)

	code := func(h http.Handler, userID, ip string) int {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.RemoteAddr = ip + ":1234"
		if userID != "" {
			req = req.WithContext(context.WithValue(req.Context(), UserIDKey, userID))
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	got := []int{code(h, "alice", "203.0.113.1"), code(h, "alice", "203.0.113.2"), code(h, "alice", "203.0.113.3"), code(h, "bob", "203.0.113.1")}
	want := []int{200, 200, 429, 200}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("codes = %v, want %v", got, want)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(context.WithValue(t.Context(), UserIDKey, "alice")))
	var body struct {
		Message, Error, Code string
		RetryAfter           int `json:"retry_after"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Code != "rate_limited" || body.Error == "" || body.Message == "" || strconv.Itoa(body.RetryAfter) != rec.Header().Get("Retry-After") {
		t.Errorf("429 body %s, %v", rec.Body, err)
	}
	if c := code(h, "", "203.0.113.1"); c != http.StatusUnauthorized {
		t.Fatalf("no user = %d, want 401", c)
	}
	if c := code(RateLimitPerUser(&hostctx.RedisResolver{}, "reset-tfa", 2, time.Minute)(ok), "alice", "203.0.113.1"); c != http.StatusServiceUnavailable {
		t.Fatalf("no Redis = %d, want fail-closed 503", c)
	}
	if c := code(RateLimitPerUser(nil, "reset-tfa", 2, time.Minute)(ok), "alice", "203.0.113.1"); c != http.StatusServiceUnavailable {
		t.Fatalf("nil resolver = %d, want 503", c)
	}
}

func TestRateLimitUnavailableWritesOnlyWhenBlocking(t *testing.T) {
	for _, tc := range []struct {
		typ   RateLimitType
		block bool
	}{{RateLimitAuth, true}, {RateLimitPassword, true}, {RateLimitGeneral, false}, {RateLimitAgent, false}} {
		rec := httptest.NewRecorder()
		got := rateLimitUnavailable(rec, httptest.NewRequest(http.MethodGet, "/", nil), tc.typ)
		if got != tc.block || (rec.Body.Len() > 0) != tc.block {
			t.Errorf("type %d: blocked=%v body=%q, want blocked=%v", tc.typ, got, rec.Body.String(), tc.block)
		}
	}
}

func TestRateLimitByKeyRedisErrorFallsThroughOnce(t *testing.T) {
	client, mr := newRateLimitRedis(t)
	mr.Close()
	calls := 0
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusOK)
	})
	h := RateLimitByKey(&hostctx.RedisResolver{Default: client}, "t", 1, time.Minute, func(*http.Request) string { return "k" })(next)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if calls != 1 || rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("calls=%d code=%d body=%q", calls, rec.Code, rec.Body.String())
	}
}
