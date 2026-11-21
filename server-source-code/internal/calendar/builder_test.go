package calendar

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type fakeSource struct {
	runs    []db.CalendarPatchRunGroupsRow
	reports []db.CalendarScheduledReportsRow
	alerts  []db.CalendarAlertsRow
	jobs    []db.CalendarJobHistoryGroupsRow
	layers  []db.ListPolicyScheduleLayersRow
	members map[string][]string
	calls   []string
	lastRng store.CalendarRange
}

func (f *fakeSource) PatchRunGroups(_ context.Context, r store.CalendarRange) ([]db.CalendarPatchRunGroupsRow, error) {
	f.calls, f.lastRng = append(f.calls, "runs"), r
	return f.runs, nil
}
func (f *fakeSource) ApprovalDeadlineGroups(context.Context, store.CalendarRange) ([]db.CalendarApprovalDeadlineGroupsRow, error) {
	f.calls = append(f.calls, "deadlines")
	return nil, nil
}
func (f *fakeSource) RebootGroups(context.Context, store.CalendarRange) ([]db.CalendarRebootGroupsRow, error) {
	f.calls = append(f.calls, "reboots")
	return nil, nil
}
func (f *fakeSource) RolloutRings(context.Context, store.CalendarRange) ([]db.CalendarRolloutRingsRow, error) {
	f.calls = append(f.calls, "rings")
	return nil, nil
}
func (f *fakeSource) ScheduledReports(context.Context, store.CalendarRange) ([]db.CalendarScheduledReportsRow, error) {
	f.calls = append(f.calls, "reports")
	return f.reports, nil
}
func (f *fakeSource) JobHistoryGroups(context.Context, store.CalendarRange) ([]db.CalendarJobHistoryGroupsRow, error) {
	f.calls = append(f.calls, "jobs")
	return f.jobs, nil
}
func (f *fakeSource) Alerts(context.Context, store.CalendarRange) ([]db.CalendarAlertsRow, error) {
	f.calls = append(f.calls, "alerts")
	return f.alerts, nil
}
func (f *fakeSource) ScheduleLayers(context.Context) ([]db.ListPolicyScheduleLayersRow, error) {
	f.calls = append(f.calls, "layers")
	return f.layers, nil
}
func (f *fakeSource) DefaultPolicySettings(context.Context) (*db.GetDefaultPolicySettingsRow, error) {
	return nil, nil
}
func (f *fakeSource) HostGroupMemberships(context.Context) (map[string][]string, error) {
	return f.members, nil
}
func (f *fakeSource) HostNames(_ context.Context, ids []string) (map[string]string, error) {
	f.calls = append(f.calls, "host_names")
	out := map[string]string{}
	for _, id := range ids {
		out[id] = "name-" + id
	}
	return out, nil
}

var (
	testNow  = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	allPerms = &models.RolePermission{CanViewHosts: true, CanViewReports: true, CanViewDashboard: true, CanManageNotifications: true}
)

func newTestBuilder(src Source) *Builder {
	return NewBuilder(src).WithClock(func() time.Time { return testNow })
}

func weekQuery() Query {
	return Query{From: testNow.Add(-72 * time.Hour), To: testNow.Add(96 * time.Hour)}
}

func kindsOf(evs []Event) []Kind {
	var out []Kind
	for _, e := range evs {
		if !slices.Contains(out, e.Kind) {
			out = append(out, e.Kind)
		}
	}
	return out
}

func TestPermittedKindsFollowPermissions(t *testing.T) {
	cases := []struct {
		name  string
		perms *models.RolePermission
		env   Env
		want  []Kind
	}{
		{"hosts only", &models.RolePermission{CanViewHosts: true}, Env{AlertsEnabled: true},
			[]Kind{KindPolicyWindow, KindPatchRun, KindApprovalDeadline, KindReboot, KindRolloutRing}},
		{"reports with alerts off", &models.RolePermission{CanViewReports: true}, Env{}, []Kind{}},
		{"reports with alerts on", &models.RolePermission{CanViewReports: true}, Env{AlertsEnabled: true}, []Kind{KindAlert}},
		{"notifications only", &models.RolePermission{CanManageNotifications: true}, Env{}, []Kind{KindScheduledReport}},
		{"dashboard only", &models.RolePermission{CanViewDashboard: true}, Env{}, []Kind{KindServerJob}},
		{"dashboard in admin mode", &models.RolePermission{CanViewDashboard: true}, Env{AdminMode: true}, []Kind{}},
		{"nothing", &models.RolePermission{}, Env{AlertsEnabled: true}, []Kind{}},
	}
	for _, c := range cases {
		got := Permitted(Viewer{Perms: c.perms}, c.env)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestBuildSkipsUnpermittedSourcesAndDefaultsAlertOff(t *testing.T) {
	src := &fakeSource{
		alerts: []db.CalendarAlertsRow{{ID: "a1", Type: "host_down", Severity: "critical", Title: "x", CreatedAt: pgtime.From(testNow)}},
		runs: []db.CalendarPatchRunGroupsRow{{GroupID: "b1", FirstRunID: "r1", HostCount: 2, StartAt: pgtime.From(testNow),
			Statuses: []string{"completed"}, HostIds: []string{"h1", "h2"}}},
	}
	res, err := newTestBuilder(src).Build(context.Background(), Viewer{Perms: &models.RolePermission{CanViewReports: true}}, Env{AlertsEnabled: true}, weekQuery())
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(src.calls, "runs") || slices.Contains(src.calls, "layers") {
		t.Errorf("read host sources without can_view_hosts: %v", src.calls)
	}
	if slices.Contains(src.calls, "alerts") {
		t.Errorf("alerts read without being asked for")
	}
	if !slices.Equal(res.KindsAvailable, []Kind{KindAlert}) {
		t.Errorf("kinds_available = %v", res.KindsAvailable)
	}
	res, err = newTestBuilder(src).Build(context.Background(), Viewer{Perms: &models.RolePermission{CanViewReports: true}}, Env{AlertsEnabled: true},
		Query{From: weekQuery().From, To: weekQuery().To, Kinds: []Kind{KindAlert, KindPatchRun}})
	if err != nil {
		t.Fatal(err)
	}
	if got := kindsOf(res.Events); !slices.Equal(got, []Kind{KindAlert}) {
		t.Errorf("requested a forbidden kind and got %v", got)
	}
	if res.Events[0].Minimal != "Alert: host down (critical)" {
		t.Errorf("minimal alert title = %q", res.Events[0].Minimal)
	}
}

func TestBuildPatchRunEvent(t *testing.T) {
	src := &fakeSource{runs: []db.CalendarPatchRunGroupsRow{{GroupID: "b1", FirstRunID: "r1", HostCount: 12, OpenCount: 0, StartAt: pgtime.From(testNow),
		CompletedAt: pgtime.From(testNow.Add(40 * time.Minute)), Statuses: []string{"completed", "failed"}, HostIds: []string{"h1"}}}}
	res, err := newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{ContextHost: "ctx.example.com"},
		Query{From: weekQuery().From, To: weekQuery().To, Kinds: []Kind{KindPatchRun}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Events) != 1 {
		t.Fatalf("events = %+v", res.Events)
	}
	e := res.Events[0]
	if e.UID != "patch_run-b1@ctx.example.com" || e.Title != "Patch run: Manual (12 hosts)" || e.Status != StatusFailed ||
		!e.End.Equal(testNow.Add(40*time.Minute)) || e.Link != "/patching/runs/r1" || e.Refs.HostNames[0] != "name-h1" {
		t.Errorf("unexpected event %+v", e)
	}
}

func TestBuildFiltersHiddenStatusesAndTruncates(t *testing.T) {
	var runs []db.CalendarPatchRunGroupsRow
	for i := 0; i < 5; i++ {
		runs = append(runs, db.CalendarPatchRunGroupsRow{GroupID: string(rune('a' + i)), FirstRunID: "r", HostCount: 1,
			StartAt: pgtime.From(testNow.Add(time.Duration(i) * time.Hour)), Statuses: []string{"completed"}, PolicyID: "p" + string(rune('0'+i%2))})
	}
	src := &fakeSource{runs: runs}
	q := Query{From: weekQuery().From, To: weekQuery().To, Kinds: []Kind{KindPatchRun},
		Hidden: []Hidden{{Type: HideByPolicy, Value: "p1"}, {Type: HideByUID, Value: "patch_run-a@"}}, Limit: 1}
	res, err := newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Events) != 1 || !res.Truncated || res.Events[0].UID != "patch_run-c@" {
		t.Errorf("got %+v truncated=%v", res.Events, res.Truncated)
	}
	q.Limit, q.Statuses = 0, []Status{StatusFailed}
	res, err = newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q)
	if err != nil || len(res.Events) != 0 {
		t.Errorf("status filter: %+v %v", res.Events, err)
	}
}

func TestBuildPolicyWindowsGroupsHosts(t *testing.T) {
	settings := []byte(`{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":90,"timezone":"UTC"}}`)
	var layers []db.ListPolicyScheduleLayersRow
	for _, h := range []string{"h1", "h2", "h3"} {
		layers = append(layers, db.ListPolicyScheduleLayersRow{HostID: h, HostStatus: "active", PolicyID: "pol", PolicyName: "Prod", PolicySettings: settings,
			OverrideSettings: []byte(`{}`), TargetType: "group"})
	}
	layers = append(layers, db.ListPolicyScheduleLayersRow{HostID: "h4", HostStatus: "pending", PolicyID: "pol", PolicyName: "Prod", PolicySettings: settings,
		OverrideSettings: []byte(`{}`), TargetType: "group"})
	src := &fakeSource{layers: layers, members: map[string][]string{"h1": {"g1"}, "h2": {"g2"}}}
	q := Query{From: testNow, To: testNow.Add(48 * time.Hour), Kinds: []Kind{KindPolicyWindow}}
	res, err := newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{ContextHost: "c"}, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Events) != 2 {
		t.Fatalf("want one window per day, got %+v", res.Events)
	}
	e := res.Events[0]
	if e.Refs.HostCount != 3 || e.Title != "Patch window: Prod (3 hosts)" || !e.Start.Equal(time.Date(2026, 11, 21, 2, 0, 0, 0, time.UTC)) ||
		e.End.Sub(e.Start) != 90*time.Minute || !slices.Equal(e.Refs.HostGroupIDs, []string{"g1", "g2"}) || e.Status != StatusScheduled {
		t.Errorf("unexpected window %+v", e)
	}
	q.HostGroupIDs = []string{"g2"}
	res, err = newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{ContextHost: "c"}, q)
	if err != nil || len(res.Events) != 2 || res.Events[0].Refs.HostCount != 1 {
		t.Errorf("group filter: %+v %v", res.Events, err)
	}
}

func TestBuildServerJobsHiddenInAdminMode(t *testing.T) {
	q := Query{From: testNow, To: testNow.Add(48 * time.Hour), Kinds: []Kind{KindServerJob}}
	res, err := newTestBuilder(&fakeSource{}).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q)
	if err != nil || len(res.Events) == 0 {
		t.Fatalf("single-context install shows daily jobs: %v %v", res.Events, err)
	}
	res, err = newTestBuilder(&fakeSource{}).Build(context.Background(), Viewer{Perms: allPerms}, Env{AdminMode: true}, q)
	if err != nil || len(res.Events) != 0 {
		t.Errorf("process-wide jobs shown in admin mode: %v %v", res.Events, err)
	}
}

func TestBuildScheduledReportRepeats(t *testing.T) {
	next := time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC)
	src := &fakeSource{reports: []db.CalendarScheduledReportsRow{{ID: "rep", Name: "Weekly", CronExpr: "0 8 * * *", Enabled: true, Timezone: "UTC",
		NextRunAt: pgtime.From(next)}}}
	q := Query{From: testNow, To: testNow.Add(72 * time.Hour), Kinds: []Kind{KindScheduledReport}}
	res, err := newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q)
	if err != nil || len(res.Events) != 3 {
		t.Fatalf("want 3 daily runs, got %+v %v", res.Events, err)
	}
	q.PolicyIDs = []string{"p"}
	res, err = newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q)
	if err != nil || len(res.Events) != 0 {
		t.Errorf("reports have no policy and must drop out under a policy filter: %+v", res.Events)
	}
}

func TestBuildDefaultKindsExcludeAlertsAndServerJobs(t *testing.T) {
	src := &fakeSource{alerts: []db.CalendarAlertsRow{{ID: "a1", Type: "host_down", Severity: "critical", Title: "x", CreatedAt: pgtime.From(testNow)}}}
	res, err := newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{AlertsEnabled: true}, Query{From: testNow, To: testNow.Add(48 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(src.calls, "jobs") || slices.Contains(src.calls, "alerts") {
		t.Errorf("opt-in sources read by default: %v", src.calls)
	}
	if got := kindsOf(res.Events); slices.Contains(got, KindServerJob) || slices.Contains(got, KindAlert) {
		t.Errorf("default build returned %v", got)
	}
	if !slices.Contains(res.KindsAvailable, KindServerJob) || !slices.Contains(res.KindsAvailable, KindAlert) {
		t.Errorf("opt-in kinds must still be listed as available: %v", res.KindsAvailable)
	}
}

func TestBuildHostRefsNeedViewHosts(t *testing.T) {
	jobs := []db.CalendarJobHistoryGroupsRow{{QueueName: "agent-commands", JobName: "report_now", HourAt: pgtime.From(testNow.Add(-time.Hour)),
		JobCount: 2, HostCount: 2, StartAt: pgtime.From(testNow.Add(-time.Hour)), EndAt: pgtime.From(testNow.Add(-50 * time.Minute)), HostIds: []string{"h1", "h2"}}}
	q := Query{From: testNow.Add(-24 * time.Hour), To: testNow, Kinds: []Kind{KindServerJob}}
	src := &fakeSource{jobs: jobs}
	res, err := newTestBuilder(src).Build(context.Background(), Viewer{Perms: &models.RolePermission{CanViewDashboard: true}}, Env{}, q)
	if err != nil || len(res.Events) != 1 {
		t.Fatalf("events = %+v %v", res.Events, err)
	}
	if e := res.Events[0]; e.Refs.HostIDs != nil || e.Refs.HostNames != nil || e.Refs.HostCount != 2 {
		t.Errorf("dashboard-only viewer got host refs %+v", e.Refs)
	}
	if slices.Contains(src.calls, "host_names") {
		t.Errorf("host names resolved for a viewer without can_view_hosts")
	}
	out, err := json.Marshal(res)
	if err != nil || strings.Contains(string(out), "host_ids") || strings.Contains(string(out), "host_names") {
		t.Errorf("JSON carries host refs: %s %v", out, err)
	}
	res, err = newTestBuilder(&fakeSource{jobs: jobs}).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q)
	if err != nil || len(res.Events) != 1 || !slices.Equal(res.Events[0].Refs.HostNames, []string{"name-h1", "name-h2"}) {
		t.Errorf("host viewer should get names: %+v %v", res.Events, err)
	}
}

func TestBuildTruncationKeepsFutureFirst(t *testing.T) {
	var runs []db.CalendarPatchRunGroupsRow
	for i := -10; i < 10; i++ {
		runs = append(runs, db.CalendarPatchRunGroupsRow{GroupID: fmt.Sprintf("g%03d", i+10), FirstRunID: "r", HostCount: 1,
			StartAt: pgtime.From(testNow.Add(time.Duration(i)*time.Hour + time.Minute)), Statuses: []string{"completed"}})
	}
	slices.Reverse(runs)
	q := Query{From: testNow.Add(-24 * time.Hour), To: testNow.Add(24 * time.Hour), Kinds: []Kind{KindPatchRun}, Limit: 5}
	src := &fakeSource{runs: runs}
	res, err := newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q)
	if err != nil {
		t.Fatal(err)
	}
	if !src.lastRng.Now.Equal(testNow) {
		t.Errorf("sources not given now: %v", src.lastRng.Now)
	}
	if !res.Truncated || len(res.Events) != 5 || res.Events[0].Start.Before(testNow) {
		t.Fatalf("future must win the budget: truncated=%v %+v", res.Truncated, res.Events)
	}
	if want := testNow.Add(time.Minute); !res.Events[0].Start.Equal(want) {
		t.Errorf("first kept event %v, want the nearest future %v", res.Events[0].Start, want)
	}
	q.Limit = 13
	res, err = newTestBuilder(&fakeSource{runs: runs}).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q)
	if err != nil || len(res.Events) != 13 || !res.Truncated {
		t.Fatalf("got %d events truncated=%v %v", len(res.Events), res.Truncated, err)
	}
	if want := testNow.Add(-3*time.Hour + time.Minute); !res.Events[0].Start.Equal(want) {
		t.Errorf("past remainder should be the most recent: first %v, want %v", res.Events[0].Start, want)
	}
	if !slices.IsSortedFunc(res.Events, func(a, b Event) int { return a.Start.Compare(b.Start) }) {
		t.Errorf("output not ascending")
	}
}

func TestBuildPolicyWindowOccurrenceCapTruncates(t *testing.T) {
	settings := []byte(`{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC"}}`)
	src := &fakeSource{layers: []db.ListPolicyScheduleLayersRow{{HostID: "h1", HostStatus: "active", PolicyID: "pol", PolicyName: "P",
		PolicySettings: settings, OverrideSettings: []byte(`{}`), TargetType: "group"}}}
	q := Query{From: testNow, To: testNow.Add(time.Duration(maxOccurrences+10) * 24 * time.Hour), Kinds: []Kind{KindPolicyWindow}}
	res, err := newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || len(res.Events) != maxOccurrences {
		t.Errorf("occurrence cap: %d events truncated=%v", len(res.Events), res.Truncated)
	}
}

func TestBuildServerJobsSkippedEntirelyInAdminMode(t *testing.T) {
	src := &fakeSource{jobs: []db.CalendarJobHistoryGroupsRow{{QueueName: "q", JobName: "j", HourAt: pgtime.From(testNow), JobCount: 1,
		StartAt: pgtime.From(testNow), EndAt: pgtime.From(testNow)}}}
	q := Query{From: testNow.Add(-time.Hour), To: testNow.Add(time.Hour), Kinds: []Kind{KindServerJob}}
	res, err := newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{AdminMode: true}, q)
	if err != nil || len(res.Events) != 0 || slices.Contains(src.calls, "jobs") || slices.Contains(res.KindsAvailable, KindServerJob) {
		t.Errorf("admin mode: events=%+v calls=%v kinds=%v err=%v", res.Events, src.calls, res.KindsAvailable, err)
	}
}

func TestBuildScheduledReportStaleNextRun(t *testing.T) {
	stale := testNow.AddDate(-1, 0, 0)
	src := &fakeSource{reports: []db.CalendarScheduledReportsRow{{ID: "rep", Name: "Daily", CronExpr: "0 8 * * *", Enabled: true, Timezone: "UTC",
		NextRunAt: pgtime.From(stale)}}}
	q := Query{From: testNow, To: testNow.Add(72 * time.Hour), Kinds: []Kind{KindScheduledReport}}
	res, err := newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q)
	if err != nil || len(res.Events) != 3 || res.Truncated {
		t.Fatalf("stale next_run_at: want 3 in-range runs, got %+v truncated=%v %v", res.Events, res.Truncated, err)
	}
	if !res.Events[0].Start.Equal(time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC)) {
		t.Errorf("first run %v", res.Events[0].Start)
	}
	src.reports[0].CronExpr = "0 * * * *"
	q.To = testNow.Add(10 * 24 * time.Hour)
	res, err = newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q)
	if err != nil || len(res.Events) != maxReportRepeats || !res.Truncated {
		t.Errorf("hourly report: %d events truncated=%v %v", len(res.Events), res.Truncated, err)
	}
	feed := Query{From: testNow.Add(-FeedPast), To: testNow.Add(72 * time.Hour), Kinds: []Kind{KindScheduledReport}}
	src.reports[0].CronExpr = "0 8 * * *"
	res, err = newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, feed)
	if err != nil || len(res.Events) != 3 || res.Events[0].Start.Before(testNow) {
		t.Errorf("feed range with stale next_run_at must start at now: %+v %v", res.Events, err)
	}
	src.reports[0].CronExpr = "0 * * * *"
	feed.To = testNow.Add(10 * 24 * time.Hour)
	res, err = newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, feed)
	if err != nil || len(res.Events) != maxReportRepeats || !res.Truncated || res.Events[0].Start.Before(testNow) {
		t.Errorf("stalled hourly report in a feed: %d events, first %v, truncated=%v %v", len(res.Events), res.Events[0].Start, res.Truncated, err)
	}
}

func TestBuildManyPolicyWindowsKeepTomorrowForLastPolicy(t *testing.T) {
	settings := []byte(`{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC"}}`)
	var layers []db.ListPolicyScheduleLayersRow
	const policies = 18
	for i := 0; i < policies; i++ {
		layers = append(layers, db.ListPolicyScheduleLayersRow{HostID: fmt.Sprintf("h%02d", i), HostStatus: "active", PolicyID: fmt.Sprintf("pol%02d", i),
			PolicyName: "P", PolicySettings: settings, OverrideSettings: []byte(`{}`), TargetType: "group"})
	}
	q := Query{From: testNow.Add(-60 * 24 * time.Hour), To: testNow.Add(61 * 24 * time.Hour), Kinds: []Kind{KindPolicyWindow}}
	res, err := newTestBuilder(&fakeSource{layers: layers}).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || len(res.Events) != MaxEvents {
		t.Fatalf("got %d events truncated=%v", len(res.Events), res.Truncated)
	}
	tomorrow := time.Date(2026, 11, 21, 2, 0, 0, 0, time.UTC)
	last := fmt.Sprintf("pol%02d", policies-1)
	if !slices.ContainsFunc(res.Events, func(e Event) bool { return e.Refs.PolicyID == last && e.Start.Equal(tomorrow) }) {
		t.Errorf("tomorrow's window for %s was dropped", last)
	}
	if !slices.IsSortedFunc(res.Events, func(a, b Event) int { return a.Start.Compare(b.Start) }) {
		t.Errorf("output not ascending")
	}
}

func TestKeepNearFutureTreatsInProgressAsCurrent(t *testing.T) {
	ev := func(uid string, start, end time.Duration) Event {
		e := Event{UID: uid, Start: testNow.Add(start)}
		if end != 0 {
			e.End = testNow.Add(end)
		}
		return e
	}
	sorted := []Event{
		ev("running", -5*time.Hour, time.Hour),
		ev("past1", -3*time.Hour, -2*time.Hour),
		ev("past2", -2*time.Hour, -time.Hour),
		ev("open-ended-past", -30*time.Minute, 0),
		ev("future1", time.Hour, 2*time.Hour),
		ev("future2", 2*time.Hour, 3*time.Hour),
	}
	uids := func(es []Event) []string {
		var out []string
		for _, e := range es {
			out = append(out, e.UID)
		}
		return out
	}
	if got := uids(keepNearFuture(sorted, testNow, 3)); !slices.Equal(got, []string{"running", "future1", "future2"}) {
		t.Errorf("limit 3 = %v", got)
	}
	if got := uids(keepNearFuture(sorted, testNow, 4)); !slices.Equal(got, []string{"running", "open-ended-past", "future1", "future2"}) {
		t.Errorf("limit 4 = %v", got)
	}
	if got := uids(keepNearFuture(sorted, testNow, 5)); !slices.Equal(got, []string{"running", "past2", "open-ended-past", "future1", "future2"}) {
		t.Errorf("limit 5 = %v", got)
	}
}

func perHostWindowLayers(hosts, policies int) []db.ListPolicyScheduleLayersRow {
	settings := []byte(`{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC"}}`)
	layers := make([]db.ListPolicyScheduleLayersRow, 0, hosts)
	for i := 0; i < hosts; i++ {
		n := i / policies
		layers = append(layers, db.ListPolicyScheduleLayersRow{HostID: fmt.Sprintf("h%05d", i), HostStatus: "active", PolicyID: fmt.Sprintf("pol%02d", i%policies),
			PolicyName: "P", PolicySettings: settings, TargetType: "group",
			OverrideSettings: fmt.Appendf(nil, `{"version":1,"schedule":{"window_start":"%02d:%02d"}}`, n/60%24, n%60)})
	}
	return layers
}

func BenchmarkPolicyWindowsPerHostFeed(b *testing.B) {
	for _, hosts := range []int{1000, 5000} {
		b.Run(fmt.Sprintf("hosts=%d", hosts), func(b *testing.B) {
			src := &fakeSource{layers: perHostWindowLayers(hosts, 50)}
			q := Query{From: testNow.Add(-FeedPast), To: testNow.Add(FeedFuture), Kinds: []Kind{KindPolicyWindow}}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestBuildPerHostPolicyWindowsStayBounded(t *testing.T) {
	src := &fakeSource{layers: perHostWindowLayers(5000, 50)}
	q := Query{From: testNow.Add(-FeedPast), To: testNow.Add(FeedFuture), Kinds: []Kind{KindPolicyWindow}}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	res, err := newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 256<<20 {
		t.Errorf("allocated %d MiB for 5000 per-host windows", allocated>>20)
	}
	if !res.Truncated || len(res.Events) != MaxEvents {
		t.Fatalf("got %d events truncated=%v", len(res.Events), res.Truncated)
	}
	first, last := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 21, 0, 39, 0, 0, time.UTC)
	if !res.Events[0].Start.Equal(first) || !res.Events[len(res.Events)-1].Start.Equal(last) {
		t.Errorf("kept %v..%v, want the nearest upcoming %v..%v", res.Events[0].Start, res.Events[len(res.Events)-1].Start, first, last)
	}
	for _, e := range res.Events {
		if e.Refs.HostCount != 1 || len(e.Refs.HostIDs) != 1 || e.Status != StatusScheduled {
			t.Fatalf("unexpected window %+v", e)
		}
	}
	if !slices.IsSortedFunc(res.Events, func(a, b Event) int { return a.Start.Compare(b.Start) }) {
		t.Errorf("output not ascending")
	}
}

func TestBuildPerHostPolicyWindowsStatusFilterBeforeTrim(t *testing.T) {
	src := &fakeSource{layers: perHostWindowLayers(1000, 50)}
	q := Query{From: testNow.Add(-FeedPast), To: testNow.Add(FeedFuture), Kinds: []Kind{KindPolicyWindow}, Statuses: []Status{StatusDone}}
	res, err := newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || len(res.Events) != MaxEvents {
		t.Fatalf("got %d events truncated=%v", len(res.Events), res.Truncated)
	}
	if want := time.Date(2026, 11, 20, 0, 19, 0, 0, time.UTC); !res.Events[len(res.Events)-1].Start.Equal(want) {
		t.Errorf("last done window %v, want the most recent %v", res.Events[len(res.Events)-1].Start, want)
	}
	for _, e := range res.Events {
		if e.Status != StatusDone {
			t.Fatalf("status filter leaked %+v", e)
		}
	}
}

func TestBuildScheduledReportBadCronStaleNextRun(t *testing.T) {
	src := &fakeSource{reports: []db.CalendarScheduledReportsRow{{ID: "rep", Name: "Broken", CronExpr: "not a cron", Enabled: true, Timezone: "UTC",
		NextRunAt: pgtime.From(testNow.AddDate(0, 0, -10))}}}
	feed := Query{From: testNow.Add(-FeedPast), To: testNow.Add(FeedFuture), Kinds: []Kind{KindScheduledReport}}
	res, err := newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, feed)
	if err != nil || len(res.Events) != 0 {
		t.Errorf("stale next_run_at with an unparseable cron must not show as scheduled: %+v %v", res.Events, err)
	}
	next := testNow.Add(24 * time.Hour)
	src.reports[0].NextRunAt = pgtime.From(next)
	res, err = newTestBuilder(src).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, feed)
	if err != nil || len(res.Events) != 1 || !res.Events[0].Start.Equal(next) || res.Events[0].Status != StatusScheduled {
		t.Errorf("future next_run_at with an unparseable cron: %+v %v", res.Events, err)
	}
}
