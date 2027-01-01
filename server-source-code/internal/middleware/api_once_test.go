package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

func TestTheWorkBehindAnIdempotencyKey(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	a := &ApiRoutes{redis: &hostctx.RedisResolver{Default: rdb}}
	worked := 0
	work := func(http.ResponseWriter, *http.Request) {}
	send := func(host, key, body string, change func(context.Context) context.Context) (rec *httptest.ResponseRecorder) {
		rec = httptest.NewRecorder()
		ctx := context.WithValue(context.Background(), ApiTokenKey, &db.AutoEnrollmentToken{ID: "t"})
		ctx = context.WithValue(ctx, chi.RouteCtxKey, chi.NewRouteContext())
		ctx = apiscope.WithNotes(hostctx.WithEntry(ctx, &hostctx.Entry{Host: host}), map[string]any{})
		if change != nil {
			ctx = change(ctx)
		}
		r := httptest.NewRequest(http.MethodPost, "/job", strings.NewReader(body)).WithContext(ctx)
		r.Header.Set(idempotencyHeader, key)
		defer func() { _ = recover() }()
		a.Once(func(w http.ResponseWriter, r *http.Request) { worked++; work(w, r) })(rec, r)
		return rec
	}
	answer := func(code int) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
	}

	for _, code := range []int{400, 404, 409, 422, 500, 503} {
		work, worked = answer(code), 0
		send("a", "refused", "{}", nil)
		if send("a", "refused", "{}", nil); worked != 2 {
			t.Errorf("an answer of %d was kept", code)
		}
	}
	work, worked = answer(202), 0
	send("a", "context", "{}", nil)
	if send("b", "context", "{}", nil); worked != 2 {
		t.Error("another context got the kept answer")
	}

	work = func(w http.ResponseWriter, r *http.Request) {
		until, limited := r.Context().Deadline()
		if left := time.Until(until); r.Context().Err() != nil || !limited || left > 5*time.Minute || left < 4*time.Minute {
			t.Errorf("detached work: %v, until %v %v", r.Context().Err(), until, limited)
		}
		w.WriteHeader(202)
	}
	send("a", "gone", "{}", func(ctx context.Context) context.Context {
		ctx, cancel := context.WithDeadline(ctx, time.Now().Add(time.Hour))
		t.Cleanup(cancel)
		return ctx
	})

	work, worked = func(http.ResponseWriter, *http.Request) { panic("dead") }, 0
	mr.FlushAll()
	send("a", "dead", "{}", nil)
	keys := mr.Keys()
	if len(keys) != 1 {
		t.Fatalf("keys %v", keys)
	}
	raw, _ := mr.Get(keys[0])
	var mark map[string]any
	if err := json.Unmarshal([]byte(raw), &mark); err != nil {
		t.Fatal(err)
	}
	mark["began"] = time.Now().Add(-idempotencyUnknown - time.Second)
	old, _ := json.Marshal(mark)
	if err := mr.Set(keys[0], string(old)); err != nil {
		t.Fatal(err)
	}
	if idempotencyUnknown <= idempotencyWork {
		t.Errorf("a request counts as ended after %v, but may work for %v", idempotencyUnknown, idempotencyWork)
	}
	began := time.Now()
	rec := send("a", "dead", "{}", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "idempotency_outcome_unknown") || rec.Header().Get("Retry-After") != "" || time.Since(began) > 5*time.Second {
		t.Errorf("a dead request: %d %s %v", rec.Code, rec.Body, rec.Header())
	}
	if rec := send("a", "dead", "{} ", nil); !strings.Contains(rec.Body.String(), "idempotency_key_reused") || worked != 1 {
		t.Errorf("another body: %d %s, worked %d times", rec.Code, rec.Body, worked)
	}
}
