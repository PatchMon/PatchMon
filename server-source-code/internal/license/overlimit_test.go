package license

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func intp(v int) *int { return &v }

func TestBlockingMaxHosts(t *testing.T) {
	cases := []struct {
		name string
		e    Entitlements
		want *int
	}{
		{"no limit", Entitlements{}, nil},
		{"Cloud licence in warn mode does not block", Entitlements{Cloud: true, LicenceMaxHosts: intp(10), OverLimit: licfmt.OverLimitWarn}, nil},
		{"Cloud licence in block mode", Entitlements{Cloud: true, LicenceMaxHosts: intp(10), OverLimit: licfmt.OverLimitBlock}, intp(10)},
		{"registry limit always blocks", Entitlements{Cloud: true, RegistryMaxHosts: intp(5), LicenceMaxHosts: intp(50), OverLimit: licfmt.OverLimitWarn}, intp(5)},
		{"lower of the two in block mode", Entitlements{Cloud: true, RegistryMaxHosts: intp(50), LicenceMaxHosts: intp(10), OverLimit: licfmt.OverLimitBlock}, intp(10)},
		{"self-hosted licence in block mode never blocks", Entitlements{LicenceMaxHosts: intp(50), OverLimit: licfmt.OverLimitBlock}, nil},
		{"self-hosted licence in warn mode never blocks", Entitlements{LicenceMaxHosts: intp(50), OverLimit: licfmt.OverLimitWarn}, nil},
	}
	for _, c := range cases {
		got := c.e.BlockingMaxHosts()
		if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestNeedsReconcile(t *testing.T) {
	cases := []struct {
		name  string
		limit *int
		c     store.OverLimitCounts
		want  bool
	}{
		{"no limit and nothing read-only", nil, store.OverLimitCounts{Working: 500}, false},
		{"no limit releases what is read-only", nil, store.OverLimitCounts{Working: 5, ReadOnly: 2}, true},
		{"at the limit", intp(10), store.OverLimitCounts{Working: 10, ReadOnly: 40}, false},
		{"over the limit", intp(10), store.OverLimitCounts{Working: 11}, true},
		{"room and hosts waiting", intp(10), store.OverLimitCounts{Working: 9, ReadOnly: 1}, true},
		{"room and nothing waiting", intp(10), store.OverLimitCounts{Working: 3}, false},
	}
	for _, c := range cases {
		if got := needsReconcile(c.limit, c.c); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestReleasedHostHoldsItsSeat(t *testing.T) {
	now := time.Now().UTC()
	old := now.Add(-90 * 24 * time.Hour)
	recent := now.Add(-time.Hour)
	if holdsSeat(&models.Host{Status: "active", LastUpdate: old}, now) {
		t.Fatal("a host silent for 90 days holds a seat")
	}
	if !holdsSeat(&models.Host{Status: "active", LastUpdate: old, ReadOnlyReleasedAt: &recent}, now) {
		t.Fatal("a host released from read-only an hour ago does not hold a seat")
	}
	if holdsSeat(&models.Host{Status: "pending", CreatedAt: old, LastUpdate: old, ReadOnlyReleasedAt: &old}, now) {
		t.Fatal("a release 90 days ago still holds a seat")
	}
}

func TestReadOnlyHostIsRefusedWithoutTheStore(t *testing.T) {
	at := time.Now()
	svc := NewService(nil, nil, nil, Config{}, nil)
	h := &models.Host{ID: "h1", Status: "active", LastUpdate: at, ReadOnlyAt: &at}
	ref, ok := AsRefusal(svc.AdmitHostChange(context.Background(), h, h))
	if !ok || ref.Body["code"] != CodeHostReadOnly {
		t.Fatalf("read-only host admitted: %v", ref)
	}
}

func TestSummaryDates(t *testing.T) {
	since := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	c := store.OverLimitCounts{Working: 10, ReadOnly: 4, EarliestReadOnlyAt: &since}
	off := NewService(nil, nil, nil, Config{ReadOnlyRemovalDays: 30, ReadOnlyWarningDays: 7}, nil).summarise(c, intp(10))
	if off.Hosts != 4 || off.RemovalEnabled || off.RemovalAt != nil || off.WarningAt != nil {
		t.Fatalf("removal off: %+v", off)
	}
	on := NewService(nil, nil, nil, Config{ReadOnlyRemoval: true, ReadOnlyRemovalDays: 30, ReadOnlyWarningDays: 7}, nil).summarise(c, intp(10))
	if on.RemovalAt == nil || !on.RemovalAt.Equal(time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("removal date: %v", on.RemovalAt)
	}
	if on.WarningAt == nil || !on.WarningAt.Equal(time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("warning date: %v", on.WarningAt)
	}
}

func TestReadOnlyRemovalConfigDefaultsOff(t *testing.T) {
	t.Setenv("PATCHMON_LICENSE_READ_ONLY_REMOVAL", "")
	t.Setenv("PATCHMON_LICENSE_READ_ONLY_REMOVAL_DAYS", "")
	t.Setenv("PATCHMON_LICENSE_READ_ONLY_WARNING_DAYS", "")
	c := ConfigFromEnv(false, false, "1.0.0")
	if c.ReadOnlyRemoval || c.ReadOnlyRemovalDays != 30 || c.ReadOnlyWarningDays != 7 {
		t.Fatalf("defaults: %+v", c)
	}
	t.Setenv("PATCHMON_LICENSE_READ_ONLY_REMOVAL", "on")
	t.Setenv("PATCHMON_LICENSE_READ_ONLY_REMOVAL_DAYS", "14")
	t.Setenv("PATCHMON_LICENSE_READ_ONLY_WARNING_DAYS", "3")
	c = ConfigFromEnv(false, false, "1.0.0")
	if !c.ReadOnlyRemoval || c.ReadOnlyRemovalDays != 14 || c.ReadOnlyWarningDays != 3 {
		t.Fatalf("set: %+v", c)
	}
	t.Setenv("PATCHMON_LICENSE_READ_ONLY_REMOVAL", "true")
	t.Setenv("PATCHMON_LICENSE_READ_ONLY_REMOVAL_DAYS", "0")
	t.Setenv("PATCHMON_LICENSE_READ_ONLY_WARNING_DAYS", "90")
	c = ConfigFromEnv(false, false, "1.0.0")
	if c.ReadOnlyRemoval || c.ReadOnlyRemovalDays != 30 || c.ReadOnlyWarningDays != 7 {
		t.Fatalf("invalid values: %+v", c)
	}
}

func TestHostRefusalCarriesTheRetryHint(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteHostRefusal(rec, HostRefusalBody(ReadOnlyRefusal()), int(RefusalRetryAfter.Seconds()))
	if rec.Code != http.StatusPaymentRequired || rec.Header().Get("Retry-After") != "21600" {
		t.Fatalf("%d Retry-After=%q", rec.Code, rec.Header().Get("Retry-After"))
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != CodeHostReadOnly || body["retry_after_seconds"] != float64(21600) {
		t.Fatalf("body: %v", body)
	}
}

func enrol(t *testing.T, d *database.DB, name string, enrolled, lastUpdate time.Time) string {
	t.Helper()
	id := insertHost(t, d, "active", name, lastUpdate)
	exec(t, d, `UPDATE hosts SET created_at = $2, friendly_name = $3 WHERE id = $1`, id, enrolled, name)
	return id
}

func readOnlyNames(t *testing.T, d *database.DB) []string {
	t.Helper()
	tx, err := d.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	rows, err := tx.Query(context.Background(), `SELECT friendly_name FROM hosts WHERE read_only_at IS NOT NULL ORDER BY friendly_name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

func scanOne(t *testing.T, d *database.DB, dest any, sql string, args ...any) {
	t.Helper()
	tx, err := d.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := tx.QueryRow(context.Background(), sql, args...).Scan(dest); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func lowerLimit(t *testing.T, svc *Service, d *database.DB, maxHosts int) context.Context {
	t.Helper()
	svc.EvictHost("")
	return hostctx.WithEntry(hostctx.WithDB(context.Background(), d), &hostctx.Entry{Host: "", MaxHosts: &maxHosts})
}

func TestLoweredLimitMakesTheNewestHostsReadOnly(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc, hosts := cappedService(t, d, 100, licfmt.OverLimitWarn)
	now := time.Now().UTC()
	for i := 0; i < 5; i++ {
		enrol(t, d, fmt.Sprintf("host-%d", i), now.Add(time.Duration(i-10)*time.Hour), now)
	}
	enrol(t, d, "silent", now.Add(-100*24*time.Hour), now.Add(-40*24*time.Hour))
	var closed []store.SeatHost
	svc.SetReadOnlyHooks(nil, func(_ string, h []store.SeatHost) { closed = append(closed, h...) })

	ctx := lowerLimit(t, svc, d, 3)
	svc.HostsChanged(ctx)
	if got := fmt.Sprint(readOnlyNames(t, d)); got != "[host-3 host-4]" {
		t.Fatalf("read-only after the limit dropped to 3: %s", got)
	}
	if len(closed) != 2 {
		t.Fatalf("connections closed: %d", len(closed))
	}
	svc.HostsChanged(ctx)
	if got := fmt.Sprint(readOnlyNames(t, d)); got != "[host-3 host-4]" {
		t.Fatalf("second run changed the set: %s", got)
	}

	var oldest string
	scanOne(t, d, &oldest, `SELECT id FROM hosts WHERE friendly_name = 'host-0'`)
	if err := hosts.Delete(ctx, oldest); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(readOnlyNames(t, d)); got != "[host-4]" {
		t.Fatalf("read-only after an older host was deleted: %s", got)
	}
	var released string
	scanOne(t, d, &released, `SELECT id FROM hosts WHERE friendly_name = 'host-3'`)
	h := loadHost(t, d, released)
	if h.ReadOnlyAt != nil || h.ReadOnlyReleasedAt == nil {
		t.Fatalf("released host: %+v %+v", h.ReadOnlyAt, h.ReadOnlyReleasedAt)
	}
	if err := svc.AdmitHostChange(ctx, h, h); err != nil {
		t.Fatalf("released host refused: %v", err)
	}

	svc.HostsChanged(lowerLimit(t, svc, d, 50))
	if got := readOnlyNames(t, d); len(got) != 0 {
		t.Fatalf("read-only after the limit was raised: %v", got)
	}
}

func TestWarnModeAndNoLimitLeaveHostsAlone(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc, _ := cappedService(t, d, 2, licfmt.OverLimitWarn)
	ctx := cloudCtx(d)
	now := time.Now().UTC()
	for i := 0; i < 5; i++ {
		enrol(t, d, fmt.Sprintf("host-%d", i), now.Add(time.Duration(i-10)*time.Hour), now)
	}
	svc.HostsChanged(ctx)
	if got := readOnlyNames(t, d); len(got) != 0 {
		t.Fatalf("warn mode made hosts read-only: %v", got)
	}
	exec(t, d, `UPDATE hosts SET read_only_at = CURRENT_TIMESTAMP WHERE friendly_name = 'host-4'`)
	svc.HostsChanged(ctx)
	if got := readOnlyNames(t, d); len(got) != 0 {
		t.Fatalf("a read-only host stayed read-only without a blocking limit: %v", got)
	}
}

func TestReturningHostOverTheLimitBecomesReadOnly(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc, _ := cappedService(t, d, 2, licfmt.OverLimitBlock)
	ctx := cloudCtx(d)
	now := time.Now().UTC()
	enrol(t, d, "live-0", now.Add(-3*time.Hour), now)
	enrol(t, d, "live-1", now.Add(-2*time.Hour), now)
	silent := enrol(t, d, "silent", now.Add(-100*24*time.Hour), now.Add(-40*24*time.Hour))
	h := loadHost(t, d, silent)
	if ref, ok := AsRefusal(svc.AdmitHostChange(ctx, h, h)); !ok || ref.Body["code"] != CodeHostLimitReached {
		t.Fatalf("silent host admitted over the limit: %v", ref)
	}
	if got := fmt.Sprint(readOnlyNames(t, d)); got != "[silent]" {
		t.Fatalf("read-only: %s", got)
	}
	h = loadHost(t, d, silent)
	if ref, ok := AsRefusal(svc.AdmitHostChange(ctx, h, h)); !ok || ref.Body["code"] != CodeHostReadOnly {
		t.Fatalf("second call: %v", ref)
	}
}

func TestReturningHostIsAdmittedWhenOnlyDeletedMachinesFillTheLimit(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc, _ := cappedService(t, d, 2, licfmt.OverLimitBlock)
	ctx := cloudCtx(d)
	now := time.Now().UTC()
	enrol(t, d, "live-0", now.Add(-3*time.Hour), now)
	exec(t, d, `INSERT INTO license_seat_ledger (machine_key, last_seen_at, last_host_id) VALUES ('deletedmachine', CURRENT_TIMESTAMP, 'gone')`)
	silent := enrol(t, d, "silent", now.Add(-100*24*time.Hour), now.Add(-40*24*time.Hour))
	h := loadHost(t, d, silent)
	if err := svc.AdmitHostChange(ctx, h, h); err != nil {
		t.Fatalf("existing host refused while only one host is working: %v", err)
	}
}

func TestRemovalIsOffUnlessEnabledAndRunsOnce(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc, _ := cappedService(t, d, 1, licfmt.OverLimitBlock)
	svc.SetDeps(Deps{Audit: store.NewAuditLogsStore(d)})
	ctx := cloudCtx(d)
	now := time.Now().UTC()
	enrol(t, d, "keeps", now.Add(-50*24*time.Hour), now)
	enrol(t, d, "recent", now.Add(-20*24*time.Hour), now.Add(-10*24*time.Hour))
	enrol(t, d, "expired", now.Add(-10*24*time.Hour), now.Add(-31*24*time.Hour))
	exec(t, d, `UPDATE hosts SET read_only_at = CURRENT_TIMESTAMP - interval '10 days' WHERE friendly_name = 'recent'`)
	exec(t, d, `UPDATE hosts SET read_only_at = CURRENT_TIMESTAMP - interval '31 days' WHERE friendly_name = 'expired'`)

	svc.Sweep(ctx, "")
	if n := countHosts(t, d); n != 3 {
		t.Fatalf("hosts after a sweep with removal off: %d", n)
	}

	enrol(t, d, "expired too", now.Add(-9*24*time.Hour), now.Add(-31*24*time.Hour))
	exec(t, d, `UPDATE hosts SET read_only_at = CURRENT_TIMESTAMP - interval '31 days' WHERE friendly_name = 'expired too'`)
	var asked []string
	svc.SetHostsRemovedHook(func(_ context.Context, host string) { asked = append(asked, host) })
	svc.cfg.ReadOnlyRemoval, svc.cfg.ReadOnlyRemovalDays = true, 30
	svc.Sweep(ctx, "a.example.com")
	svc.Sweep(ctx, "a.example.com")
	if len(asked) != 1 || asked[0] != "a.example.com" {
		t.Errorf("matching asked for in %q, want one request for two removals in two sweeps", asked)
	}
	if n := countHosts(t, d); n != 2 {
		t.Fatalf("hosts after two sweeps with removal on: %d", n)
	}
	if got := fmt.Sprint(readOnlyNames(t, d)); got != "[recent]" {
		t.Fatalf("read-only left: %s", got)
	}
	var audits int
	scanOne(t, d, &audits, `SELECT count(*) FROM audit_logs WHERE event = 'license.read_only_host_removed'`)
	if audits != 2 {
		t.Fatalf("audit rows for two removals: %d", audits)
	}
}

func TestUsageReportsReadOnlyHosts(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc, _ := cappedService(t, d, 1, licfmt.OverLimitBlock)
	svc.cfg.ReadOnlyRemoval, svc.cfg.ReadOnlyRemovalDays, svc.cfg.ReadOnlyWarningDays = true, 30, 7
	ctx := cloudCtx(d)
	now := time.Now().UTC()
	enrol(t, d, "keeps", now.Add(-50*24*time.Hour), now)
	u, err := svc.usage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if u.ReadOnlyHosts != 0 || u.ReadOnlyRemovalAt != "" {
		t.Fatalf("usage with nothing read-only: %+v", u)
	}
	enrol(t, d, "newer", now.Add(-time.Hour), now)
	svc.HostsChanged(ctx)
	u, err = svc.usage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if u.ReadOnlyHosts != 1 || u.ReadOnlySince == "" || u.ReadOnlyRemovalAt == "" || u.ReadOnlyWarningAt == "" {
		t.Fatalf("usage with one read-only host: %+v", u)
	}
}

func TestCombinedAllowanceHidesTheSeparateMacRow(t *testing.T) {
	resetRegistryForTest()
	t.Cleanup(resetRegistryForTest)
	RegisterModule("pmvas", "CVE scanning", "")
	RegisterModule("macos", "macOS agent", "")
	RegisterLimit(LimitInfo{Key: "pmvas", Label: CombinedHostsLabel, Module: "pmvas", External: true})
	RegisterLimit(LimitInfo{Key: "macos", Label: "macOS agents", Module: "macos",
		Combined: &CombinedLimit{Key: "pmvas", Label: CombinedHostsLabel}})
	active := map[string]ModuleState{"pmvas": ModuleActive, "macos": ModuleActive, "core": ModuleActive}
	keys := func(e Entitlements) []string {
		rows, _ := limitRows(e, usageView{limits: map[string]int{"pmvas": 7, "macos": 2}})
		var out []string
		for _, r := range rows {
			out = append(out, r.Key)
		}
		return out
	}
	if got := keys(Entitlements{Modules: active, Limits: map[string]int{"pmvas": 25, "macos": 25}}); len(got) != 1 || got[0] != "pmvas" {
		t.Fatalf("rows with pmvas set: %v", got)
	}
	if got := keys(Entitlements{Modules: map[string]ModuleState{"macos": ModuleActive}, Limits: map[string]int{"macos": 3}}); len(got) != 1 || got[0] != "macos" {
		t.Fatalf("rows without pmvas: %v", got)
	}
}
