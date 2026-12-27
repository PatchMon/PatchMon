package store

import (
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestAlertDaysStartAtMidnightInTheTimeZone(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	if _, err := d.Exec(t.Context(), `INSERT INTO alerts (id, type, severity, title, message, created_at, updated_at, resolved_at) VALUES
		('a', 't', 'error', 't', 'm', '2026-10-24 18:29:59', NOW(), '2026-10-24 18:30:00'), ('b', 't', 'error', 't', 'm', '2026-10-24 18:30:00', NOW(), NULL),
		('c', 't', 'error', 't', 'm', '2026-10-25 23:30:00', NOW(), NULL), ('old', 't', 'error', 't', 'm', '2026-08-01', NOW(), '2026-08-02')`); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	for tz, want := range map[string]map[string][2]int32{
		"Asia/Calcutta": {"2026-10-24": {1, 0}, "2026-10-25": {1, 1}, "2026-10-26": {1, 0}},
		"Europe/London": {"2026-10-24": {2, 1}, "2026-10-25": {1, 0}},
		"Europe/Kiev":   {"2026-10-24": {2, 1}, "2026-10-26": {1, 0}},
		"No/Zone":       {"2026-10-24": {2, 1}, "2026-10-25": {1, 0}},
	} {
		o, err := NewAlertsStore(d).Overview(t.Context(), tz, now)
		if err != nil || len(o.Days) != 30 || o.Days[29].Day != "2026-10-26" || o.Days[0].Day != "2026-09-27" {
			t.Fatalf("%s: %+v, %v", tz, o.Days, err)
		}
		for _, day := range o.Days {
			if got := [2]int32{day.Created, day.Resolved}; got != want[day.Day] || day.Error != day.Created {
				t.Errorf("%s, %s: %+v, want %v", tz, day.Day, day, want[day.Day])
			}
		}
	}
}

func TestAlertDaysWhereClocksChangeAtMidnight(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	if _, err := d.Exec(t.Context(), `INSERT INTO alerts (id, type, severity, title, message, created_at, updated_at) VALUES
		('before', 't', 'error', 't', 'm', '2026-09-06 03:59:59', NOW()), ('after', 't', 'error', 't', 'm', '2026-09-06 04:00:00', NOW()), ('late', 't', 'error', 't', 'm', '2026-09-07 02:59:59', NOW())`); err != nil {
		t.Fatal(err)
	}
	o, err := NewAlertsStore(d).Overview(t.Context(), "America/Santiago", time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int32{"2026-09-05": 1, "2026-09-06": 2}
	for i, day := range o.Days {
		if name := time.Date(2026, 8, 12+i, 0, 0, 0, 0, time.UTC).Format(time.DateOnly); day.Day != name || day.Created != want[name] {
			t.Errorf("day %d: %+v, want %s with %d", i, day, name, want[name])
		}
	}
}
