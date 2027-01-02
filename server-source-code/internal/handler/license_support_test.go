package handler

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestLicenseSupportStoreFailureIsAnError(t *testing.T) {
	svc := license.NewService(store.NewLicenseStore(pgtest.Failing(errDBDown)), licfmt.Keyring{}, nil, license.Config{}, nil)
	rec := httptest.NewRecorder()
	NewLicenseHandler(svc, nil, nil, nil).Support(rec, httptest.NewRequest(http.MethodGet, "/license/support", nil))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "support_tier") {
		t.Fatalf("%d %s, want 500 without a tier", rec.Code, rec.Body.String())
	}
}

func TestLicenseSupportResolvesInTheRequestContext(t *testing.T) {
	home, other := pgtest.OpenEmpty(t), pgtest.OpenEmpty(t)
	resolver := &hostctx.DBResolver{Default: home}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kr, err := licfmt.NewKeyring(licfmt.Key{Kid: "off-unit", Class: licfmt.ClassOffline, PublicKey: pub})
	if err != nil {
		t.Fatal(err)
	}
	lst := store.NewLicenseStore(resolver)
	svc := license.NewService(lst, kr, nil, license.Config{}, nil)
	perms := store.NewPermissionsStore(resolver)
	homeCtx := hostctx.WithEntry(hostctx.WithDB(context.Background(), home), &hostctx.Entry{ID: "a", Host: "a.example"})
	otherCtx := hostctx.WithEntry(hostctx.WithDB(context.Background(), other), &hostctx.Entry{ID: "b", Host: "b.example"})

	uploadLicence := func(ctx context.Context) {
		t.Helper()
		id, err := lst.InstallIdentity(ctx)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC().Truncate(time.Second)
		hosts := 10
		tok, err := licfmt.Sign("off-unit", &licfmt.Payload{
			Customer: "Example Ltd", CustomerID: "cus_00000000000000000000000001", DocID: "ldoc_00000000000000000000000001",
			LicenceID: "lic_00000000000000000000000001", InstallID: id.InstallID,
			Issued: now.Add(-time.Hour), NotBefore: now.Add(-time.Hour), Expires: now.Add(30 * 24 * time.Hour), TermEnd: now.Add(30 * 24 * time.Hour),
			GraceDays: 14, MaxHosts: &hosts, Mode: licfmt.ModeOffline, Modules: []string{"core"}, Plan: "pro", V: licfmt.Version,
			Limits: map[string]int{}, OverLimit: licfmt.OverLimitBlock,
		}, priv)
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.Upload(ctx, "", tok); err != nil {
			t.Fatal(err)
		}
	}
	uploadLicence(otherCtx)
	if _, err := lst.State(homeCtx); err != nil {
		t.Fatal(err)
	}
	if _, err := home.Exec(context.Background(), `UPDATE license_state SET support_tier = 'standard'`); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Exec(context.Background(), `UPDATE license_state SET support_tier = 'priority'`); err != nil {
		t.Fatal(err)
	}

	route := middleware.RequirePermission("can_use_support", perms)(http.HandlerFunc(NewLicenseHandler(svc, nil, perms, nil).Support))
	get := func(ctx context.Context) (int, string) {
		rec := httptest.NewRecorder()
		route.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/license/support", nil).WithContext(context.WithValue(ctx, middleware.UserRoleKey, "readonly")))
		return rec.Code, strings.TrimSpace(rec.Body.String())
	}
	if code, body := get(otherCtx); code != http.StatusOK || body != `{"support_tier":"priority"}` {
		t.Fatalf("licensed context: %d %s", code, body)
	}
	if code, body := get(homeCtx); code != http.StatusOK || body != `{"support_tier":null}` {
		t.Fatalf("context without a usable licence: %d %s", code, body)
	}
	if _, err := other.Exec(context.Background(), `UPDATE role_permissions SET can_use_support = false WHERE role = 'readonly'`); err != nil {
		t.Fatal(err)
	}
	if code, body := get(otherCtx); code != http.StatusForbidden {
		t.Fatalf("permission off in this context: %d %s", code, body)
	}
	if code, body := get(homeCtx); code != http.StatusOK {
		t.Fatalf("permission still on in the other context: %d %s", code, body)
	}
}
