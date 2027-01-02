package accountlink_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink/accountlinktest"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
)

const idemKey = "3f1c2d7e-5b1a-4c55-9d1e-0a1b2c3d4e5f"

type web struct {
	*accountlink.TestFixture
	t    *testing.T
	srv  *httptest.Server
	logs *syncBuffer
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type panicky struct{ *accountlink.Service }

func (panicky) CreateTicket(*accountlink.Transfer, accountlink.Actor, string, *accountlink.Form) (*accountlink.CreatedTicket, error) {
	panic("broken")
}

func newWeb(t *testing.T) *web {
	t.Helper()
	w := &web{TestFixture: accountlink.NewTestFixture(t), t: t, logs: &syncBuffer{}}
	w.LogTo(w.logs)
	w.Connect(w.A, "u1")
	w.serve(handler.NewAccountLinkHandler(w.Service, nil, nil, nil, nil, nil, w.Recorder(), true, slog.New(slog.NewTextHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))))
	return w
}

// remember makes req come from a browser that is known for its user.
func (w *web) remember(req *http.Request) {
	user := req.Header.Get("X-User")
	if user == "" {
		user = "u1"
	}
	ctx := w.A
	if req.Header.Get("X-Context") == accountlink.TestHostB {
		ctx = w.B
	}
	req.AddCookie(w.Proof(ctx, user))
}

func (w *web) serve(h *handler.AccountLinkHandler) {
	r := chi.NewRouter()
	r.Use(middleware.Recovery(slog.New(slog.NewTextHandler(w.logs, nil))))
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			host := r.Header.Get("X-Context")
			ctx := hostctx.WithEntry(r.Context(), &hostctx.Entry{Host: host, Slug: "x"})
			user := r.Header.Get("X-User")
			if user == "" {
				user = "u1"
			}
			next.ServeHTTP(rw, r.WithContext(context.WithValue(ctx, middleware.UserIDKey, user)))
		})
	})
	r.Post("/tickets", h.CreateTicket)
	r.Post("/tickets/{reference}/replies", h.ReplyToTicket)
	r.Get("/tickets/{reference}/attachments/{id}", h.TicketAttachment)
	srv := httptest.NewUnstartedServer(r)
	srv.Config.ReadTimeout = 400 * time.Millisecond
	srv.Config.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)
	srv.Start()
	srv.Client().Timeout = 30 * time.Second
	w.t.Cleanup(srv.Close)
	w.srv = srv
}

type answer struct {
	status int
	body   map[string]any
	raw    string
}

func (w *web) send(host, path, contentType string, body io.Reader, key string) (answer, error) {
	req, err := http.NewRequest(http.MethodPost, w.srv.URL+path, body)
	if err != nil {
		w.t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-Context", host)
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("X-Expected-User", "u1")
	w.remember(req)
	resp, err := w.srv.Client().Do(req)
	if err != nil {
		return answer{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	a := answer{status: resp.StatusCode, raw: strings.TrimSpace(string(b))}
	_ = json.Unmarshal(b, &a.body)
	return a, err
}

type field struct{ name, file, value string }

func form(t *testing.T, fields ...field) (string, *bytes.Buffer) {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for _, f := range fields {
		var dst io.Writer
		var err error
		if f.file != "" {
			dst, err = mw.CreateFormFile(f.name, f.file)
		} else {
			dst, err = mw.CreateFormField(f.name)
		}
		if err == nil {
			_, err = io.WriteString(dst, f.value)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return mw.FormDataContentType(), &b
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
}

var ticketText = []field{{name: "subject", value: "Host will not patch"}, {name: "description", value: "line one\r\nline two"}, {name: "impact", value: "site"}}

func TestCreateTicketStreamsTheForm(t *testing.T) {
	w := newWeb(t)
	const size = 12 << 20
	sum := sha256.New()
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		for _, f := range ticketText {
			_ = mw.WriteField(f.name, f.value)
		}
		chunk := bytes.Repeat([]byte("0123456789abcdef"), 4096)
		for _, name := range []string{"../../etc/pass\"wd.txt", "log.txt"} {
			dst, _ := mw.CreateFormFile("files[]", name)
			for n := 0; n < size; n += len(chunk) {
				_, _ = dst.Write(chunk)
				if name == "log.txt" {
					_, _ = sum.Write(chunk)
				}
				if n%(4<<20) == 0 {
					time.Sleep(100 * time.Millisecond)
				}
			}
		}
		_ = mw.Close()
		_ = pw.Close()
	}()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	a, err := w.send(accountlink.TestHostA, "/tickets", mw.FormDataContentType(), pr, idemKey)
	runtime.ReadMemStats(&after)
	if err != nil || a.status != http.StatusCreated {
		t.Fatalf("%d %s, %v", a.status, a.raw, err)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 8<<20 {
		t.Errorf("%d MB allocated for a 24 MB upload", used>>20)
	}
	want := `{"ticket":{"reference":"T-2652-0007","subject":"Host will not patch","status":"open","created_at":"2026-12-21T10:00:00Z","updated_at":"2026-12-21T11:00:00Z","can_reply":true},"support":{"unknown":false,"plan":"cloud_free","included":true,"best_effort":true,"unlimited":false,"allowed":6,"used":8,"over":2,"period_start":"2026-03-14","period_end":"2027-03-13","joins_open":true,"as_of":"` + accountlink.CoverTime(w.TestFixture) + `","stale":false}}`
	if a.raw != want {
		t.Errorf("answer\n%s\nwant\n%s", a.raw, want)
	}
	ups := w.Portal.Uploads()
	if len(ups) != 1 || ups[0].Path != "/tickets" || ups[0].Key != idemKey || fmt.Sprint(ups[0].Fields) != fmt.Sprint(map[string]string{"subject": "Host will not patch", "description": "line one\nline two", "impact": "site"}) {
		t.Fatalf("uploads %+v", ups)
	}
	files := ups[0].Files
	if len(files) != 2 || files[0].Name != "pass_wd.txt" || files[1].Name != "log.txt" || files[1].Size != size || files[1].Sum != [sha256.Size]byte(sum.Sum(nil)) {
		t.Errorf("files %+v", files)
	}
	if !strings.Contains(w.Audits(w.A), `"support_ticket_created"`) || !strings.Contains(w.Audits(w.A), "T-2652-0007") {
		t.Errorf("audits %s", w.Audits(w.A))
	}
	if w.SlotsInUse() != 0 {
		t.Error("the slot was kept")
	}
}

func TestReplyToTicket(t *testing.T) {
	w := newWeb(t)
	ct, b := form(t, field{name: "body", value: "Thanks"}, field{name: "files[]", file: "a.txt", value: "x"})
	a, err := w.send(accountlink.TestHostA, "/tickets/T-2652-0007/replies", ct, b, idemKey)
	want := `{"message":{"id":"991","from":"you","author":"Ana Ruiz","text":"Hello","sent_at":"2026-12-21T10:00:00Z","attachments":[{"id":"77","name":"log.txt","size":5}]}}`
	if err != nil || a.status != http.StatusCreated || a.raw != want {
		t.Errorf("%d %s, %v", a.status, a.raw, err)
	}
	if ups := w.Portal.Uploads(); len(ups) != 1 || ups[0].Path != "/tickets/T-2652-0007/replies" || ups[0].Fields["body"] != "Thanks" {
		t.Errorf("uploads %+v", ups)
	}
	for _, ref := range []string{"T-1", "T-2652-0007%2f..", "x"} {
		ct, b := form(t, field{name: "body", value: "x"})
		if a, _ := w.send(accountlink.TestHostA, "/tickets/"+ref+"/replies", ct, b, idemKey); a.status != http.StatusNotFound || a.body["code"] != "not_found" {
			t.Errorf("%s: %d", ref, a.status)
		}
	}
}

func TestUploadsThatAreRefusedHere(t *testing.T) {
	big := strings.Repeat("x", 20<<20+1)
	half := strings.Repeat("x", 13<<20)
	many := append([]field(nil), ticketText...)
	for range 11 {
		many = append(many, field{name: "files[]", file: "a", value: "x"})
	}
	with := func(extra ...field) []field { return append(append([]field(nil), ticketText...), extra...) }
	for name, tc := range map[string]struct {
		key    string
		fields []field
		status int
		code   string
		marked string
	}{
		"no key":              {"", ticketText, 400, "invalid_request", ""},
		"key is no UUID":      {"{3f1c2d7e-5b1a-4c55-9d1e-0a1b2c3d4e5f}", ticketText, 400, "invalid_request", ""},
		"nothing given":       {idemKey, nil, 422, "validation_failed", "[subject description]"},
		"blank subject":       {idemKey, []field{{name: "subject", value: "  "}, ticketText[1]}, 422, "validation_failed", "[subject]"},
		"long subject":        {idemKey, []field{{name: "subject", value: strings.Repeat("é", 251)}, ticketText[1]}, 422, "validation_failed", "[subject]"},
		"huge description":    {idemKey, []field{ticketText[0], {name: "description", value: strings.Repeat("x", 1<<20)}}, 422, "validation_failed", "[description]"},
		"unknown impact":      {idemKey, []field{ticketText[0], ticketText[1], {name: "impact", value: "planet"}}, 422, "validation_failed", "[impact]"},
		"names a context":     {idemKey, with(field{name: "patchmon", value: "workspace:1"}), 400, "invalid_request", ""},
		"field given twice":   {idemKey, with(ticketText[0]), 400, "invalid_request", ""},
		"text after a file":   {idemKey, []field{ticketText[0], ticketText[1], {name: "files[]", file: "a", value: "x"}, ticketText[2]}, 400, "invalid_request", ""},
		"file in a text part": {idemKey, []field{{name: "subject", file: "a", value: "x"}, ticketText[1]}, 400, "invalid_request", ""},
		"one file too large":  {idemKey, with(field{name: "files[]", file: "a", value: big}), 413, "too_large", "[files]"},
		"files too large":     {idemKey, with(field{name: "files[]", file: "a", value: half}, field{name: "files[]", file: "b", value: half}), 413, "too_large", "[files]"},
		"too many files":      {idemKey, many, 413, "too_large", "[files]"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWeb(t)
			ct, b := form(t, tc.fields...)
			a, err := w.send(accountlink.TestHostA, "/tickets", ct, b, tc.key)
			if err != nil || a.status != tc.status || a.body["code"] != tc.code || (tc.marked != "" && fmt.Sprint(a.body["fields"]) != tc.marked) {
				t.Errorf("%d %s, %v", a.status, a.raw, err)
			}
			if len(w.Portal.Uploads()) != 0 || w.SlotsInUse() != 0 {
				t.Errorf("uploads %d, slots %d", len(w.Portal.Uploads()), w.SlotsInUse())
			}
		})
	}
	w := newWeb(t)
	if a, _ := w.send(accountlink.TestHostA, "/tickets", "application/json", strings.NewReader(`{}`), idemKey); a.status != 400 {
		t.Errorf("JSON body: %d", a.status)
	}
	if a, _ := w.send(accountlink.TestHostA, "/tickets", "multipart/form-data; boundary=x", strings.NewReader("--x\r\nbroken"), idemKey); a.status != 400 {
		t.Errorf("broken form: %d %s", a.status, a.raw)
	}
}

func TestPortalRefusalsReachTheBrowser(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		code   string
		want   int
		shown  string
	}{
		"no support":         {403, "support_not_included", 403, "support_not_included"},
		"key reused":         {409, "idempotency_conflict", 409, "idempotency_conflict"},
		"cover unknown":      {503, "cover_unknown", 503, "cover_unknown"},
		"too many":           {429, "rate_limited", 429, "rate_limited"},
		"busy":               {503, "temporarily_unavailable", 503, "temporarily_unavailable"},
		"portal broken":      {500, "server_error", 503, "temporarily_unavailable"},
		"proof needed":       {403, "proof_required", 503, "temporarily_unavailable"},
		"token rejected":     {401, "invalid_token", 503, "temporarily_unavailable"},
		"scope withdrawn":    {403, "insufficient_scope", 409, "insufficient_scope"},
		"portal invalidated": {422, "validation_failed", 422, "validation_failed"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWeb(t)
			w.Portal.AskToWait(60)
			w.Portal.Refuse("/tickets", tc.status, tc.code, 1)
			ct, b := form(t, ticketText...)
			a, err := w.send(accountlink.TestHostA, "/tickets", ct, b, idemKey)
			if err != nil || a.status != tc.want || a.body["code"] != tc.shown || strings.Contains(a.raw, "for engineers") {
				t.Fatalf("%d %s, %v", a.status, a.raw, err)
			}
			if tc.shown == "insufficient_scope" {
				return
			}
			ct, b = form(t, ticketText...)
			if a, err := w.send(accountlink.TestHostA, "/tickets", ct, b, idemKey); err != nil || a.status != 201 {
				t.Errorf("the same key again: %d %s, %v", a.status, a.raw, err)
			}
		})
	}
}

func TestEarlyRefusalDoesNotWaitForTheUpload(t *testing.T) {
	w := newWeb(t)
	w.Portal.AnswerEarly()
	w.Portal.Refuse("/tickets", http.StatusConflict, "idempotency_conflict", 1)
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	stop := make(chan struct{})
	go func() {
		for _, f := range ticketText {
			_ = mw.WriteField(f.name, f.value)
		}
		if dst, err := mw.CreateFormFile("files[]", "a"); err == nil {
			_, _ = dst.Write([]byte("x"))
		}
		<-stop
		_ = pw.Close()
	}()
	start := time.Now()
	a, err := w.send(accountlink.TestHostA, "/tickets", mw.FormDataContentType(), pr, idemKey)
	if err != nil || a.status != http.StatusConflict || a.body["code"] != "idempotency_conflict" {
		t.Errorf("%d %s, %v", a.status, a.raw, err)
	}
	close(stop)
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("took %v", d)
	}
	eventually(t, "slot returned", func() bool { return w.SlotsInUse() == 0 })
}

func (w *web) stalled(host string) (cancel func(), done chan answer) { return w.stalledAs(host, "u1") }

func (w *web) stalledAs(host, user string) (cancel func(), done chan answer) {
	ctx, stop := context.WithCancel(context.Background())
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		for _, f := range ticketText {
			_ = mw.WriteField(f.name, f.value)
		}
		if dst, err := mw.CreateFormFile("files[]", "a"); err == nil {
			_, _ = dst.Write(bytes.Repeat([]byte("x"), 1<<16))
		}
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.srv.URL+"/tickets", pr)
	if err != nil {
		w.t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Context", host)
	req.Header.Set("Idempotency-Key", idemKey)
	req.Header.Set("X-Expected-User", user)
	req.Header.Set("X-User", user)
	done = make(chan answer, 1)
	go func() {
		a := answer{}
		w.remember(req)
		if resp, err := w.srv.Client().Do(req); err == nil {
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			a = answer{status: resp.StatusCode, raw: string(b)}
			_ = json.Unmarshal(b, &a.body)
		}
		_ = pw.Close()
		done <- a
	}()
	return stop, done
}

func TestAStalledUploadLosesItsSlot(t *testing.T) {
	w := newWeb(t)
	w.TransferTimes(700*time.Millisecond, time.Minute)
	cancel, done := w.stalled(accountlink.TestHostA)
	defer cancel()
	eventually(t, "started", func() bool { return w.SlotsInUse() == 1 })
	eventually(t, "slot returned", func() bool { return w.SlotsInUse() == 0 })
	if a := accountlinktest.Receive(t, "the call", done); a.status != http.StatusRequestTimeout || a.body["code"] != "upload_timeout" {
		t.Errorf("%d %s", a.status, a.raw)
	}
	if len(w.Portal.Uploads()) != 0 {
		t.Error("a cut-off ticket arrived")
	}
}

func TestATransferEndsAtItsLimit(t *testing.T) {
	w := newWeb(t)
	w.TransferTimes(time.Minute, 700*time.Millisecond)
	cancel, _ := w.stalled(accountlink.TestHostA)
	defer cancel()
	eventually(t, "started", func() bool { return w.SlotsInUse() == 1 })
	eventually(t, "slot returned", func() bool { return w.SlotsInUse() == 0 })
}

func TestCancelAndPanicGiveTheSlotBack(t *testing.T) {
	w := newWeb(t)
	cancel, _ := w.stalled(accountlink.TestHostA)
	eventually(t, "started", func() bool { return w.SlotsInUse() == 1 })
	cancel()
	eventually(t, "slot returned after a cancel", func() bool { return w.SlotsInUse() == 0 })

	w.serve(handler.NewAccountLinkHandler(panicky{w.Service}, nil, nil, nil, nil, nil, w.Recorder(), true, nil))
	ct, b := form(t, ticketText...)
	if a, err := w.send(accountlink.TestHostA, "/tickets", ct, b, idemKey); err != nil || a.status != 500 {
		t.Errorf("%d, %v", a.status, err)
	}
	if w.SlotsInUse() != 0 {
		t.Error("the slot was kept after a panic")
	}
}

func TestSlotsPerContext(t *testing.T) {
	w := newWeb(t)
	w.Connect(w.B, "u1")
	for _, user := range []string{"u2", "u3"} {
		w.Connect(w.A, user)
		cancel, _ := w.stalledAs(accountlink.TestHostA, user)
		defer cancel()
	}
	eventually(t, "two running", func() bool { return w.SlotsInUse() == 2 })
	ct, b := form(t, ticketText...)
	start := time.Now()
	a, err := w.send(accountlink.TestHostA, "/tickets", ct, b, idemKey)
	if err != nil || a.status != 503 || a.body["retry_after"] != float64(10) || time.Since(start) > 2*time.Second {
		t.Errorf("third upload: %d %s, %v", a.status, a.raw, err)
	}
	ct, b = form(t, ticketText...)
	if a, err := w.send(accountlink.TestHostB, "/tickets", ct, b, idemKey); err != nil || a.status != 201 {
		t.Errorf("another context: %d %s, %v", a.status, a.raw, err)
	}
	if _, err := w.Service.Tickets(w.A, w.Who(w.A, "u1"), accountlink.TicketQuery{}); err != nil {
		t.Errorf("reading beside two stalled uploads: %v", err)
	}
}

func TestFailedUploadsNeverOpenTheBreaker(t *testing.T) {
	w := newWeb(t)
	w.Portal.Refuse("/tickets", http.StatusBadGateway, "", 8)
	for range 8 {
		ct, b := form(t, ticketText...)
		if a, err := w.send(accountlink.TestHostA, "/tickets", ct, b, idemKey); err != nil || a.status != 503 {
			t.Fatalf("%d %s, %v", a.status, a.raw, err)
		}
	}
	if _, err := w.Service.Tickets(w.A, w.Who(w.A, "u1"), accountlink.TicketQuery{}); err != nil {
		t.Errorf("err = %v", err)
	}
}

func (w *web) download(path string) (*http.Response, []byte, error) {
	req, err := http.NewRequest(http.MethodGet, w.srv.URL+path, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	req.Header.Set("X-Context", accountlink.TestHostA)
	w.remember(req)
	resp, err := w.srv.Client().Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	return resp, b, err
}

func TestDownload(t *testing.T) {
	w := newWeb(t)
	file := bytes.Repeat([]byte("<script>"), 100_000)
	w.Portal.SetFile(file)
	resp, b, err := w.download("/tickets/T-2652-0007/attachments/77")
	if err != nil || resp.StatusCode != 200 || !bytes.Equal(b, file) {
		t.Fatalf("%v, %d bytes, %v", resp, len(b), err)
	}
	for k, want := range map[string]string{"Content-Type": "application/octet-stream", "Content-Disposition": "attachment; filename=log.txt", "X-Content-Type-Options": "nosniff",
		"Content-Security-Policy": "default-src 'none'; sandbox", "Cache-Control": "no-store"} {
		if got := resp.Header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	for path, want := range map[string]int{"/tickets/T-2652-0007/attachments/78": 404, "/tickets/T-2652-0007/attachments/7x": 404, "/tickets/T-1/attachments/77": 404} {
		if resp, _, err := w.download(path); err != nil || resp.StatusCode != want {
			t.Errorf("%s: %v, %v", path, resp, err)
		}
	}
	w.Portal.Refuse("/tickets/T-2652-0007/attachments/77", http.StatusNotFound, "not_found", 1)
	if resp, b, _ := w.download("/tickets/T-2652-0007/attachments/77"); resp.StatusCode != 404 || resp.Header.Get("Content-Disposition") != "" {
		t.Errorf("%d %s", resp.StatusCode, b)
	}
	if w.SlotsInUse() != 0 {
		t.Error("a slot was kept")
	}
}

func TestABrokenDownloadNeverLooksComplete(t *testing.T) {
	for name, tc := range map[string]struct {
		size, claim int
		status      int
	}{
		"larger than allowed, no length": {22 << 20, -1, 200},
		"cut off by the portal":          {1 << 20, 2 << 20, 200},
		"larger than allowed, announced": {22 << 20, 22 << 20, 502},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWeb(t)
			w.Portal.SetFile(make([]byte, tc.size))
			w.Portal.ClaimLength(tc.claim)
			resp, b, err := w.download("/tickets/T-2652-0007/attachments/77")
			if resp == nil {
				return
			}
			if resp.StatusCode != tc.status || (tc.status == 200 && err == nil) {
				t.Errorf("%d, %d bytes, err %v", resp.StatusCode, len(b), err)
			}
			eventually(t, "slot returned", func() bool { return w.SlotsInUse() == 0 })
		})
	}
}

func TestNothingPrivateIsLoggedOrAudited(t *testing.T) {
	w := newWeb(t)
	for _, status := range []int{201, 400, 403, 409, 500} {
		if status != 201 {
			w.Portal.Refuse("/tickets", status, "secret_code_text", 1)
		}
		ct, b := form(t, field{name: "subject", value: "my-subject"}, field{name: "description", value: "my-description"}, field{name: "files[]", file: "my-file.txt", value: "my-bytes"})
		_, _ = w.send(accountlink.TestHostA, "/tickets", ct, b, idemKey)
	}
	ct, b := form(t, field{name: "body", value: "my-reply"}, field{name: "files[]", file: "my-file.txt", value: strings.Repeat("x", 20<<20+1)})
	_, _ = w.send(accountlink.TestHostA, "/tickets/T-2652-0007/replies", ct, b, idemKey)
	_, _, _ = w.download("/tickets/T-2652-0007/attachments/77")
	all := w.logs.String() + w.Audits(w.A)
	for _, private := range []string{"my-", idemKey, "pmla1_", "pmlr1_", "pmls1_", "log.txt", "Ana Ruiz"} {
		if strings.Contains(all, private) {
			t.Errorf("%q in logs or audits:\n%s", private, all)
		}
	}
}

func TestCleanFileName(t *testing.T) {
	for in, want := range map[string]string{
		"log.txt": "log.txt", `C:\Users\ana\log.txt`: "log.txt", "../../x": "x", "a\r\nSet-Cookie: x": "a__Set-Cookie_ x", "evil\u202egnp.exe": "evil_gnp.exe",
		"...": "file", "": "file", "a/": "file", "r\u00e9sum\u00e9.pdf": "r\u00e9sum\u00e9.pdf", strings.Repeat("a", 300) + ".log": strings.Repeat("a", 146) + ".log",
	} {
		if got := accountlink.CleanFileName(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func (w *web) list() *accountlink.TicketList {
	w.t.Helper()
	l, err := w.Service.Tickets(w.A, w.Who(w.A, "u1"), accountlink.TicketQuery{})
	if err != nil {
		w.t.Fatal(err)
	}
	return l
}

func TestTheCachedListIsDroppedAfterASend(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		code   string
		drops  bool
	}{
		"sent":         {0, "", true},
		"conflict":     {409, "idempotency_conflict", true},
		"no answer":    {502, "", true},
		"refused":      {403, "support_not_included", false},
		"rate limited": {429, "rate_limited", false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWeb(t)
			w.list()
			for _, path := range []string{"/tickets", "/tickets/T-2652-0007/replies"} {
				w.list()
				reads := len(w.Portal.Queries())
				if tc.status != 0 {
					w.Portal.Refuse(path, tc.status, tc.code, 1)
				}
				fields := ticketText
				if path != "/tickets" {
					fields = []field{{name: "body", value: "x"}}
				}
				ct, b := form(t, fields...)
				if _, err := w.send(accountlink.TestHostA, path, ct, b, idemKey); err != nil {
					t.Fatal(err)
				}
				w.list()
				if dropped := len(w.Portal.Queries()) > reads; dropped != tc.drops {
					t.Errorf("%s: dropped %v", path, dropped)
				}
			}
		})
	}
}

type untouched struct{ t *testing.T }

func (u untouched) Read([]byte) (int, error) {
	u.t.Error("the body was read")
	return 0, io.EOF
}

func TestExpectedUser(t *testing.T) {
	w := newWeb(t)
	h := handler.NewAccountLinkHandler(w.Service, nil, nil, nil, nil, nil, w.Recorder(), true, slog.New(slog.NewTextHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	r := chi.NewRouter()
	r.Post("/tickets", h.CreateTicket)
	r.Post("/tickets/{reference}/replies", h.ReplyToTicket)
	calls := w.Portal.Total()
	for name, tc := range map[string]struct {
		values []string
		status int
		code   string
	}{
		"another user": {[]string{"somebody-else"}, 409, "user_changed"},
		"other case":   {[]string{"U1"}, 409, "user_changed"},
		"missing":      {nil, 400, "invalid_request"},
		"empty":        {[]string{""}, 400, "invalid_request"},
		"twice":        {[]string{"u1", "u1"}, 400, "invalid_request"},
		"list":         {[]string{"u1, u2"}, 400, "invalid_request"},
		"too long":     {[]string{strings.Repeat("a", 65)}, 400, "invalid_request"},
	} {
		for _, path := range []string{"/tickets", "/tickets/T-2652-0007/replies"} {
			req := httptest.NewRequest(http.MethodPost, path, untouched{t}).WithContext(context.WithValue(w.A, middleware.UserIDKey, "u1"))
			req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
			req.Header.Set("Idempotency-Key", idemKey)
			req.Header["X-Expected-User"] = tc.values
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			var body map[string]any
			_ = json.Unmarshal(rec.Body.Bytes(), &body)
			if rec.Code != tc.status || body["code"] != tc.code || body["error"] == "" {
				t.Errorf("%s, %s: %d %s", name, path, rec.Code, rec.Body)
			}
		}
	}
	if w.Portal.Total() != calls || w.SlotsInUse() != 0 || strings.Contains(w.logs.String()+w.Audits(w.A), "somebody-else") {
		t.Error("a refused form left something behind")
	}
}

func TestARefusedStalledUploadIsAnsweredSoon(t *testing.T) {
	w := newWeb(t)
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	req, err := http.NewRequest(http.MethodPost, w.srv.URL+"/tickets", pr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Context", accountlink.TestHostA)
	req.Header.Set("X-Expected-User", "somebody-else")
	w.remember(req)
	resp, err := w.srv.Client().Do(req)
	if err != nil {
		t.Fatalf("no answer while the upload is still open: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("%d", resp.StatusCode)
	}

	h := handler.NewAccountLinkHandler(w.Service, nil, nil, nil, nil, nil, w.Recorder(), true, slog.New(slog.DiscardHandler))
	direct := httptest.NewRequest(http.MethodPost, "/tickets", untouched{t}).WithContext(context.WithValue(w.A, middleware.UserIDKey, "u1"))
	direct.Header.Set("X-Expected-User", "somebody-else")
	rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	before := time.Now()
	h.CreateTicket(rec, direct)
	if after := time.Now(); rec.Code != http.StatusConflict || rec.reads.Before(before) || rec.reads.After(after.Add(2*time.Second)) {
		t.Errorf("%d, and the server reads on until %s, now %s; want at most 2 seconds", rec.Code, rec.reads, after)
	}
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	reads time.Time
}

func (r *deadlineRecorder) SetReadDeadline(t time.Time) error {
	r.reads = t
	return nil
}

func TestOneTransferAtATimePerUser(t *testing.T) {
	w := newWeb(t)
	cancel, _ := w.stalled(accountlink.TestHostA)
	defer cancel()
	eventually(t, "started", func() bool { return w.SlotsInUse() == 1 })
	ct, b := form(t, ticketText...)
	if a, err := w.send(accountlink.TestHostA, "/tickets", ct, b, idemKey); err != nil || a.status != 409 || a.body["code"] != "transfer_in_progress" || a.body["retry_after"] != float64(5) {
		t.Errorf("a second upload by the same user: %d %s, %v", a.status, a.raw, err)
	}
	if resp, _, err := w.download("/tickets/T-2652-0007/attachments/77"); err != nil || resp.StatusCode != 409 || resp.Header.Get("Retry-After") != "5" {
		t.Errorf("a download beside it: %v, %v", resp, err)
	}
	cancel()
	eventually(t, "slot returned", func() bool { return w.SlotsInUse() == 0 })
}

func TestATrickleLosesItsSlot(t *testing.T) {
	w := newWeb(t)
	w.TransferTimes(600*time.Millisecond, time.Minute)
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	mw := multipart.NewWriter(pw)
	go func() {
		for _, f := range ticketText {
			_ = mw.WriteField(f.name, f.value)
		}
		dst, err := mw.CreateFormFile("files[]", "a")
		for err == nil {
			_, err = dst.Write([]byte("x"))
			time.Sleep(20 * time.Millisecond)
		}
	}()
	start := time.Now()
	a, err := w.send(accountlink.TestHostA, "/tickets", mw.FormDataContentType(), pr, idemKey)
	if err != nil || a.status != http.StatusRequestTimeout || time.Since(start) > 5*time.Second {
		t.Errorf("%d %s, %v after %v", a.status, a.raw, err, time.Since(start))
	}
	if w.SlotsInUse() != 0 {
		t.Error("the slot was kept")
	}
}

func TestStalledDownloads(t *testing.T) {
	file := bytes.Repeat([]byte("0123456789abcdef"), 20<<16)
	t.Run("the portal stops sending", func(t *testing.T) {
		w := newWeb(t)
		w.TransferTimes(500*time.Millisecond, time.Minute)
		w.Portal.SetFile(file)
		w.Portal.StallFileAfter(1 << 20)
		start := time.Now()
		resp, b, err := w.download("/tickets/T-2652-0007/attachments/77")
		if resp == nil || resp.StatusCode != 200 || err == nil || len(b) != 1<<20 || time.Since(start) > 5*time.Second {
			t.Errorf("%d bytes, %v after %v", len(b), err, time.Since(start))
		}
		eventually(t, "slot returned", func() bool { return w.SlotsInUse() == 0 })
	})
	t.Run("the browser stops reading", func(t *testing.T) {
		w := newWeb(t)
		w.TransferTimes(500*time.Millisecond, time.Minute)
		w.Portal.SetFile(file)
		req, err := http.NewRequest(http.MethodGet, w.srv.URL+"/tickets/T-2652-0007/attachments/77", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Context", accountlink.TestHostA)
		w.remember(req)
		resp, err := w.srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		eventually(t, "slot returned", func() bool { return w.SlotsInUse() == 0 })
		if b, err := io.ReadAll(resp.Body); err == nil {
			t.Errorf("the file looks complete: %d of %d bytes", len(b), len(file))
		}
	})
}

func TestALostAnswerIsRecoveredWithTheSameKey(t *testing.T) {
	w := newWeb(t)
	w.Portal.LoseAnswers(3)
	for i := range 4 {
		ct, b := form(t, ticketText...)
		a, err := w.send(accountlink.TestHostA, "/tickets", ct, b, idemKey)
		want := http.StatusServiceUnavailable
		if i == 3 {
			want = http.StatusCreated
		}
		if err != nil || a.status != want {
			t.Fatalf("try %d: %d %s, %v", i, a.status, a.raw, err)
		}
	}
	if n := len(w.Portal.Uploads()); n != 1 {
		t.Errorf("%d tickets were made", n)
	}
}

func TestHourlyLimitCountsTicketsNotTries(t *testing.T) {
	w := newWeb(t)
	try := func(key string, fields ...field) answer {
		t.Helper()
		ct, b := form(t, fields...)
		a, err := w.send(accountlink.TestHostA, "/tickets", ct, b, key)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	key := func(n int) string { return fmt.Sprintf("3f1c2d7e-5b1a-4c55-9d1e-%012d", n) }
	for range 15 {
		if a := try(key(0), ticketText[0]); a.status != 422 {
			t.Fatalf("refused form: %d %s", a.status, a.raw)
		}
	}
	for n := range 10 {
		for range 2 {
			if a := try(key(n), ticketText...); a.status != 201 {
				t.Fatalf("ticket %d: %d %s", n, a.status, a.raw)
			}
		}
	}
	a := try(key(10), ticketText...)
	if wait, _ := a.body["retry_after"].(float64); a.status != 429 || a.body["code"] != "rate_limited" || wait < 3500 || wait > 3600 {
		t.Errorf("the 11th ticket: %d %s", a.status, a.raw)
	}
	if a := try(key(3), ticketText...); a.status != 201 {
		t.Errorf("a key that was counted before: %d %s", a.status, a.raw)
	}
	ct, b := form(t, field{name: "body", value: "x"})
	if a, err := w.send(accountlink.TestHostA, "/tickets/T-2652-0007/replies", ct, b, key(10)); err != nil || a.status != 201 {
		t.Errorf("a reply: %d %s, %v", a.status, a.raw, err)
	}
	if n := len(w.Portal.Uploads()); n != 11 {
		t.Errorf("uploads = %d", n)
	}
}

func TestUploadsWaitWhenThePortalAskedTo(t *testing.T) {
	w := newWeb(t)
	w.Portal.AskToWait(90)
	w.Portal.Refuse("/tickets", http.StatusTooManyRequests, "rate_limited", 1)
	_, _ = w.Service.Tickets(w.A, w.Who(w.A, "u1"), accountlink.TicketQuery{})
	calls := w.Portal.Count("/tickets")
	ct, b := form(t, ticketText...)
	if a, err := w.send(accountlink.TestHostA, "/tickets", ct, b, idemKey); err != nil || a.status != 429 || w.Portal.Count("/tickets") != calls {
		t.Errorf("%d %s, %v", a.status, a.raw, err)
	}
}

func TestHugePartHeadersAreRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		size, status int
	}{"ordinary": {1 << 10, 201}, "huge": {200 << 10, 400}} {
		w := newWeb(t)
		long := "--b\r\nX-Pad: " + strings.Repeat("a", tc.size) + "\r\n"
		body := "--b\r\nContent-Disposition: form-data; name=\"subject\"\r\n\r\ns\r\n" +
			"--b\r\nContent-Disposition: form-data; name=\"description\"\r\n\r\nd\r\n" +
			long + "Content-Disposition: form-data; name=\"files[]\"; filename=\"a\"\r\n\r\nx\r\n" +
			long + "Content-Disposition: form-data; name=\"files[]\"; filename=\"b\"\r\n\r\ny\r\n--b--\r\n"
		a, err := w.send(accountlink.TestHostA, "/tickets", "multipart/form-data; boundary=b", strings.NewReader(body), idemKey)
		if err != nil || a.status != tc.status {
			t.Errorf("%s: %d %s, %v", name, a.status, a.raw, err)
		}
	}
}

func TestARequestThePortalCannotReadIsLoggedWithoutContent(t *testing.T) {
	w := newWeb(t)
	w.Portal.Refuse("/tickets", http.StatusBadRequest, "invalid_request", 1)
	ct, b := form(t, field{name: "subject", value: "my-subject"}, field{name: "description", value: "my-text"})
	_, _ = w.send(accountlink.TestHostA, "/tickets", ct, b, idemKey)
	if l := w.logs.String(); strings.Count(l, "could not read a request") != 1 || !strings.Contains(l, "route=tickets code=invalid_request") || strings.Contains(l, "my-") {
		t.Errorf("logs: %s", l)
	}
}
