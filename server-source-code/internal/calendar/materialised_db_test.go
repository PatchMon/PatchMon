package calendar

import (
	"context"
	"fmt"
	"io"
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

type matFixture struct {
	t     testing.TB
	d     *database.DB
	ctx   context.Context
	store *store.CalendarStore
}

func newMatFixture(t testing.TB) *matFixture {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	f := &matFixture{t: t, d: d, ctx: hostctx.WithDB(context.Background(), d)}
	f.store = store.NewCalendarStore(&hostctx.DBResolver{Default: d})
	f.exec(`DELETE FROM policies`)
	f.exec(`DELETE FROM calendar_changes`)
	return f
}

func (f *matFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.d.Exec(context.Background(), sql, args...); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
}

func (f *matFixture) count(sql string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.d.RawQueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (f *matFixture) host(id, status string) {
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, status) VALUES ($1, 'name-' || $1, 'linux', '1', NOW(), $1, $1, $2)`, id, status)
}

func (f *matFixture) policy(id, settings string, priority int) {
	f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ($1, $1 || '-name', $2, $3::jsonb)`, id, priority, settings)
}

func (f *matFixture) generator(now time.Time) *Generator {
	return NewGenerator(f.store, func(context.Context) (string, error) { return "UTC", nil }).WithClock(func() time.Time { return now })
}

func (f *matFixture) rebuild(now time.Time, full bool) RebuildStats {
	f.t.Helper()
	stats, err := f.generator(now).Rebuild(f.ctx, full)
	if err != nil {
		f.t.Fatalf("rebuild: %v", err)
	}
	return stats
}

func (f *matFixture) layers() ([]db.ListPolicyScheduleLayersRow, map[string][]string) {
	f.t.Helper()
	rows, err := f.store.ScheduleLayers(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	members, err := f.store.HostGroupMemberships(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	return rows, members
}

type onRequestOnly struct{ Source }

type spySource struct {
	*store.CalendarStore
	pages int
}

func (s *spySource) WindowRows(ctx context.Context, p store.CalendarWindowScan) ([]store.CalendarWindowOccurrence, error) {
	s.pages++
	return s.CalendarStore.WindowRows(ctx, p)
}

func scheduleJSON(rng *rand.Rand, withTrigger bool) string {
	tzs := []string{"UTC", "Europe/London", "America/New_York", "Asia/Kolkata"}
	recs := []string{`"recurrence":"daily"`, `"recurrence":"weekly","weekdays":[1,3,5]`, `"recurrence":"weekly","weekdays":[0]`}
	starts := []string{"01:30", "02:30", "00:50", "09:00", "11:50", "23:45"}
	mins := []int{5, 14, 15, 30, 60, 600, 1440}
	parts := []string{fmt.Sprintf(`"window_start":"%s"`, starts[rng.Intn(len(starts))]), fmt.Sprintf(`"window_minutes":%d`, mins[rng.Intn(len(mins))])}
	if rng.Intn(2) == 0 {
		parts = append(parts, fmt.Sprintf(`"timezone":"%s"`, tzs[rng.Intn(len(tzs))]))
	}
	if withTrigger {
		parts = append(parts, `"trigger":"recurring"`, recs[rng.Intn(len(recs))])
	}
	return `{"version":1,"schedule":{` + strings.Join(parts, ",") + `}}`
}

func (f *matFixture) seedRandom(rng *rand.Rand, hosts int) {
	npol := 1 + rng.Intn(3)
	for p := 0; p < npol; p++ {
		f.policy(fmt.Sprintf("p%d", p), scheduleJSON(rng, true), 10+p)
	}
	for g := 0; g < 3; g++ {
		f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ($1, $1, NOW())`, fmt.Sprintf("g%d", g))
		f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ($1, 'group', $2)`, fmt.Sprintf("p%d", rng.Intn(npol)), fmt.Sprintf("g%d", g))
	}
	for i := 0; i < hosts; i++ {
		id := fmt.Sprintf("h%02d", i)
		status := "active"
		if rng.Intn(10) == 0 {
			status = "pending"
		}
		f.host(id, status)
		f.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ($1, $1, $2)`, id, fmt.Sprintf("g%d", rng.Intn(3)))
		if rng.Intn(3) == 0 {
			f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ($1, 'host', $2)`, fmt.Sprintf("p%d", rng.Intn(npol)), id)
		}
		if rng.Intn(3) == 0 {
			f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, $2::jsonb)`, id, scheduleJSON(rng, false))
		}
	}
}

func TestMaterialisedMatchesNaiveAndOnRequest(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	bases := []time.Time{time.Date(2026, 3, 20, 10, 0, 0, 0, time.UTC), time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC), testNow}
	var compared, truncated, merged, scanned int
	for scenario := 0; scenario < 6; scenario++ {
		f := newMatFixture(t)
		f.seedRandom(rng, 4+rng.Intn(14))
		gen := bases[scenario%len(bases)]
		f.rebuild(gen, true)
		layers, members := f.layers()
		env := Env{ContextHost: "ctx", OrgTimezone: "UTC"}
		fails := 0
		for i := 0; i < 80 && fails < 3; i++ {
			now := gen.Add(time.Duration(rng.Intn(4*24*60)-2*24*60) * time.Minute)
			from := now.Add(-time.Duration(rng.Intn(40*24*60)) * time.Minute)
			to := from.Add(time.Duration(60+rng.Intn(60*24*60)) * time.Minute)
			c := windowCase{layers: layers, members: members, now: now}
			c.q = Query{From: from, To: to, Limit: 1 + rng.Intn(40), Kinds: []Kind{KindPolicyWindow}}
			switch rng.Intn(4) {
			case 0:
				c.q.Statuses = []Status{[]Status{StatusDone, StatusRunning, StatusScheduled}[rng.Intn(3)]}
			case 1:
				c.q.Statuses = []Status{StatusDone, StatusRunning}
			}
			if rng.Intn(3) == 0 {
				c.q.Hidden = append(c.q.Hidden, Hidden{Type: HideByPolicy, Value: "p0"})
			}
			if uids := naiveUIDs(c); rng.Intn(2) == 0 && len(uids) > 0 {
				c.q.Hidden = append(c.q.Hidden, Hidden{Type: HideByUID, Value: uids[rng.Intn(len(uids))]})
			}
			if rng.Intn(4) == 0 {
				c.q.HostGroupIDs = []string{"g1"}
			}
			if rng.Intn(5) == 0 {
				c.q.PolicyIDs = []string{"p0"}
			}
			want, wantTrunc := naivePolicyWindows(layers, members, env, c.q, now)
			compared += len(want)
			if wantTrunc {
				truncated++
			}
			for _, e := range want {
				if e.Refs.HostCount > 1 {
					merged++
				}
			}
			clock := func() time.Time { return now }
			spy := &spySource{CalendarStore: f.store}
			mat, err := NewBuilder(spy).WithClock(clock).Build(f.ctx, Viewer{Perms: allPerms}, env, c.q)
			if err != nil {
				t.Fatal(err)
			}
			if spy.pages > 0 {
				scanned++
			}
			req, err := NewBuilder(onRequestOnly{f.store}).WithClock(clock).Build(f.ctx, Viewer{Perms: allPerms}, env, c.q)
			if err != nil {
				t.Fatal(err)
			}
			label := fmt.Sprintf("scenario %d query %d now=%v q=%+v", scenario, i, now, c.q)
			if diffEvents(t, label+" materialised", want, mat.Events, wantTrunc, mat.Truncated) ||
				diffEvents(t, label+" on-request", want, req.Events, wantTrunc, req.Truncated) {
				fails++
			}
		}
	}
	if compared < 1000 || truncated < 20 || merged < 100 || scanned < 400 {
		t.Errorf("the randomised cases are too thin: %d events, %d truncated, %d merged, %d scanned", compared, truncated, merged, scanned)
	}
	t.Logf("compared %d events, %d truncated queries, %d merged windows, %d queries read pre-generated rows", compared, truncated, merged, scanned)
}

const dailyUTC = `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC"}}`

func TestGeneratorHorizonRebuildAndPrune(t *testing.T) {
	f := newMatFixture(t)
	f.policy("pa", dailyUTC, 10)
	f.host("h1", "active")
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('pa', 'host', 'h1')`)
	stats := f.rebuild(testNow, true)
	if !stats.Full || stats.Sets != 1 || stats.Hosts != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	st, err := f.store.BuildState(f.ctx)
	if err != nil || st == nil {
		t.Fatalf("state %v %v", st, err)
	}
	if !st.BuiltFrom.Equal(testNow.Add(-MaterialisedPast)) || !st.BuiltThrough.Equal(testNow.Add(MaterialisedFuture)) || st.MaxWindow != time.Hour || st.Pending {
		t.Fatalf("state = %+v", st)
	}
	days := int((MaterialisedPast + MaterialisedFuture) / (24 * time.Hour))
	if n := f.count(`SELECT COUNT(*) FROM calendar_occurrences WHERE kind = 'policy_window'`); n < days-1 || n > days+1 {
		t.Fatalf("%d daily windows over %d days", n, days)
	}
	before := f.count(`SELECT COUNT(*) FROM calendar_occurrences`)
	f.rebuild(testNow, true)
	if n := f.count(`SELECT COUNT(*) FROM calendar_occurrences`); n != before {
		t.Fatalf("a second full build left %d rows, want %d", n, before)
	}
	if st2, _ := f.store.BuildState(f.ctx); st2.Version != st.Version+1 {
		t.Fatalf("version %d after %d", st2.Version, st.Version)
	}
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		go func() {
			_, err := f.generator(testNow).Rebuild(f.ctx, true)
			errs <- err
		}()
	}
	for i := 0; i < 4; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent rebuild: %v", err)
		}
	}
	if n := f.count(`SELECT COUNT(*) FROM calendar_occurrences`); n != before {
		t.Fatalf("concurrent full builds left %d rows, want %d", n, before)
	}
	later := testNow.Add(30 * 24 * time.Hour)
	f.rebuild(later, true)
	if n := f.count(`SELECT COUNT(*) FROM calendar_occurrences WHERE active_until <= $1 OR starts_at >= $2`, later.Add(-MaterialisedPast), later.Add(MaterialisedFuture)); n != 0 {
		t.Fatalf("%d rows outside the new horizon", n)
	}
	if n := f.count(`SELECT COUNT(*) FROM calendar_occurrences WHERE starts_at > $1`, testNow.Add(MaterialisedFuture)); n < 29 {
		t.Fatalf("the horizon did not move forward: %d new rows", n)
	}
}

func TestGeneratorPerHostOverridesAndDST(t *testing.T) {
	f := newMatFixture(t)
	f.policy("pa", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"01:30","window_minutes":60,"timezone":"Europe/London"}}`, 10)
	f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'g', NOW())`)
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('pa', 'group', 'g')`)
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("h%d", i)
		f.host(id, "active")
		f.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ($1, $1, 'g')`, id)
	}
	f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('h3', '{"version":1,"schedule":{"window_start":"22:00"}}'), ('h4', '{"version":1,"schedule":{"window_start":"22:00"}}')`)
	f.host("hp", "pending")
	f.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('hp', 'hp', 'g')`)
	gen := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	stats := f.rebuild(gen, true)
	if stats.Sets != 2 || stats.Hosts != 5 {
		t.Fatalf("stats = %+v, want 2 schedule sets over 5 hosts", stats)
	}
	if n := f.count(`SELECT COUNT(*) FROM calendar_window_sets WHERE host_count = 3 AND first_host_id = 'h0' AND timezone = 'Europe/London'`); n != 1 {
		t.Fatalf("missing the 3-host set")
	}
	var spring, after time.Time
	if err := f.d.RawQueryRow(context.Background(), `SELECT MIN(o.starts_at) FROM calendar_occurrences o JOIN calendar_window_sets s ON s.id = o.set_id
		WHERE s.host_count = 3 AND o.starts_at >= '2026-03-29' AND o.starts_at < '2026-03-30'`).Scan(&spring); err != nil {
		t.Fatal(err)
	}
	if err := f.d.RawQueryRow(context.Background(), `SELECT MIN(o.starts_at) FROM calendar_occurrences o JOIN calendar_window_sets s ON s.id = o.set_id
		WHERE s.host_count = 3 AND o.starts_at >= '2026-03-30' AND o.starts_at < '2026-03-31'`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC); !spring.Equal(want) {
		t.Errorf("spring-forward day window at %v, want %v (01:30 skipped, moved to 02:30 BST)", spring, want)
	}
	if want := time.Date(2026, 3, 30, 0, 30, 0, 0, time.UTC); !after.Equal(want) {
		t.Errorf("first BST window at %v, want %v", after, want)
	}
}

func TestChangeTriggersAndPartialRebuild(t *testing.T) {
	f := newMatFixture(t)
	f.policy("pa", dailyUTC, 10)
	f.policy("pb", dailyUTC, 20)
	for _, h := range []string{"h1", "h2"} {
		f.host(h, "active")
	}
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('pa', 'host', 'h1'), ('pb', 'host', 'h2')`)
	f.exec(`INSERT INTO scheduled_reports (id, name, cron_expr, next_run_at) VALUES ('rep', 'Daily', '0 8 * * *', $1)`, testNow.Add(20*time.Hour))
	f.rebuild(testNow, true)
	scopes := func() string {
		var s string
		if err := f.d.RawQueryRow(context.Background(), `SELECT COALESCE(string_agg(DISTINCT scope || ':' || source_id, ','), '') FROM calendar_changes`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := scopes(); s != "" {
		t.Fatalf("a build left changes behind: %s", s)
	}
	f.exec(`UPDATE hosts SET last_update = NOW(), status = 'inactive' WHERE id = 'h1'`)
	f.exec(`UPDATE scheduled_reports SET last_run_at = NOW(), next_run_at = NOW() + interval '1 day', name = 'Renamed'`)
	if s := scopes(); s != "" {
		t.Fatalf("report runs and host reports must not mark the calendar: %s", s)
	}
	pbRows := f.count(`SELECT COUNT(*) FROM calendar_occurrences WHERE source_id = 'pb'`)
	f.exec(`UPDATE policies SET settings = replace(settings::text, '02:00', '05:00')::jsonb WHERE id = 'pa'`)
	f.exec(`UPDATE scheduled_reports SET cron_expr = '0 9 * * *'`)
	if s := scopes(); s != "policy:pa,report:rep" {
		t.Fatalf("scopes = %q", s)
	}
	if st, _ := f.store.BuildState(f.ctx); !st.Pending {
		t.Fatalf("state not pending after a change")
	}
	f.exec(`UPDATE calendar_occurrences SET capped = true WHERE source_id = 'pb'`)
	stats := f.rebuild(testNow.Add(time.Hour), false)
	if stats.Full || stats.Sets != 1 || stats.Reports == 0 {
		t.Fatalf("partial stats = %+v", stats)
	}
	if n := f.count(`SELECT COUNT(*) FROM calendar_occurrences WHERE source_id = 'pb' AND capped`); n != pbRows {
		t.Fatalf("a policy rebuild touched another policy's rows")
	}
	if n := f.count(`SELECT COUNT(*) FROM calendar_occurrences WHERE source_id = 'pa' AND EXTRACT(HOUR FROM starts_at) <> 5`); n != 0 {
		t.Fatalf("%d pa windows not at 05:00", n)
	}
	if n := f.count(`SELECT COUNT(*) FROM calendar_occurrences WHERE kind = 'scheduled_report' AND EXTRACT(HOUR FROM starts_at) <> 9`); n != 0 {
		t.Fatalf("%d report runs not at 09:00", n)
	}
	if s := scopes(); s != "" {
		t.Fatalf("changes left after a rebuild: %s", s)
	}
	for _, c := range []struct{ sql, want string }{
		{`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'g', NOW())`, ""},
		{`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', 'h1', 'g')`, "windows:"},
		{`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('h2', '{}')`, "windows:"},
		{`UPDATE policies SET priority = 5 WHERE id = 'pb'`, "windows:"},
		{`UPDATE hosts SET status = 'pending' WHERE id = 'h2'`, "windows:"},
		{`DELETE FROM hosts WHERE id = 'h2'`, "windows:"},
	} {
		f.exec(`DELETE FROM calendar_changes`)
		f.exec(c.sql)
		if s := scopes(); s != c.want {
			t.Errorf("%s: scopes = %q, want %q", c.sql, s, c.want)
		}
	}
	f.exec(`DELETE FROM calendar_changes`)
	f.exec(`INSERT INTO settings (id, updated_at) SELECT 's', NOW() WHERE NOT EXISTS (SELECT 1 FROM settings)`)
	f.exec(`UPDATE settings SET timezone = 'Europe/Berlin'`)
	if s := scopes(); s != "windows:" {
		t.Errorf("timezone change: scopes = %q", s)
	}
}

func TestGeneratorReportCap(t *testing.T) {
	f := newMatFixture(t)
	f.exec(`INSERT INTO scheduled_reports (id, name, cron_expr, next_run_at) VALUES ('fast', 'Fast', '* * * * *', $1), ('daily', 'Daily', '0 8 * * *', $2), ('off', 'Off', '0 8 * * *', $2)`,
		testNow.Add(time.Minute), testNow.Add(20*time.Hour))
	f.exec(`UPDATE scheduled_reports SET enabled = false WHERE id = 'off'`)
	f.rebuild(testNow, true)
	if n := f.count(`SELECT COUNT(*) FROM calendar_occurrences WHERE source_id = 'fast'`); n != maxReportOccurrences {
		t.Fatalf("fast report has %d rows", n)
	}
	if n := f.count(`SELECT COUNT(*) FROM calendar_occurrences WHERE source_id = 'fast' AND capped`); n != 1 {
		t.Fatalf("fast report capped rows = %d", n)
	}
	if n := f.count(`SELECT COUNT(*) FROM calendar_occurrences WHERE source_id = 'off'`); n != 0 {
		t.Fatalf("disabled report has %d rows", n)
	}
	days := int(MaterialisedFuture / (24 * time.Hour))
	if n := f.count(`SELECT COUNT(*) FROM calendar_occurrences WHERE source_id = 'daily'`); n < days-1 || n > days+1 {
		t.Fatalf("daily report has %d rows", n)
	}
	perms := Viewer{Perms: allPerms}
	q := Query{From: testNow, To: testNow.Add(3 * 24 * time.Hour), Kinds: []Kind{KindScheduledReport}}
	res, err := NewBuilder(f.store).WithClock(func() time.Time { return testNow }).Build(f.ctx, perms, Env{OrgTimezone: "UTC"}, q)
	if err != nil {
		t.Fatal(err)
	}
	want, err := NewBuilder(onRequestOnly{f.store}).WithClock(func() time.Time { return testNow }).Build(f.ctx, perms, Env{OrgTimezone: "UTC"}, q)
	if err != nil {
		t.Fatal(err)
	}
	diffEvents(t, "reports", want.Events, res.Events, want.Truncated, res.Truncated)
	q.From, q.To = testNow.Add(2*24*time.Hour), testNow.Add(3*24*time.Hour)
	res, err = NewBuilder(f.store).WithClock(func() time.Time { return testNow }).Build(f.ctx, perms, Env{OrgTimezone: "UTC"}, q)
	if err != nil || !res.Truncated {
		t.Fatalf("a range past the capped report's rows must be marked truncated: %v %v", res.Truncated, err)
	}
}

func TestReadPathColdStartAndHorizon(t *testing.T) {
	f := newMatFixture(t)
	f.policy("pa", dailyUTC, 10)
	f.host("h1", "active")
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('pa', 'host', 'h1')`)
	requests := 0
	build := func(q Query) (Result, int) {
		spy := &spySource{CalendarStore: f.store}
		res, err := NewBuilder(spy).WithClock(func() time.Time { return testNow }).WithRebuildRequest(func(context.Context) { requests++ }).
			Build(f.ctx, Viewer{Perms: allPerms}, Env{OrgTimezone: "UTC"}, q)
		if err != nil {
			t.Fatal(err)
		}
		return res, spy.pages
	}
	week := Query{From: testNow.Add(-3 * 24 * time.Hour), To: testNow.Add(4 * 24 * time.Hour), Kinds: []Kind{KindPolicyWindow}}
	res, pages := build(week)
	if pages != 0 || requests != 1 || len(res.Events) != 7 {
		t.Fatalf("cold start: pages=%d requests=%d events=%d", pages, requests, len(res.Events))
	}
	f.rebuild(testNow, true)
	res, pages = build(week)
	if pages == 0 || requests != 1 || len(res.Events) != 7 {
		t.Fatalf("built: pages=%d requests=%d events=%d", pages, requests, len(res.Events))
	}
	far := Query{From: testNow.Add(200 * 24 * time.Hour), To: testNow.Add(207 * 24 * time.Hour), Kinds: []Kind{KindPolicyWindow}}
	res, pages = build(far)
	if pages != 0 || len(res.Events) != 7 {
		t.Fatalf("beyond the horizon: pages=%d events=%d", pages, len(res.Events))
	}
	f.exec(`UPDATE policies SET name = 'renamed' WHERE id = 'pa'`)
	_, pages = build(week)
	if pages == 0 || requests != 2 {
		t.Fatalf("pending change: pages=%d requests=%d", pages, requests)
	}
	res, err := NewBuilder(f.store).WithClock(func() time.Time { return testNow }).WithRebuildRequest(func(context.Context) { requests++ }).
		Build(f.ctx, Viewer{Perms: allPerms}, Env{OrgTimezone: "Europe/Paris"}, week)
	if err != nil || requests != 3 || len(res.Events) != 7 {
		t.Fatalf("timezone mismatch: %v requests=%d events=%d", err, requests, len(res.Events))
	}
}

func seedPerHostWindows(f *matFixture, hosts, policies int) {
	f.t.Helper()
	for p := 0; p < policies; p++ {
		f.policy(fmt.Sprintf("pol%02d", p), dailyUTC, 10+p)
	}
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
		SELECT 'h' || lpad(i::text, 5, '0'), 'name-h' || lpad(i::text, 5, '0'), 'linux', '1', NOW(), 'h' || i, 'h' || i FROM generate_series(0, $1 - 1) i`, hosts)
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id)
		SELECT 'pol' || lpad((i % $2)::text, 2, '0'), 'host', 'h' || lpad(i::text, 5, '0') FROM generate_series(0, $1 - 1) i`, hosts, policies)
	f.exec(`INSERT INTO host_policy_overrides (host_id, settings)
		SELECT 'h' || lpad(i::text, 5, '0'), jsonb_build_object('version', 1, 'schedule', jsonb_build_object('window_start',
			lpad(((i / $2) / 60 % 24)::text, 2, '0') || ':' || lpad(((i / $2) % 60)::text, 2, '0')))
		FROM generate_series(0, $1 - 1) i`, hosts, policies)
	f.exec(`DELETE FROM calendar_changes`)
}

func BenchmarkCalendarRead5000PerHostWindows(b *testing.B) {
	f := newMatFixture(b)
	seedPerHostWindows(f, 5000, 50)
	f.rebuild(testNow, true)
	env := Env{OrgTimezone: "UTC", ContextHost: "ctx"}
	page := Query{From: testNow.Add(-7 * 24 * time.Hour), To: testNow.Add(35 * 24 * time.Hour)}
	feed := Query{From: testNow.Add(-FeedPast), To: testNow.Add(FeedFuture), Limit: MaxEvents}
	for _, src := range []struct {
		name string
		s    Source
	}{{"on-request", onRequestOnly{f.store}}, {"materialised", f.store}} {
		b.Run("events/"+src.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := NewBuilder(src.s).WithClock(func() time.Time { return testNow }).Build(f.ctx, Viewer{Perms: allPerms}, env, page); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("feed/"+src.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				res, err := NewBuilder(src.s).WithClock(func() time.Time { return testNow }).Build(f.ctx, Viewer{Perms: allPerms}, env, feed)
				if err != nil {
					b.Fatal(err)
				}
				if err := WriteICS(io.Discard, res.Events, ICSOptions{Name: "f", Detail: "full", Now: testNow}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkGenerator5000PerHostWindows(b *testing.B) {
	f := newMatFixture(b)
	seedPerHostWindows(f, 5000, 50)
	b.ReportAllocs()
	for b.Loop() {
		f.rebuild(testNow, true)
	}
}

func (s *spySource) WindowSetIDs(ctx context.Context, policyIDs, hiddenPolicies, groupIDs []string) ([]string, error) {
	s.pages++
	return s.CalendarStore.WindowSetIDs(ctx, policyIDs, hiddenPolicies, groupIDs)
}
