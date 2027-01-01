package server

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestHealthDoesNotWaitForAHungRedis(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = c.Close() })
		}
	}()
	hung := goredis.NewClient(&goredis.Options{Addr: ln.Addr().String(), DialTimeout: time.Minute, ReadTimeout: time.Minute, WriteTimeout: time.Minute})
	t.Cleanup(func() { _ = hung.Close() })
	rec := httptest.NewRecorder()
	start := time.Now()
	healthHandler(pgtest.Open(t), hung)(rec, httptest.NewRequest(http.MethodGet, "/health?format=json", nil))
	if d := time.Since(start); d > healthRedisTimeout+2*time.Second {
		t.Errorf("waited %s", d)
	}
	if want := `{"status":"unhealthy","database":"ok","redis":"unhealthy"}`; rec.Code != http.StatusServiceUnavailable || rec.Body.String() != want {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}
