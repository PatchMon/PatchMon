package vuln

import (
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

func TestHostLimitReason(t *testing.T) {
	full := scanLimits{host: 2, hasHost: true, day: 1, hasDay: true, scanned: 2}
	cases := []struct {
		name   string
		l      scanLimits
		s      db.ListVulnHostStatesRow
		today  int
		reason string
	}{
		{"no limits", scanLimits{}, db.ListVulnHostStatesRow{}, 5, ""},
		{"new host past the host limit", full, db.ListVulnHostStatesRow{}, 0, skipHostLimit},
		{"host holding a slot", full, db.ListVulnHostStatesRow{HasSlot: true, Scanned: true}, 0, ""},
		{"room for another host", scanLimits{host: 3, hasHost: true, scanned: 2}, db.ListVulnHostStatesRow{}, 0, ""},
		{"daily limit used", full, db.ListVulnHostStatesRow{HasSlot: true, Scanned: true}, 1, skipDailyLimit},
		{"daily limit not used", full, db.ListVulnHostStatesRow{HasSlot: true, Scanned: true}, 0, ""},
	}
	for _, c := range cases {
		if got := c.l.hostLimitReason(c.s, c.today); got != c.reason {
			t.Errorf("%s: got %q, want %q", c.name, got, c.reason)
		}
	}
}

func TestLimitSkipIsNotAnError(t *testing.T) {
	body := limitSkip(skipDailyLimit, 1)
	if body["status"] != "skipped" || body["reason"] != "daily_limit" || body["limit"] != 1 {
		t.Fatalf("skip body %v", body)
	}
	if _, hasError := body["error"]; hasError {
		t.Fatalf("skip body carries an error: %v", body)
	}
	if optionalText("") != nil || optionalText("host_limit") != "host_limit" {
		t.Fatal("optionalText")
	}
}
