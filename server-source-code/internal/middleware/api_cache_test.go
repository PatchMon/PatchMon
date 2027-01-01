package middleware

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

func TestKeptAnswersStayWithTheirContextAndLimit(t *testing.T) {
	c := newAPICache()
	now := time.Now()
	c.now = func() time.Time { return now }
	one, two := &database.DB{}, &database.DB{}
	worked := 0
	get := func(d *database.DB, host, path string, status int, groups ...string) string {
		ctx := hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: host})
		if groups != nil {
			ctx = apiscope.WithGroups(ctx, groups)
		}
		rec := httptest.NewRecorder()
		c.serve(rec, httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx), d, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			worked++
			w.WriteHeader(status)
			_, _ = fmt.Fprint(w, worked)
		}))
		return rec.Body.String()
	}
	first := get(one, "a", "/x?b=2&a=1", 200)
	for what, got := range map[string]string{
		"another context":         get(one, "b", "/x?b=2&a=1", 200),
		"another database":        get(two, "a", "/x?b=2&a=1", 200),
		"a limit":                 get(one, "a", "/x?b=2&a=1", 200, "g1"),
		"another limit":           get(one, "a", "/x?b=2&a=1", 200, "g1", "g2"),
		"a limit without a group": get(one, "a", "/x?b=2&a=1", 200, []string{}...),
		"another parameter":       get(one, "a", "/x?b=2&a=2", 200),
	} {
		if got == first {
			t.Errorf("%s got the kept answer", what)
		}
	}
	if got := get(one, "a", "/x?a=1&b=2", 200); got != first {
		t.Errorf("an equal request got %s, want %s", got, first)
	}
	if a, b := get(one, "a", "/y", 200, "g1", "g2"), get(one, "a", "/y", 200, "g2", "g1"); a != b {
		t.Error("the order of the groups matters")
	}
	if a, b := get(one, "a", "/z", 500), get(one, "a", "/z", 500); a == b {
		t.Error("an error was kept")
	}
	now = now.Add(apiCacheFor + time.Second)
	if got := get(one, "a", "/x?b=2&a=1", 200); got == first {
		t.Error("an old answer was kept")
	}
}

func TestTheKeptAnswersAreBounded(t *testing.T) {
	c := newAPICache()
	body := strings.Repeat("x", 900<<10)
	for host := range 20 {
		for i := range 10 {
			ctx := hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: fmt.Sprint("h", host)})
			r := httptest.NewRequest(http.MethodGet, fmt.Sprint("/x?i=", i), nil).WithContext(ctx)
			c.serve(httptest.NewRecorder(), r, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
		}
		if n := c.ofContext[fmt.Sprint("h", host)]; n > apiCacheContextMax {
			t.Errorf("a context keeps %d bytes", n)
		}
	}
	if c.size > apiCacheMax || c.size == 0 {
		t.Errorf("%d bytes are kept", c.size)
	}
}

func TestEqualRequestsAtOnceAreWorkedOutOnce(t *testing.T) {
	c := newAPICache()
	var worked atomic.Int32
	var all sync.WaitGroup
	for range 20 {
		all.Go(func() {
			rec := httptest.NewRecorder()
			c.serve(rec, httptest.NewRequest(http.MethodGet, "/x", nil), nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				worked.Add(1)
				time.Sleep(50 * time.Millisecond)
				_, _ = w.Write([]byte("answer"))
			}))
			if rec.Body.String() != "answer" {
				t.Errorf("got %q", rec.Body)
			}
		})
	}
	all.Wait()
	if worked.Load() != 1 {
		t.Errorf("worked out %d times", worked.Load())
	}
}

func TestAWriteEndsTheKeptAnswersOfItsContext(t *testing.T) {
	c := newAPICache()
	in := func(host string) context.Context {
		return hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: host})
	}
	get := func(host, answer string, during func()) string {
		rec := httptest.NewRecorder()
		c.serve(rec, httptest.NewRequest(http.MethodGet, "/x", nil).WithContext(in(host)), nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if during != nil {
				during()
			}
			_, _ = w.Write([]byte(answer))
		}))
		return rec.Body.String()
	}
	get("a", "old", nil)
	get("b", "other", nil)
	c.written(in("a"))
	if got := get("a", "new", nil); got != "new" {
		t.Errorf("after a write: %s", got)
	}
	if got := get("b", "changed", nil); got != "other" {
		t.Errorf("a write in another context ended the answer: %s", got)
	}
	c.written(in("a"))
	get("a", "began before", func() { c.written(in("a")) })
	if got := get("a", "fresh", nil); got != "fresh" {
		t.Errorf("an answer that began before a write was kept: %s", got)
	}
	if c.ofContext["a"] <= 0 || c.size <= 0 {
		t.Errorf("sizes %v, %d", c.ofContext, c.size)
	}
}
