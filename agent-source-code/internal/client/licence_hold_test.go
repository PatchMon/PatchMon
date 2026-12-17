package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func withFreshLicenceHold(t *testing.T, now func() time.Time) *licenceHoldState {
	t.Helper()
	prev := licenceHold
	licenceHold = &licenceHoldState{now: now, jitter: func(time.Duration) time.Duration { return 0 }}
	t.Cleanup(func() { licenceHold = prev })
	return licenceHold
}

func refusingServer(t *testing.T, calls *atomic.Int32, status *atomic.Int32, body, retryAfter string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if int(status.Load()) != http.StatusOK && retryAfter != "" {
			w.Header().Set("Retry-After", retryAfter)
		}
		w.WriteHeader(int(status.Load()))
		if int(status.Load()) == http.StatusOK {
			_, _ = w.Write([]byte(`{"message":"ok"}`))
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestLicenceRefusalHoldsEveryRequestUntilTheHintPasses(t *testing.T) {
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	withFreshLicenceHold(t, func() time.Time { return now })
	var calls, status atomic.Int32
	status.Store(http.StatusPaymentRequired)
	srv := refusingServer(t, &calls, &status, `{"error":"This host is read-only","code":"host_read_only","retry_after_seconds":21600}`, "21600")
	c := newTestClient(t, srv.URL)

	_, err := c.Ping(context.Background(), nil)
	var refused *LicenceRefusedError
	if !errors.As(err, &refused) || refused.Code != "host_read_only" || refused.RetryAfter != 6*time.Hour {
		t.Fatalf("first ping: %v", err)
	}
	if got := LicenceHoldRemaining(); got != 6*time.Hour {
		t.Fatalf("hold after the refusal: %v", got)
	}

	started := time.Now()
	if _, err := c.Ping(context.Background(), nil); !errors.Is(err, ErrLicenceHeld) {
		t.Fatalf("second ping: %v", err)
	}
	if _, err := newTestClient(t, srv.URL).GetIntegrationStatus(context.Background()); !errors.Is(err, ErrLicenceHeld) {
		t.Fatalf("another client's request while held: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("requests that reached the server: %d, want 1", calls.Load())
	}
	if took := time.Since(started); took > time.Second {
		t.Fatalf("held requests took %v; they must fail without retries", took)
	}

	now = now.Add(6*time.Hour + time.Second)
	status.Store(http.StatusOK)
	if _, err := c.Ping(context.Background(), nil); err != nil {
		t.Fatalf("ping after the hold passed: %v", err)
	}
	if LicenceHoldRemaining() != 0 || licenceHold.refusals != 0 {
		t.Fatalf("hold not lifted by an accepted check-in: %v, %d refusals", LicenceHoldRemaining(), licenceHold.refusals)
	}
}

func TestRetryLicenceNowLetsOneRequestThrough(t *testing.T) {
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	withFreshLicenceHold(t, func() time.Time { return now })
	var calls, status atomic.Int32
	status.Store(http.StatusPaymentRequired)
	srv := refusingServer(t, &calls, &status, `{"error":"Licence host limit reached","code":"host_limit_reached"}`, "3600")
	c := newTestClient(t, srv.URL)

	_, _ = c.Ping(context.Background(), nil)
	RetryLicenceNow()
	if _, err := c.Ping(context.Background(), nil); errors.Is(err, ErrLicenceHeld) {
		t.Fatal("a requested retry was held back")
	}
	if calls.Load() != 2 {
		t.Fatalf("requests that reached the server: %d, want 2", calls.Load())
	}
	if LicenceHoldRemaining() != time.Hour {
		t.Fatalf("hold after the second refusal: %v", LicenceHoldRemaining())
	}
}

func TestLicenceHoldDurations(t *testing.T) {
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	h := withFreshLicenceHold(t, func() time.Time { return now })
	for i, want := range []time.Duration{6 * time.Hour, 12 * time.Hour, 24 * time.Hour, 24 * time.Hour} {
		if got := h.refused(0).Sub(now); got != want {
			t.Errorf("refusal %d without a hint: %v, want %v", i+1, got, want)
		}
	}
	if got := h.refused(time.Second).Sub(now); got != licenceHoldFloor {
		t.Errorf("hint below the floor: %v", got)
	}
	if got := h.refused(90 * 24 * time.Hour).Sub(now); got != licenceHoldMax {
		t.Errorf("hint above the cap: %v", got)
	}
	if got := h.refused(2 * time.Hour).Sub(now); got != 2*time.Hour {
		t.Errorf("hint in range: %v", got)
	}
}

func TestOnlyWholeHostRefusalsStartTheHold(t *testing.T) {
	now := time.Now()
	withFreshLicenceHold(t, func() time.Time { return now })
	h := http.Header{}
	for _, body := range []string{
		`{"error":"module not available in your plan","code":"module_not_available","module":"vuln"}`,
		`not json`,
		`{}`,
	} {
		if ObserveLicenceRefusal(http.StatusPaymentRequired, h, []byte(body)) != nil || LicenceHoldRemaining() != 0 {
			t.Errorf("402 %s started the hold", body)
		}
	}
	if ObserveLicenceRefusal(http.StatusServiceUnavailable, h, []byte(`{"code":"host_read_only"}`)) != nil {
		t.Error("a 503 started the hold")
	}
	if e := ObserveLicenceRefusal(http.StatusPaymentRequired, h, []byte(`{"error":"x","code":"module_limit_reached"}`)); e == nil || LicenceHoldRemaining() != licenceHoldBase {
		t.Errorf("limit refusal from a server that sends no hint: %v, hold %v", e, LicenceHoldRemaining())
	}
}

func TestPatchAndRebootResultsAreSentWhileHeld(t *testing.T) {
	now := time.Now()
	h := withFreshLicenceHold(t, func() time.Time { return now })
	h.refused(6 * time.Hour)
	var calls, status atomic.Int32
	status.Store(http.StatusOK)
	srv := refusingServer(t, &calls, &status, "", "")
	c := newTestClient(t, srv.URL)

	if err := c.SendRebootStatus(context.Background(), "reboot-1", "completed", "", nil); err != nil {
		t.Fatalf("reboot status while held: %v", err)
	}
	if err := c.SendPatchRunItems(context.Background(), "run-1", nil); err != nil {
		t.Fatalf("patch items while held: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("results that reached the server: %d, want 2", calls.Load())
	}
	if LicenceHoldRemaining() == 0 {
		t.Fatal("a delivered result lifted the hold")
	}
}
