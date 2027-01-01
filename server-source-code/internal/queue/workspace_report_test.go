package queue

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"

	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestAReportContainsOnlyItsOwnWorkspace(t *testing.T) {
	const beta = "beta.example.test"
	got := map[string][]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got[r.URL.Path] = append(got[r.URL.Path], string(b))
	}))
	defer srv.Close()
	prev := outboundClient
	outboundClient = func(_ context.Context, d time.Duration) *http.Client { return &http.Client{Timeout: d} }
	defer func() { outboundClient = prev }()
	dbs := map[string]*database.DB{}
	names := map[string]string{"": "mainmark", wsAcme: "acmemark", beta: "betamark"}
	for host, m := range names {
		d := pgtest.OpenEmpty(t)
		dbs[host] = d
		for _, q := range []string{
			`INSERT INTO install_state (id, setup_completed_at) VALUES (1, NOW())`,
			`INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, last_update, created_at, updated_at) VALUES ('h', '` + m + `-host', 'debian', '12', 'active', 'a', 'a', NOW(), NOW(), NOW())`,
			`INSERT INTO compliance_profiles (id, name, type, updated_at) VALUES ('p', '` + m + `-profile', 'openscap', NOW())`,
			`INSERT INTO compliance_scans (id, host_id, profile_id, started_at, completed_at, status, total_rules, passed, failed, score, updated_at) VALUES ('s', 'h', 'p', NOW(), NOW(), 'completed', 10, 5, 5, 50, NOW())`,
			`INSERT INTO alerts (id, type, severity, title, message, metadata, updated_at) VALUES ('a', 'host_down', 'critical', '` + m + `-alert', '', '{"host_id":"h"}', NOW())`,
			`INSERT INTO notification_destinations (id, channel_type, display_name, config_encrypted) VALUES ('d', 'webhook', 'd', '{"url":"` + srv.URL + `/` + m + `"}')`,
			`INSERT INTO scheduled_reports (id, name, definition, destination_ids) VALUES ('rep', '` + m + `-report', '{"sections":["executive_summary","compliance_summary","hosts_offline","open_alerts","hosts_by_updates"]}', '["d"]')`,
		} {
			if _, err := d.Exec(t.Context(), q); err != nil {
				t.Fatal(err, q)
			}
		}
	}
	ws := hostctxtest.Workspaces(t, dbs, nil, workspaceEntry("a", wsAcme), workspaceEntry("b", beta))
	qc := asynq.NewClient(asynq.RedisClientOpt{Addr: miniredis.RunT(t).Addr()})
	defer func() { _ = qc.Close() }()
	mux := Mux(MuxOpts{DB: dbs[""], PoolCache: ws.Pools(), QueueClient: qc, Log: discardLog()})
	for range 2 {
		for _, host := range []string{"", wsAcme, beta} {
			task, err := NewScheduledReportRunTask(ScheduledReportRunPayload{ReportID: "rep", Host: host}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err := mux.ProcessTask(t.Context(), task); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, own := range names {
		if len(got["/"+own]) != 2 {
			t.Errorf("%s got %d reports, want 2", own, len(got["/"+own]))
		}
		for _, body := range got["/"+own] {
			for _, mark := range names {
				if strings.Contains(body, mark) != (mark == own) {
					t.Errorf("the report of %s: contains %s is %v", own, mark, mark != own)
				}
			}
		}
	}
}
