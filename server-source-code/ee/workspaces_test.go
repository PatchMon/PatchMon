package ee

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func TestWithoutAnEngineThereAreNoWorkspaces(t *testing.T) {
	d, ctx, log := pgtest.OpenEmpty(t), context.Background(), slog.New(slog.DiscardHandler)
	for name, cfg := range map[string]*config.Config{"plain": {}, "Cloud": {RegistryDatabaseURL: "postgresql://registry"}} {
		pools, err := StartWorkspaces(ctx, cfg, d, "https://patch.example.test", nil, log)
		if err != nil || pools != nil || pools.Workspaces() != nil || hostctx.WithMain(ctx, pools.Workspaces()) != ctx || hostctx.ProcessMode() != hostctx.ModePlain {
			t.Errorf("%s: %v %v %v", name, pools != nil, pools.Workspaces() != nil, err)
		}
	}
	undo := hostctx.EnableWorkspaces()
	undo()
	t.Cleanup(undo)
	pools, err := StartWorkspaces(ctx, &config.Config{MSPWorkspacesEnabled: true}, d, "https://patch.example.test", nil, log)
	if err != nil || pools.Workspaces() == nil || hostctx.KindOf(hostctx.WithMain(ctx, pools.Workspaces())) != hostctx.KindMain {
		t.Errorf("switched on: %v %v", pools != nil, err)
	}
}

func TestTheStoredLicenceDecidesAtStart(t *testing.T) {
	ctx, log := context.Background(), slog.New(slog.DiscardHandler)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kr, err := licfmt.NewKeyring(licfmt.Key{Kid: "off-unit", Class: licfmt.ClassOffline, PublicKey: pub})
	if err != nil {
		t.Fatal(err)
	}
	const ids = "00000000000000000000000001"
	for module, on := range map[string]bool{"msp": true, "msp_clients": false} {
		t.Run(module, func(t *testing.T) {
			undo := hostctx.EnableWorkspaces()
			undo()
			t.Cleanup(undo)
			d := pgtest.OpenEmpty(t)
			id, err := store.NewLicenseStore(d).InstallIdentity(ctx)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
			end := start.Add(720 * time.Hour)
			token, err := licfmt.Sign("off-unit", &licfmt.Payload{Customer: "Example Ltd", CustomerID: "cus_" + ids, DocID: "ldoc_" + ids, LicenceID: "lic_" + ids, InstallID: id.InstallID,
				Issued: start, NotBefore: start, Expires: end, TermEnd: end, Mode: licfmt.ModeOffline, Modules: []string{"core", module}, Plan: "community", V: licfmt.Version, OverLimit: licfmt.OverLimitWarn}, priv)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.Exec(ctx, `UPDATE license_state SET source = 'file', token = $1`, token); err != nil {
				t.Fatal(err)
			}
			pools, err := StartWorkspaces(ctx, &config.Config{}, d, "https://patch.example.test", kr, log)
			if err != nil || (pools.Workspaces() != nil) != on || (hostctx.ProcessMode() == hostctx.ModeWorkspaces) != on {
				t.Fatalf("on %v, mode %v, err %v, want on %v", pools.Workspaces() != nil, hostctx.ProcessMode(), err, on)
			}
		})
	}
}
