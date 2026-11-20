package calendar

import (
	"context"
	"slices"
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
	return nil, nil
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
	out := map[string]string{}
	for _, id := range ids {
		out[id] = "name-" + id
	}
	return out, nil
}

var (
	testNow  = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	allPerms = &models.RolePermission{CanViewHosts: true, CanViewReports: true, CanViewDashboard: true}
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
		{"reports with alerts off", &models.RolePermission{CanViewReports: true}, Env{}, []Kind{KindScheduledReport}},
		{"reports with alerts on", &models.RolePermission{CanViewReports: true}, Env{AlertsEnabled: true}, []Kind{KindScheduledReport, KindAlert}},
		{"dashboard only", &models.RolePermission{CanViewDashboard: true}, Env{}, []Kind{KindServerJob}},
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
	if !slices.Equal(res.KindsAvailable, []Kind{KindScheduledReport, KindAlert}) {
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
