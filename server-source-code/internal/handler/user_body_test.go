package handler

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
)

func shrinkUserLane(t *testing.T, bodies, decoded int64, wait, slow time.Duration) {
	t.Helper()
	old := userLane
	userLane = agentLane{newBodyBudget(bodies), newBodyBudget(decoded)}
	for _, b := range []*bodyBudget{userLane.bodies, userLane.decoded} {
		b.wait, b.slow = wait, slow
	}
	t.Cleanup(func() {
		for name, b := range map[string]*bodyBudget{"bodies": userLane.bodies, "decoded": userLane.decoded} {
			b.mu.Lock()
			if b.used != 0 || len(b.waiting) != 0 || len(b.contexts) != 0 {
				t.Errorf("%s: %d bytes, %d waiting, %d contexts left over", name, b.used, len(b.waiting), len(b.contexts))
			}
			b.mu.Unlock()
		}
		userLane = old
	})
}

// userServer serves a handler to signed-in users of the context named in X-Context.
func userServer(t *testing.T, serve http.HandlerFunc) *httptest.Server {
	t.Helper()
	res := hostctx.NewConfigResolver(&config.Config{}, &config.ResolvedConfig{JSONBodyLimitBytes: 5 * mib}, nil)
	h := middleware.BodyLimitFor(res, func(c *config.ResolvedConfig) int64 { return c.JSONBodyLimitBytes })(jsonlimit.Answer(serve))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.Header.Get("X-Context")
		h.ServeHTTP(w, r.WithContext(hostctx.WithEntry(r.Context(), &hostctx.Entry{ID: name, Host: name})))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func decodeAny(after func()) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var v map[string]any
		if err := decodeJSON(r, &v); err != nil {
			Error(w, http.StatusBadRequest, "Invalid request body")
			return
		}
		after()
		JSON(w, http.StatusOK, "ok")
	}
}

type userRequest struct {
	net.Conn
	last []byte
	sent chan struct{}
}

// startUpload sends all of body but the last byte. Uploads share the bytes of body, so that they hold no memory themselves.
func startUpload(t *testing.T, srv *httptest.Server, name string, body []byte) *userRequest {
	t.Helper()
	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	_, _ = fmt.Fprintf(c, "POST / HTTP/1.1\r\nHost: x\r\nX-Context: %s\r\nConnection: close\r\nContent-Length: %d\r\n\r\n", name, len(body))
	u := &userRequest{c, body[len(body)-1:], make(chan struct{})}
	go func() {
		defer close(u.sent)
		_, _ = c.Write(body[:len(body)-1])
	}()
	return u
}

func (u *userRequest) finish() {
	go func() {
		<-u.sent
		_, _ = u.Write(u.last)
	}()
}

func (u *userRequest) answer() (int, http.Header, string) {
	resp, err := http.ReadResponse(bufio.NewReader(u.Conn), nil)
	if err != nil {
		return 0, nil, err.Error()
	}
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

func send(t *testing.T, srv *httptest.Server, name string, body []byte) (int, http.Header, string) {
	t.Helper()
	u := startUpload(t, srv, name, body)
	u.finish()
	return u.answer()
}

func text(n int) []byte { return []byte(`{"a":"` + strings.Repeat("x", n-8) + `"}`) }

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s did not happen", what)
}

func used(b *bodyBudget) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}

const wantBusy = `{"error":"The server is busy with other large requests. Try again in a few seconds"}`

func TestLargeUserRequestsWaitForAPlace(t *testing.T) {
	shrinkUserLane(t, 8*mib, 64*mib, 300*time.Millisecond, time.Minute)
	srv := userServer(t, decodeAny(func() {}))
	held := []*userRequest{startUpload(t, srv, "a", text(3*mib)), startUpload(t, srv, "b", text(4*mib))}
	waitFor(t, "both uploads", func() bool { return used(userLane.bodies) == 7*mib })

	began := time.Now()
	code, header, body := send(t, srv, "c", text(2*mib))
	if code != http.StatusServiceUnavailable || strings.TrimSpace(body) != wantBusy || header.Get("Retry-After") != "5" {
		t.Errorf("without a place: %d %q %s", code, header.Get("Retry-After"), body)
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("the answer took %s", took)
	}
	for _, name := range []string{"a", "b", "c"} {
		if code, _, body := send(t, srv, name, text(freeBody)); code != http.StatusOK {
			t.Errorf("%s: a request of 64 KB: %d %s", name, code, body)
		}
	}
	if code, _, body := send(t, srv, "c", text(1*mib)); code != http.StatusOK {
		t.Errorf("a request that fits: %d %s", code, body)
	}
	for _, u := range held {
		u.finish()
		if code, _, body := u.answer(); code != http.StatusOK {
			t.Errorf("an upload that had its place: %d %s", code, body)
		}
	}
}

func TestAUserRequestKeepsItsPlaceUntilItIsServed(t *testing.T) {
	shrinkUserLane(t, 16*mib, 16*mib, 300*time.Millisecond, time.Minute)
	working, finish := make(chan struct{}), make(chan struct{})
	first := true
	srv := userServer(t, decodeAny(func() {
		if first {
			first = false
			close(working)
			<-finish
			panic(http.ErrAbortHandler)
		}
	}))
	u := startUpload(t, srv, "a", text(3*mib))
	u.finish()
	<-working
	if n := used(userLane.decoded); n != 12*mib {
		t.Errorf("%d bytes held for the decoded body", n)
	}
	if code, _, body := send(t, srv, "b", text(3*mib)); code != http.StatusServiceUnavailable {
		t.Errorf("a second one: %d %s", code, body)
	}
	_ = u.Close()
	time.Sleep(50 * time.Millisecond)
	if used(userLane.decoded) == 0 {
		t.Error("the place was given back when the user left, with the handler still at work")
	}
	close(finish)
	waitFor(t, "giving the place back", func() bool { return used(userLane.decoded) == 0 })
	if code, _, body := send(t, srv, "b", text(3*mib)); code != http.StatusOK {
		t.Errorf("after that: %d %s", code, body)
	}
}

func TestOneContextCannotTakeEveryPlace(t *testing.T) {
	shrinkUserLane(t, 8*mib, 64*mib, time.Second, time.Minute)
	srv := userServer(t, decodeAny(func() {}))
	var flood []*userRequest
	for range 10 {
		flood = append(flood, startUpload(t, srv, "a", text(2*mib)))
	}
	waitFor(t, "the flood", func() bool { return used(userLane.bodies) == 4*mib })
	ids := make([]string, 10_000)
	for i := range ids {
		ids[i] = "6f1c2d3e-0000-4000-8000-000000000001"
	}
	b, _ := json.Marshal(map[string]any{"hostIds": ids})
	began := time.Now()
	if code, _, body := send(t, srv, "b", b); code != http.StatusOK || time.Since(began) > 500*time.Millisecond {
		t.Errorf("another context's 10,000 hosts: %d %s after %s", code, body, time.Since(began))
	}
	for _, u := range flood {
		_ = u.Close()
	}
	waitFor(t, "the end of the flood", func() bool { return used(userLane.bodies) == 0 })
}

func TestASlowUserUploadGivesWay(t *testing.T) {
	shrinkUserLane(t, 4*mib, 64*mib, 2*time.Second, 200*time.Millisecond)
	srv := userServer(t, decodeAny(func() {}))
	slow := startUpload(t, srv, "a", text(4*mib))
	waitFor(t, "the slow upload", func() bool { return used(userLane.bodies) != 0 })
	if code, _, body := send(t, srv, "b", text(3*mib)); code != http.StatusOK {
		t.Errorf("the request that waited: %d %s", code, body)
	}
	if code, _, body := slow.answer(); code != http.StatusServiceUnavailable || strings.TrimSpace(body) != wantBusy {
		t.Errorf("the slow upload: %d %s", code, body)
	}
}

func TestLargeUserBodiesDecodeAsBefore(t *testing.T) {
	shrinkUserLane(t, 16*mib, 64*mib, 100*time.Millisecond, time.Minute)
	post := func(body io.Reader, length int64) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/", body)
		r.ContentLength = length
		return r
	}
	type fields struct {
		Name string   `json:"name" max:"10"`
		IDs  []string `json:"ids"`
	}
	ids := strings.Repeat(`"0123456789",`, 10_000) + `"last"`
	for name, c := range map[string]struct {
		body string
		want func(error, fields) bool
	}{
		"values":         {`{"name":"n","ids":[` + ids + `]}`, func(err error, v fields) bool { return err == nil && len(v.IDs) == 10_001 && v.Name == "n" }},
		"a long field":   {`{"name":"too-long-name","ids":[` + ids + `]}`, func(err error, _ fields) bool { var e *jsonlimit.FieldError; return errors.As(err, &e) }},
		"cut off":        {`{"name":"n","ids":[` + ids, func(err error, _ fields) bool { return err != nil }},
		"too many":       {`{"ids":[` + strings.Repeat(`"",`, 100_001) + `""]}`, func(err error, _ fields) bool { var e *jsonlimit.RequestError; return errors.As(err, &e) }},
		"small, no size": {`{"name":"n"}`, func(err error, v fields) bool { return err == nil && v.Name == "n" }},
		"empty":          {``, func(err error, _ fields) bool { return errors.Is(err, io.EOF) }},
	} {
		for _, length := range []int64{int64(len(c.body)), -1} {
			var v fields
			if err := decodeJSON(post(strings.NewReader(c.body), length), &v); !c.want(err, v) {
				t.Errorf("%s, length %d: %v, %d IDs", name, length, err, len(v.IDs))
			}
		}
	}
	rec := httptest.NewRecorder()
	release, err := userLane.bodies.acquire(context.Background(), "", 16*mib)
	if err != nil {
		t.Fatal(err)
	}
	if !refusedBody(rec, decodeJSON(post(bytes.NewReader(text(mib)), mib), &fields{})) || rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Errorf("a handler that goes on without a body: %d %s", rec.Code, rec.Body)
	}
	release()
}

func TestUserRequestsHoldALimitedAmountOfMemory(t *testing.T) {
	shrinkUserLane(t, 16*mib, 64*mib, 20*time.Second, time.Minute)
	srv := userServer(t, decodeAny(func() {}))
	live := func() int64 {
		var m runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	body := text(5 * mib)
	base := live()
	var all []*userRequest
	for i := range 12 {
		all = append(all, startUpload(t, srv, fmt.Sprint("c", i%3), body))
	}
	waitFor(t, "every request", func() bool {
		userLane.bodies.mu.Lock()
		defer userLane.bodies.mu.Unlock()
		return len(userLane.bodies.waiting) == 9
	})
	time.Sleep(200 * time.Millisecond)
	if held := (live() - base) / mib; held > 24 {
		t.Errorf("12 requests of 5 MB that wait for their last byte hold %d MB", held)
	}
	var wg sync.WaitGroup
	for _, u := range all {
		wg.Go(func() {
			u.finish()
			if code, _, text := u.answer(); code != http.StatusOK {
				t.Errorf("%d %s", code, text)
			}
		})
	}
	wg.Wait()
}

func TestASmallLimitNeedsNoPlace(t *testing.T) {
	shrinkUserLane(t, 8*mib, 8*mib, 5*time.Second, time.Minute)
	release, err := userLane.bodies.acquire(context.Background(), "", 8*mib)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	res := hostctx.NewConfigResolver(&config.Config{}, &config.ResolvedConfig{}, nil)
	h := middleware.BodyLimitFor(res, func(*config.ResolvedConfig) int64 { return freeBody })(decodeAny(func() {}))
	for size, want := range map[int]int{freeBody: http.StatusOK, freeBody + 1: http.StatusBadRequest, 2 * mib: http.StatusBadRequest} {
		for _, length := range []int64{int64(size), -1} {
			r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(text(size)))
			r.ContentLength = length
			rec, began := httptest.NewRecorder(), time.Now()
			h.ServeHTTP(rec, r)
			if took := time.Since(began); rec.Code != want || took > time.Second {
				t.Errorf("%d bytes, length %d: %d after %s, want %d", size, length, rec.Code, took, want)
			}
		}
	}
}
