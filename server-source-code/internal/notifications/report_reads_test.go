package notifications

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestAReportReadsALimitedAmount(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	build := func(ctx context.Context, section string) (string, error) {
		_, html, _, err := BuildScheduledReport(ctx, d, "Alerts", []byte(`{"sections":["`+section+`"]}`), ReportBranding{})
		return html, err
	}
	for _, c := range []struct {
		alerts  int
		refused bool
	}{{1000, false}, {5000, true}} {
		if _, err := d.Exec(t.Context(), `INSERT INTO alerts (id, type, severity, title, message, is_active, updated_at) SELECT i, 't', 'error', 'Disk full', repeat('x', 10000), true, NOW() FROM generate_series(1, $1::int) i ON CONFLICT DO NOTHING`, c.alerts); err != nil {
			t.Fatal(err)
		}
		html, err := build(t.Context(), "open_alerts")
		if errors.Is(err, ErrReportTooLarge) != c.refused || strings.Contains(html, "Disk full") == c.refused {
			t.Errorf("%d alerts: %v, %d bytes", c.alerts, err, len(html))
		}
	}
	if _, err := build(t.Context(), "hosts_offline"); err != nil {
		t.Errorf("a report without alerts: %v", err)
	}
	oneReport <- struct{}{}
	defer func() { <-oneReport }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := build(ctx, "hosts_offline"); !errors.Is(err, context.Canceled) {
		t.Errorf("a report beside another one: %v", err)
	}
}
