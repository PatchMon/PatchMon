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
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestPingRefusedByTheLicenceMarksTheHost(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := hostctx.WithDB(context.Background(), d)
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
	newTestHost(t, hosts, "active")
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

	h := NewInstallHandler(hosts, nil, nil, nil, nil).WithLicense(svc)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/hosts/ping", nil).WithContext(ctx)
	req.ContentLength = 0
	req.Header.Set("X-API-ID", stale.ApiID)
	req.Header.Set("X-API-KEY", stale.ApiKey)
	rec := httptest.NewRecorder()
	h.ServePing(rec, req)
	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("ping from a host outside the seat window over the cap: %d %s", rec.Code, rec.Body.String())
	}
	got, err := hosts.GetByID(ctx, stale.ID)
	if err != nil || got == nil || got.LicenseRefusedPlatform == nil {
		t.Fatalf("host not marked refused: %+v %v", got, err)
	}
}
