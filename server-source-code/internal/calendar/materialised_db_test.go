package calendar

import (
	"context"
	"errors"
	"fmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"io"
	"math/rand"
	"net/url"
	"os"
	"slices"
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
	return NewGenerator(f.store, func(context.Context, *string) string { return "UTC" }, nil).WithClock(func() time.Time { return now })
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

func fromTable(res Result, k Kind) bool {
	return slices.Contains(res.fromTable, k)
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
		id := fmt.Sprintf("h%03d", i)
		status := "active"
		if rng.Intn(10) == 0 {
			status = "pending"
		}
		f.host(id, status)
		f.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ($1, $1, $2)`, id, fmt.Sprintf("g%d", rng.Intn(3)))
		if rng.Intn(3) == 0 {
			f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ($1, 'host', $2)`, fmt.Sprintf("p%d", rng.Intn(npol)), id)
		}
		switch rng.Intn(6) {
		case 0, 1:
			f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, $2::jsonb)`, id, scheduleJSON(rng, false))
		case 2:
			f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, '{"version":1,"schedule":{"approval":"required"}}')`, id)
		case 3:
			f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, '{"version":1,"schedule":{"window_minutes":30}}')`, id)
		}
	}
}

func (f *matFixture) seedManyOnOnePolicy(override string) {
	f.policy("pa", dailyUTC, 10)
	for i := 0; i < 120; i++ {
		id := fmt.Sprintf("h%03d", i)
		f.host(id, "active")
		f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('pa', 'host', $1)`, id)
		if i%2 == 0 {
			f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, $2::jsonb)`, id, override)
		}
	}
}

func TestMaterialisedMatchesNaiveAndOnRequest(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	bases := []time.Time{time.Date(2026, 3, 20, 10, 0, 0, 0, time.UTC), time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC), testNow}
	var compared, truncated, merged, scanned, big int
	for scenario := 0; scenario < 9; scenario++ {
		f := newMatFixture(t)
		switch scenario {
		case 6:
			f.seedManyOnOnePolicy(`{"version":1,"schedule":{"window_minutes":30}}`)
		case 7:
			f.seedManyOnOnePolicy(`{"version":1,"schedule":{"approval":"required"}}`)
		case 8:
			f.seedRandom(rng, 130)
		default:
			f.seedRandom(rng, 4+rng.Intn(60))
		}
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
				if e.Refs.HostCount > refHostLimit {
					big++
				}
			}
			clock := func() time.Time { return now }
			mat, err := NewBuilder(f.store).WithClock(clock).Build(f.ctx, Viewer{Perms: allPerms}, env, c.q)
			if err != nil {
				t.Fatal(err)
			}
			if fromTable(mat, KindPolicyWindow) {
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
	if compared < 1000 || truncated < 20 || merged < 100 || scanned < 700 || big < 50 {
		t.Errorf("the randomised cases are too thin: %d events, %d truncated, %d merged, %d scanned, %d over 50 hosts", compared, truncated, merged, scanned, big)
	}
	t.Logf("compared %d events, %d truncated queries, %d merged windows, %d over 50 hosts, %d queries read pre-generated rows", compared, truncated, merged, big, scanned)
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
	if !st.BuiltFrom.Equal(testNow.Add(-MaterialisedPast)) || !st.BuiltThrough.Equal(testNow.Add(MaterialisedFuture)) || st.MaxWindow != time.Hour || st.PendingWindows {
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
		if err := <-errs; err != nil && !errors.Is(err, store.ErrCalendarRebuildBusy) {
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
	if st, _ := f.store.BuildState(f.ctx); !st.PendingWindows {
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
		{`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m2', 'h1', 'g') ON CONFLICT (host_id, host_group_id) DO NOTHING`, ""},
		{`DELETE FROM host_group_memberships WHERE host_id = 'nobody'`, ""},
		{`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, status) VALUES ('hpend', 'hpend', 'linux', '1', NOW(), 'hpend', 'hpend', 'pending')`, ""},
		{`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('mp', 'hpend', 'g')`, ""},
		{`DELETE FROM host_group_memberships WHERE id = 'mp'`, ""},
		{`UPDATE policy_assignments SET target_id = target_id WHERE false`, ""},
		{`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('h2', '{"version":1}')`, ""},
		{`UPDATE host_policy_overrides SET settings = '{"version":1,"reboot":{"reboot_policy":"never"}}' WHERE host_id = 'h2'`, ""},
		{`UPDATE host_policy_overrides SET settings = '{"version":1,"schedule":{"window_start":"04:00"}}' WHERE host_id = 'h2'`, "windows:"},
		{`DELETE FROM host_policy_overrides WHERE host_id = 'h2'`, "windows:"},
		{`UPDATE policies SET priority = 5 WHERE id = 'pb'`, "windows:"},
		{`INSERT INTO policies (id, name, priority, settings) VALUES ('pc', 'pc', 50, '{}')`, "policy:pc"},
		{`DELETE FROM policies WHERE id = 'pc'`, "policy:pc"},
		{`UPDATE hosts SET agent_permissions = '{"allow":true}'::jsonb WHERE id = 'h1'`, ""},
		{`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, status) VALUES ('hp', 'hp', 'linux', '1', NOW(), 'hp', 'hp', 'pending')`, ""},
		{`UPDATE hosts SET last_update = NOW(), status = 'active' WHERE id = 'hp'`, "windows:"},
		{`UPDATE hosts SET status = 'pending' WHERE id = 'hp'`, "windows:"},
		{`DELETE FROM hosts WHERE id = 'hp'`, ""},
		{`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ('hq', 'hq', 'linux', '1', NOW(), 'hq', 'hq')`, "windows:"},
		{`DELETE FROM hosts WHERE id = 'hq'`, "windows:"},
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

func TestReadPathColdStartHorizonAndPending(t *testing.T) {
	f := newMatFixture(t)
	f.policy("pa", dailyUTC, 10)
	f.host("h1", "active")
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('pa', 'host', 'h1')`)
	f.exec(`INSERT INTO scheduled_reports (id, name, cron_expr, next_run_at) VALUES ('rep', 'Daily', '0 8 * * *', $1)`, testNow.Add(20*time.Hour))
	requests := 0
	build := func(q Query, tz string) Result {
		res, err := NewBuilder(f.store).WithClock(func() time.Time { return testNow }).WithRebuildRequest(func(context.Context) { requests++ }).
			Build(f.ctx, Viewer{Perms: allPerms}, Env{OrgTimezone: tz}, q)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	week := Query{From: testNow.Add(-3 * 24 * time.Hour), To: testNow.Add(4 * 24 * time.Hour), Kinds: []Kind{KindPolicyWindow, KindScheduledReport}}
	count := func(res Result, k Kind) int {
		n := 0
		for _, e := range res.Events {
			if e.Kind == k {
				n++
			}
		}
		return n
	}
	res := build(week, "UTC")
	if len(res.fromTable) != 0 || requests != 1 || count(res, KindPolicyWindow) != 7 || count(res, KindScheduledReport) != 4 {
		t.Fatalf("cold start: table=%v requests=%d events=%d", res.fromTable, requests, len(res.Events))
	}
	f.rebuild(testNow, true)
	res = build(week, "UTC")
	if !fromTable(res, KindPolicyWindow) || !fromTable(res, KindScheduledReport) || requests != 1 || count(res, KindPolicyWindow) != 7 || count(res, KindScheduledReport) != 4 {
		t.Fatalf("built: table=%v requests=%d events=%d", res.fromTable, requests, len(res.Events))
	}
	far := Query{From: testNow.Add(200 * 24 * time.Hour), To: testNow.Add(207 * 24 * time.Hour), Kinds: []Kind{KindPolicyWindow}}
	if res = build(far, "UTC"); len(res.fromTable) != 0 || len(res.Events) != 7 {
		t.Fatalf("beyond the horizon: table=%v events=%d", res.fromTable, len(res.Events))
	}
	f.exec(`UPDATE policies SET settings = replace(settings::text, '02:00', '06:00')::jsonb WHERE id = 'pa'`)
	res = build(week, "UTC")
	if fromTable(res, KindPolicyWindow) || !fromTable(res, KindScheduledReport) || requests != 2 {
		t.Fatalf("pending window change: table=%v requests=%d", res.fromTable, requests)
	}
	for _, e := range res.Events {
		if e.Kind == KindPolicyWindow && e.Start.Hour() != 6 {
			t.Fatalf("a pending change served the old window %v", e.Start)
		}
	}
	f.exec(`UPDATE scheduled_reports SET cron_expr = '0 9 * * *'`)
	res = build(week, "UTC")
	if fromTable(res, KindScheduledReport) {
		t.Fatalf("pending report change read the stored runs")
	}
	f.rebuild(testNow, false)
	if res = build(week, "Europe/Paris"); len(res.fromTable) != 0 || count(res, KindPolicyWindow) != 7 {
		t.Fatalf("timezone mismatch: table=%v events=%d", res.fromTable, len(res.Events))
	}
}

func TestIncrementalRebuildTouchesOneSet(t *testing.T) {
	f := newMatFixture(t)
	seedPerHostWindows(f, 200, 10)
	f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'g', NOW())`)
	f.exec(`DELETE FROM calendar_changes`)
	f.rebuild(testNow, true)
	rows := f.count(`SELECT COUNT(*) FROM calendar_occurrences`)
	f.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', 'h00007', 'g')`)
	stats := f.rebuild(testNow, false)
	if stats.Full || stats.Sets != 0 || stats.SetsDeleted != 0 || stats.SetsUpdated != 1 || stats.Windows != 0 || stats.Hosts != 0 {
		t.Fatalf("group change stats = %+v", stats)
	}
	if n := f.count(`SELECT COUNT(*) FROM calendar_window_sets WHERE 'g' = ANY(group_ids)`); n != 1 {
		t.Fatalf("%d sets carry the new group", n)
	}
	f.exec(`UPDATE host_policy_overrides SET settings = '{"version":1,"schedule":{"window_start":"12:34"}}' WHERE host_id = 'h00007'`)
	stats = f.rebuild(testNow, false)
	if stats.Sets != 1 || stats.SetsDeleted != 1 || stats.SetsUpdated != 0 || stats.Hosts != 1 || stats.Windows < 270 || stats.Windows > 290 {
		t.Fatalf("schedule change stats = %+v", stats)
	}
	if n := f.count(`SELECT COUNT(*) FROM calendar_occurrences`); n != rows {
		t.Fatalf("%d rows after moving one host, want %d", n, rows)
	}
	f.exec(`UPDATE host_policy_overrides SET settings = '{"version":1,"schedule":{"window_start":"00:01"}}' WHERE host_id = 'h00007'`)
	stats = f.rebuild(testNow, false)
	if stats.Sets != 0 || stats.SetsDeleted != 1 || stats.SetsUpdated != 1 || stats.Hosts != 1 || stats.Windows != 0 {
		t.Fatalf("joining an existing set stats = %+v", stats)
	}
	rows = f.count(`SELECT COUNT(*) FROM calendar_occurrences`)
	stats = f.rebuild(testNow.Add(24*time.Hour), true)
	if stats.Sets != 0 || stats.SetsDeleted != 0 || stats.Windows < 198 || stats.Windows > 200 {
		t.Fatalf("daily horizon move stats = %+v, want one new window per set", stats)
	}
	if n := f.count(`SELECT COUNT(*) FROM calendar_occurrences`); n < rows-2 || n > rows+2 {
		t.Fatalf("%d rows after a day, want about %d", n, rows)
	}
	layers, members := f.layers()
	q := Query{From: testNow, To: testNow.Add(48 * time.Hour), Kinds: []Kind{KindPolicyWindow}}
	env := Env{OrgTimezone: "UTC"}
	clock := func() time.Time { return testNow.Add(24 * time.Hour) }
	want, wantTrunc := naivePolicyWindows(layers, members, env, q, clock())
	res, err := NewBuilder(f.store).WithClock(clock).Build(f.ctx, Viewer{Perms: allPerms}, env, q)
	if err != nil || !fromTable(res, KindPolicyWindow) {
		t.Fatalf("read after incremental builds: %v %v", err, res.fromTable)
	}
	diffEvents(t, "after incremental builds", want, res.Events, wantTrunc, res.Truncated)
}

func TestSetHostGroupsResaveRecordsNothing(t *testing.T) {
	f := newMatFixture(t)
	f.host("h1", "active")
	for _, g := range []string{"g1", "g2"} {
		f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ($1, $1, NOW())`, g)
	}
	hosts := store.NewHostsStore(&hostctx.DBResolver{Default: f.d})
	if err := hosts.SetHostGroupsChecked(f.ctx, []string{"h1"}, []string{"g1", "g2"}, nil); err != nil {
		t.Fatal(err)
	}
	f.exec(`DELETE FROM calendar_changes`)
	if err := hosts.SetHostGroupsChecked(f.ctx, []string{"h1"}, []string{"g2", "g1"}, nil); err != nil {
		t.Fatal(err)
	}
	if n := f.count(`SELECT COUNT(*) FROM calendar_changes`); n != 0 {
		t.Fatalf("re-saving the same groups recorded %d changes", n)
	}
	if err := hosts.SetHostGroupsChecked(f.ctx, []string{"h1"}, []string{"g2"}, nil); err != nil {
		t.Fatal(err)
	}
	if n := f.count(`SELECT COUNT(*) FROM calendar_changes`); n != 1 {
		t.Fatalf("leaving a group recorded %d changes", n)
	}
	if n := f.count(`SELECT COUNT(*) FROM host_group_memberships WHERE host_id = 'h1'`); n != 1 {
		t.Fatalf("%d memberships left", n)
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
	var wal float64
	n := 0
	for b.Loop() {
		b.StopTimer()
		f.exec(`DELETE FROM calendar_build_state`)
		f.exec(`DELETE FROM calendar_occurrences`)
		f.exec(`DELETE FROM calendar_window_sets`)
		lsn := f.walLSN()
		b.StartTimer()
		f.rebuild(testNow, true)
		b.StopTimer()
		wal += f.walSince(lsn)
		n++
		b.StartTimer()
	}
	b.ReportMetric(wal/float64(n), "wal-B/op")
}

func (f *matFixture) walLSN() string {
	var lsn string
	if err := f.d.RawQueryRow(context.Background(), `SELECT pg_current_wal_lsn()::text`).Scan(&lsn); err != nil {
		f.t.Fatal(err)
	}
	return lsn
}

func (f *matFixture) walSince(lsn string) float64 {
	var n float64
	if err := f.d.RawQueryRow(context.Background(), `SELECT pg_wal_lsn_diff(pg_current_wal_lsn(), $1::pg_lsn)::float8`, lsn).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func BenchmarkIncrementalRebuild5000(b *testing.B) {
	f := newMatFixture(b)
	seedPerHostWindows(f, 5000, 50)
	f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'g', NOW())`)
	f.exec(`DELETE FROM calendar_changes`)
	f.rebuild(testNow, true)
	cases := []struct {
		name   string
		change func(i int)
	}{
		{"agent-permissions", func(i int) {
			f.exec(`UPDATE hosts SET agent_permissions = jsonb_build_object('n', $1::int) WHERE id = 'h00007'`, i)
		}},
		{"group-membership", func(i int) {
			if i%2 == 0 {
				f.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', 'h00007', 'g')`)
			} else {
				f.exec(`DELETE FROM host_group_memberships WHERE id = 'm'`)
			}
		}},
		{"override-start", func(i int) {
			f.exec(`UPDATE host_policy_overrides SET settings = jsonb_build_object('version', 1, 'schedule', jsonb_build_object('window_start', $1::text)) WHERE host_id = 'h00007'`,
				fmt.Sprintf("23:%02d", i%60))
		}},
	}
	for _, c := range cases {
		b.Run(c.name, func(b *testing.B) {
			var wal float64
			i := 0
			for b.Loop() {
				b.StopTimer()
				c.change(i)
				i++
				lsn := f.walLSN()
				b.StartTimer()
				f.rebuild(testNow, false)
				b.StopTimer()
				wal += f.walSince(lsn)
				b.StartTimer()
			}
			b.ReportMetric(wal/float64(i), "wal-B/op")
		})
	}
	b.Run("daily", func(b *testing.B) {
		var wal float64
		day := 0
		for b.Loop() {
			day++
			b.StopTimer()
			f.exec(`CHECKPOINT`)
			lsn := f.walLSN()
			b.StartTimer()
			f.rebuild(testNow.Add(time.Duration(day)*24*time.Hour), true)
			b.StopTimer()
			wal += f.walSince(lsn)
			b.StartTimer()
		}
		b.ReportMetric(wal/float64(day), "wal-B/op")
	})
}

func (f *matFixture) addHostOnPolicy(id, policyID, start string) {
	f.host(id, "active")
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ($1, 'host', $2)`, policyID, id)
	f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, jsonb_build_object('version', 1, 'schedule', jsonb_build_object('window_start', $2::text)))`, id, start)
}

func TestWindowsCapHysteresisAndBudget(t *testing.T) {
	f := newMatFixture(t)
	seedPerHostWindows(f, 20, 2)
	oldMax, oldResume, oldBudget := maxWindowRows, resumeWindowRows, rebuildBudgetRows
	maxWindowRows, resumeWindowRows, rebuildBudgetRows = 5700, 5400, 6000
	defer func() { maxWindowRows, resumeWindowRows, rebuildBudgetRows = oldMax, oldResume, oldBudget }()
	if stats := f.rebuild(testNow, true); stats.Capped || stats.Sets != 20 {
		t.Fatalf("20 sets under the cap: %+v", stats)
	}
	f.addHostOnPolicy("hx1", "pol00", "21:01")
	stats := f.rebuild(testNow.Add(time.Minute), false)
	if !stats.Capped {
		t.Fatalf("21 sets over the cap: %+v", stats)
	}
	if n := f.count(`SELECT COUNT(*) FROM calendar_occurrences WHERE kind = 'policy_window'`); n != 0 {
		t.Fatalf("%d window rows kept over the cap", n)
	}
	q := Query{From: testNow, To: testNow.Add(24 * time.Hour), Kinds: []Kind{KindPolicyWindow}}
	res, err := NewBuilder(f.store).WithClock(func() time.Time { return testNow }).Build(f.ctx, Viewer{Perms: allPerms}, Env{OrgTimezone: "UTC"}, q)
	if err != nil || fromTable(res, KindPolicyWindow) || len(res.Events) != 21 {
		t.Fatalf("capped read: %v table=%v events=%d", err, res.fromTable, len(res.Events))
	}
	f.exec(`DELETE FROM hosts WHERE id = 'hx1'`)
	if stats := f.rebuild(testNow.Add(2*time.Minute), false); !stats.Capped {
		t.Fatalf("20 sets are above the resume mark and must stay capped: %+v", stats)
	}
	f.exec(`DELETE FROM hosts WHERE id = 'h00019'`)
	_, err = f.generator(testNow.Add(3*time.Minute)).Rebuild(f.ctx, false)
	cool, ok := errors.AsType[*RebuildCooldownError](err)
	if !ok || cool.RetryAfter < 2*time.Minute || cool.RetryAfter > 3*time.Minute {
		t.Fatalf("leaving the cap must wait for the budget to refill: %v", err)
	}
	if st, _ := f.store.BuildState(f.ctx); !st.WindowsCapped || !st.PendingWindows {
		t.Fatalf("a deferred build must leave the state and the changes alone: %+v", st)
	}
	if stats := f.rebuild(testNow.Add(7*time.Minute), false); stats.Capped || stats.Sets != 19 {
		t.Fatalf("19 sets after the budget window: %+v", stats)
	}
}

func TestRebuildBudgetThrottlesSmallAndReportEdits(t *testing.T) {
	f := newMatFixture(t)
	seedPerHostWindows(f, 200, 10)
	old := rebuildBudgetRows
	rebuildBudgetRows = 10_000
	defer func() { rebuildBudgetRows = old }()
	f.rebuild(testNow, true)
	at := testNow.Add(time.Minute)
	applied := 0
	var err error
	for i := 0; i < 40; i++ {
		f.exec(`UPDATE host_policy_overrides SET settings = jsonb_build_object('version', 1, 'schedule', jsonb_build_object('window_start', $1::text)) WHERE host_id = 'h00007'`,
			fmt.Sprintf("22:%02d", i))
		if _, err = f.generator(at).Rebuild(f.ctx, false); err != nil {
			break
		}
		applied++
	}
	cool, ok := errors.AsType[*RebuildCooldownError](err)
	if !ok || applied < 10 || applied > 20 || cool.RetryAfter > time.Minute {
		t.Fatalf("small edits: %d applied before %v", applied, err)
	}
	q := Query{From: testNow, To: testNow.Add(24 * time.Hour), Kinds: []Kind{KindPolicyWindow}}
	res, err := NewBuilder(f.store).WithClock(func() time.Time { return at }).Build(f.ctx, Viewer{Perms: allPerms}, Env{OrgTimezone: "UTC"}, q)
	if err != nil || fromTable(res, KindPolicyWindow) {
		t.Fatalf("deferred windows must be read on request: %v %v", err, res.fromTable)
	}
	later := testNow.Add(10 * time.Minute)
	f.rebuild(later, false)
	f.exec(`INSERT INTO scheduled_reports (id, name, cron_expr, next_run_at) SELECT 'rep' || i, 'R' || i, '0 8 * * *', $1 FROM generate_series(1, 20) i`, later.Add(time.Hour))
	if stats := f.rebuild(later.Add(time.Minute), false); stats.Reports < 3500 {
		t.Fatalf("report insert: %+v", stats)
	}
	f.exec(`UPDATE scheduled_reports SET cron_expr = '0 9 * * *'`)
	_, err = f.generator(later.Add(2*time.Minute)).Rebuild(f.ctx, false)
	if _, ok := errors.AsType[*RebuildCooldownError](err); !ok {
		t.Fatalf("a bulk report edit over the budget must wait: %v", err)
	}
}

func TestConcurrentRebuildsDoNotWait(t *testing.T) {
	f := newMatFixture(t)
	seedPerHostWindows(f, 50, 5)
	f.rebuild(testNow, true)
	start := time.Now()
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		go func() {
			_, err := f.generator(testNow.Add(time.Duration(i)*time.Hour)).Rebuild(f.ctx, true)
			errs <- err
		}()
	}
	var ok, busy int
	for i := 0; i < 4; i++ {
		switch err := <-errs; {
		case err == nil:
			ok++
		case errors.Is(err, store.ErrCalendarRebuildBusy):
			busy++
		default:
			t.Fatalf("concurrent rebuild: %v", err)
		}
	}
	if ok == 0 || ok+busy != 4 {
		t.Fatalf("ok=%d busy=%d", ok, busy)
	}
	if elapsed := time.Since(start); elapsed > 900*time.Millisecond {
		t.Errorf("concurrent rebuilds took %v; a busy context must be refused at once", elapsed)
	}
}

func TestBuildsNeverHoldTwoConnections(t *testing.T) {
	f := newMatFixture(t)
	seedPerHostWindows(f, 20, 2)
	f.exec(`INSERT INTO scheduled_reports (id, name, cron_expr, next_run_at, last_run_at) VALUES ('rep', 'Daily', '0 8 * * *', $1, $2)`, testNow.Add(20*time.Hour), testNow.Add(-4*time.Hour))
	f.exec(`DELETE FROM calendar_changes`)
	f.rebuild(testNow, true)
	var name string
	if err := f.d.RawQueryRow(context.Background(), `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	kinds := [][]Kind{{KindPolicyWindow, KindPatchRun, KindReboot}, {KindScheduledReport, KindAlert}, {KindPolicyWindow, KindScheduledReport, KindServerJob},
		{KindPatchRun, KindApprovalDeadline, KindRolloutRing}}
	for _, conns := range []int{1, 2, 5} {
		for _, builds := range []int{conns, conns + 2} {
			small, err := database.NewFromURL(context.Background(), u.String(), conns, 0, &config.Config{DBConnectTimeout: 5})
			if err != nil {
				t.Fatal(err)
			}
			st := store.NewCalendarStore(&hostctx.DBResolver{Default: small})
			ctx := hostctx.WithDB(context.Background(), small)
			errs := make(chan error, builds)
			start := time.Now()
			for i := 0; i < builds; i++ {
				go func() {
					c, cancel := context.WithTimeout(ctx, 5*time.Second)
					defer cancel()
					q := Query{From: testNow.Add(-24 * time.Hour), To: testNow.Add(24 * time.Hour), Kinds: kinds[i%len(kinds)]}
					res, err := NewBuilder(st).WithClock(func() time.Time { return testNow }).Build(c, Viewer{Perms: allPerms}, Env{OrgTimezone: "UTC", AlertsEnabled: true}, q)
					if err == nil && slices.Contains(q.Kinds, KindPolicyWindow) && !fromTable(res, KindPolicyWindow) {
						err = errors.New("windows not read from the table")
					}
					errs <- err
				}()
			}
			for i := 0; i < builds; i++ {
				if err := <-errs; err != nil {
					t.Fatalf("%d builds on a %d-connection pool: %v", builds, conns, err)
				}
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Errorf("%d builds on a %d-connection pool took %v", builds, conns, elapsed)
			}
			small.Close()
		}
	}
}

func BenchmarkHeavyEditOnOnePolicy5000(b *testing.B) {
	f := newMatFixture(b)
	seedPerHostWindows(f, 5000, 1)
	f.rebuild(testNow, true)
	feed := Query{From: testNow.Add(-FeedPast), To: testNow.Add(FeedFuture), Limit: MaxEvents}
	readFeed := func(at time.Time) (time.Duration, bool) {
		start := time.Now()
		res, err := NewBuilder(f.store).WithClock(func() time.Time { return at }).Build(f.ctx, Viewer{Perms: allPerms}, Env{OrgTimezone: "UTC"}, feed)
		if err != nil {
			b.Fatal(err)
		}
		return time.Since(start), fromTable(res, KindPolicyWindow)
	}
	edit := 0
	for b.Loop() {
		at := testNow.Add(time.Duration(edit*12+1) * time.Minute)
		edit++
		f.exec(`UPDATE host_policy_overrides SET settings = jsonb_set(settings, '{schedule,window_minutes}', to_jsonb($1::int))`, 30+edit)
		f.exec(`CHECKPOINT`)
		lsn := f.walLSN()
		start := time.Now()
		stats := f.rebuild(at, false)
		b.Logf("heavy edit %d: %v, %.0f MB WAL, sets +%d -%d, cost %d rows", edit, time.Since(start), f.walSince(lsn)/1e6, stats.Sets, stats.SetsDeleted, stats.Cost)
		f.exec(`UPDATE host_policy_overrides SET settings = jsonb_set(settings, '{schedule,window_minutes}', to_jsonb($1::int))`, 300+edit)
		lsn = f.walLSN()
		start = time.Now()
		_, err := f.generator(at.Add(time.Minute)).Rebuild(f.ctx, false)
		pendingRead, table := readFeed(at.Add(time.Minute))
		b.Logf("edit again a minute later: %v after %v, %.0f MB WAL; feed while pending %v (from table %v)", err, time.Since(start), f.walSince(lsn)/1e6, pendingRead, table)
		f.rebuild(at.Add(6*time.Minute), false)
		var dead int
		time.Sleep(1500 * time.Millisecond)
		if err := f.d.RawQueryRow(context.Background(), `SELECT n_dead_tup FROM pg_stat_user_tables WHERE relname = 'calendar_occurrences'`).Scan(&dead); err != nil {
			b.Fatal(err)
		}
		read, _ := readFeed(at.Add(6 * time.Minute))
		b.Logf("after the deferred edit lands: %d dead tuples, feed %v", dead, read)
	}
}

func TestOrphanWindowRowsAreNotShown(t *testing.T) {
	f := newMatFixture(t)
	seedPerHostWindows(f, 2, 1)
	f.rebuild(testNow, true)
	f.exec(`INSERT INTO calendar_occurrences (kind, source_id, set_id, starts_at, active_until, ends_at)
		VALUES ('policy_window', 'pol00', 'gone', $1, $2, $2)`, testNow.Add(3*time.Hour), testNow.Add(4*time.Hour))
	q := Query{From: testNow, To: testNow.Add(24 * time.Hour), Kinds: []Kind{KindPolicyWindow}}
	res, err := NewBuilder(f.store).WithClock(func() time.Time { return testNow }).Build(f.ctx, Viewer{Perms: allPerms}, Env{OrgTimezone: "UTC"}, q)
	if err != nil || !fromTable(res, KindPolicyWindow) {
		t.Fatalf("read: %v %v", err, res.fromTable)
	}
	for _, e := range res.Events {
		if e.Refs.HostCount == 0 {
			t.Fatalf("an orphan row showed as %q", e.Title)
		}
	}
	if len(res.Events) != 2 {
		t.Fatalf("%d events, want the two real windows", len(res.Events))
	}
}

func TestRebuildBudgetOverdraftIsRepaid(t *testing.T) {
	f := newMatFixture(t)
	seedPerHostWindows(f, 200, 10)
	old := rebuildBudgetRows
	rebuildBudgetRows = 10_000
	defer func() { rebuildBudgetRows = old }()
	f.rebuild(testNow, true)
	f.exec(`UPDATE policies SET settings = jsonb_set(settings, '{schedule,window_minutes}', '90')`)
	stats := f.rebuild(testNow.Add(time.Minute), false)
	if stats.Cost < 100_000 || stats.Sets != 200 {
		t.Fatalf("a rebuild larger than the bucket runs when the bucket is full: %+v", stats)
	}
	st, _ := f.store.BuildState(f.ctx)
	if st.BudgetTokens != -rebuildBudgetRows {
		t.Fatalf("the bucket must go into debt, at most one bucket deep: %d tokens", st.BudgetTokens)
	}
	f.exec(`UPDATE host_policy_overrides SET settings = jsonb_set(settings, '{schedule,window_start}', '"23:59"') WHERE host_id = 'h00007'`)
	gen := f.generator(testNow.Add(2 * time.Minute))
	_, err := gen.Rebuild(f.ctx, false)
	cool, ok := errors.AsType[*RebuildCooldownError](err)
	if !ok || cool.RetryAfter < 3*time.Minute || cool.RetryAfter > 6*time.Minute {
		t.Fatalf("a small edit a minute later must wait for the debt: %v", err)
	}
	f.exec(`UPDATE calendar_build_state SET budget_tokens = $1`, rebuildBudgetRows)
	if _, err := gen.Rebuild(f.ctx, false); err == nil {
		t.Fatalf("a refused context must not plan again until its refusal ends")
	}
	if _, err := f.generator(testNow.Add(2*time.Minute)).Rebuild(f.ctx, false); err != nil {
		t.Fatalf("with the debt paid the edit runs: %v", err)
	}
	if stats, err := gen.Rebuild(f.ctx, true); err != nil || !stats.Full {
		t.Fatalf("the daily build ignores the refusal: %+v %v", stats, err)
	}
}

func TestFirstBuildRunsOnlyWithoutState(t *testing.T) {
	f := newMatFixture(t)
	seedPerHostWindows(f, 10, 2)
	stats, err := f.generator(testNow).FirstBuild(f.ctx)
	if err != nil || stats.Skipped || stats.Sets != 10 {
		t.Fatalf("first build: %+v %v", stats, err)
	}
	if stats, err := f.generator(testNow.Add(time.Hour)).FirstBuild(f.ctx); err != nil || !stats.Skipped {
		t.Fatalf("a context with a build must be left alone: %+v %v", stats, err)
	}
}

func TestFeedsServeStoredRowsWhilePending(t *testing.T) {
	f := newMatFixture(t)
	f.policy("pa", dailyUTC, 10)
	f.host("h1", "active")
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('pa', 'host', 'h1')`)
	week := Query{From: testNow.Add(-3 * 24 * time.Hour), To: testNow.Add(4 * 24 * time.Hour), Kinds: []Kind{KindPolicyWindow}}
	feed := week
	feed.AllowStale = true
	requests := 0
	build := func(q Query, tz string) Result {
		res, err := NewBuilder(f.store).WithClock(func() time.Time { return testNow }).WithRebuildRequest(func(context.Context) { requests++ }).
			Build(f.ctx, Viewer{Perms: allPerms}, Env{OrgTimezone: tz}, q)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := build(feed, "UTC"); fromTable(res, KindPolicyWindow) || requests != 1 {
		t.Fatalf("no build yet: a feed is answered on request: %v", res.fromTable)
	}
	f.rebuild(testNow, true)
	f.exec(`UPDATE policies SET settings = replace(settings::text, '02:00', '06:00')::jsonb WHERE id = 'pa'`)
	res := build(feed, "UTC")
	if !fromTable(res, KindPolicyWindow) || requests != 2 || len(res.Events) != 7 || res.Events[0].Start.Hour() != 2 {
		t.Fatalf("pending: a feed keeps the stored rows: table=%v requests=%d", res.fromTable, requests)
	}
	if res := build(week, "UTC"); fromTable(res, KindPolicyWindow) || res.Events[0].Start.Hour() != 6 {
		t.Fatalf("pending: the page stays exact")
	}
	if res := build(feed, "Europe/Paris"); fromTable(res, KindPolicyWindow) {
		t.Fatalf("stored rows built for another org time zone must not be served")
	}
	f.exec(`UPDATE calendar_changes SET created_at = $1`, testNow.Add(-16*time.Minute))
	if res := build(feed, "UTC"); fromTable(res, KindPolicyWindow) {
		t.Fatalf("changes pending for more than 15 minutes must not be served stale")
	}
}

func TestDebtDoesNotKeepDeletedPoliciesInFeeds(t *testing.T) {
	f := newMatFixture(t)
	seedPerHostWindows(f, 200, 10)
	old := rebuildBudgetRows
	rebuildBudgetRows = 10_000
	defer func() { rebuildBudgetRows = old }()
	f.rebuild(testNow, true)
	f.exec(`UPDATE policies SET settings = jsonb_set(settings, '{schedule,window_minutes}', '90')`)
	f.rebuild(testNow.Add(time.Minute), false)
	st, _ := f.store.BuildState(f.ctx)
	if st.BudgetTokens < -rebuildBudgetRows {
		t.Fatalf("one rebuild left %d tokens, more than one bucket of debt", st.BudgetTokens)
	}
	f.exec(`DELETE FROM hosts WHERE id IN ('h00017', 'h00018')`)
	f.exec(`DELETE FROM policies WHERE id = 'pol07'`)
	if _, err := f.generator(testNow.Add(2*time.Minute)).Rebuild(f.ctx, false); err == nil {
		t.Fatalf("the deletion must wait for the debt")
	}
	q := Query{From: testNow.Add(-FeedPast), To: testNow.Add(FeedFuture), Kinds: []Kind{KindPolicyWindow}, AllowStale: true}
	res, err := NewBuilder(f.store).WithClock(func() time.Time { return testNow.Add(2 * time.Minute) }).Build(f.ctx, Viewer{Perms: allPerms}, Env{OrgTimezone: "UTC"}, q)
	if err != nil || !fromTable(res, KindPolicyWindow) {
		t.Fatalf("feed: %v %v", err, res.fromTable)
	}
	for _, e := range res.Events {
		if e.Refs.PolicyID == "pol07" {
			t.Fatalf("a deleted policy is still served: %s", e.Title)
		}
		if slices.Contains(e.Refs.HostIDs, "h00017") {
			t.Fatalf("a deleted host is still listed in %s", e.Title)
		}
		if e.Refs.HostCount == 0 || (len(e.Refs.HostIDs) < 50 && e.Refs.HostCount != len(e.Refs.HostIDs)) {
			t.Fatalf("host count %d does not match the hosts left in %s", e.Refs.HostCount, e.Title)
		}
	}
}

func TestTimezoneRebuildIsNotCharged(t *testing.T) {
	f := newMatFixture(t)
	seedPerHostWindows(f, 200, 10)
	f.exec(`UPDATE policies SET settings = settings #- '{schedule,timezone}'`)
	f.exec(`DELETE FROM calendar_changes`)
	old := rebuildBudgetRows
	rebuildBudgetRows = 10_000
	defer func() { rebuildBudgetRows = old }()
	f.rebuild(testNow, true)
	f.exec(`UPDATE policies SET settings = jsonb_set(settings, '{schedule,window_minutes}', '90')`)
	f.rebuild(testNow.Add(time.Minute), false)
	gen := NewGenerator(f.store, func(context.Context, *string) string { return "Europe/Paris" }, nil).WithClock(func() time.Time { return testNow.Add(2 * time.Minute) })
	stats, err := gen.Rebuild(f.ctx, false)
	if err != nil || !stats.Full || stats.Sets == 0 {
		t.Fatalf("an org time zone change must rebuild even in debt: %+v %v", stats, err)
	}
	zone := func(name string, at time.Time) *Generator {
		return NewGenerator(f.store, func(context.Context, *string) string { return name }, nil).WithClock(func() time.Time { return at })
	}
	_, err = zone("Asia/Tokyo", testNow.Add(3*time.Minute)).Rebuild(f.ctx, false)
	if _, ok := errors.AsType[*RebuildCooldownError](err); !ok {
		t.Fatalf("a second time zone change within %s must be charged to the budget: %v", timezoneExemptEvery, err)
	}
	later := testNow.Add(2*time.Minute + timezoneExemptEvery)
	f.exec(`UPDATE calendar_build_state SET budget_tokens = $1, budget_at = $2`, -rebuildBudgetRows, later)
	stats, err = zone("Asia/Tokyo", later).Rebuild(f.ctx, false)
	if err != nil || !stats.Full {
		t.Fatalf("a time zone change after the cooldown must rebuild even in debt: %+v %v", stats, err)
	}
	charged := later.Add(time.Minute)
	f.exec(`UPDATE calendar_build_state SET budget_tokens = $1, budget_at = $2`, rebuildBudgetRows, charged)
	stats, err = zone("Europe/Paris", charged).Rebuild(f.ctx, false)
	if err != nil || !stats.Full {
		t.Fatalf("a charged time zone change runs on a full bucket: %+v %v", stats, err)
	}
	st, _ := f.store.BuildState(f.ctx)
	if want := rebuildBudgetRows - stats.Cost; st.BudgetTokens != want || want >= -rebuildBudgetRows {
		t.Fatalf("a charged time zone rebuild pays its whole cost: %d tokens, want %d", st.BudgetTokens, want)
	}
}

func TestRefusalIgnoredWithoutState(t *testing.T) {
	f := newMatFixture(t)
	seedPerHostWindows(f, 200, 10)
	old := rebuildBudgetRows
	rebuildBudgetRows = 10_000
	defer func() { rebuildBudgetRows = old }()
	f.rebuild(testNow, true)
	f.exec(`UPDATE policies SET settings = jsonb_set(settings, '{schedule,window_minutes}', '90')`)
	f.rebuild(testNow.Add(time.Minute), false)
	f.exec(`UPDATE host_policy_overrides SET settings = jsonb_set(settings, '{schedule,window_start}', '"23:59"') WHERE host_id = 'h00007'`)
	gen := f.generator(testNow.Add(2 * time.Minute))
	if _, err := gen.Rebuild(f.ctx, false); err == nil {
		t.Fatalf("want a refusal")
	}
	f.exec(`DELETE FROM calendar_build_state`)
	if stats, err := gen.Rebuild(f.ctx, false); err != nil || !stats.Full {
		t.Fatalf("with no stored state the cached refusal must not apply: %+v %v", stats, err)
	}
}
