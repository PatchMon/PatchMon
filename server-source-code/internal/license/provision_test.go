package license

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const testKeyText = "PMK1-ABCD-EFGH-JKMN-PQRS-TVWX-YZ01-2345-6789"

type fakeLicenceServer struct {
	*httptest.Server
	maxHosts atomic.Int32
	calls    atomic.Int32
	releases atomic.Int32
}

func newFakeLicenceServer(t *testing.T, priv ed25519.PrivateKey) *fakeLicenceServer {
	t.Helper()
	f := &fakeLicenceServer{}
	f.maxHosts.Store(10)
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		if r.URL.Path == "/v1/release" {
			f.releases.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var body struct {
			Install installDescriptor `json:"install"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		now := time.Now().UTC().Truncate(time.Second)
		p := payload([]string{"core", "macos"}, 30)
		hosts := int(f.maxHosts.Load())
		p.MaxHosts = &hosts
		p.InstallID, p.Issued, p.NotBefore = body.Install.InstallID, now.Add(-time.Minute), now.Add(-time.Minute)
		p.Expires, p.TermEnd = now.Add(30*24*time.Hour), now.Add(30*24*time.Hour)
		tok, err := licfmt.Sign("off-unit", p, priv)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"activation_id": "act_1", "activation_token": "tok_1",
			"licence": map[string]string{"token": tok}, "refresh_after": now.Add(24 * time.Hour),
		})
	}))
	t.Cleanup(f.Close)
	return f
}

func provisionFixture(t *testing.T) (*Service, *fakeLicenceServer, context.Context, *store.LicenseStore, *database.DB) {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	registerEE(t)
	t.Setenv("AI_ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	kr, priv := testKey(t)
	f := newFakeLicenceServer(t, priv)
	st := store.NewLicenseStore(d)
	svc := NewService(st, kr, nil, Config{ServerURL: f.URL, Online: true, AdminMode: true, MultiContext: true, allowLocalHTTP: true}, nil)
	svc.SetDeps(Deps{Enc: enc})
	ctx := hostctx.WithEntry(hostctx.WithDB(context.Background(), d), &hostctx.Entry{Host: "sona.example.invalid", Status: "active"})
	return svc, f, ctx, st, d
}

func flowCode(err error) string {
	var fe *FlowError
	if errors.As(err, &fe) {
		return fe.Code
	}
	return ""
}

func TestProvisionRefusesWithoutAContext(t *testing.T) {
	svc, f, ctx, _, _ := provisionFixture(t)
	noEntry := hostctx.WithDB(context.Background(), hostctx.DBFromContext(ctx))
	if err := svc.Provision(noEntry, testKeyText, nil); flowCode(err) != "unknown_context" {
		t.Fatalf("provision without context: %v", err)
	}
	if err := svc.PlatformRefresh(noEntry); flowCode(err) != "unknown_context" {
		t.Fatalf("refresh without context: %v", err)
	}
	svc.cfg.MultiContext = false
	if err := svc.Provision(ctx, testKeyText, nil); flowCode(err) != "unknown_context" {
		t.Fatalf("provision in single-context mode: %v", err)
	}
	if f.calls.Load() != 0 {
		t.Fatalf("licence server called %d times", f.calls.Load())
	}
}

func TestProvisionStoresAProvisionedLicenceAndRefreshPicksUpNewLimits(t *testing.T) {
	svc, f, ctx, st, _ := provisionFixture(t)
	if err := svc.PlatformRefresh(ctx); flowCode(err) != "license_not_online" {
		t.Fatalf("refresh before provisioning: %v", err)
	}
	if err := svc.Provision(ctx, testKeyText, nil); err != nil {
		t.Fatal(err)
	}
	state, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Source != SourceProvisioned || state.ActivationTokenEnc == "" || state.LicenceKeyHint != "6789" {
		t.Fatalf("state after provision %+v", state)
	}
	status, err := svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != StateActive || !status.Managed || status.Seats["max_hosts"] == nil || *status.Seats["max_hosts"].(*int) != 10 {
		t.Fatalf("status after provision state=%s managed=%v seats=%v", status.State, status.Managed, status.Seats)
	}

	f.maxHosts.Store(30)
	if err := svc.PlatformRefresh(ctx); err != nil {
		t.Fatal(err)
	}
	status, err = svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := *status.Seats["max_hosts"].(*int); got != 30 {
		t.Fatalf("max_hosts after refresh %d, want 30", got)
	}

	before := f.calls.Load()
	if err := svc.Provision(ctx, testKeyText, nil); err != nil {
		t.Fatal(err)
	}
	if f.calls.Load() != before+1 {
		t.Fatalf("re-provisioning the same key made %d calls, want 1 refresh", f.calls.Load()-before)
	}
}

func TestProvisioningANewKeyReleasesTheOldActivation(t *testing.T) {
	svc, f, ctx, st, _ := provisionFixture(t)
	if err := svc.Provision(ctx, testKeyText, nil); err != nil {
		t.Fatal(err)
	}
	if f.releases.Load() != 0 {
		t.Fatalf("first provision released %d activations", f.releases.Load())
	}
	other := "PMK1-ZZZZ-EFGH-JKMN-PQRS-TVWX-YZ01-2345-1111"
	if err := svc.Provision(ctx, other, nil); err != nil {
		t.Fatal(err)
	}
	if f.releases.Load() != 1 {
		t.Fatalf("replacing the key released %d activations, want 1", f.releases.Load())
	}
	state, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.LicenceKeyHint != "1111" || state.Source != SourceProvisioned {
		t.Fatalf("state after replacing the key %+v", state)
	}
}

func TestProvisionHonoursTheExpectedLicence(t *testing.T) {
	svc, f, ctx, _, _ := provisionFixture(t)
	wrong := "lic_00000000000000000000000099"
	if err := svc.Provision(ctx, testKeyText, &wrong); flowCode(err) != "licence_mismatch" {
		t.Fatalf("expecting a licence on an empty context: %v", err)
	}
	none := ""
	if err := svc.Provision(ctx, testKeyText, &none); err != nil {
		t.Fatal(err)
	}
	source, held := svc.Held(ctx)
	if source != SourceProvisioned || held != "lic_00000000000000000000000001" {
		t.Fatalf("held %s %s", source, held)
	}
	if err := svc.Provision(ctx, testKeyText, &none); err != nil {
		t.Fatalf("retrying the same key after a lost response: %v", err)
	}
	other := "PMK1-ZZZZ-EFGH-JKMN-PQRS-TVWX-YZ01-2345-1111"
	before := f.calls.Load()
	if err := svc.Provision(ctx, other, &none); flowCode(err) != "licence_mismatch" {
		t.Fatalf("expecting nothing on a licensed context: %v", err)
	}
	if err := svc.Provision(ctx, other, &wrong); flowCode(err) != "licence_mismatch" {
		t.Fatalf("expecting another licence: %v", err)
	}
	if f.calls.Load() != before {
		t.Fatal("a refused precondition contacted the licence server")
	}
	if err := svc.Provision(ctx, other, &held); err != nil {
		t.Fatalf("expecting the held licence: %v", err)
	}
}

func TestProvisionAnswersBusyWhileAnotherDeliveryHoldsTheLock(t *testing.T) {
	svc, f, ctx, st, _ := provisionFixture(t)
	held, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- st.WithProvisionLock(ctx, func(context.Context) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	err := svc.Provision(ctx, testKeyText, nil)
	close(release)
	if lerr := <-done; lerr != nil {
		t.Fatal(lerr)
	}
	if flowCode(err) != "provision_in_progress" {
		t.Fatalf("provision while the lock is held: %v", err)
	}
	if f.calls.Load() != 0 {
		t.Fatalf("a busy provision contacted the licence server %d times", f.calls.Load())
	}
	if err := svc.Provision(ctx, testKeyText, nil); err != nil {
		t.Fatalf("provision after the lock is released: %v", err)
	}
}

func TestProvisionLockIsNotTheVulnSlotLock(t *testing.T) {
	svc, _, ctx, _, d := provisionFixture(t)
	tx, err := d.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := d.Queries.WithTx(tx).LockVulnHostSlots(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := svc.Provision(ctx, testKeyText, nil); err != nil {
		t.Fatalf("provision while the vuln slot lock is held: %v", err)
	}
}
