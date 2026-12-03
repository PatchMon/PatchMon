package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
)

type rejectionRow struct {
	at      *time.Time
	reason  *string
	message *string
}

func reportRejection(t *testing.T, d *database.DB, hostID string) rejectionRow {
	t.Helper()
	var r rejectionRow
	if err := d.RawQueryRow(context.Background(),
		`SELECT report_rejected_at, report_rejected_reason, report_rejected_message FROM hosts WHERE id = $1`, hostID).
		Scan(&r.at, &r.reason, &r.message); err != nil {
		t.Fatal(err)
	}
	return r
}

func packagesJSON(n int) string {
	var b strings.Builder
	b.WriteString(`[`)
	for i := range n {
		if i > 0 {
			b.WriteString(`,`)
		}
		fmt.Fprintf(&b, `{"name":"pkg-%06d","currentVersion":"1.0.%d","description":"%s"}`, i, i, strings.Repeat("d", 120))
	}
	b.WriteString(`]`)
	return b.String()
}

func postReport(t *testing.T, url string, host *models.Host, body string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-ID", host.ApiID)
	req.Header.Set("X-API-KEY", host.ApiKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %d bytes: %v (the client must be able to read the rejection)", len(body), err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestServeUpdate_OversizedBodyIsIdentifiableAndFlagsHostUntilNextReport(t *testing.T) {
	d, hosts := identityDB(t)
	host := newTestHost(t, hosts, "active")
	h := NewInstallHandler(hosts, store.NewSettingsStore(d), nil, store.NewReportStore(d), nil)

	const limit = 64 * 1024
	res := hostctx.NewConfigResolver(&config.Config{}, &config.ResolvedConfig{AgentUpdateBodyLimitBytes: limit}, nil)
	r := chi.NewRouter()
	r.With(middleware.BodyLimitFor(res, func(c *config.ResolvedConfig) int64 { return c.AgentUpdateBodyLimitBytes })).
		Post("/api/v1/hosts/update", h.ServeUpdate)
	srv := httptest.NewServer(r)
	defer srv.Close()
	url := srv.URL + "/api/v1/hosts/update"

	big := `{"packages":` + packagesJSON(9000) + `,"repositories":[],"osType":"debian","osVersion":"12","hostname":"big"}`
	if len(big) < 16*limit {
		t.Fatalf("test body is only %d bytes", len(big))
	}
	status, out := postReport(t, url, host, big)
	if status != http.StatusRequestEntityTooLarge || out["code"] != store.ReportRejectedBodyTooLarge {
		t.Fatalf("got %d %v, want 413 with code %s", status, out, store.ReportRejectedBodyTooLarge)
	}
	if out["limit_bytes"] != float64(limit) {
		t.Errorf("limit_bytes = %v, want %d", out["limit_bytes"], limit)
	}
	got := reportRejection(t, d, host.ID)
	if got.at == nil || got.reason == nil || *got.reason != store.ReportRejectedBodyTooLarge || got.message == nil || !strings.Contains(*got.message, "AGENT_UPDATE_BODY_LIMIT") {
		t.Fatalf("host flag after the refusal = %+v", got)
	}

	hostnameOnly := `{"sections":["hostname"],"hostname":"small","osType":"debian","osVersion":"12"}`
	if status, out := postReport(t, url, host, hostnameOnly); status != http.StatusOK {
		t.Fatalf("hostname-only report: %d %v", status, out)
	}
	if reportRejection(t, d, host.ID).at == nil {
		t.Fatal("a report without packages cleared the flag, but the package list is still stale")
	}

	small := `{"packages":[{"name":"bash","currentVersion":"5.2"}],"repositories":[],"osType":"debian","osVersion":"12","hostname":"small"}`
	if status, out := postReport(t, url, host, small); status != http.StatusOK {
		t.Fatalf("accepted report: %d %v", status, out)
	}
	if got := reportRejection(t, d, host.ID); got.at != nil || got.reason != nil || got.message != nil {
		t.Fatalf("flag after an accepted report = %+v, want cleared", got)
	}
}

func TestServeUpdate_TooManyPackagesIs413AndKeepsFirstRefusalTime(t *testing.T) {
	d, hosts := identityDB(t)
	host := newTestHost(t, hosts, "active")
	h := NewInstallHandler(hosts, store.NewSettingsStore(d), nil, store.NewReportStore(d), nil)
	srv := httptest.NewServer(http.HandlerFunc(h.ServeUpdate))
	defer srv.Close()

	body := `{"packages":` + packagesJSON(maxReportPackages+1) + `,"repositories":[],"osType":"debian","osVersion":"12","hostname":"many"}`
	status, out := postReport(t, srv.URL, host, body)
	if status != http.StatusRequestEntityTooLarge || out["code"] != store.ReportRejectedTooManyPackages {
		t.Fatalf("got %d %v, want 413 with code %s", status, out, store.ReportRejectedTooManyPackages)
	}
	first := reportRejection(t, d, host.ID)
	if first.at == nil || *first.reason != store.ReportRejectedTooManyPackages {
		t.Fatalf("host flag = %+v", first)
	}

	entered, err := hosts.MarkReportRejected(context.Background(), host.ID, store.ReportRejectedBodyTooLarge, "again", first.at.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	again := reportRejection(t, d, host.ID)
	if entered || !again.at.Equal(*first.at) || *again.reason != store.ReportRejectedBodyTooLarge {
		t.Fatalf("second refusal: entered=%v row=%+v, want the first time kept and the latest reason", entered, again)
	}
}
