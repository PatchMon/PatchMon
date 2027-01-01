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

func TestMissingLimitKeysAreUnlimited(t *testing.T) {
	l := scanLimits{scanned: 1000}
	if got := l.hostLimitReason(db.ListVulnHostStatesRow{}, 1000); got != "" {
		t.Fatalf("no pmvas or pmvas_scans_day key: %q", got)
	}
	onlyHost := scanLimits{host: 25, hasHost: true, scanned: 3}
	if got := onlyHost.hostLimitReason(db.ListVulnHostStatesRow{HasSlot: true, Scanned: true}, 50); got != "" {
		t.Fatalf("pack without pmvas_scans_day limited the day: %q", got)
	}
}

func TestLimitValueFollowsTheReason(t *testing.T) {
	l := scanLimits{host: 25, hasHost: true, day: 1, hasDay: true}
	if l.value(skipHostLimit) != 25 || l.value(skipDailyLimit) != 1 {
		t.Fatalf("values %d %d", l.value(skipHostLimit), l.value(skipDailyLimit))
	}
	row := hostRow(db.ListVulnHostStatesRow{HostID: "h"}, 0, skipHostLimit, 25)
	if row["limit_reason"] != skipHostLimit || row["limit_value"] != 25 {
		t.Fatalf("row %v", row)
	}
	row = hostRow(db.ListVulnHostStatesRow{HostID: "h"}, 0, "", 25)
	if row["limit_reason"] != nil || row["limit_value"] != nil {
		t.Fatalf("row without a reason %v", row)
	}
}

func TestCountedMacNeverNeedsAPlace(t *testing.T) {
	full := scanLimits{host: 25, hasHost: true, scanned: 25}
	if got := full.hostLimitReason(db.ListVulnHostStatesRow{CountedMac: true}, 0); got != "" {
		t.Fatalf("a Mac already counted in the allowance was refused: %q", got)
	}
	if got := full.hostLimitReason(db.ListVulnHostStatesRow{}, 0); got != skipHostLimit {
		t.Fatalf("a Linux host past the combined allowance: %q", got)
	}
}
