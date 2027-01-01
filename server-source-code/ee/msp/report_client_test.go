package msp_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
)

func (r *rig) secondGroup(w *world) string {
	second := &owner{mark: "secondmark"}
	w.group(r, second)
	r.insert("msp_client_groups", map[string]any{"host_group_id": second.groupID, "client_id": r.alpha.clientID})
	return second.groupID
}

func storedReport(r *rig, id string) (def notifications.ReportDefinition) {
	r.t.Helper()
	var raw []byte
	if err := r.d.RawQueryRow(context.Background(), `SELECT definition FROM scheduled_reports WHERE id = $1`, id).Scan(&raw); err != nil {
		r.t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &def); err != nil {
		r.t.Fatal(err)
	}
	return def
}

func runStoredReport(r *rig, id string) (note string, err error) {
	r.t.Helper()
	task, err := queue.NewScheduledReportRunTask(queue.ScheduledReportRunPayload{ReportID: id}, time.Now())
	if err != nil {
		r.t.Fatal(err)
	}
	err = queue.NewScheduledReportRunHandler(r.d, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil))).ProcessTask(context.Background(), task)
	if scan := r.d.RawQueryRow(context.Background(), `SELECT COALESCE(error_message, '') FROM scheduled_report_runs WHERE scheduled_report_id = $1 ORDER BY created_at DESC LIMIT 1`, id).Scan(&note); scan != nil {
		r.t.Fatal(scan)
	}
	return note, err
}

func TestAReportStopsWhenItsGroupsLeaveItsClient(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	w, _, _ := seedAll(r)
	second := r.secondGroup(w)
	toBeta := func(group string) func() {
		return func() {
			r.exec(`UPDATE msp_client_groups SET client_id = $1 WHERE host_group_id = $2`, r.beta.clientID, group)
		}
	}
	// In this order: each change builds on the state the one before it left.
	for _, c := range []struct {
		name   string
		groups []string
		change func()
		sent   bool
	}{
		{"one of two groups is deleted", []string{r.alpha.groupID, "gone"}, func() {}, true},
		{"one group goes to another client", []string{r.alpha.groupID, second}, toBeta(second), false},
		{"its only group goes to another client", []string{r.alpha.groupID}, toBeta(r.alpha.groupID), false},
		{"its only group becomes internal", []string{r.alpha.groupID}, func() { r.exec(`DELETE FROM msp_client_groups WHERE host_group_id = $1`, r.alpha.groupID) }, false},
		{"its only group is deleted", []string{second}, func() { r.exec(`DELETE FROM host_groups WHERE id = $1`, second) }, false},
	} {
		groups, _ := json.Marshal(c.groups)
		def, err := notifications.SetReportClient(t.Context(), r.d, []byte(`{"sections":["hosts_offline"],"host_group_ids":`+string(groups)+`}`))
		if err != nil || !notifications.ReportHasClient(def) {
			t.Fatal(c.name, string(def), err)
		}
		c.change()
		_, html, out, err := notifications.BuildScheduledReport(t.Context(), r.d, "R", def, notifications.ReportBranding{})
		if c.sent != (err == nil) || !c.sent && (!errors.Is(err, notifications.ErrReportClientChanged) || html+out != "") {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestAReportStopsWhenItsClientIsDeleted(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	r.insert("scheduled_reports", map[string]any{"id": "old", "name": "old", "definition": `{"sections":["hosts_offline"],"host_group_ids":["` + r.alpha.groupID + `"]}`})
	if _, err := runStoredReport(r, "old"); err != nil {
		t.Fatal(err)
	}
	if got := storedReport(r, "old"); got.ClientID != r.alpha.clientID || len(got.HostGroupIDs) != 1 || len(got.Sections) != 1 {
		t.Fatalf("the first run stored %+v", got)
	}
	r.exec(`DELETE FROM msp_client_users WHERE client_id = $1`, r.alpha.clientID)
	r.exec(`DELETE FROM msp_clients WHERE id = $1`, r.alpha.clientID)
	if note, err := runStoredReport(r, "old"); !errors.Is(err, notifications.ErrReportClientChanged) || note != notifications.ErrReportClientChanged.Error() {
		t.Errorf("%q %v", note, err)
	}
	clientscope.Install(nil)
	defer clientscope.Install(r.hook)
	if _, err := runStoredReport(r, "old"); !errors.Is(err, notifications.ErrReportClientChanged) {
		t.Errorf("without the Enterprise code: %v", err)
	}
}

func TestSavingAReportStoresItsClient(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	staffToken := r.login(staff + "-admin")
	save := func(method, path, client string, groups ...string) string {
		list, _ := json.Marshal(groups)
		rec := r.do(staffToken, method, "/api/v1/notifications/scheduled-reports"+path, `{"name":"r","definition":{"client_id":"`+client+`","sections":["hosts_offline"],"host_group_ids":`+string(list)+`}}`)
		var answer struct {
			ID string `json:"id"`
		}
		if rec.Code >= 300 || json.Unmarshal(rec.Body.Bytes(), &answer) != nil {
			t.Fatalf("%s %v: %d %s", method, groups, rec.Code, rec.Body)
		}
		return answer.ID
	}
	id := save(http.MethodPost, "", r.beta.clientID, r.alpha.groupID)
	if got := storedReport(r, id).ClientID; got != r.alpha.clientID {
		t.Errorf("created for %q, want the client of its group", got)
	}
	save(http.MethodPut, "/"+id, r.alpha.clientID, r.alpha.groupID, r.beta.groupID)
	if got := storedReport(r, id).ClientID; got != "" {
		t.Errorf("groups of two clients: stored %q", got)
	}
	save(http.MethodPut, "/"+id, "", r.beta.groupID)
	r.exec(`UPDATE msp_client_groups SET client_id = $1 WHERE host_group_id = $2`, r.alpha.clientID, r.beta.groupID)
	for _, groups := range []string{`"` + r.beta.groupID + `","` + r.beta.groupID + `"`, `"` + r.beta.groupID + `","gone"`, `"","` + r.beta.groupID + `"`} {
		same := `{"name":"renamed","definition":{"sections":["hosts_offline"],"host_group_ids":[` + groups + `]}}`
		if rec := r.do(staffToken, http.MethodPut, "/api/v1/notifications/scheduled-reports/"+id, same); rec.Code != http.StatusConflict || storedReport(r, id).ClientID != r.beta.clientID {
			t.Errorf("saved again with %s after the group moved: %d %s, stored %q", groups, rec.Code, rec.Body, storedReport(r, id).ClientID)
		}
	}
	save(http.MethodPut, "/"+id, "", r.alpha.groupID)
	if got := storedReport(r, id).ClientID; got != r.alpha.clientID {
		t.Errorf("other groups were chosen: stored %q", got)
	}
	r.exec(`UPDATE msp_client_groups SET client_id = $1 WHERE host_group_id = $2`, r.beta.clientID, r.beta.groupID)
	save(http.MethodPut, "/"+id, "", r.beta.groupID)
	if rec := r.do(staffToken, http.MethodPut, "/api/v1/notifications/scheduled-reports/"+id, `{"enabled":false}`); rec.Code != http.StatusOK || storedReport(r, id).ClientID != r.beta.clientID {
		t.Errorf("a change of something else: %d, stored %q", rec.Code, storedReport(r, id).ClientID)
	}
}

func TestAClientIsNotToldThereIsNothingWhenAReadFails(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	if _, _, err := r.report(everySection, r.alpha.groupID); err != nil {
		t.Fatal(err)
	}
	for section, table := range map[string]string{"recent_patch_runs": "patch_runs", "hosts_by_updates": "host_packages", "top_security_packages": "host_packages", "open_alerts": "alerts", "compliance_summary": "compliance_scans"} {
		t.Run(section, func(t *testing.T) {
			tx, err := r.d.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			if _, err := tx.Exec(t.Context(), "LOCK TABLE "+table+" IN ACCESS EXCLUSIVE MODE"); err != nil {
				t.Fatal(err)
			}
			stop := make(chan struct{})
			defer close(stop)
			go func() {
				for {
					select {
					case <-stop:
						return
					case <-time.After(50 * time.Millisecond):
						_, _ = r.d.Exec(context.Background(), `SELECT pg_cancel_backend(pid) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`)
					}
				}
			}()
			if html, _, err := r.report([]string{section}, r.alpha.groupID); err == nil || html != "" || !strings.Contains(err.Error(), section) {
				t.Errorf("%v %.200s", err, html)
			}
		})
	}
	if _, _, err := r.report(everySection, r.alpha.groupID); err != nil {
		t.Errorf("after the locks: %v", err)
	}
}

func TestAHostThatMovesDuringTheBuildStopsTheReport(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	var move func()
	msp.OnQuery(r.hook, func(sql string) {
		if move != nil && strings.Contains(sql, "GetHostIDsByGroup") {
			f := move
			move = nil
			f()
		}
	})
	w, _, _ := seedAll(r)
	host := r.alpha.hosts[0]
	move = func() {
		r.exec(`DELETE FROM host_group_memberships WHERE host_id = $1`, host)
		w.join(r, host, r.beta.groupID)
	}
	if html, _, err := r.report([]string{"open_alerts"}, r.alpha.groupID); err == nil || html != "" {
		t.Errorf("the host moved and the report was built: %v", err)
	}
	if html, _, err := r.report([]string{"hosts_offline"}, r.alpha.groupID); err != nil || strings.Contains(html, host) {
		t.Errorf("the next one: %v", err)
	}
}

func TestReleaseNoticesAreNotInAClientsReport(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	for _, kind := range []string{"server_update", "agent_update"} {
		r.insert("alerts", map[string]any{"id": uuid.NewString(), "type": kind, "severity": "informational", "title": "noticemark", "message": "", "updated_at": time.Now().UTC()})
	}
	html, rows, err := r.report([]string{"open_alerts"}, r.alpha.groupID)
	if err != nil || strings.Contains(html, "noticemark") || fmt.Sprint(rows["open_alerts"][0]) != "[total 0]" {
		t.Errorf("%v %v", rows, err)
	}
	if html, _, err = r.report([]string{"open_alerts"}, r.alpha.groupID, r.beta.groupID); err != nil || !strings.Contains(html, "noticemark") {
		t.Errorf("a report for staff: %v", err)
	}
}

func TestReportsLeaveRoomForTheClientsUsers(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	_, _, done, err := r.hook.OpenReport(t.Context(), r.d, r.alpha.clientID)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	short, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, _, _, err := r.hook.OpenReport(short, r.d, r.beta.clientID); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a second report at the same time: %v", err)
	}
	if rec := r.do(r.alpha.token, http.MethodGet, "/api/v1/dashboard/hosts?limit=5", ""); rec.Code != http.StatusOK {
		t.Errorf("the client's page: %d", rec.Code)
	}
}

func TestOlderReportsGetTheirClientBeforeTheyRun(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	w, _, _ := seedAll(r)
	second := r.secondGroup(w)
	groups := `"host_group_ids":["` + r.alpha.groupID + `","` + second + `"]`
	for id, def := range map[string]string{
		"clean":          `{"sections":["hosts_offline"],` + groups + `}`,
		"text version":   `{"version":"1",` + groups + `}`,
		"text row limit": `{"limits":{"top_hosts":"20"},` + groups + `}`,
		"half a row":     `{"limits":{"top_hosts":20.5},"other":"<&>",` + groups + `}`,
		"switched off":   `{` + groups + `}`,
		"for staff":      `{"host_group_ids":["` + r.alpha.groupID + `","` + r.beta.groupID + `"]}`,
		"no groups":      `{}`,
		"unreadable":     `{"host_group_ids":"x"}`,
	} {
		r.insert("scheduled_reports", map[string]any{"id": id, "name": id, "definition": def, "enabled": id != "switched off"})
	}
	queue.RehydrateScheduledReports(asynq.NewClient(asynq.RedisClientOpt{Addr: miniredis.RunT(t).Addr()}), r.d, nil, nil)
	r.exec(`UPDATE msp_client_groups SET client_id = $1 WHERE host_group_id = $2`, r.beta.clientID, second)
	r.exec(`UPDATE scheduled_reports SET enabled = true`)
	for _, id := range []string{"clean", "text version", "text row limit", "half a row", "switched off"} {
		if _, err := runStoredReport(r, id); !errors.Is(err, notifications.ErrReportClientChanged) {
			t.Errorf("%s: %v", id, err)
		}
	}
	for _, id := range []string{"for staff", "no groups"} {
		if _, err := runStoredReport(r, id); err != nil || storedReport(r, id).ClientID != "" {
			t.Errorf("%s: %v", id, err)
		}
	}
	if _, err := runStoredReport(r, "unreadable"); !errors.Is(err, notifications.ErrReportScopeUnreadable) {
		t.Errorf("unreadable: %v", err)
	}
}

func TestChangingSomethingElseKeepsAClientStoredMeanwhile(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	stored := `{"client_id":"` + r.alpha.clientID + `","host_group_ids":["` + r.alpha.groupID + `"]}`
	r.insert("scheduled_reports", map[string]any{"id": "r", "name": "r", "definition": stored})
	row, err := r.d.Queries.GetScheduledReportByID(t.Context(), "r")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.d.Queries.UpdateScheduledReport(t.Context(), db.UpdateScheduledReportParams{ID: "r", Name: "renamed", CronExpr: row.CronExpr, Enabled: true, DestinationIds: row.DestinationIds, Timezone: "UTC"}); err != nil {
		t.Fatal(err)
	}
	if got := storedReport(r, "r"); got.ClientID != r.alpha.clientID || len(got.HostGroupIDs) != 1 {
		t.Errorf("stored %+v", got)
	}
}
