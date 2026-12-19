package vuln

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net/http/httptest"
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

func TestSelfHostedBlockModeRefusesTheExtraScannedHostButNotEnrolment(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := hostctx.WithDB(context.Background(), d)
	license.RegisterModule(Module, "CVE scanning", "")
	license.RegisterLimit(license.LimitInfo{Key: "pmvas", Label: license.CombinedHostsLabel, Module: Module, External: true,
		Usage: func(ctx context.Context, tx store.SeatTx) (int, error) { return tx.MacOrVulnHosts(ctx) }})
	license.RegisterLimit(license.LimitInfo{Key: "pmvas_scans_day", Label: "CVE scans per host per day", Module: Module, External: true})
	lst := store.NewLicenseStore(d)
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
	cap25 := 25
	tok, err := licfmt.Sign("off-unit", &licfmt.Payload{
		Customer: "Example Ltd", CustomerID: "cus_00000000000000000000000001", DocID: "ldoc_00000000000000000000000001",
		LicenceID: "lic_00000000000000000000000001", InstallID: id.InstallID,
		Issued: now.Add(-time.Hour), NotBefore: now.Add(-time.Hour), Expires: now.Add(30 * 24 * time.Hour), TermEnd: now.Add(30 * 24 * time.Hour),
		GraceDays: 14, MaxHosts: &cap25, Mode: licfmt.ModeOffline, Modules: []string{"core", Module}, Plan: "community", V: licfmt.Version,
		Limits: map[string]int{"pmvas": 25, "pmvas_scans_day": 1}, OverLimit: licfmt.OverLimitBlock,
	}, priv)
	if err != nil {
		t.Fatal(err)
	}
	svc := license.NewService(lst, kr, nil, license.Config{}, nil)
	if err := svc.Upload(ctx, "", tok); err != nil {
		t.Fatal(err)
	}
	hosts := store.NewHostsStore(d).WithSeatPolicy(svc)
	var ids []string
	for i := 0; i < 26; i++ {
		mid := "pending-" + uuid.NewString()
		h := &models.Host{MachineID: &mid, FriendlyName: fmt.Sprintf("host-%d", i), OSType: "linux", OSVersion: "1", Status: "active",
			ApiID: uuid.NewString(), ApiKey: uuid.NewString()}
		if err := hosts.Create(ctx, h); err != nil {
			t.Fatalf("host %d refused enrolment on a self-hosted block-mode licence: %v", i, err)
		}
		ids = append(ids, h.ID)
	}
	for _, hid := range ids[:25] {
		if _, err := d.Exec(ctx, `INSERT INTO vuln_host_state (host_id, last_scan_at) VALUES ($1, NOW())`, hid); err != nil {
			t.Fatal(err)
		}
	}
	a := &api{d: server.ModuleDeps{DB: d, License: svc}}
	req := httptest.NewRequest("POST", "/api/v1/hosts/vuln-inventory", nil).WithContext(ctx)
	lim, ok := a.limit(req, "pmvas")
	if !ok || lim != 25 {
		t.Fatalf("pmvas limit %d %v", lim, ok)
	}
	claimed, err := a.claimHostSlot(req, ids[25], lim)
	if err != nil || claimed {
		t.Fatalf("26th host claimed a scanning place: %v %v", claimed, err)
	}
	if !a.overLimitBlocks(req, "pmvas", lim) {
		t.Fatal("block mode did not refuse the 26th scanned host")
	}
	if claimed, err := a.claimHostSlot(req, ids[0], lim); err != nil || !claimed {
		t.Fatalf("a host holding a place lost it: %v %v", claimed, err)
	}
	h, err := store.NewHostsStore(d).GetByID(ctx, ids[25])
	if err != nil || h == nil {
		t.Fatal(err)
	}
	if err := svc.AdmitHostChange(ctx, h, h); err != nil || h.ReadOnlyAt != nil {
		t.Fatalf("26th host cannot report or patch: %v read-only %v", err, h.ReadOnlyAt)
	}
	if _, has := a.limit(req, "pmvas_lookups_month"); has {
		t.Fatal("a key the licence does not set must be unlimited")
	}
}
