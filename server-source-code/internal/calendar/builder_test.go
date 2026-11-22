package calendar

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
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
	mu      sync.Mutex
}

func (f *fakeSource) note(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeSource) PatchRunGroups(_ context.Context, r store.CalendarRange) ([]db.CalendarPatchRunGroupsRow, error) {
	f.note("runs")
	f.mu.Lock()
	f.lastRng = r
	f.mu.Unlock()
	return f.runs, nil
}
func (f *fakeSource) ApprovalDeadlineGroups(context.Context, store.CalendarRange) ([]db.CalendarApprovalDeadlineGroupsRow, error) {
	f.note("deadlines")
	return nil, nil
}
func (f *fakeSource) RebootGroups(context.Context, store.CalendarRange) ([]db.CalendarRebootGroupsRow, error) {
	f.note("reboots")
	return nil, nil
}
func (f *fakeSource) RolloutRings(context.Context, store.CalendarRange) ([]db.CalendarRolloutRingsRow, error) {
	f.note("rings")
	return nil, nil
}
func (f *fakeSource) ScheduledReports(context.Context, store.CalendarRange) ([]db.CalendarScheduledReportsRow, error) {
	f.note("reports")
	return f.reports, nil
}
func (f *fakeSource) JobHistoryGroups(context.Context, store.CalendarRange) ([]db.CalendarJobHistoryGroupsRow, error) {
	f.note("jobs")
	return f.jobs, nil
}
func (f *fakeSource) Alerts(context.Context, store.CalendarRange) ([]db.CalendarAlertsRow, error) {
	f.note("alerts")
	return f.alerts, nil
}
func (f *fakeSource) ScheduleLayers(context.Context) ([]db.ListPolicyScheduleLayersRow, error) {
	f.note("layers")
	return f.layers, nil
}
func (f *fakeSource) DefaultPolicySettings(context.Context) (*db.GetDefaultPolicySettingsRow, error) {
	return nil, nil
}
func (f *fakeSource) HostGroupMemberships(context.Context) (map[string][]string, error) {
	return f.members, nil
}
func (f *fakeSource) HostNames(_ context.Context, ids []string) (map[string]string, error) {
	f.note("host_names")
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

func naivePolicyWindows(layers []db.ListPolicyScheduleLayersRow, members map[string][]string, env Env, q Query, now time.Time) ([]Event, bool) {
	type merged struct {
		ev        Event
		hosts     []string
		groups    map[string]bool
		firstHost string
		loc       *time.Location
	}
	byKey := map[string]*merged{}
	for _, row := range layers {
		if row.HostStatus == "pending" {
			continue
		}
		e, pid, name, err := policy.FromScheduleLayers(row, nil, policy.Source{Kind: policy.SourceDefault})
		if err != nil || pid == "" || e.Schedule.Trigger != "recurring" {
			continue
		}
		if len(q.PolicyIDs) > 0 && !slices.Contains(q.PolicyIDs, pid) {
			continue
		}
		if len(q.HostGroupIDs) > 0 && !slices.ContainsFunc(members[row.HostID], func(g string) bool { return slices.Contains(q.HostGroupIDs, g) }) {
			continue
		}
		loc := policy.Location(e.Schedule.Timezone, env.OrgTimezone)
		length := policy.WindowLength(e.Schedule)
		for _, at := range policy.WindowOccurrences(e.Schedule, q.From, q.To, loc, 100000) {
			key := pid + "|" + at.String()
			m := byKey[key]
			if m == nil {
				m = &merged{ev: Event{UID: "policy_window-" + pid + "-" + fmt.Sprint(at.Unix()) + "@" + env.ContextHost, Kind: KindPolicyWindow,
					Start: at, End: at.Add(length), Link: "/policies/" + pid, Refs: Refs{PolicyID: pid, PolicyName: name}}, groups: map[string]bool{}, firstHost: row.HostID, loc: loc}
				byKey[key] = m
			}
			if at.Add(length).After(m.ev.End) {
				m.ev.End = at.Add(length)
			}
			if row.HostID < m.firstHost {
				m.firstHost, m.loc = row.HostID, loc
			}
			m.hosts = append(m.hosts, row.HostID)
			for _, g := range members[row.HostID] {
				m.groups[g] = true
			}
		}
	}
	var out []Event
	for _, m := range byKey {
		ev := m.ev
		switch {
		case now.Before(ev.Start):
			ev.Status = StatusScheduled
		case now.Before(ev.End):
			ev.Status = StatusRunning
		default:
			ev.Status = StatusDone
		}
		if len(q.Statuses) > 0 && !slices.Contains(q.Statuses, ev.Status) {
			continue
		}
		if slices.ContainsFunc(q.Hidden, func(h Hidden) bool {
			return (h.Type == HideByPolicy && h.Value == ev.Refs.PolicyID) || (h.Type == HideByUID && h.Value == ev.UID) || (h.Type == HideByKind && h.Value == string(ev.Kind))
		}) {
			continue
		}
		sort.Strings(m.hosts)
		ev.Refs.HostCount = len(m.hosts)
		ev.Refs.HostIDs = m.hosts[:min(len(m.hosts), refHostLimit)]
		for _, id := range ev.Refs.HostIDs {
			ev.Refs.HostNames = append(ev.Refs.HostNames, "name-"+id)
		}
		for g := range m.groups {
			ev.Refs.HostGroupIDs = append(ev.Refs.HostGroupIDs, g)
		}
		sort.Strings(ev.Refs.HostGroupIDs)
		ev.Title = fmt.Sprintf("Patch window: %s (%s)", policyLabel(ev.Refs.PolicyName), hostsLabel(ev.Refs.HostCount))
		ev.Minimal = ev.Title
		ev.Detail = "Window opens " + ev.Start.In(m.loc).Format("Mon 2 Jan 2006 15:04") + " " + m.loc.String() + "."
		if ev.End.Sub(ev.Start) < 15*time.Minute {
			ev.End = ev.Start.Add(15 * time.Minute)
		}
		out = append(out, ev)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Start.Equal(out[j].Start) {
			return out[i].Start.Before(out[j].Start)
		}
		return out[i].UID < out[j].UID
	})
	limit := q.Limit
	if limit <= 0 || limit > MaxEvents {
		limit = MaxEvents
	}
	if len(out) <= limit {
		return out, false
	}
	var upcoming, past []Event
	for _, e := range out {
		if e.End.Before(now) {
			past = append(past, e)
		} else {
			upcoming = append(upcoming, e)
		}
	}
	if len(upcoming) >= limit {
		return upcoming[:limit], true
	}
	keep := append(past[len(past)-(limit-len(upcoming)):], upcoming...)
	sort.Slice(keep, func(i, j int) bool {
		if !keep[i].Start.Equal(keep[j].Start) {
			return keep[i].Start.Before(keep[j].Start)
		}
		return keep[i].UID < keep[j].UID
	})
	return keep, true
}

type windowCase struct {
	layers  []db.ListPolicyScheduleLayersRow
	members map[string][]string
	q       Query
	now     time.Time
}

func randomWindowCase(rng *rand.Rand, base time.Time, uidOf func(windowCase) []string) windowCase {
	tzs := []string{"UTC", "Europe/London", "America/New_York", "Asia/Kolkata"}
	mins := []int{1, 5, 10, 14, 15, 16, 30, 60, 120, 600, 1440}
	recs := []string{`"recurrence":"daily"`, `"recurrence":"weekly","weekdays":[1,3,5]`, `"recurrence":"weekly","weekdays":[4]`}
	npol := 1 + rng.Intn(3)
	nhost := 1 + rng.Intn(12)
	c := windowCase{members: map[string][]string{}}
	for i := 0; i < nhost; i++ {
		tz := tzs[rng.Intn(len(tzs))]
		if rng.Intn(2) == 0 {
			tz = "UTC"
		}
		start := fmt.Sprintf("%02d:%02d", 9+rng.Intn(5), []int{0, 30, 45, 50, 55}[rng.Intn(5)])
		if rng.Intn(3) == 0 {
			start = "11:50"
		}
		if rng.Intn(3) == 0 {
			start = []string{"01:30", "02:30", "00:50", "05:50", "06:55"}[rng.Intn(5)]
		}
		settings := fmt.Sprintf(`{"version":1,"schedule":{"trigger":"recurring",%s,"window_start":"%s","window_minutes":%d,"timezone":"%s"}}`, recs[rng.Intn(len(recs))], start, mins[rng.Intn(len(mins))], tz)
		override := `{}`
		if rng.Intn(4) == 0 {
			override = fmt.Sprintf(`{"version":1,"schedule":{"window_start":"%02d:15"}}`, rng.Intn(24))
		}
		status := "active"
		if rng.Intn(10) == 0 {
			status = "pending"
		}
		id := fmt.Sprintf("h%02d", i)
		c.layers = append(c.layers, db.ListPolicyScheduleLayersRow{HostID: id, HostStatus: status, PolicyID: fmt.Sprintf("p%d", rng.Intn(npol)), PolicyName: "P",
			PolicySettings: []byte(settings), OverrideSettings: []byte(override), TargetType: "group"})
		if rng.Intn(2) == 0 {
			c.members[id] = []string{fmt.Sprintf("g%d", rng.Intn(3))}
		}
	}
	c.now = base.Add(time.Duration(rng.Intn(240)-60) * time.Minute)
	from := c.now.Add(-time.Duration(rng.Intn(10*24*60)) * time.Minute)
	to := c.now.Add(time.Duration(rng.Intn(10*24*60)-5*24*60) * time.Minute)
	if !to.After(from) {
		to = from.Add(time.Duration(1+rng.Intn(3000)) * time.Minute)
	}
	c.q = Query{From: from, To: to, Limit: 1 + rng.Intn(15), Kinds: []Kind{KindPolicyWindow}}
	switch rng.Intn(4) {
	case 0:
		c.q.Statuses = []Status{[]Status{StatusDone, StatusRunning, StatusScheduled}[rng.Intn(3)]}
	case 1:
		c.q.Statuses = []Status{StatusDone, StatusRunning}
	}
	if rng.Intn(3) == 0 {
		c.q.Hidden = append(c.q.Hidden, Hidden{Type: HideByPolicy, Value: fmt.Sprintf("p%d", rng.Intn(npol))})
	}
	if rng.Intn(3) == 0 && uidOf != nil {
		if uids := uidOf(c); len(uids) > 0 {
			c.q.Hidden = append(c.q.Hidden, Hidden{Type: HideByUID, Value: uids[rng.Intn(len(uids))]})
		}
	}
	if rng.Intn(4) == 0 {
		c.q.HostGroupIDs = []string{"g1"}
	}
	if rng.Intn(5) == 0 {
		c.q.PolicyIDs = []string{"p0"}
	}
	return c
}

var windowCaseBases = []time.Time{testNow, time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC), time.Date(2026, 11, 1, 6, 0, 0, 0, time.UTC), time.Date(2026, 3, 8, 7, 0, 0, 0, time.UTC)}

func naiveUIDs(c windowCase) []string {
	q := c.q
	q.Limit, q.Statuses, q.Hidden = MaxEvents, nil, nil
	evs, _ := naivePolicyWindows(c.layers, c.members, Env{ContextHost: "ctx"}, q, c.now)
	out := make([]string, 0, len(evs))
	for _, e := range evs {
		out = append(out, e.UID)
	}
	return out
}

func diffEvents(t *testing.T, label string, want, got []Event, wantTrunc, gotTrunc bool) bool {
	t.Helper()
	if (len(want) == 0 && len(got) == 0 || reflect.DeepEqual(want, got)) && wantTrunc == gotTrunc {
		return false
	}
	t.Errorf("%s: truncated want %v got %v; %d vs %d events", label, wantTrunc, gotTrunc, len(want), len(got))
	for i := 0; i < max(len(want), len(got)); i++ {
		var a, b Event
		if i < len(want) {
			a = want[i]
		}
		if i < len(got) {
			b = got[i]
		}
		if !reflect.DeepEqual(a, b) {
			t.Logf("  [%d]\n   want %+v\n   got  %+v", i, a, b)
		}
	}
	return true
}

func TestPolicyWindowsMatchNaiveReference(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	fails := 0
	for iter := 0; iter < 20000 && fails < 3; iter++ {
		c := randomWindowCase(rng, windowCaseBases[iter%len(windowCaseBases)], naiveUIDs)
		env := Env{ContextHost: "ctx"}
		want, wantTrunc := naivePolicyWindows(c.layers, c.members, env, c.q, c.now)
		res, err := NewBuilder(&fakeSource{layers: c.layers, members: c.members}).WithClock(func() time.Time { return c.now }).Build(context.Background(), Viewer{Perms: allPerms}, env, c.q)
		if err != nil {
			t.Fatal(err)
		}
		if diffEvents(t, fmt.Sprintf("iter %d now=%v q=%+v", iter, c.now, c.q), want, res.Events, wantTrunc, res.Truncated) {
			fails++
		}
	}
}
