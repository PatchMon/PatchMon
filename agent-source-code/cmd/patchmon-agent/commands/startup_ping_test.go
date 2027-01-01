package commands

import (
	"encoding/json"
	"testing"
	"time"

	"patchmon-agent/internal/system"
)

func TestTheStartupPingCarriesOnlyTheBootTime(t *testing.T) {
	if startupPing(nil) != nil {
		t.Error("without a boot time it must stay the empty heartbeat")
	}
	boot := time.Date(2027, 1, 1, 11, 3, 0, 0, time.UTC)
	got, err := json.Marshal(startupPing(&boot))
	if err != nil || string(got) != `{"hashes":{},"metrics":{"bootTime":"2027-01-01T11:03:00Z"}}` {
		t.Errorf("%s %v", got, err)
	}
}

func TestTheStartupPingAndTheReportAgreeOnTheBootTime(t *testing.T) {
	d := system.New(logger)
	alone, report := d.BootTime(), d.GetSystemInfo().BootTime
	if alone == nil || report == nil || alone.Sub(*report).Abs() > 30*time.Second {
		t.Errorf("startup %v, report %v", alone, report)
	}
}
