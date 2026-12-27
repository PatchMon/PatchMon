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
		hosts   int
		refused bool
	}{{100, false}, {900, true}} {
		if _, err := d.Exec(t.Context(), `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, notes, created_at, updated_at)
			SELECT i, 'web-01', 'debian', '12', 'active', i, i, repeat('n', 40000), NOW(), NOW() FROM generate_series(1, $1::int) i ON CONFLICT DO NOTHING`, c.hosts); err != nil {
			t.Fatal(err)
		}
		html, err := build(t.Context(), "hosts_by_updates")
		if errors.Is(err, ErrReportTooLarge) != c.refused || strings.Contains(html, "web-01") == c.refused {
			t.Errorf("%d hosts: %v, %d bytes", c.hosts, err, len(html))
		}
	}
	if _, err := build(t.Context(), "hosts_offline"); err != nil {
		t.Errorf("a report without notes: %v", err)
	}
	oneReport <- struct{}{}
	defer func() { <-oneReport }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := build(ctx, "hosts_offline"); !errors.Is(err, context.Canceled) {
		t.Errorf("a report beside another one: %v", err)
	}
}
