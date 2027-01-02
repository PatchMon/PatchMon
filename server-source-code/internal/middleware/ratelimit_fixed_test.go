package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

func TestRateLimitFixed(t *testing.T) {
	client, _ := newRateLimitRedis(t)
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	code := func(h http.Handler, ip string) int {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.RemoteAddr = ip + ":1234"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	h := RateLimitFixed(&hostctx.RedisResolver{Default: client}, "oauth", 2, time.Minute)(ok)
	got := []int{code(h, "203.0.113.1"), code(h, "203.0.113.1"), code(h, "203.0.113.1"), code(h, "203.0.113.2")}
	want := []int{200, 200, 429, 200}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("codes = %v, want %v", got, want)
		}
	}
	if c := code(RateLimitFixed(&hostctx.RedisResolver{}, "oauth", 2, time.Minute)(ok), "203.0.113.1"); c != http.StatusServiceUnavailable {
		t.Fatalf("no Redis = %d, want fail-closed 503", c)
	}
	if c := code(RateLimitFixed(nil, "oauth", 2, time.Minute)(ok), "203.0.113.1"); c != http.StatusServiceUnavailable {
		t.Fatalf("nil resolver = %d, want 503", c)
	}
	if c := code(RateLimitFixed(nil, "oauth", 0, time.Minute)(ok), "203.0.113.1"); c != http.StatusOK {
		t.Fatalf("disabled limit = %d, want 200", c)
	}
}
