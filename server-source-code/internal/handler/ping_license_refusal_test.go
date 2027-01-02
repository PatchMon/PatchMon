package handler

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestPingRefusedByTheLicenceMarksTheHost(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := hostctx.WithEntry(hostctx.WithDB(context.Background(), d), &hostctx.Entry{Host: ""})
	hosts := store.NewHostsStore(d)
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
	one := 1
	tok, err := licfmt.Sign("off-unit", &licfmt.Payload{
		Customer: "Example Ltd", CustomerID: "cus_00000000000000000000000001", DocID: "ldoc_00000000000000000000000001",
		LicenceID: "lic_00000000000000000000000001", InstallID: id.InstallID,
		Issued: now.Add(-time.Hour), NotBefore: now.Add(-time.Hour), Expires: now.Add(30 * 24 * time.Hour), TermEnd: now.Add(30 * 24 * time.Hour),
		GraceDays: 14, MaxHosts: &one, Mode: licfmt.ModeOffline, Modules: []string{"core"}, Plan: "pro", V: licfmt.Version,
		Limits: map[string]int{}, OverLimit: licfmt.OverLimitBlock,
	}, priv)
	if err != nil {
		t.Fatal(err)
	}
	svc := license.NewService(lst, kr, nil, license.Config{}, nil)
	if err := svc.Upload(ctx, "", tok); err != nil {
		t.Fatal(err)
	}
	other := newTestHost(t, hosts, "active")
	stale := newTestHost(t, hosts, "active")
	tx, err := d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE hosts SET last_update = $2 WHERE id = $1`, stale.ID, now.Add(-40*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	h := NewInstallHandler(hosts, store.NewSettingsStore(d), nil, store.NewReportStore(d), nil).WithLicense(svc)
	rec := httptest.NewRecorder()
	h.ServePing(rec, pingRequest(ctx, stale))
	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("ping from a host outside the seat window over the cap: %d %s", rec.Code, rec.Body.String())
	}
	got, err := hosts.GetByID(ctx, stale.ID)
	if err != nil || got == nil || got.LicenseRefusedPlatform == nil {
		t.Fatalf("host not marked refused: %+v %v", got, err)
	}

	if err := store.NewHostsStore(d).WithSeatPolicy(svc).Delete(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	h.ServePing(rec, pingRequest(ctx, stale))
	if rec.Code != http.StatusOK {
		t.Fatalf("ping after a seat was freed: %d %s", rec.Code, rec.Body.String())
	}
	got, err = hosts.GetByID(ctx, stale.ID)
	if err != nil || got == nil || got.LicenseRefusedPlatform != nil {
		t.Fatalf("refusal not cleared by an admitted ping: %+v %v", got, err)
	}
}

func pingRequest(ctx context.Context, host *models.Host) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/hosts/ping", nil).WithContext(ctx)
	req.ContentLength = 0
	req.Header.Set("X-API-ID", host.ApiID)
	req.Header.Set("X-API-KEY", host.ApiKey)
	return req
}

func TestPingFromAReadOnlyHostIsRefusedAndWritesNothing(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := hostctx.WithDB(context.Background(), d)
	hosts := store.NewHostsStore(d)
	kr, err := license.CompiledKeyring()
	if err != nil {
		t.Fatal(err)
	}
	svc := license.NewService(store.NewLicenseStore(d), kr, nil, license.Config{}, nil)
	host := newTestHost(t, hosts, "active")
	tx, err := d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE hosts SET read_only_at = CURRENT_TIMESTAMP WHERE id = $1`, host.ID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	before, err := hosts.GetByID(ctx, host.ID)
	if err != nil || before == nil || before.ReadOnlyAt == nil {
		t.Fatalf("host not read-only: %+v %v", before, err)
	}

	h := NewInstallHandler(hosts, store.NewSettingsStore(d), nil, store.NewReportStore(d), nil).WithLicense(svc)
	rec := httptest.NewRecorder()
	h.ServePing(rec, pingRequest(ctx, host))
	if rec.Code != http.StatusPaymentRequired || rec.Header().Get("Retry-After") != "21600" {
		t.Fatalf("ping from a read-only host: %d Retry-After=%q %s", rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
	}
	after, err := hosts.GetByID(ctx, host.ID)
	if err != nil || after == nil {
		t.Fatal(err)
	}
	if !after.UpdatedAt.Equal(before.UpdatedAt) || !after.LastUpdate.Equal(before.LastUpdate) || after.LicenseRefusedPlatform != nil {
		t.Fatalf("refused ping wrote to the host: before %v/%v after %v/%v refused=%v",
			before.UpdatedAt, before.LastUpdate, after.UpdatedAt, after.LastUpdate, after.LicenseRefusedPlatform)
	}
}
