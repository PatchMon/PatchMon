package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPatchResultSurvivesClientRestart(t *testing.T) {
	for _, stage := range []string{"completed", "failed", "cancelled", "dry_run_completed"} {
		t.Run(stage, func(t *testing.T) {
			var online atomic.Bool
			var delivered atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !online.Load() {
					w.WriteHeader(503)
					return
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if body["stage"] != stage || body["output"] != "fixture output" || body["reboot_required"] != true {
					t.Errorf("lost result fields: %v", body)
				}
				if r.URL.Path != "/api/v1/patching/runs/test-run/output" {
					t.Errorf("unexpected path: %s", r.URL.Path)
				}
				delivered.Add(1)
			}))
			defer srv.Close()
			c := newTestClient(t, srv.URL)
			c.client.SetRetryCount(0)
			reboot := true
			if err := c.SendPatchFinal(context.Background(), "test-run", stage, "fixture output", "fixture diagnostic", &reboot); err == nil {
				t.Fatal("expected unavailable backend")
			}
			files, _ := filepath.Glob(filepath.Join(c.patchOutboxDir(), "*.json"))
			if len(files) != 1 {
				t.Fatalf("receipts: %v", files)
			}
			data, _ := os.ReadFile(files[0])
			if strings.Contains(string(data), "test-api-key") {
				t.Fatal("credential in receipt")
			}
			if info, _ := os.Stat(files[0]); runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
				t.Fatal("receipt is not private")
			}
			fresh := newTestClient(t, srv.URL)
			fresh.patchStateDir = c.patchStateDir
			fresh.client.SetRetryCount(0)
			online.Store(true)
			if n, err := fresh.FlushPatchResults(context.Background()); err != nil || n != 1 {
				t.Fatalf("replay: %d %v", n, err)
			}
			if n, err := fresh.FlushPatchResults(context.Background()); err != nil || n != 0 {
				t.Fatalf("second replay: %d %v", n, err)
			}
			if delivered.Load() != 1 {
				t.Fatal("unexpected delivery count")
			}
		})
	}
}
func TestPatchOutboxEnrollmentIsolation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	c.client.SetRetryCount(0)
	if err := c.SendPatchOutput(context.Background(), "run", "completed", "output", ""); err == nil {
		t.Fatal("expected failure")
	}
	c.credentials.APIID = "replacement-enrollment"
	if n, err := c.FlushPatchResults(context.Background()); err != nil || n != 0 {
		t.Fatalf("cross-enrollment replay: %d %v", n, err)
	}
}
func TestPatchOutboxKeepsUnacknowledgedAndMalformedReceipts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	c.client.SetRetryCount(0)
	_ = c.SendPatchFinal(context.Background(), "run", "failed", "output", "error", nil)
	path := filepath.Join(c.patchOutboxDir(), "broken.json")
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if n, err := c.FlushPatchResults(context.Background()); err == nil || n != 0 {
		t.Fatalf("unconfirmed results: %d %v", n, err)
	}
	files, _ := filepath.Glob(filepath.Join(c.patchOutboxDir(), "*.json"))
	if len(files) != 2 {
		t.Fatalf("lost receipts: %v", files)
	}
}
func TestPatchOutboxDiskFailureStillReports(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { calls.Add(1) }))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	c.patchStateDir = filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(c.patchStateDir, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.SendPatchFinal(context.Background(), "run", "completed", "", "", nil); err == nil {
		t.Fatal("disk error hidden")
	}
	if calls.Load() != 1 {
		t.Fatal("disk failure prevented best-effort delivery")
	}
}

func setPatchOutboxClock(t *testing.T, now time.Time) *time.Time {
	t.Helper()
	cur := now
	prev := patchOutboxNow
	patchOutboxNow = func() time.Time { return cur }
	t.Cleanup(func() { patchOutboxNow = prev })
	return &cur
}

func readPatchReceipts(t *testing.T, c *Client, pattern string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(c.patchOutboxDir(), pattern))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestPatchOutboxQuarantinesDefinitiveRejection(t *testing.T) {
	for _, status := range []int{400, 404, 409, 410, 413, 422} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var online atomic.Bool
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				if !online.Load() {
					w.WriteHeader(503)
					return
				}
				w.WriteHeader(status)
			}))
			defer srv.Close()
			c := newTestClient(t, srv.URL)
			c.client.SetRetryCount(0)
			if err := c.SendPatchFinal(context.Background(), "run", "completed", "out", "", nil); err == nil {
				t.Fatal("expected failure")
			}
			online.Store(true)
			if n, err := c.FlushPatchResults(context.Background()); err == nil || n != 0 {
				t.Fatalf("rejected replay: %d %v", n, err)
			}
			if got := readPatchReceipts(t, c, "*.json"); len(got) != 0 {
				t.Fatalf("rejected receipt still pending: %v", got)
			}
			if got := readPatchReceipts(t, c, "*.json"+patchRejectedSuffix); len(got) != 1 {
				t.Fatalf("rejected receipt not kept aside: %v", got)
			}
			before := calls.Load()
			if n, err := c.FlushPatchResults(context.Background()); err != nil || n != 0 {
				t.Fatalf("second pass: %d %v", n, err)
			}
			if calls.Load() != before {
				t.Fatal("rejected receipt was retried")
			}
		})
	}
}

func TestPatchOutboxLiveRejectionQuarantines(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(404) }))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	c.client.SetRetryCount(0)
	if err := c.SendPatchFinal(context.Background(), "run", "failed", "out", "err", nil); err == nil {
		t.Fatal("expected failure")
	}
	if got := readPatchReceipts(t, c, "*.json"); len(got) != 0 {
		t.Fatalf("pending: %v", got)
	}
	if got := readPatchReceipts(t, c, "*"+patchRejectedSuffix); len(got) != 1 {
		t.Fatalf("rejected: %v", got)
	}
}

func TestPatchOutboxTransientFailuresBackOff(t *testing.T) {
	for _, status := range []int{401, 403, 408, 429, 500, 502, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var online atomic.Bool
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				if !online.Load() {
					w.WriteHeader(status)
				}
			}))
			defer srv.Close()
			clock := setPatchOutboxClock(t, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
			c := newTestClient(t, srv.URL)
			c.client.SetRetryCount(0)
			if err := c.SendPatchFinal(context.Background(), "run", "completed", "out", "", nil); err == nil {
				t.Fatal("expected failure")
			}
			var waits []time.Duration
			for attempt := 1; attempt <= 9; attempt++ {
				before := calls.Load()
				if _, err := c.FlushPatchResults(context.Background()); err == nil {
					t.Fatal("expected replay failure")
				}
				if calls.Load() != before+1 {
					t.Fatalf("attempt %d: expected one post", attempt)
				}
				files := readPatchReceipts(t, c, "*.json")
				if len(files) != 1 {
					t.Fatalf("receipt not retained: %v", files)
				}
				data, err := os.ReadFile(files[0])
				if err != nil {
					t.Fatal(err)
				}
				var r patchReceipt
				if err := json.Unmarshal(data, &r); err != nil {
					t.Fatal(err)
				}
				if r.Attempts != attempt {
					t.Fatalf("attempts = %d, want %d", r.Attempts, attempt)
				}
				wait := r.NextAttempt.Sub(*clock)
				waits = append(waits, wait)
				*clock = clock.Add(wait - time.Second)
				if _, err := c.FlushPatchResults(context.Background()); err != nil {
					t.Fatalf("not-yet-due pass: %v", err)
				}
				if calls.Load() != before+1 {
					t.Fatal("receipt retried before its backoff elapsed")
				}
				*clock = clock.Add(time.Second)
			}
			if waits[0] != patchReplayBaseBackoff || waits[1] != 2*patchReplayBaseBackoff {
				t.Fatalf("backoff not exponential: %v", waits)
			}
			if waits[len(waits)-1] != patchReplayMaxBackoff {
				t.Fatalf("backoff not capped: %v", waits)
			}
			online.Store(true)
			if n, err := c.FlushPatchResults(context.Background()); err != nil || n != 1 {
				t.Fatalf("recovery: %d %v", n, err)
			}
		})
	}
}

func TestPatchOutboxExpiresOldReceipts(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(503)
	}))
	defer srv.Close()
	clock := setPatchOutboxClock(t, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	c := newTestClient(t, srv.URL)
	c.client.SetRetryCount(0)
	_ = c.SendPatchFinal(context.Background(), "run", "completed", "out", "", nil)
	legacy := filepath.Join(c.patchOutboxDir(), patchReceiptName("legacy"))
	if err := os.WriteFile(legacy, []byte(`{"run_id":"legacy","body":{"stage":"failed"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	old := clock.Add(-patchReceiptMaxAge - time.Hour)
	if err := os.Chtimes(legacy, old, old); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(c.patchOutboxDir(), "broken.json")
	if err := os.WriteFile(broken, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(broken, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := c.FlushPatchResults(context.Background()); err == nil {
		t.Fatal("expected failure")
	}
	if calls.Load() != 2 {
		t.Fatalf("expired receipts were posted: %d calls", calls.Load())
	}
	if got := readPatchReceipts(t, c, "*.json"); len(got) != 1 {
		t.Fatalf("pending after first pass: %v", got)
	}
	*clock = clock.Add(patchReceiptMaxAge + time.Minute)
	before := calls.Load()
	if _, err := c.FlushPatchResults(context.Background()); err == nil {
		t.Fatal("expected expiry error")
	}
	if calls.Load() != before {
		t.Fatal("expired receipt was posted")
	}
	if got := readPatchReceipts(t, c, "*.json"); len(got) != 0 {
		t.Fatalf("expired receipt still pending: %v", got)
	}
	if got := readPatchReceipts(t, c, "*"+patchRejectedSuffix); len(got) != 3 {
		t.Fatalf("expired receipts not moved aside: %v", got)
	}
}

func TestPatchOutboxPrunesRejected(t *testing.T) {
	clock := setPatchOutboxClock(t, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	c := newTestClient(t, "http://127.0.0.1:1")
	dir := c.patchOutboxDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < patchRejectedMaxRetained+5; i++ {
		p := filepath.Join(dir, patchReceiptName(string(rune('a'+i)))+patchRejectedSuffix)
		if err := os.WriteFile(p, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		mod := clock.Add(-time.Duration(i) * time.Hour)
		if i == 0 {
			mod = clock.Add(-patchRejectedMaxAge - time.Hour)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.FlushPatchResults(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := readPatchReceipts(t, c, "*"+patchRejectedSuffix)
	if len(got) != patchRejectedMaxRetained {
		t.Fatalf("retained %d rejected receipts", len(got))
	}
	if _, err := os.Stat(filepath.Join(dir, patchReceiptName("a")+patchRejectedSuffix)); !os.IsNotExist(err) {
		t.Fatal("over-age rejected receipt kept")
	}
	if _, err := os.Stat(filepath.Join(dir, patchReceiptName(string(rune('a'+patchRejectedMaxRetained+4)))+patchRejectedSuffix)); !os.IsNotExist(err) {
		t.Fatal("oldest rejected receipt kept beyond the cap")
	}
}

func waitPatchOutboxLock(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !patchOutboxMu.TryLock() {
		if time.Now().After(deadline) {
			t.Fatal("outbox lock held during HTTP")
		}
		time.Sleep(5 * time.Millisecond)
	}
	patchOutboxMu.Unlock()
}

func TestPatchOutboxLockNotHeldDuringHTTP(t *testing.T) {
	var online atomic.Bool
	arrived := make(chan struct{}, 4)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !online.Load() {
			w.WriteHeader(503)
			return
		}
		arrived <- struct{}{}
		<-release
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	c.client.SetRetryCount(0)
	_ = c.SendPatchFinal(context.Background(), "replayed", "completed", "out", "", nil)
	online.Store(true)

	type result struct {
		n   int
		err error
	}
	flushed := make(chan result, 1)
	go func() {
		n, err := c.FlushPatchResults(context.Background())
		flushed <- result{n, err}
	}()
	<-arrived
	waitPatchOutboxLock(t)

	live := make(chan error, 1)
	go func() { live <- c.SendPatchFinal(context.Background(), "live", "completed", "out", "", nil) }()
	<-arrived
	waitPatchOutboxLock(t)

	other := newTestClient(t, srv.URL)
	other.patchStateDir = c.patchStateDir
	if n, err := other.FlushPatchResults(context.Background()); err != nil || n != 0 {
		t.Fatalf("concurrent pass replayed an in-flight receipt: %d %v", n, err)
	}

	close(release)
	if r := <-flushed; r.err != nil || r.n != 1 {
		t.Fatalf("replay: %d %v", r.n, r.err)
	}
	if err := <-live; err != nil {
		t.Fatalf("live: %v", err)
	}
	if got := readPatchReceipts(t, c, "*"); len(got) != 0 {
		t.Fatalf("outbox not empty: %v", got)
	}
}

func TestPatchOutboxLiveAndReplaySameReceipt(t *testing.T) {
	var online atomic.Bool
	var delivered atomic.Int32
	arrived := make(chan struct{}, 4)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !online.Load() {
			w.WriteHeader(503)
			return
		}
		arrived <- struct{}{}
		<-release
		delivered.Add(1)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	c.client.SetRetryCount(0)
	_ = c.SendPatchFinal(context.Background(), "run", "completed", "out", "", nil)
	online.Store(true)

	flushed := make(chan error, 1)
	go func() {
		_, err := c.FlushPatchResults(context.Background())
		flushed <- err
	}()
	<-arrived
	live := make(chan error, 1)
	go func() { live <- c.SendPatchFinal(context.Background(), "run", "completed", "out", "", nil) }()
	<-arrived
	close(release)
	if err := <-flushed; err != nil {
		t.Fatalf("replay: %v", err)
	}
	if err := <-live; err != nil {
		t.Fatalf("live: %v", err)
	}
	if delivered.Load() != 2 {
		t.Fatalf("deliveries: %d", delivered.Load())
	}
	if got := readPatchReceipts(t, c, "*"); len(got) != 0 {
		t.Fatalf("outbox not empty: %v", got)
	}
}
