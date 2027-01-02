package fleet

import (
	"net/http"
	"testing"
	"time"
)

func TestAClockThatWasAheadForOneReportDoesNotSilenceTheMember(t *testing.T) {
	home, client, id := joined(t)
	const ahead = 30 * 24 * time.Hour
	clock.Add(int64(ahead))
	client.report()
	clock.Add(-int64(ahead))
	if row := client.current(); row.ReportNumber != 1 || row.NextAt.Time.Before(testUnit.now().Add(ahead-time.Hour)) {
		t.Fatalf("the report with the wrong clock: %+v", row)
	}
	client.send("", "")
	row := client.current()
	if wait := row.NextAt.Time.Sub(testUnit.now()); row.ReportNumber != 2 || wait > 2*reportEvery {
		t.Fatalf("number %d, next in %v", row.ReportNumber, wait)
	}
	home.wantStatus(id, statusOK)

	client.exec(`UPDATE msp_fleet_homes SET next_at = $1`, testUnit.now().Add(maxReportEvery))
	client.send("", "")
	if got := client.current().ReportNumber; got != 2 {
		t.Errorf("a report that waits an hour was sent early: number %d", got)
	}
}

func TestANoticeThatFailsKeepsTheReasonOfTheRefusal(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	unknown, _ := newJoinCode(home.host)
	if out := client.join(unknown); out.code() != "code_refused" {
		t.Fatalf("%d %s", out.status, out.body)
	}
	before := client.must(200, "GET", "/fleet-membership", nil).get("join_error.at")
	stillRefused := func(when string, failures int) {
		t.Helper()
		v := client.must(200, "GET", "/fleet-membership", nil)
		if v.get("join_error.code") != "code_refused" || v.get("join_error.at") != before {
			t.Errorf("%s: %s", when, v.body)
		}
		if n := client.count(`SELECT failures FROM msp_fleet_homes WHERE token_enc IS NOT NULL`); n != failures {
			t.Errorf("%s: %d failed notices, want %d", when, n, failures)
		}
	}
	home.intercept(func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
		w.WriteHeader(http.StatusTooManyRequests)
	})
	client.report()
	stillRefused("the home is busy", 1)
	home.goDown()
	client.report()
	stillRefused("the home is down", 2)
}

func TestTheSpreadStaysWithinTheLimits(t *testing.T) {
	for asked, around := range map[int]time.Duration{0: minReportEvery, 60: minReportEvery, 300: 5 * time.Minute, 3600: maxReportEvery, 86400: maxReportEvery} {
		seen := map[time.Duration]bool{}
		for range 500 {
			d := reportWait(asked)
			if d < minReportEvery || d > maxReportEvery || d < around*9/10 || d > around*11/10 {
				t.Fatalf("asked for %d seconds, waits %v", asked, d)
			}
			seen[d] = true
		}
		if len(seen) < 100 {
			t.Errorf("asked for %d seconds: only %d different waits", asked, len(seen))
		}
	}
}
