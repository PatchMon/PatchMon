package vuln

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func registerCombinedLimits() {
	combined := func(ctx context.Context, tx store.SeatTx) (int, error) { return tx.MacOrVulnHosts(ctx) }
	combinedExcept := func(ctx context.Context, tx store.SeatTx, hostID string) (int, error) {
		return tx.MacOrVulnHostsExcept(ctx, hostID)
	}
	license.RegisterModule(Module, "CVE scanning", "")
	license.RegisterModule("macos", "macOS agent", "")
	license.RegisterLimit(license.LimitInfo{Key: "pmvas", Label: license.CombinedHostsLabel, Module: Module, External: true, Usage: combined,
		Alone: &license.AloneUse{Label: license.CVEHostsLabel, Usage: func(ctx context.Context, tx store.SeatTx) (int, error) { return tx.CVEHosts(ctx) }}})
	license.RegisterLimit(license.LimitInfo{Key: liveLimit, Label: "CVE live updates", Module: Module, Flag: true, Running: LiveUpdatesRunning})
	license.RegisterLimit(license.LimitInfo{Key: "pmvas_scans_day", Label: "CVE scans per host per day", Module: Module, External: true})
	license.RegisterLimit(license.LimitInfo{
		Key: "macos", Label: "macOS agents", Module: "macos",
		Usage: func(ctx context.Context, tx store.SeatTx) (int, error) {
			by, err := tx.PlatformCounts(ctx)
			return by["darwin"], err
		},
		Consumes: func(h *models.Host) bool { return h.ExpectedPlatform != nil && *h.ExpectedPlatform == "darwin" },
		Combined: &license.CombinedLimit{Key: "pmvas", Label: license.CombinedHostsLabel, Usage: combinedExcept},
	})
}

func uploadLicence(t *testing.T, ctx context.Context, lst *store.LicenseStore, limits map[string]int, modules []string) *license.Service {
	t.Helper()
	id, err := lst.InstallIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kr, err := licfmt.NewKeyring(licfmt.Key{Kid: "off-unit", Class: licfmt.ClassOffline, PublicKey: pub})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	tok, err := licfmt.Sign("off-unit", &licfmt.Payload{
		Customer: "Example Ltd", CustomerID: "cus_00000000000000000000000001", DocID: "ldoc_00000000000000000000000001",
		LicenceID: "lic_00000000000000000000000001", InstallID: id.InstallID,
		Issued: now.Add(-time.Hour), NotBefore: now.Add(-time.Hour), Expires: now.Add(30 * 24 * time.Hour), TermEnd: now.Add(30 * 24 * time.Hour),
		GraceDays: 14, Mode: licfmt.ModeOffline, Modules: modules, Plan: "community", V: licfmt.Version,
		Limits: limits, OverLimit: licfmt.OverLimitBlock,
	}, priv)
	if err != nil {
		t.Fatal(err)
	}
	svc := license.NewService(lst, kr, nil, license.Config{}, nil)
	if err := svc.Upload(ctx, "", tok); err != nil {
		t.Fatal(err)
	}
	return svc
}

func newHost(t *testing.T, ctx context.Context, hosts *store.HostsStore, name string, mac bool) (*models.Host, error) {
	t.Helper()
	mid := "pending-" + uuid.NewString()
	h := &models.Host{MachineID: &mid, FriendlyName: name, OSType: "linux", OSVersion: "1", Status: "active", ApiID: uuid.NewString(), ApiKey: uuid.NewString()}
	if mac {
		darwin := "darwin"
		h.ExpectedPlatform = &darwin
	}
	return h, hosts.Create(ctx, h)
}

func TestCombinedHostsIncludingMacs(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := hostctx.WithDB(context.Background(), d)
	registerCombinedLimits()
	lst := store.NewLicenseStore(d)
	svc := uploadLicence(t, ctx, lst, map[string]int{"pmvas": 25, "macos": 25}, []string{"core", Module, "macos"})
	hosts := store.NewHostsStore(d).WithSeatPolicy(svc)

	var linux []*models.Host
	for i := 0; i < 26; i++ {
		h, err := newHost(t, ctx, hosts, fmt.Sprintf("linux-%d", i), false)
		if err != nil {
			t.Fatalf("core host %d refused: %v", i, err)
		}
		linux = append(linux, h)
	}
	for _, h := range linux[:24] {
		if _, err := d.Exec(ctx, `INSERT INTO vuln_host_state (host_id, last_scan_at) VALUES ($1, NOW())`, h.ID); err != nil {
			t.Fatal(err)
		}
	}
	mac, err := newHost(t, ctx, hosts, "mac-1", true)
	if err != nil {
		t.Fatalf("first Mac refused at 24 of 25: %v", err)
	}
	count := func() int64 {
		t.Helper()
		n, err := d.Queries.CountMacOrVulnHosts(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if got := count(); got != 25 {
		t.Fatalf("24 CVE hosts and 1 Mac counted as %d", got)
	}
	if _, err := newHost(t, ctx, hosts, "mac-2", true); err == nil {
		t.Fatal("a second Mac was enrolled past 25 hosts including Macs")
	} else if ref, ok := license.AsRefusal(err); !ok || ref.Body["limit_key"] != "pmvas" {
		t.Fatalf("second Mac refusal %v", err)
	}

	a := &api{d: server.ModuleDeps{DB: d, License: svc}}
	req := httptest.NewRequest("POST", "/", nil).WithContext(ctx)
	if claimed, err := a.claimHostSlot(req, linux[24].ID, 25); err != nil || claimed {
		t.Fatalf("26th CVE host claimed a place: %v %v", claimed, err)
	}
	if claimed, err := a.claimHostSlot(req, mac.ID, 25); err != nil || !claimed {
		t.Fatalf("the counted Mac could not be scanned: %v %v", claimed, err)
	}
	if got := count(); got != 25 {
		t.Fatalf("scanning the Mac changed the count to %d", got)
	}
	if _, err := newHost(t, ctx, hosts, "linux-extra", false); err != nil {
		t.Fatalf("core enrolment refused at the combined allowance: %v", err)
	}
}

func TestMacLimitStandsAloneWithoutPmvas(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := hostctx.WithDB(context.Background(), d)
	registerCombinedLimits()
	svc := uploadLicence(t, ctx, store.NewLicenseStore(d), map[string]int{"macos": 2}, []string{"core", "macos"})
	hosts := store.NewHostsStore(d).WithSeatPolicy(svc)
	for i := 0; i < 2; i++ {
		if _, err := newHost(t, ctx, hosts, fmt.Sprintf("mac-%d", i), true); err != nil {
			t.Fatalf("Mac %d refused under macos 2: %v", i, err)
		}
	}
	_, err := newHost(t, ctx, hosts, "mac-3", true)
	if ref, ok := license.AsRefusal(err); !ok || ref.Body["limit_key"] != "macos" {
		t.Fatalf("third Mac without pmvas: %v", err)
	}
}

func TestScannedMacFreesItsPlaceOnceInactive(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := hostctx.WithDB(context.Background(), d)
	registerCombinedLimits()
	svc := uploadLicence(t, ctx, store.NewLicenseStore(d), map[string]int{"pmvas": 25}, []string{"core", Module, "macos"})
	hosts := store.NewHostsStore(d).WithSeatPolicy(svc)
	mac, err := newHost(t, ctx, hosts, "mac-1", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO vuln_host_state (host_id, last_scan_at) VALUES ($1, NOW())`, mac.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := d.Queries.CountMacOrVulnHosts(ctx, ""); err != nil || n != 1 {
		t.Fatalf("active scanned Mac counted %d, %v", n, err)
	}
	if _, err := d.Exec(ctx, `UPDATE hosts SET last_update = NOW() - interval '40 days' WHERE id = $1`, mac.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := d.Queries.CountMacOrVulnHosts(ctx, ""); err != nil || n != 0 {
		t.Fatalf("a scanned Mac silent for 40 days still counted %d, %v", n, err)
	}
}

func TestHostAlreadyCountedIsAdmittedAsAMacAtTheAllowance(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := hostctx.WithDB(context.Background(), d)
	registerCombinedLimits()
	svc := uploadLicence(t, ctx, store.NewLicenseStore(d), map[string]int{"pmvas": 2}, []string{"core", Module, "macos"})
	hosts := store.NewHostsStore(d).WithSeatPolicy(svc)
	scanned, err := newHost(t, ctx, hosts, "linux-scanned", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO vuln_host_state (host_id, last_scan_at) VALUES ($1, NOW())`, scanned.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := newHost(t, ctx, hosts, "mac-1", true); err != nil {
		t.Fatalf("Mac at 1 of 2 refused: %v", err)
	}
	before, err := store.NewHostsStore(d).GetByID(ctx, scanned.ID)
	if err != nil {
		t.Fatal(err)
	}
	after := *before
	darwin := "darwin"
	after.ExpectedPlatform = &darwin
	if err := svc.AdmitHostChange(ctx, before, &after); err != nil {
		t.Fatalf("a slot holder already counted was refused as a Mac at 2 of 2: %v", err)
	}

	stale, err := newHost(t, ctx, store.NewHostsStore(d), "mac-stale", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `UPDATE hosts SET last_update = NOW() - interval '40 days', status = 'active' WHERE id = $1`, stale.ID); err != nil {
		t.Fatal(err)
	}
	old, err := store.NewHostsStore(d).GetByID(ctx, stale.ID)
	if err != nil {
		t.Fatal(err)
	}
	err = svc.AdmitHostChange(ctx, old, old)
	if ref, ok := license.AsRefusal(err); !ok || ref.Body["limit_key"] != "pmvas" {
		t.Fatalf("a returning Mac that was not counted got in at 2 of 2: %v", err)
	}
}

func TestMacClassifierCopiesAgree(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := hostctx.WithDB(context.Background(), d)
	for i, h := range []struct{ os, pm, expected string }{
		{"macOS", "", ""}, {"Darwin", "", ""}, {"Mac OS X", "", ""}, {"linux", "macos", ""},
		{"unknown", "", "darwin"}, {"unknown", "", "macos"}, {"ubuntu", "apt", ""}, {"windows", "", "windows"},
		{"FreeBSD", "pkg", ""}, {"unknown", "", ""},
	} {
		if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, last_update, status, api_id, api_key, package_manager, expected_platform)
			VALUES ($1, $1, $2, '1', NOW(), NOW(), 'active', 'api-' || $1, $1, NULLIF($3, ''), NULLIF($4, ''))`,
			fmt.Sprintf("h%d", i), h.os, h.pm, h.expected); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := d.Queries.CountActiveHostsByPlatform(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var darwin int64
	for _, r := range rows {
		if r.Platform == "darwin" {
			darwin = r.Hosts
		}
	}
	combined, err := d.Queries.CountMacOrVulnHosts(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	states, err := d.Queries.ListVulnHostStates(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var counted int64
	for _, s := range states {
		if s.CountedMac {
			counted++
		}
		if (s.HostID == "h7" || s.HostID == "h9") && s.CountedMac {
			t.Errorf("non-Mac host %s with no package manager counted as a Mac", s.HostID)
		}
	}
	if darwin != 6 || combined != darwin || counted != darwin {
		t.Fatalf("darwin %d, combined %d, counted_mac %d; want all 6", darwin, combined, counted)
	}
	if _, err := d.Exec(ctx, `INSERT INTO vuln_host_state (host_id, last_scan_at) SELECT id, NOW() FROM hosts`); err != nil {
		t.Fatal(err)
	}
	if all, err := d.Queries.CountMacOrVulnHosts(ctx, ""); err != nil || all != 10 {
		t.Fatalf("with a slot on every host counted %d, %v; want 10 (6 Macs, 4 others, none twice)", all, err)
	}
}

func TestLicencePageFigures(t *testing.T) {
	for name, tc := range map[string]struct {
		limits map[string]int
		want   string
	}{
		"no limit":        {nil, "pmvas/Hosts with CVE scanning/3[] macos/macOS agents/2[]"},
		"limit on Macs":   {map[string]int{"macos": 5}, "pmvas/Hosts with CVE scanning/3[] macos/macOS agents/2[]"},
		"shared":          {map[string]int{"pmvas": 25}, "pmvas/Hosts with CVE scanning or macOS/4[Hosts with CVE scanning/3 macOS agents/2 ]"},
		"shared and Macs": {map[string]int{"pmvas": 25, "macos": 25}, "pmvas/Hosts with CVE scanning or macOS/4[Hosts with CVE scanning/3 macOS agents/2 ]"},
	} {
		t.Run(name, func(t *testing.T) {
			d := pgtest.OpenEmpty(t)
			ctx := hostctx.WithDB(context.Background(), d)
			registerCombinedLimits()
			svc := uploadLicence(t, ctx, store.NewLicenseStore(d), tc.limits, []string{"core", Module, "macos"})
			hosts := store.NewHostsStore(d)
			for _, h := range []struct {
				name                string
				mac, scanned, stale bool
			}{{"linux-1", false, true, false}, {"linux-2", false, true, true}, {"linux-3", false, false, false}, {"mac-1", true, true, false}, {"mac-2", true, false, false}, {"mac-3", true, true, true}} {
				host, err := newHost(t, ctx, hosts, h.name, h.mac)
				if err != nil {
					t.Fatal(err)
				}
				if h.scanned {
					if _, err := d.Exec(ctx, `INSERT INTO vuln_host_state (host_id, last_scan_at) VALUES ($1, NOW())`, host.ID); err != nil {
						t.Fatal(err)
					}
				}
				if h.stale {
					if _, err := d.Exec(ctx, `UPDATE hosts SET last_update = NOW() - interval '40 days' WHERE id = $1`, host.ID); err != nil {
						t.Fatal(err)
					}
				}
			}
			st, err := svc.Status(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, l := range st.Limits {
				if l.Flag || l.Used == nil {
					continue
				}
				parts := ""
				for _, p := range l.Parts {
					parts += fmt.Sprintf("%s/%d ", p.Label, p.Used)
				}
				got = append(got, fmt.Sprintf("%s/%s/%d[%s]", l.Key, l.Label, *l.Used, parts))
			}
			slices.SortFunc(got, func(a, b string) int { return strings.Compare(b, a) })
			if strings.Join(got, " ") != tc.want {
				t.Errorf("got  %s\nwant %s", strings.Join(got, " "), tc.want)
			}
		})
	}
}

func TestLiveUpdatesRunOnlyWhileTheFeedAnswers(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := hostctx.WithDB(context.Background(), d)
	lst := store.NewLicenseStore(d)
	running := func() bool {
		t.Helper()
		var got bool
		if err := lst.Read(ctx, func(tx store.SeatTx) (err error) {
			got, err = LiveUpdatesRunning(ctx, tx)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if running() {
		t.Error("never polled: running")
	}
	now := time.Now()
	for _, tc := range []struct {
		status string
		ok     *time.Time
		want   bool
	}{
		{feedStatusUnavailable, nil, false}, {feedStatusBackoff, nil, false}, {feedStatusOK, &now, true}, {feedStatusMore, &now, true}, {feedStatusBackoff, &now, true},
		{feedStatusUnavailable, &now, false}, {feedStatusNotLicensed, &now, false}, {feedStatusLicence, &now, false},
	} {
		if err := saveFeedState(ctx, d, feedState{Status: tc.status, NextPollAt: now, LastSuccessAt: tc.ok}); err != nil {
			t.Fatal(err)
		}
		if got := running(); got != tc.want {
			t.Errorf("%s, answered before %v: running %v", tc.status, tc.ok != nil, got)
		}
	}
}

func TestAnOfflineLicenceDoesNotKeepLiveUpdatesOn(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := hostctx.WithDB(context.Background(), d)
	registerCombinedLimits()
	now := time.Now()
	if err := saveFeedState(ctx, d, feedState{Status: feedStatusOK, NextPollAt: now, LastSuccessAt: &now}); err != nil {
		t.Fatal(err)
	}
	lst := store.NewLicenseStore(d)
	for limit, want := range map[int]bool{1: true, 0: false} {
		st, err := uploadLicence(t, ctx, lst, map[string]int{liveLimit: limit}, []string{"core", Module}).Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(st.Limits, func(l license.StatusLimit) bool { return l.Key == liveLimit })
		if i < 0 || st.Limits[i].ComingSoon != want {
			t.Errorf("limit %d: %+v", limit, st.Limits)
		}
	}
}
