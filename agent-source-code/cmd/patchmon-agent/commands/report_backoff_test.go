package commands

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/pkg/models"
)

func withFreshReportBackoff(t *testing.T, now func() time.Time) {
	t.Helper()
	prev := reportBackoff
	reportBackoff = &reportSizeBackoff{now: now}
	t.Cleanup(func() { reportBackoff = prev })
}

func TestOversizedPartialIsSentOnceAndHeldNextTick(t *testing.T) {
	var uploads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		uploads.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		_, _ = w.Write([]byte(`{"error":"Report exceeds the 5mb AGENT_UPDATE_BODY_LIMIT.","code":"report_body_too_large","limit_bytes":5242880}`))
	}))
	defer srv.Close()

	m, _ := newHostIDFixture(t, "", nil)
	m.GetConfig().PatchmonServer = srv.URL
	if err := m.LoadCredentials(); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	withFreshReportBackoff(t, func() time.Time { return now })
	payload := &models.ReportPayload{Packages: []models.Package{{Name: "a", CurrentVersion: "1"}}}
	httpClient := client.New(m, logger)

	fullSent, err := sendMainSections(context.Background(), httpClient, payload, []string{models.SectionPackages})
	if !isReportTooLarge(err) {
		t.Fatalf("err = %v, want a report-too-large error", err)
	}
	if fullSent || uploads.Load() != 1 {
		t.Fatalf("uploads = %d, fullSent = %v; a size refusal must not fall back to the larger full report", uploads.Load(), fullSent)
	}

	now = now.Add(30 * time.Minute)
	if _, err := sendMainSections(context.Background(), httpClient, payload, []string{models.SectionPackages}); !errors.Is(err, errReportHeld) {
		t.Fatalf("second tick err = %v, want it held back", err)
	}
	if uploads.Load() != 1 {
		t.Fatalf("uploads = %d after a held tick, want 1", uploads.Load())
	}

	now = now.Add(31 * time.Minute)
	if _, err := sendMainSections(context.Background(), httpClient, payload, []string{models.SectionPackages}); !isReportTooLarge(err) {
		t.Fatalf("after the hold err = %v, want one more attempt", err)
	}
	if uploads.Load() != 2 {
		t.Fatalf("uploads = %d after the hold expired, want 2", uploads.Load())
	}
}

func TestBusyServerGetsThePartialReportOnce(t *testing.T) {
	var uploads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		uploads.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"The server is busy with other large requests. Try again later."}`))
	}))
	defer srv.Close()

	m, _ := newHostIDFixture(t, "", nil)
	m.GetConfig().PatchmonServer = srv.URL
	if err := m.LoadCredentials(); err != nil {
		t.Fatal(err)
	}
	withFreshReportBackoff(t, time.Now)
	payload := &models.ReportPayload{Packages: []models.Package{{Name: "a", CurrentVersion: "1"}}}
	for tick := int32(1); tick <= 2; tick++ {
		fullSent, err := sendMainSections(context.Background(), client.New(m, logger), payload, []string{models.SectionPackages})
		if !errors.Is(err, client.ErrServerBusy) || !strings.Contains(err.Error(), "The server is busy") || fullSent || uploads.Load() != tick {
			t.Fatalf("tick %d: err = %v, fullSent = %v, %d uploads", tick, err, fullSent, uploads.Load())
		}
	}
}

func TestReportBackoffDoublesToACapAndClearsOnDelivery(t *testing.T) {
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	withFreshReportBackoff(t, func() time.Time { return now })
	tooLarge := &client.ReportTooLargeError{Message: "too large"}

	want := []time.Duration{time.Hour, 2 * time.Hour, 4 * time.Hour, 8 * time.Hour, 12 * time.Hour, 12 * time.Hour, 12 * time.Hour}
	for i, w := range want {
		reportBackoff.observe(tooLarge)
		if got := reportBackoff.until.Sub(now); got != w {
			t.Fatalf("refusal %d: hold = %v, want %v", i+1, got, w)
		}
	}

	reportBackoff.observe(errors.New("connection refused"))
	if reportBackoff.heldError() == nil {
		t.Fatal("an unrelated failure lifted the hold")
	}
	reportBackoff.observe(nil)
	if err := reportBackoff.heldError(); err != nil {
		t.Fatalf("hold survived a delivered report: %v", err)
	}
}
