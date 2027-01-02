package license

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func exec(t *testing.T, d *database.DB, sql string, args ...any) {
	t.Helper()
	tx, err := d.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(context.Background(), sql, args...); err != nil {
		_ = tx.Rollback(context.Background())
		t.Fatalf("%s: %v", sql, err)
	}
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func execErr(d *database.DB, sql string) error {
	tx, err := d.Begin(context.Background())
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	_, err = tx.Exec(context.Background(), sql)
	return err
}

func insertHost(t *testing.T, d *database.DB, status, machineID string, lastUpdate time.Time) string {
	t.Helper()
	id := uuid.NewString()
	exec(t, d, `INSERT INTO hosts (id, machine_id, friendly_name, os_type, os_version, last_update, status, api_id, api_key, created_at, updated_at)
		VALUES ($1, $2, $1, 'linux', '1', $3, $4, $1, $1, $3, $3)`, id, machineID, lastUpdate, status)
	return id
}

func TestInstallIdentityIsImmutable(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	st := store.NewLicenseStore(d)
	id, err := st.InstallIdentity(context.Background())
	if err != nil || !licfmt.ValidInstallID(id.InstallID) {
		t.Fatalf("install id %v %v", id, err)
	}
	for _, sql := range []string{
		"UPDATE install_identity SET install_id = gen_random_uuid()",
		"DELETE FROM install_identity",
		"TRUNCATE install_identity",
	} {
		if err := execErr(d, sql); err == nil {
			t.Errorf("%s was allowed", sql)
		}
	}
	again, _ := st.InstallIdentity(context.Background())
	if again.InstallID != id.InstallID {
		t.Fatal("install id changed")
	}
}

func TestSeatCount(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	now := time.Now().UTC()
	insertHost(t, d, "active", "aaaa-1", now)
	insertHost(t, d, "active", "aaaa-1", now)
	insertHost(t, d, "active", "stale-1", now.Add(-40*24*time.Hour))
	insertHost(t, d, "pending", "pending-x", now)
	exec(t, d, `INSERT INTO license_seat_ledger (machine_key, last_seen_at) VALUES ('deleted1', $1), ('deletedold', $2), ('aaaa1', $1)`, now, now.Add(-40*24*time.Hour))
	u, err := store.NewLicenseStore(d).Usage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if u.ActiveHosts30d != 4 {
		t.Fatalf("seats %d, want 4 (two live clones, one pending, one deleted machine)", u.ActiveHosts30d)
	}
}

func cappedService(t *testing.T, d *database.DB, maxHosts int, mode string) (*Service, *store.HostsStore) {
	t.Helper()
	registerEE(t)
	kr, priv := testKey(t)
	st := store.NewLicenseStore(d)
	id, err := st.InstallIdentity(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	p := payload([]string{"core", "macos"}, 30)
	p.InstallID, p.Issued, p.NotBefore = id.InstallID, now.Add(-time.Hour), now.Add(-time.Hour)
	p.Expires, p.TermEnd = now.Add(30*24*time.Hour), now.Add(30*24*time.Hour)
	p.MaxHosts, p.OverLimit = &maxHosts, mode
	svc := NewService(st, kr, nil, Config{}, nil)
	if err := svc.Upload(context.Background(), "", sign(t, priv, p)); err != nil {
		t.Fatal(err)
	}
	return svc, store.NewHostsStore(d).WithSeatPolicy(svc)
}

func cloudCtx(d *database.DB) context.Context {
	return hostctx.WithEntry(hostctx.WithDB(context.Background(), d), &hostctx.Entry{Host: ""})
}

func raceCreate(t *testing.T, ctx context.Context, hosts *store.HostsStore, n int) (created, refused int64) {
	t.Helper()
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			mid := fmt.Sprintf("pending-%s", uuid.NewString())
			h := &models.Host{MachineID: &mid, FriendlyName: fmt.Sprintf("race-%d", i), OSType: "unknown", OSVersion: "unknown", Status: "pending", ApiID: uuid.NewString(), ApiKey: uuid.NewString()}
			err := hosts.Create(ctx, h)
			if err == nil {
				atomic.AddInt64(&created, 1)
				return
			}
			if _, ok := AsRefusal(err); ok {
				atomic.AddInt64(&refused, 1)
				return
			}
			t.Errorf("unexpected error: %v", err)
		}(i)
	}
	wg.Wait()
	return created, refused
}

func countHosts(t *testing.T, d *database.DB) int64 {
	t.Helper()
	n, err := d.Queries.CountAllHosts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSeatCapHoldsUnderParallelEnrolment(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	_, hosts := cappedService(t, d, 5, licfmt.OverLimitBlock)
	for i := 0; i < 4; i++ {
		insertHost(t, d, "active", fmt.Sprintf("m-%d", i), time.Now().UTC())
	}
	created, refused := raceCreate(t, cloudCtx(d), hosts, 50)
	if created != 1 || refused != 49 || countHosts(t, d) != 5 {
		t.Fatalf("created %d refused %d rows %d, want 1 49 5", created, refused, countHosts(t, d))
	}
}

func TestWarnModeKeepsEnrolling(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	_, hosts := cappedService(t, d, 2, licfmt.OverLimitWarn)
	created, refused := raceCreate(t, cloudCtx(d), hosts, 6)
	if created != 6 || refused != 0 {
		t.Fatalf("created %d refused %d, want 6 0", created, refused)
	}
}

func TestMacLimitBlocksNewDarwinHosts(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc, hosts := cappedService(t, d, 100, licfmt.OverLimitBlock)
	resetRegistryForTest()
	RegisterModule("macos", "macOS agent", "")
	svc.EvictHost("")
	RegisterLimit(LimitInfo{
		Key: "macos", Label: "macOS agents", Module: "macos",
		Usage: func(ctx context.Context, tx store.SeatTx) (int, error) {
			by, err := tx.PlatformCounts(ctx)
			return by["darwin"], err
		},
		Consumes: func(h *models.Host) bool { return h.ExpectedPlatform != nil && *h.ExpectedPlatform == "darwin" },
	})
	ctx := hostctx.WithDB(context.Background(), d)
	darwin := "darwin"
	ok := 0
	for i := 0; i < 5; i++ {
		mid := "pending-" + uuid.NewString()
		h := &models.Host{MachineID: &mid, FriendlyName: fmt.Sprintf("mac-%d", i), OSType: "unknown", OSVersion: "unknown", Status: "pending", ApiID: uuid.NewString(), ApiKey: uuid.NewString(), ExpectedPlatform: &darwin}
		err := hosts.Create(ctx, h)
		if err == nil {
			ok++
			continue
		}
		ref, isRef := AsRefusal(err)
		if !isRef || ref.Body["code"] != "module_limit_reached" {
			t.Fatalf("unexpected error %v", err)
		}
	}
	if ok != 3 {
		t.Fatalf("admitted %d Macs, want 3", ok)
	}
	if svc.Has(ctx, "macos") != ModuleActive {
		t.Fatal("macos not active")
	}
}

func TestLicensingMigrationDownUpKeepsInstallID(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	st := store.NewLicenseStore(d)
	before, err := st.InstallIdentity(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"000065_v2-1-53_licensing.down.sql", "000065_v2-1-53_licensing.up.sql", "000065_v2-1-53_licensing.up.sql"} {
		b, err := os.ReadFile("../migrate/migrations/" + f)
		if err != nil {
			t.Fatal(err)
		}
		exec(t, d, string(b))
	}
	reapplyLaterLicensingMigrations(t, d, "000065")
	after, err := st.InstallIdentity(context.Background())
	if err != nil || after.InstallID != before.InstallID {
		t.Fatalf("install id %v -> %v (%v)", before, after, err)
	}
	if _, err := st.State(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestReportThatTurnsAHostIntoAMacIsAdmitted(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc, _ := cappedService(t, d, 100, licfmt.OverLimitBlock)
	resetRegistryForTest()
	RegisterModule("macos", "macOS agent", "")
	svc.EvictHost("")
	RegisterLimit(LimitInfo{
		Key: "macos", Label: "macOS agents", Module: "macos",
		Usage: func(ctx context.Context, tx store.SeatTx) (int, error) {
			by, err := tx.PlatformCounts(ctx)
			return by["darwin"], err
		},
		Consumes: func(h *models.Host) bool {
			return store.IsMacOSHost(h.PackageManager, h.OSType) || (h.ExpectedPlatform != nil && *h.ExpectedPlatform == "darwin")
		},
		Mark: func(ctx context.Context, tx store.SeatTx, id string) error {
			return tx.MarkExpectedPlatform(ctx, id, "darwin")
		},
	})
	ctx := hostctx.WithDB(context.Background(), d)
	admitted := 0
	for i := 0; i < 5; i++ {
		id := insertHost(t, d, "active", fmt.Sprintf("lin-%d", i), time.Now().UTC())
		before := &models.Host{ID: id, OSType: "linux"}
		pm := "macos"
		after := &models.Host{ID: id, OSType: "linux", PackageManager: &pm}
		err := svc.AdmitHostChange(ctx, before, after)
		if err == nil {
			admitted++
			continue
		}
		if ref, ok := AsRefusal(err); !ok || ref.Body["code"] != "module_limit_reached" {
			t.Fatalf("unexpected error %v", err)
		}
	}
	if admitted != 3 {
		t.Fatalf("admitted %d package-manager Macs, want 3", admitted)
	}
}

func TestClockMarkAdvancesAtMostTwoHoursPerSample(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	st := store.NewLicenseStore(d)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	if err := st.AdvanceClockHighWater(ctx, now); err != nil {
		t.Fatal(err)
	}
	if err := st.AdvanceClockHighWater(ctx, now.Add(5*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	s, err := st.State(ctx)
	if err != nil || s.ClockHighWaterAt == nil || s.ClockHighWaterAt.After(now.Add(2*time.Hour)) {
		t.Fatalf("clock mark %v (%v), want at most now+2h", s.ClockHighWaterAt, err)
	}
}

func TestRollingTheClockBackCannotReviveAnExpiredFile(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	registerEE(t)
	kr, priv := testKey(t)
	st := store.NewLicenseStore(d)
	ctx := hostctx.WithDB(context.Background(), d)
	id, err := st.InstallIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	issued := time.Now().UTC().Truncate(time.Second).Add(-90 * 24 * time.Hour)
	p := payload([]string{"core", "macos"}, 30)
	p.InstallID, p.Issued, p.NotBefore = id.InstallID, issued, issued
	p.Expires, p.TermEnd = issued.Add(30*24*time.Hour), issued.Add(30*24*time.Hour)
	tok := sign(t, priv, p)

	svc := NewService(st, kr, nil, Config{}, nil)
	svc.now = func() time.Time { return issued.Add(24 * time.Hour) }
	if err := svc.Upload(ctx, "", tok); err != nil {
		t.Fatal(err)
	}
	real := time.Now().UTC()
	for at := issued.Add(24 * time.Hour); at.Before(real); at = at.Add(2 * time.Hour) {
		if err := st.AdvanceClockHighWater(ctx, at); err != nil {
			t.Fatal(err)
		}
	}
	svc.now = func() time.Time { return real }
	svc.EvictHost("")
	if s := svc.Has(ctx, "macos"); s != ModuleReadOnly {
		t.Fatalf("expired licence state %s, want read_only", s)
	}

	svc.now = func() time.Time { return issued.Add(10 * 24 * time.Hour) }
	svc.EvictHost("")
	err = svc.Upload(ctx, "", tok)
	var fe *FlowError
	if !errors.As(err, &fe) || fe.Code != ReasonClockRollback {
		t.Fatalf("re-upload with the clock set back: %v, want %s", err, ReasonClockRollback)
	}
	if s := svc.Has(ctx, "macos"); s == ModuleActive {
		t.Fatal("rolled-back clock revived the expired licence")
	}
	if err := svc.Release(ctx, "", true); err != nil {
		t.Fatal(err)
	}
	if err := svc.Upload(ctx, "", tok); err == nil {
		t.Fatal("upload after release revived the expired licence")
	}
}

func TestCacheRevisionCheckIsRaceFree(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc, _ := cappedService(t, d, 10, licfmt.OverLimitWarn)
	ctx := hostctx.WithDB(context.Background(), d)
	base := time.Now()
	var tick int64
	svc.now = func() time.Time { return base.Add(time.Duration(atomic.AddInt64(&tick, 1)) * time.Second) }
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if svc.Has(ctx, "macos") != ModuleActive {
					t.Error("macos not active")
					return
				}
				if j%5 == 0 {
					svc.EvictHost("")
				}
			}
		}()
	}
	wg.Wait()
}

func TestSeatCheckFailsClosedWhenLicenceStateIsUnreadable(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc, hosts := cappedService(t, d, 10, licfmt.OverLimitBlock)
	svc.EvictHost("")
	d.Close()
	mid := "pending-" + uuid.NewString()
	h := &models.Host{MachineID: &mid, FriendlyName: "x", OSType: "unknown", OSVersion: "unknown", Status: "pending", ApiID: uuid.NewString(), ApiKey: uuid.NewString()}
	err := hosts.Create(hostctx.WithDB(context.Background(), d), h)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("create with an unreadable licence: %v, want ErrUnavailable", err)
	}
}

func TestUploadOverOnlineLicenceKeepsOnlineCredentials(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	registerEE(t)
	kr, priv := testKey(t)
	st := store.NewLicenseStore(d)
	ctx := hostctx.WithDB(context.Background(), d)
	id, err := st.InstallIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	p := payload([]string{"core"}, 30)
	p.InstallID, p.Issued, p.NotBefore = id.InstallID, now.Add(-time.Hour), now.Add(-time.Hour)
	p.Expires, p.TermEnd = now.Add(30*24*time.Hour), now.Add(30*24*time.Hour)
	tok := sign(t, priv, p)
	if err := st.StoreDocument(ctx, store.StoredDocument{Source: SourceOnline, Token: tok, IssuedAt: p.Issued, ExpiresAt: p.Expires,
		LicenceKeyEnc: "enc-key", LicenceKeyHint: "ABCD", ActivationID: "act_1", ActivationTokenEnc: "enc-token"}); err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, kr, nil, Config{}, nil)
	if err := svc.Upload(ctx, "", tok); err != nil {
		t.Fatal(err)
	}
	got, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != SourceFile || got.ActivationTokenEnc != "enc-token" || got.LicenceKeyEnc != "enc-key" || got.LicenceKeyHint != "ABCD" {
		t.Fatalf("state after upload %+v", got)
	}
	page, err := svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if page.Licence.Mode != licfmt.ModeOffline || page.Licence.KeyHint != "" {
		t.Fatalf("the page names a key for an offline licence: %+v", page.Licence)
	}
}

func loadHost(t *testing.T, d *database.DB, id string) *models.Host {
	t.Helper()
	h, err := store.NewHostsStore(d).GetByID(hostctx.WithDB(context.Background(), d), id)
	if err != nil || h == nil {
		t.Fatalf("load host %s: %v", id, err)
	}
	return h
}

func TestHostsOutsideTheSeatWindowMustTakeASeatAgain(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc, _ := cappedService(t, d, 3, licfmt.OverLimitBlock)
	ctx := cloudCtx(d)
	now := time.Now().UTC()
	for i := 0; i < 3; i++ {
		insertHost(t, d, "active", fmt.Sprintf("live-%d", i), now)
	}
	silent := insertHost(t, d, "active", "silent-1", now.Add(-40*24*time.Hour))
	pending := insertHost(t, d, "pending", "pending-old", now.Add(-40*24*time.Hour))
	exec(t, d, `UPDATE hosts SET created_at = $2 WHERE id = $1`, pending, now.Add(-40*24*time.Hour))
	for _, id := range []string{silent, pending} {
		h := loadHost(t, d, id)
		err := svc.AdmitHostChange(ctx, h, h)
		if ref, ok := AsRefusal(err); !ok || ref.Body["code"] != "host_limit_reached" {
			t.Fatalf("host %s outside the window reported again: %v", id, err)
		}
	}
	fresh := loadHost(t, d, insertHost(t, d, "active", "live-x", now))
	if err := svc.AdmitHostChange(ctx, fresh, fresh); err != nil {
		t.Fatalf("a host holding a seat was refused: %v", err)
	}
}

func TestSilentMacMustFitUnderTheMacLimitAgain(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc, _ := cappedService(t, d, 100, licfmt.OverLimitBlock)
	resetRegistryForTest()
	RegisterModule("macos", "macOS agent", "")
	svc.EvictHost("")
	RegisterLimit(LimitInfo{
		Key: "macos", Label: "macOS agents", Module: "macos",
		Usage: func(ctx context.Context, tx store.SeatTx) (int, error) {
			by, err := tx.PlatformCounts(ctx)
			return by["darwin"], err
		},
		Consumes: func(h *models.Host) bool { return store.IsMacOSHost(h.PackageManager, h.OSType) },
	})
	ctx := hostctx.WithDB(context.Background(), d)
	now := time.Now().UTC()
	for i := 0; i < 3; i++ {
		id := insertHost(t, d, "active", fmt.Sprintf("mac-%d", i), now)
		exec(t, d, `UPDATE hosts SET os_type = 'macOS' WHERE id = $1`, id)
	}
	old := insertHost(t, d, "active", "mac-old", now.Add(-40*24*time.Hour))
	exec(t, d, `UPDATE hosts SET os_type = 'macOS' WHERE id = $1`, old)
	h := loadHost(t, d, old)
	err := svc.AdmitHostChange(ctx, h, h)
	if ref, ok := AsRefusal(err); !ok || ref.Body["code"] != "module_limit_reached" {
		t.Fatalf("silent Mac reported again over the Mac limit: %v", err)
	}
}

func TestRegistryCapCountsEveryHostRow(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc, hosts := cappedService(t, d, 100, licfmt.OverLimitWarn)
	n2 := 2
	ctx := hostctx.WithEntry(hostctx.WithDB(context.Background(), d), &hostctx.Entry{Host: "", MaxHosts: &n2})
	svc.EvictHost("")
	insertHost(t, d, "active", "old-1", time.Now().UTC().Add(-90*24*time.Hour))
	insertHost(t, d, "active", "old-2", time.Now().UTC().Add(-90*24*time.Hour))
	mid := "pending-" + uuid.NewString()
	h := &models.Host{MachineID: &mid, FriendlyName: "x", OSType: "unknown", OSVersion: "unknown", Status: "pending", ApiID: uuid.NewString(), ApiKey: uuid.NewString()}
	if _, ok := AsRefusal(hosts.Create(ctx, h)); !ok {
		t.Fatal("a third host row was created over a registry cap of 2")
	}
}

func TestStoringALicenceLowersTheClockMarkByApplicationTimeNotDatabaseTime(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	registerEE(t)
	kr, priv := testKey(t)
	st := store.NewLicenseStore(d)
	ctx := hostctx.WithDB(context.Background(), d)
	id, err := st.InstallIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	real := time.Now().UTC().Truncate(time.Second)
	if err := st.AdvanceClockHighWater(ctx, real); err != nil {
		t.Fatal(err)
	}
	p := payload([]string{"core"}, 30)
	p.InstallID, p.Issued, p.NotBefore = id.InstallID, real.Add(-40*time.Hour), real.Add(-40*time.Hour)
	p.Expires, p.TermEnd = real.Add(20*24*time.Hour), real.Add(20*24*time.Hour)
	svc := NewService(st, kr, nil, Config{}, nil)
	appNow := real.Add(-30 * time.Hour)
	svc.now = func() time.Time { return appNow }
	if err := svc.Upload(ctx, "", sign(t, priv, p)); err != nil {
		t.Fatal(err)
	}
	got, err := st.State(ctx)
	if err != nil || got.ClockHighWaterAt == nil {
		t.Fatalf("state %v %v", got, err)
	}
	if diff := got.ClockHighWaterAt.Sub(appNow); diff < -time.Second || diff > time.Second {
		t.Fatalf("clock mark %s, want the application's verification time %s", got.ClockHighWaterAt, appNow)
	}
}

func TestFingerprintIncludesTheClusterIdentifierWhenReadable(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	st := store.NewLicenseStore(d)
	ctx := context.Background()
	id, err := st.InstallIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cluster := st.ClusterIdentifier(ctx)
	if cluster == "" {
		t.Skip("the test role cannot read pg_control_system()")
	}
	if fingerprint(id, cluster) == fingerprint(id, "") {
		t.Fatal("fingerprint does not depend on the cluster identifier")
	}
	if len(fingerprint(id, cluster)) != 64 {
		t.Fatal("fingerprint is not 64 hex characters")
	}
}

func TestLicenceRefusalMarkRoundTrips(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	hs := store.NewHostsStore(d)
	ctx := hostctx.WithDB(context.Background(), d)
	id := insertHost(t, d, "pending", "pending-x", time.Now().UTC())
	if err := hs.SetLicenseRefused(ctx, id, "darwin"); err != nil {
		t.Fatal(err)
	}
	if h := loadHost(t, d, id); h.LicenseRefusedPlatform == nil || *h.LicenseRefusedPlatform != "darwin" {
		t.Fatalf("mark not stored: %v", h.LicenseRefusedPlatform)
	}
	if err := hs.SetLicenseRefused(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	if h := loadHost(t, d, id); h.LicenseRefusedPlatform != nil {
		t.Fatal("mark not cleared")
	}
}

func TestRecordPoolUsageFromHeaders(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	registerEE(t)
	RegisterLimit(LimitInfo{Key: "eepool", Label: "Pooled lookups", Module: "macos", Pooled: true})
	st := store.NewLicenseStore(d)
	svc := NewService(st, nil, nil, Config{}, nil)
	ctx := hostctx.WithDB(context.Background(), d)
	h := http.Header{}
	h.Set("X-Lookups-Included", "60")
	h.Set("X-Lookups-Used", "75")
	h.Set("X-Lookups-Reset", "2026-12-01T00:00:00Z")
	if err := svc.RecordPoolUsage(ctx, "eepool", h); err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordPoolUsage(ctx, "eepool", http.Header{}); err != nil {
		t.Fatal(err)
	}
	got, err := st.PoolUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u := got["eepool"]
	if u.Used != 75 || u.Included == nil || *u.Included != 60 || u.ResetAt == nil || u.ResetAt.Day() != 1 {
		t.Fatalf("stored %+v", u)
	}
	h.Set("X-Lookups-Used", "-1")
	if err := svc.RecordPoolUsage(ctx, "eepool", h); err == nil {
		t.Fatal("negative usage accepted")
	}
	h.Set("X-Lookups-Used", "5")
	for _, key := range []string{"macos", "anything"} {
		if err := svc.RecordPoolUsage(ctx, key, h); err == nil {
			t.Fatalf("usage stored for %q, which is not a pooled limit", key)
		}
	}
}

func parallelAdmit(t *testing.T, svc *Service, ctx context.Context, hosts []*models.Host, afters []*models.Host) (admitted, refused int64) {
	t.Helper()
	var wg sync.WaitGroup
	for i := range hosts {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			err := svc.AdmitHostChange(ctx, hosts[i], afters[i])
			if err == nil {
				atomic.AddInt64(&admitted, 1)
				return
			}
			if _, ok := AsRefusal(err); ok {
				atomic.AddInt64(&refused, 1)
				return
			}
			t.Errorf("unexpected error: %v", err)
		}(i)
	}
	wg.Wait()
	return admitted, refused
}

func TestParallelStaleHostsNeverExceedTheCap(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc, _ := cappedService(t, d, 3, licfmt.OverLimitBlock)
	ctx := cloudCtx(d)
	var hosts []*models.Host
	for i := 0; i < 9; i++ {
		hosts = append(hosts, loadHost(t, d, insertHost(t, d, "active", fmt.Sprintf("stale-%d", i), time.Now().UTC().Add(-40*24*time.Hour))))
	}
	admitted, refused := parallelAdmit(t, svc, ctx, hosts, hosts)
	u, err := store.NewLicenseStore(d).Usage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if admitted != 3 || refused != 6 || u.ActiveHosts30d != 3 {
		t.Fatalf("admitted %d refused %d seats %d, want 3 6 3", admitted, refused, u.ActiveHosts30d)
	}
}

func TestParallelReportsClaimingOneDeletedMachineTakeOneSeat(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc, _ := cappedService(t, d, 1, licfmt.OverLimitBlock)
	ctx := cloudCtx(d)
	exec(t, d, `INSERT INTO license_seat_ledger (machine_key, last_seen_at) VALUES ('deletedmachine', $1)`, time.Now().UTC())
	var befores, afters []*models.Host
	for i := 0; i < 5; i++ {
		h := loadHost(t, d, insertHost(t, d, "active", fmt.Sprintf("other-%d", i), time.Now().UTC().Add(-40*24*time.Hour)))
		a := *h
		mid := "deleted-machine"
		a.MachineID = &mid
		befores, afters = append(befores, h), append(afters, &a)
	}
	admitted, refused := parallelAdmit(t, svc, ctx, befores, afters)
	if admitted != 1 || refused != 4 {
		t.Fatalf("admitted %d refused %d, want 1 4", admitted, refused)
	}
}

func TestReportedMachineIDWithNULIsSanitisedNotFatal(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc, _ := cappedService(t, d, 10, licfmt.OverLimitBlock)
	ctx := hostctx.WithDB(context.Background(), d)
	h := loadHost(t, d, insertHost(t, d, "active", "nul-host", time.Now().UTC().Add(-40*24*time.Hour)))
	after := *h
	mid := "abc\x00def-123"
	after.MachineID = &mid
	if err := svc.AdmitHostChange(ctx, h, &after); err != nil {
		t.Fatalf("admission with a NUL in the machine ID: %v", err)
	}
	got := loadHost(t, d, h.ID)
	if got.MachineID == nil || *got.MachineID != "abcdef-123" {
		t.Fatalf("stored machine id %v", got.MachineID)
	}
	if err := store.NewLicenseStore(d).TouchSeat(ctx, &mid, h.ID); err != nil {
		t.Fatalf("ledger write with a NUL: %v", err)
	}
}

func TestSelfHostedLicenceNeverCapsCoreHosts(t *testing.T) {
	for _, mode := range []string{licfmt.OverLimitBlock, licfmt.OverLimitWarn} {
		t.Run(mode, func(t *testing.T) {
			d := pgtest.OpenEmpty(t)
			svc, hosts := cappedService(t, d, 50, mode)
			ctx := hostctx.WithDB(context.Background(), d)
			e := svc.Entitlements(ctx)
			if e.BlockingMaxHosts() != nil || e.MaxHosts != nil || e.LicenceMaxHosts == nil || *e.LicenceMaxHosts != 50 {
				t.Fatalf("blocking %v max %v licence %v", e.BlockingMaxHosts(), e.MaxHosts, e.LicenceMaxHosts)
			}
			now := time.Now().UTC()
			for i := 0; i < 52; i++ {
				insertHost(t, d, "active", fmt.Sprintf("live-%d", i), now)
			}
			created, refused := raceCreate(t, ctx, hosts, 3)
			if created != 3 || refused != 0 {
				t.Fatalf("created %d refused %d past the licence max_hosts, want 3 0", created, refused)
			}
			silent := loadHost(t, d, insertHost(t, d, "active", "silent", now.Add(-40*24*time.Hour)))
			if err := svc.AdmitHostChange(ctx, silent, silent); err != nil {
				t.Fatalf("returning host refused on a self-hosted licence: %v", err)
			}
			exec(t, d, `UPDATE hosts SET read_only_at = CURRENT_TIMESTAMP WHERE friendly_name IN ('live-50', 'live-51')`)
			svc.HostsChanged(ctx)
			var readOnly int
			scanOne(t, d, &readOnly, `SELECT count(*) FROM hosts WHERE read_only_at IS NOT NULL`)
			if readOnly != 0 {
				t.Fatalf("%d hosts still read-only on a self-hosted licence", readOnly)
			}
		})
	}
}

func TestCloudLicenceCapStillBlocks(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc, hosts := cappedService(t, d, 2, licfmt.OverLimitBlock)
	ctx := cloudCtx(d)
	if b := svc.Entitlements(ctx).BlockingMaxHosts(); b == nil || *b != 2 {
		t.Fatalf("Cloud blocking limit %v, want 2", b)
	}
	now := time.Now().UTC()
	for i := 0; i < 2; i++ {
		insertHost(t, d, "active", fmt.Sprintf("live-%d", i), now)
	}
	created, refused := raceCreate(t, ctx, hosts, 3)
	if created != 0 || refused != 3 {
		t.Fatalf("created %d refused %d over a Cloud licence cap, want 0 3", created, refused)
	}
}

func TestExpiredSelfHostedLicenceDoesNotCap(t *testing.T) {
	n := 1
	ro := Verified{State: StateReadOnly, Modules: []string{"macos"}, Payload: payload(nil, 30)}
	ro.Payload.MaxHosts, ro.Payload.OverLimit = &n, licfmt.OverLimitBlock
	if e := merge(nil, ro); e.BlockingMaxHosts() != nil || e.MaxHosts != nil {
		t.Fatalf("read-only licence caps: blocking %v max %v", e.BlockingMaxHosts(), e.MaxHosts)
	}
}

func TestExternalModuleLimitsNeverBlockEnrolment(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	registerEE(t)
	kr, priv := testKey(t)
	st := store.NewLicenseStore(d)
	id, err := st.InstallIdentity(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resetRegistryForTest()
	RegisterModule("pmvas", "CVE scanning", "")
	RegisterLimit(LimitInfo{Key: "pmvas", Label: CombinedHostsLabel, Module: "pmvas", External: true,
		Usage: func(context.Context, store.SeatTx) (int, error) { return 5, nil }})
	RegisterLimit(LimitInfo{Key: "pmvas_scans_day", Label: "CVE scans per host per day", Module: "pmvas", External: true})
	now := time.Now().UTC().Truncate(time.Second)
	p := payload([]string{"core", "pmvas"}, 30)
	p.InstallID, p.Issued, p.NotBefore = id.InstallID, now.Add(-time.Hour), now.Add(-time.Hour)
	p.Expires, p.TermEnd = now.Add(30*24*time.Hour), now.Add(30*24*time.Hour)
	p.MaxHosts, p.Limits = nil, map[string]int{"pmvas": 0, "pmvas_scans_day": 1}
	svc := NewService(st, kr, nil, Config{}, nil)
	if err := svc.Upload(context.Background(), "", sign(t, priv, p)); err != nil {
		t.Fatal(err)
	}
	ctx := hostctx.WithDB(context.Background(), d)
	created, refused := raceCreate(t, ctx, store.NewHostsStore(d).WithSeatPolicy(svc), 3)
	if created != 3 || refused != 0 {
		t.Fatalf("created %d refused %d with CVE limits at 0, want 3 0", created, refused)
	}
	status, err := svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]StatusLimit{}
	for _, l := range status.Limits {
		rows[l.Key] = l
	}
	if r := rows["pmvas"]; !r.Enforced || !r.External || r.Used == nil || *r.Used != 5 || r.Limit == nil || *r.Limit != 0 || !r.Over {
		t.Fatalf("pmvas row %+v", r)
	}
	if r := rows["pmvas_scans_day"]; !r.Enforced || r.Used != nil || r.Limit == nil || *r.Limit != 1 {
		t.Fatalf("pmvas_scans_day row %+v", r)
	}
}

func reapplyLaterLicensingMigrations(t *testing.T, d *database.DB, after string) {
	t.Helper()
	files, err := filepath.Glob("../migrate/migrations/*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	for _, f := range files {
		if filepath.Base(f)[:6] <= after {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		sql := string(b)
		if strings.Contains(sql, "license_state") || strings.Contains(sql, "license_documents") || strings.Contains(sql, "license_seat_ledger") {
			exec(t, d, sql)
		}
	}
}
