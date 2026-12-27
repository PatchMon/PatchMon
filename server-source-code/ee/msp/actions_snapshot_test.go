package msp_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hibiken/asynq"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const snapshotFirst = `[{"phase":"pre","kind":"guest_snapshot","on_failure":"%s","keep_days":3}]`

func TestAClientsRunKeepsTheSnapshotOfItsPolicy(t *testing.T) {
	x := newActors(t)
	x.window(true)
	x.r.exec(`INSERT INTO hypervisors (host_id, platform, platform_name, version, id_label, node_name, cluster_key, inventory_allowed, snapshots_allowed, reported_at)
		VALUES ($1, 'privatemark', 'privatemark', '9', 'privatemark', 'privatemark', 'privatemark', true, true, NOW())`, x.r.beta.hosts[0])
	x.r.exec(`INSERT INTO hypervisor_guests (id, node_host_id, external_id, name, kind, state, first_seen_at, last_seen_at) VALUES ('g', $1, '4242', 'privatemark', 'vm', 'running', NOW(), NOW())`, x.r.beta.hosts[0])
	x.r.exec(`INSERT INTO host_hypervisor_links (host_id, guest_id, method, trust, verified_by, pinned_external_id, created_at, updated_at) VALUES ($1, 'g', 'uuid', 'verified', 'proof', '4242', NOW(), NOW())`, x.host)
	for rule, want := range map[string]int{"continue": http.StatusOK, "block": http.StatusConflict} {
		x.r.exec(`UPDATE policies SET settings = settings || jsonb_build_object('actions', $1::jsonb)`, strings.Replace(snapshotFirst, "%s", rule, 1))
		for name, token := range map[string]string{"client": x.me, "staff": x.staff} {
			x.free()
			code, out, body := x.post(token, "/patching/trigger", `{"host_id":"`+x.host+`","patch_type":"patch_all"}`)
			if code != want {
				t.Errorf("%s, %s: %d %s", rule, name, code, body)
				continue
			}
			if node := strings.Contains(body, x.r.beta.hosts[0]) || strings.Contains(body, "4242"); node != (name == "staff") {
				t.Errorf("%s, %s: names the node or guest: %v, %s", rule, name, node, body)
			}
			says := map[string]string{"continue": `"message":"No snapshot can be taken now. Ask your provider."`, "block": `"message":"This host needs a snapshot before patching,`}[rule]
			if strings.Contains(body, says) != (name == "client") {
				t.Errorf("%s, %s: %s", rule, name, body)
			}
			if rule == "continue" {
				if got := x.value(`SELECT actions->0->>'kind' FROM patch_runs WHERE id = $1`, out["patch_run_id"]); got != "guest_snapshot" {
					t.Errorf("%s: the run's action is %q", name, got)
				}
			}
		}
	}
}

func TestTheWindowIsCheckedAgainAfterTheSnapshot(t *testing.T) {
	x := newActors(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	closed := handler.NewSchedulerPatchingHandler(x.r.d, &config.Config{}, nil, nil, nil, log).ClosedWindow
	runs := queue.NewRunPatchHandler(x.r.reg, store.NewPatchRunsStore(x.r.d), nil, nil, log).WithDefaultDB(x.r.d).WithClosedWindow(closed)
	steps := queue.NewRunStepsHandler(x.r.d, nil, x.r.reg, runs, nil, log)
	agent := x.connectAgent()
	patched := func(run string) bool {
		for {
			select {
			case m := <-agent:
				if strings.Contains(m, `"run_patch"`) && strings.Contains(m, run) {
					return true
				}
			case <-time.After(300 * time.Millisecond):
				return false
			}
		}
	}
	const refused = "cancelled: The host's maintenance window is closed. It opens on "
	for _, tc := range []struct {
		name, token   string
		open, outside bool
		snapshot      string
		retry         bool
		refused       bool
	}{
		{"closed after the snapshot", x.me, false, false, "succeeded", false, true},
		{"closed after a failed snapshot, patch anyway", x.me, false, false, "warned", false, true},
		{"a retry, closed after the snapshot", x.me, false, false, "succeeded", true, true},
		{"still open", x.me, true, false, "succeeded", false, false},
		{"may act outside", x.me, false, true, "succeeded", false, false},
		{"staff", x.staff, false, false, "succeeded", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x.window(true)
			x.outside(true)
			x.free()
			x.r.exec(`DELETE FROM guest_snapshots`)
			run := x.trigger(tc.token, x.host, "")
			if tc.retry {
				x.r.exec(`UPDATE patch_runs SET status = 'failed' WHERE id = $1`, run)
				_, out, body := x.post(tc.token, "/patching/runs/"+run+"/retry", `{}`)
				var ok bool
				if run, ok = out["patch_run_id"].(string); !ok {
					t.Fatal(body)
				}
			}
			x.r.exec(`UPDATE patch_runs SET status = 'running', phase = 'pre', dispatch_deadline = NULL, actions = $2::jsonb WHERE id = $1`, run, strings.Replace(snapshotFirst, "%s", "continue", 1))
			var snapshot any
			if tc.snapshot == "succeeded" {
				snapshot = "snap"
				x.r.exec(`INSERT INTO guest_snapshots (id, host_id, node_host_id, patch_run_id, run_id, host_name, node_name, external_id, kind, platform, id_label, identity, name, state, taken_at, delete_after, created_at)
					VALUES ('snap', $1, $2, $3, $3, 'h', 'n', '104', 'vm', 'p', 'ID', '{}', 'snap', 'present', NOW(), NOW() + interval '3 days', NOW())`, x.host, x.r.beta.hosts[0], run)
			}
			x.r.exec(`INSERT INTO patch_run_steps (id, patch_run_id, ordinal, kind, status, finished_at, snapshot_id) VALUES
				($1 || '1', $1, 1, 'guest_check', 'succeeded', NOW(), NULL), ($1 || '2', $1, 2, 'guest_snapshot', $2, NOW(), $3), ($1 || '3', $1, 3, 'health_check', 'pending', NULL, NULL)`, run, tc.snapshot, snapshot)
			x.window(tc.open)
			x.outside(tc.outside)
			payload, _ := json.Marshal(queue.RunStepsPayload{RunID: run})
			if err := steps.ProcessTask(t.Context(), asynq.NewTask(queue.TypeAdvanceRunSteps, payload)); err != nil {
				t.Fatal(err)
			}
			if got := patched(run); got == tc.refused {
				t.Errorf("the guest was told to patch: %v", got)
			}
			got := x.value(`SELECT status || ': ' || COALESCE(error_message, '') FROM patch_runs WHERE id = $1`, run)
			if strings.HasPrefix(got, refused) != tc.refused {
				t.Errorf("the run is %s", got)
			}
			if tc.snapshot != "succeeded" {
				return
			}
			if due := x.value(`SELECT delete_after <= NOW() FROM guest_snapshots`); (due == "true") != tc.refused {
				t.Errorf("the snapshot is due for deletion: %s", due)
			}
			if st := x.value(`SELECT status FROM patch_run_steps WHERE id = $1`, run+"3"); (st == "skipped") != tc.refused {
				t.Errorf("the last step is %s", st)
			}
		})
	}
}
