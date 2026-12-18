package commands

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"patchmon-agent/internal/client"
)

func TestRefusedHandshakeHoldsTheWebSocketLoop(t *testing.T) {
	t.Cleanup(client.RetryLicenceNow)
	client.RetryLicenceNow()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "21600")
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"error":"This host is read-only","code":"host_read_only","retry_after_seconds":21600}`))
	}))
	defer srv.Close()
	_, resp, err := newWSDialer(false).Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/agents/ws", nil)
	if err == nil {
		t.Fatal("dial succeeded against a server that refuses the upgrade")
	}
	var refused *client.LicenceRefusedError
	if !errors.As(wsDialError(resp, err), &refused) || refused.Code != "host_read_only" {
		t.Fatalf("handshake error: %v", wsDialError(nil, err))
	}
	if got := client.LicenceHoldRemaining(); got < 6*time.Hour || got > 7*time.Hour {
		t.Fatalf("hold after a refused handshake: %v", got)
	}
	if err := runCheckIn(context.Background(), false); !errors.Is(err, client.ErrLicenceHeld) {
		t.Fatalf("check-in while held: %v", err)
	}
}

func TestWaitOutLicenceHoldSleepsUntilTheHoldEnds(t *testing.T) {
	left := 70 * time.Second
	var slept []time.Duration
	waitOutLicenceHold(func() time.Duration { return left }, func(d time.Duration) {
		slept = append(slept, d)
		left -= d
	})
	if len(slept) != 3 || slept[0] != wsLicenceHoldPoll || slept[2] != 10*time.Second {
		t.Fatalf("sleeps: %v", slept)
	}
	waitOutLicenceHold(func() time.Duration { return 0 }, func(time.Duration) { t.Fatal("slept with no hold") })
}
