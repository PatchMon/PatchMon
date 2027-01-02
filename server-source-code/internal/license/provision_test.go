package license

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

const (
	testKeyText    = "PMK1-ABCD-EFGH-JKMN-PQRS-TVWX-YZ01-2345-6789"
	testLicenceID  = "lic_00000000000000000000000001"
	otherLicenceID = "lic_00000000000000000000000002"
)

type fakeLicenceServer struct {
	*httptest.Server
	maxHosts       atomic.Int32
	calls          atomic.Int32
	releases       atomic.Int32
	activations    atomic.Int32
	inactive       atomic.Value
	refreshUnknown atomic.Bool
	refuseActivate atomic.Bool
	onActivate     atomic.Value
	issueAt        atomic.Value
	spoil          atomic.Value

	mu           sync.Mutex
	issued       []string
	released     []string
	tokenLicence map[string]string
	spent        map[string]bool
}

func (f *fakeLicenceServer) spend(code string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	was := f.spent[code]
	f.spent[code] = true
	return !was
}

func (f *fakeLicenceServer) tokens() (issued, released []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.issued...), append([]string{}, f.released...)
}

func newFakeLicenceServer(t *testing.T, priv ed25519.PrivateKey) *fakeLicenceServer {
	t.Helper()
	f := &fakeLicenceServer{tokenLicence: map[string]string{}, spent: map[string]bool{}}
	f.maxHosts.Store(10)
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		if r.URL.Path == "/v1/release" {
			f.releases.Add(1)
			f.mu.Lock()
			f.released = append(f.released, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			f.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path == "/v1/activate" && f.refuseActivate.Load() {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "activation_refused"})
			return
		}
		if r.URL.Path == "/v1/refresh" && f.refreshUnknown.Load() {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "activation_unknown"})
			return
		}
		if reason, _ := f.inactive.Load().(string); reason != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "licence_inactive", "reason": reason})
			return
		}
		var body struct {
			LicenceKey string            `json:"licence_key"`
			Install    installDescriptor `json:"install"`
			InstallID  string            `json:"install_id"`
			Code       string            `json:"code"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Code != "" && !f.spend(r.URL.Path+" "+body.Code) {
			status, code := http.StatusGone, "claim_used"
			if r.URL.Path != "/v1/claims/redeem" {
				status, code = http.StatusConflict, "trial_unavailable"
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": code})
			return
		}
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		f.mu.Lock()
		licenceID := f.tokenLicence[token]
		if r.URL.Path == "/v1/activate" {
			licenceID = testLicenceID
			if !sameLicenceKey(body.LicenceKey, testKeyText) {
				licenceID = otherLicenceID
			}
			token = fmt.Sprintf("tok_%d", f.activations.Add(1))
			f.issued = append(f.issued, token)
			f.tokenLicence[token] = licenceID
		}
		f.mu.Unlock()
		now := time.Now().UTC().Truncate(time.Second)
		start := now.Add(-time.Minute)
		if at, ok := f.issueAt.Load().(time.Time); ok {
			now, start = at, at
		}
		p := payload([]string{"core", "macos"}, 30)
		hosts := int(f.maxHosts.Load())
		p.MaxHosts = &hosts
		p.LicenceID = cmp.Or(licenceID, testLicenceID)
		p.InstallID, p.Issued, p.NotBefore = cmp.Or(body.Install.InstallID, body.InstallID), start, start
		p.Expires, p.TermEnd = now.Add(30*24*time.Hour), now.Add(30*24*time.Hour)
		key := priv
		switch spoil, _ := f.spoil.Load().(string); spoil {
		case "wrong_install":
			p.InstallID = testInstall
		case "bad_signature":
			key = ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
		}
		kid := "on-unit"
		p.Mode = licfmt.ModeOnline
		if f.spoil.Load() == "offline" {
			kid, p.Mode = "off-unit", licfmt.ModeOffline
		}
		tok, err := licfmt.Sign(kid, p, key)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if r.URL.Path == "/v1/activate" {
			if hook, _ := f.onActivate.Load().(func()); hook != nil {
				hook()
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"activation_id": "act_1", "activation_token": token,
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

func lastError(st *store.LicenseState) string {
	_, msg := splitRefreshError(st.LastRefreshError)
	return msg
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
	if err := svc.Provision(noEntry, testKeyText, ""); flowCode(err) != "unknown_context" {
		t.Fatalf("provision without context: %v", err)
	}
	if err := svc.PlatformRefresh(noEntry); flowCode(err) != "unknown_context" {
		t.Fatalf("refresh without context: %v", err)
	}
	svc.cfg.MultiContext = false
	if err := svc.Provision(ctx, testKeyText, ""); flowCode(err) != "unknown_context" {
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
	if err := svc.Provision(ctx, testKeyText, ""); err != nil {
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
	if err := svc.Provision(ctx, testKeyText, ""); err != nil {
		t.Fatal(err)
	}
	if f.calls.Load() != before+1 {
		t.Fatalf("re-provisioning the same key made %d calls, want 1 refresh", f.calls.Load()-before)
	}
}

func TestProvisioningANewKeyReleasesTheOldActivation(t *testing.T) {
	svc, f, ctx, st, _ := provisionFixture(t)
	if err := svc.Provision(ctx, testKeyText, ""); err != nil {
		t.Fatal(err)
	}
	if f.releases.Load() != 0 {
		t.Fatalf("first provision released %d activations", f.releases.Load())
	}
	other := "PMK1-ZZZZ-EFGH-JKMN-PQRS-TVWX-YZ01-2345-1111"
	if err := svc.Provision(ctx, other, testLicenceID); err != nil {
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

func TestProvisioningAnotherKeyOfTheSameLicenceDoesNotRelease(t *testing.T) {
	svc, f, ctx, st, _ := provisionFixture(t)
	first := "PMK1-ZZZZ-EFGH-JKMN-PQRS-TVWX-YZ01-2345-1111"
	if err := svc.Provision(ctx, first, ""); err != nil {
		t.Fatal(err)
	}
	rotated := "PMK1-ZZZZ-EFGH-JKMN-PQRS-TVWX-YZ01-2345-2222"
	if err := svc.Provision(ctx, rotated, otherLicenceID); err != nil {
		t.Fatal(err)
	}
	if f.releases.Load() != 0 {
		t.Fatalf("rotating a key of the same licence released %d activations, want 0", f.releases.Load())
	}
	if f.activations.Load() != 2 {
		t.Fatalf("activations %d, want 2", f.activations.Load())
	}
	state, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.LicenceKeyHint != "2222" || state.Source != SourceProvisioned {
		t.Fatalf("state after rotating the key %+v", state)
	}
}

func TestProvisionHonoursTheExpectedLicence(t *testing.T) {
	svc, f, ctx, _, _ := provisionFixture(t)
	wrong := "lic_00000000000000000000000099"
	if err := svc.Provision(ctx, testKeyText, wrong); flowCode(err) != "licence_mismatch" {
		t.Fatalf("expecting a licence on an empty context: %v", err)
	}
	none := ""
	if err := svc.Provision(ctx, testKeyText, none); err != nil {
		t.Fatal(err)
	}
	source, held := svc.Held(ctx)
	if source != SourceProvisioned || held != "lic_00000000000000000000000001" {
		t.Fatalf("held %s %s", source, held)
	}
	if err := svc.Provision(ctx, testKeyText, none); err != nil {
		t.Fatalf("retrying the same key after a lost response: %v", err)
	}
	other := "PMK1-ZZZZ-EFGH-JKMN-PQRS-TVWX-YZ01-2345-1111"
	before := f.calls.Load()
	if err := svc.Provision(ctx, other, none); flowCode(err) != "licence_mismatch" {
		t.Fatalf("expecting nothing on a licensed context: %v", err)
	}
	if err := svc.Provision(ctx, other, wrong); flowCode(err) != "licence_mismatch" {
		t.Fatalf("expecting another licence: %v", err)
	}
	if f.calls.Load() != before {
		t.Fatal("a refused precondition contacted the licence server")
	}
	if err := svc.Provision(ctx, other, held); err != nil {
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
	err := svc.Provision(ctx, testKeyText, "")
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
	if err := svc.Provision(ctx, testKeyText, ""); err != nil {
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
	if err := svc.Provision(ctx, testKeyText, ""); err != nil {
		t.Fatalf("provision while the vuln slot lock is held: %v", err)
	}
}

type recordedAudit struct {
	mu     sync.Mutex
	events []store.AuditEntry
}

func (a *recordedAudit) Record(_ context.Context, e store.AuditEntry) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, e)
	return nil
}

func (a *recordedAudit) find(event string) *store.AuditEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.events {
		if a.events[i].Event == event {
			return &a.events[i]
		}
	}
	return nil
}

func withAudit(t *testing.T, svc *Service) *recordedAudit {
	t.Helper()
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	a := &recordedAudit{}
	svc.SetDeps(Deps{Enc: enc, Audit: a})
	return a
}

func TestRevokedProvisionedLicenceIsClearedOnRefresh(t *testing.T) {
	svc, f, ctx, st, _ := provisionFixture(t)
	audit := withAudit(t, svc)
	if err := svc.Provision(ctx, testKeyText, ""); err != nil {
		t.Fatal(err)
	}
	f.inactive.Store("revoked")
	if err := svc.PlatformRefresh(ctx); flowCode(err) != "licence_inactive" {
		t.Fatalf("refresh of a revoked licence: %v", err)
	}
	state, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Source != SourceNone || state.Token != "" || state.LicenceKeyEnc != "" || state.ActivationTokenEnc != "" || state.NextRefreshAt != nil {
		t.Fatalf("state after revocation %+v", state)
	}
	if source, held := svc.Held(ctx); source != SourceNone || held != "" {
		t.Fatalf("held after revocation %s %q", source, held)
	}
	e := svc.Entitlements(ctx)
	if e.LicenceMaxHosts != nil || e.Module("macos") != ModuleAbsent || e.Module("core") != ModuleActive {
		t.Fatalf("entitlements after revocation licence_max_hosts=%v macos=%s core=%s", e.LicenceMaxHosts, e.Module("macos"), e.Module("core"))
	}
	ev := audit.find("license.revoked")
	if ev == nil || ev.Metadata["licence_id"] != "lic_00000000000000000000000001" || ev.Metadata["source"] != SourceProvisioned {
		t.Fatalf("audit %+v", ev)
	}
	if err := svc.PlatformRefresh(ctx); flowCode(err) != "license_not_online" {
		t.Fatalf("refresh after revocation: %v", err)
	}
}

func TestRevokedLicenceFoundOnReactivationIsCleared(t *testing.T) {
	svc, f, ctx, st, _ := provisionFixture(t)
	if err := svc.Provision(ctx, testKeyText, ""); err != nil {
		t.Fatal(err)
	}
	f.refreshUnknown.Store(true)
	f.inactive.Store("revoked")
	if err := svc.PlatformRefresh(ctx); flowCode(err) != "licence_inactive" {
		t.Fatalf("refresh needing reactivation of a revoked licence: %v", err)
	}
	state, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Source != SourceNone || state.Token != "" {
		t.Fatalf("state after revocation found on reactivation %+v", state)
	}
}

func TestSuspendedOrEndedProvisionedLicenceKeepsItsDocument(t *testing.T) {
	for _, reason := range []string{"suspended", "term_ended"} {
		t.Run(reason, func(t *testing.T) {
			svc, f, ctx, st, _ := provisionFixture(t)
			audit := withAudit(t, svc)
			if err := svc.Provision(ctx, testKeyText, ""); err != nil {
				t.Fatal(err)
			}
			f.inactive.Store(reason)
			if err := svc.PlatformRefresh(ctx); flowCode(err) != "licence_inactive" {
				t.Fatalf("refresh: %v", err)
			}
			state, err := st.State(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if state.Source != SourceProvisioned || state.Token == "" || lastError(state) != "licence_inactive:"+reason {
				t.Fatalf("state %+v", state)
			}
			if e := svc.Entitlements(ctx); e.LicenceMaxHosts == nil || e.Module("macos") != ModuleActive {
				t.Fatalf("entitlements lost on %s", reason)
			}
			if audit.find("license.revoked") != nil {
				t.Fatal("license.revoked audited")
			}
		})
	}
}

func TestRevokedSelfHostedLicenceKeepsItsDocument(t *testing.T) {
	svc, f, _, st, d := provisionFixture(t)
	svc.cfg.AdminMode, svc.cfg.MultiContext = false, false
	ctx := hostctx.WithDB(context.Background(), d)
	if err := svc.Activate(ctx, "", testKeyText); err != nil {
		t.Fatal(err)
	}
	f.inactive.Store("revoked")
	if err := svc.Refresh(ctx); flowCode(err) != "licence_inactive" {
		t.Fatalf("refresh: %v", err)
	}
	state, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Source != SourceOnline || state.Token == "" || lastError(state) != "licence_inactive:revoked" {
		t.Fatalf("self-hosted state after revocation %+v", state)
	}
}

func TestClearAtRevisionLeavesANewerLicence(t *testing.T) {
	svc, _, ctx, st, _ := provisionFixture(t)
	if err := svc.Provision(ctx, testKeyText, ""); err != nil {
		t.Fatal(err)
	}
	before, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordRefreshFailure(ctx, before.Revision, store.RefreshFailure{Error: "x", NextRefreshAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := st.ClearAtRevision(ctx, before.Revision); !errors.Is(err, store.ErrLicenseRevisionChanged) {
		t.Fatalf("clear at a stale revision: %v", err)
	}
	after, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.Source != SourceProvisioned || after.Token == "" {
		t.Fatalf("a stale clear removed the licence: %+v", after)
	}
}

func TestStatusJSONKeepsTheFieldsThePlatformReads(t *testing.T) {
	svc, f, ctx, _, _ := provisionFixture(t)
	f.maxHosts.Store(25)
	if err := svc.Provision(ctx, testKeyText, ""); err != nil {
		t.Fatal(err)
	}
	status, err := svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		State   string `json:"state"`
		Licence struct {
			LicenceID string `json:"licence_id"`
		} `json:"licence"`
		Seats struct {
			LicenceMaxHosts *int `json:"licence_max_hosts"`
		} `json:"seats"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if body.State != "active" || body.Licence.LicenceID != "lic_00000000000000000000000001" || body.Seats.LicenceMaxHosts == nil || *body.Seats.LicenceMaxHosts != 25 {
		t.Fatalf("status body %s", raw)
	}
}

func TestStaleRefreshDoesNotOverwriteADeliveredKey(t *testing.T) {
	svc, f, ctx, st, _ := provisionFixture(t)
	if err := svc.Provision(ctx, testKeyText, ""); err != nil {
		t.Fatal(err)
	}
	stale, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	other := "PMK1-ZZZZ-EFGH-JKMN-PQRS-TVWX-YZ01-2345-1111"
	if err := svc.Provision(ctx, other, testLicenceID); err != nil {
		t.Fatal(err)
	}
	f.refreshUnknown.Store(true)
	if err := svc.refresh(ctx, stale); err != nil {
		t.Fatalf("stale refresh: %v", err)
	}
	state, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Source != SourceProvisioned || state.LicenceKeyHint != "1111" {
		t.Fatalf("the delivered key was overwritten: %+v", state)
	}
	issued, released := f.tokens()
	if len(issued) != 3 || len(released) != 2 || released[1] != issued[2] {
		t.Fatalf("issued %v released %v: want the stale reactivation's token released", issued, released)
	}
}

func TestPlatformAndSweepRefreshesWaitForADelivery(t *testing.T) {
	svc, f, ctx, st, _ := provisionFixture(t)
	if err := svc.Provision(ctx, testKeyText, ""); err != nil {
		t.Fatal(err)
	}
	cur, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordRefreshFailure(ctx, cur.Revision, store.RefreshFailure{Error: "x", NextRefreshAt: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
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
	before := f.calls.Load()
	perr := svc.PlatformRefresh(ctx)
	svc.RefreshIfDue(ctx)
	after := f.calls.Load()
	close(release)
	if lerr := <-done; lerr != nil {
		t.Fatal(lerr)
	}
	if flowCode(perr) != "provision_in_progress" {
		t.Fatalf("platform refresh during a delivery: %v", perr)
	}
	if after != before {
		t.Fatalf("refreshes during a delivery contacted the licence server %d times", after-before)
	}
	svc.RefreshIfDue(ctx)
	if f.calls.Load() != after+1 {
		t.Fatal("a due refresh did not run once the delivery ended")
	}
}

func TestProvisionAnswersBusyWhenTheStateMovesDuringActivation(t *testing.T) {
	svc, f, ctx, st, _ := provisionFixture(t)
	audit := withAudit(t, svc)
	f.onActivate.Store(func() {
		if err := st.StoreDocument(context.Background(), store.StoredDocument{Source: SourceOnline, Token: "admin-token", LicenceKeyHint: "AAAA"}); err != nil {
			t.Error(err)
		}
	})
	if err := svc.Provision(ctx, testKeyText, ""); flowCode(err) != "provision_in_progress" {
		t.Fatalf("delivery overtaken by another write: %v", err)
	}
	state, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Source != SourceOnline || state.LicenceKeyHint != "AAAA" {
		t.Fatalf("the other write was overwritten: %+v", state)
	}
	if f.releases.Load() != 0 {
		t.Fatalf("a refused delivery released %d activations", f.releases.Load())
	}
	ev := audit.find("license.provision_conflict")
	if ev == nil || ev.Success || ev.Metadata["licence_id"] != testLicenceID || ev.Metadata["key_hint"] != "6789" || ev.Metadata["actor"] != "platform" {
		t.Fatalf("conflict audit %+v", ev)
	}
	for k, v := range ev.Metadata {
		if s, ok := v.(string); ok && strings.Contains(strings.ReplaceAll(strings.ToUpper(s), "-", ""), "ABCDEFGH") {
			t.Fatalf("audit %s carries the key", k)
		}
	}
}

func TestNewKeyWhoseActivationFailsKeepsTheOldKey(t *testing.T) {
	svc, f, ctx, st, _ := provisionFixture(t)
	if err := svc.Provision(ctx, testKeyText, ""); err != nil {
		t.Fatal(err)
	}
	f.refuseActivate.Store(true)
	other := "PMK1-ZZZZ-EFGH-JKMN-PQRS-TVWX-YZ01-2345-1111"
	if err := svc.Provision(ctx, other, testLicenceID); flowCode(err) != "activation_refused" {
		t.Fatalf("refused activation: %v", err)
	}
	state, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Source != SourceProvisioned || state.LicenceKeyHint != "6789" {
		t.Fatalf("old key lost: %+v", state)
	}
	if f.releases.Load() != 0 {
		t.Fatalf("a failed activation released %d activations", f.releases.Load())
	}
}

func TestSameKeyInAnotherSpellingOnlyRefreshes(t *testing.T) {
	svc, f, ctx, _, _ := provisionFixture(t)
	if err := svc.Provision(ctx, testKeyText, ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.Provision(ctx, "pmk1 abcd efgh jkmn pqrs tvwx yzOl 2345 6789", ""); err != nil {
		t.Fatalf("same key, other spelling: %v", err)
	}
	if f.activations.Load() != 1 {
		t.Fatalf("activations %d, want 1", f.activations.Load())
	}
}

func TestTwoStaleReactivationsOfOneLicenceKeepTheNewest(t *testing.T) {
	svc, f, ctx, st, _ := provisionFixture(t)
	if err := svc.Provision(ctx, testKeyText, ""); err != nil {
		t.Fatal(err)
	}
	first, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.refreshUnknown.Store(true)
	if err := svc.refresh(ctx, first); err != nil {
		t.Fatalf("first stale refresh: %v", err)
	}
	if err := svc.refresh(ctx, second); err != nil {
		t.Fatalf("second stale refresh: %v", err)
	}
	state, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	token, err := svc.decrypt(state.ActivationTokenEnc)
	if err != nil {
		t.Fatal(err)
	}
	issued, released := f.tokens()
	if state.Source != SourceProvisioned || state.LicenceKeyHint != "6789" || len(issued) != 3 || token != issued[2] {
		t.Fatalf("stored activation %q of %v, state %+v: want the newest", token, issued, state)
	}
	if len(released) != 0 {
		t.Fatalf("released %v: the held licence must stay bound", released)
	}
}

func TestRefreshIfDueRenewsOnAOneConnectionPool(t *testing.T) {
	registerEE(t)
	t.Setenv("AI_ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	kr, priv := testKey(t)
	f := newFakeLicenceServer(t, priv)
	cfg := Config{ServerURL: f.URL, Online: true, AdminMode: true, MultiContext: true, allowLocalHTTP: true}
	entry := &hostctx.Entry{Host: "pool.example.invalid", Status: "active"}
	wide := pgtest.Open(t)
	narrow, err := pgtest.Connect(context.Background(), pgtest.URL(t), 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(narrow.Close)

	deliver := NewService(store.NewLicenseStore(wide), kr, nil, cfg, nil)
	deliver.SetDeps(Deps{Enc: enc})
	wctx := hostctx.WithEntry(hostctx.WithDB(context.Background(), wide), entry)
	if err := deliver.Provision(wctx, testKeyText, ""); err != nil {
		t.Fatal(err)
	}
	ws := store.NewLicenseStore(wide)
	cur, err := ws.State(wctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.RecordRefreshFailure(wctx, cur.Revision, store.RefreshFailure{Error: "x", NextRefreshAt: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}

	worker := NewService(store.NewLicenseStore(narrow), kr, nil, cfg, nil)
	worker.SetDeps(Deps{Enc: enc})
	nctx := hostctx.WithEntry(hostctx.WithDB(context.Background(), narrow), entry)
	before := f.calls.Load()
	worker.RefreshIfDue(nctx)
	if f.calls.Load() != before+1 {
		t.Fatalf("licence server calls %d, want 1 refresh", f.calls.Load()-before)
	}
	after, err := ws.State(wctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.LastRefreshError != "" || after.NextRefreshAt == nil || !after.NextRefreshAt.After(time.Now()) {
		t.Fatalf("not renewed: %+v", after)
	}
}
