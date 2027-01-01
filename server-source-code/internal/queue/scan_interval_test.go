package queue

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func intervalHosts(t *testing.T, n int) *database.DB {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	for _, sql := range []string{
		fmt.Sprintf(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, compliance_enabled, compliance_on_demand_only, compliance_interval_sent)
			SELECT 'h' || n, 'h' || n, 'linux', '1', NOW(), 'h' || n, 'h' || n, true, false, 1440 FROM generate_series(1, %d) n`, n),
		`UPDATE policies SET settings = jsonb_set(settings, '{integrations,compliance_scan_interval_minutes}', '360') WHERE is_default`,
	} {
		if _, err := d.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func TestManyAgentsAreToldOverTime(t *testing.T) {
	for agents, want := range map[int]struct{ minutes, most int }{5: {1, 5}, 10: {1, 10}, 50: {60, 25}, 300: {60, 25}, 6000: {60, 150}} {
		t.Run(fmt.Sprint(agents), func(t *testing.T) {
			rows := make([]db.ListScanIntervalsToSendRow, agents)
			for i := range rows {
				rows[i].ApiID = fmt.Sprintf("patchmon_%d", i)
			}
			now, minutes := time.Unix(1798761600, 0), 0
			for ; len(rows) > 0; minutes++ {
				if minutes >= want.minutes {
					t.Fatalf("%d agents are still waiting after %d minutes", len(rows), minutes)
				}
				turn := map[string]bool{}
				for _, r := range scanIntervalTurn(rows, now.Add(time.Duration(minutes)*time.Minute)) {
					turn[r.ApiID] = true
				}
				if len(turn) > want.most {
					t.Errorf("minute %d tells %d agents", minutes, len(turn))
				}
				var left []db.ListScanIntervalsToSendRow
				for _, r := range rows {
					if !turn[r.ApiID] {
						left = append(left, r)
					}
				}
				rows = left
			}
			if agents > 100 && minutes < 15 {
				t.Errorf("%d agents were all told within %d minutes", agents, minutes)
			}
		})
	}
}

func TestOnePassAtATimeAndNoAgentTwice(t *testing.T) {
	d := intervalHosts(t, 8)
	rows, err := ScanIntervalsToSend(t.Context(), d, nil)
	if err != nil || len(rows) != 8 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	var mu sync.Mutex
	taken := 0
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			p := db.TakeScanIntervalsParams{}
			for _, r := range rows {
				p.HostIds, p.Minutes = append(p.HostIds, r.ID), append(p.Minutes, r.Minutes)
			}
			ids, err := d.Queries.TakeScanIntervals(context.Background(), p)
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			defer mu.Unlock()
			taken += len(ids)
		})
	}
	wg.Wait()
	if taken != 8 {
		t.Errorf("six senders took %d times for 8 agents", taken)
	}

	if _, err := d.Queries.ClaimPolicySchedulerLease(t.Context(), db.ClaimPolicySchedulerLeaseParams{Name: scanIntervalLease, Holder: "another server", TtlSeconds: 60}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(t.Context(), `UPDATE hosts SET compliance_interval_sending_at = NULL`); err != nil {
		t.Fatal(err)
	}
	reg := agentregistry.New()
	reg.Register("h1", false, "")
	left, err := ScanIntervalsPass(t.Context(), d, reg, "", time.Now())
	if err != nil || !left {
		t.Errorf("while another server has the pass: left %v, %v", left, err)
	}
}

func TestPassesForOneMinuteAreQueuedOnce(t *testing.T) {
	_, client, inspector := newMiniredisClient(t)
	at := time.Now().Add(5 * time.Minute).Truncate(time.Minute)
	for range 20 {
		if err := EnqueueScanIntervals(t.Context(), client, "a.example.test", at); err != nil {
			t.Fatal(err)
		}
	}
	if err := EnqueueScanIntervals(t.Context(), client, "b.example.test", at); err != nil {
		t.Fatal(err)
	}
	tasks, err := inspector.ListScheduledTasks(QueueContextWork)
	if err != nil || len(tasks) != 3 {
		t.Errorf("%d tasks, want this minute and the next for a, and one for b: %v", len(tasks), err)
	}
}

func TestAServerThatStopsWhileSendingLeavesNoWrongRecord(t *testing.T) {
	d := intervalHosts(t, 1)
	rows, err := ScanIntervalsToSend(t.Context(), d, nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	take := func() int {
		t.Helper()
		ids, err := d.Queries.TakeScanIntervals(t.Context(), db.TakeScanIntervalsParams{HostIds: []string{"h1"}, Minutes: []int32{360}})
		if err != nil {
			t.Fatal(err)
		}
		return len(ids)
	}
	if take() != 1 || take() != 0 {
		t.Error("a host being told must be taken once")
	}
	if rows, err = ScanIntervalsToSend(t.Context(), d, nil); err != nil || len(rows) != 1 {
		t.Errorf("the server stopped here, but the agent counts as told: %v", err)
	}
	if _, err := d.Exec(t.Context(), `UPDATE hosts SET compliance_interval_sending_at = NOW() - interval '61 seconds'`); err != nil {
		t.Fatal(err)
	}
	if take() != 1 {
		t.Error("another server does not take over")
	}
	if err := d.Queries.StopScanIntervalSend(t.Context(), "h1"); err != nil {
		t.Fatal(err)
	}
	if err := d.Queries.ConfirmScanIntervals(t.Context(), db.ConfirmScanIntervalsParams{HostIds: []string{"h1"}, Minutes: []int32{360}}); err != nil {
		t.Fatal(err)
	}
	if rows, err = ScanIntervalsToSend(t.Context(), d, nil); err != nil || len(rows) != 1 {
		t.Errorf("the connection ended during the send, but the agent counts as told: %v", err)
	}
}
