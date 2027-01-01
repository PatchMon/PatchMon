package license

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const (
	acmeID      = "0b0f4a52-5a3f-4a34-9a9b-2f6d5a1f7a01"
	acmeAddress = "acme.example.test"
)

// shared is a server with one workspace, acme. Main holds a licence for 3 Macs in block mode.
type shared struct {
	svc        *Service
	dbs        map[string]*database.DB
	main, acme context.Context
	kr         licfmt.Keyring
	token      string
	file       string
	calls      *fakeLicenceServer
	elsewhere  func(own string) (Usage, error)
}

// sharedEngine is the part of the engine that shares main's licence, with a count the test sets.
type sharedEngine struct {
	*hostctxtest.Engine
	s *shared
}

func (e sharedEngine) Elsewhere(ctx context.Context, _ bool) (Usage, error) {
	return e.s.elsewhere(hostctx.ContextID(ctx))
}

func (e sharedEngine) Holder(ctx context.Context) context.Context { return hostctx.WithMain(ctx, e) }

func (e sharedEngine) Withhold(ctx context.Context, got Entitlements) {
	if inWorkspace(ctx) {
		delete(got.Modules, "msp")
		delete(got.From, "msp")
	}
}

func registerMacs(t *testing.T) {
	t.Helper()
	resetRegistryForTest()
	t.Cleanup(resetRegistryForTest)
	RegisterModule("macos", "macOS agent", "")
	RegisterModule("pmvas", "CVE scanning", "")
	RegisterModule("msp", "MSP mode", "")
	darwin := func(h *models.Host) bool { return h.ExpectedPlatform != nil && *h.ExpectedPlatform == "darwin" }
	RegisterLimit(LimitInfo{Key: "macos", Label: "macOS agents", Module: "macos", Consumes: darwin,
		Usage: func(ctx context.Context, tx store.SeatTx) (int, error) {
			by, err := tx.PlatformCounts(ctx)
			return by["darwin"], err
		},
		Mark: func(ctx context.Context, tx store.SeatTx, id string) error {
			return tx.MarkExpectedPlatform(ctx, id, "darwin")
		}})
	RegisterLimit(LimitInfo{Key: "lookups", Label: "Lookups", Module: "pmvas", Pooled: true})
}

func newShared(t *testing.T) *shared {
	t.Helper()
	registerMacs(t)
	kr, priv := testKey(t)
	s := &shared{dbs: map[string]*database.DB{"": pgtest.OpenEmpty(t), acmeAddress: pgtest.OpenEmpty(t)}, kr: kr, calls: newFakeLicenceServer(t, priv)}
	d := s.dbs[""]
	ws := sharedEngine{hostctxtest.Workspaces(t, s.dbs, nil, &hostctx.Entry{ID: acmeID, Host: acmeAddress, DatabaseURL: "postgresql://u:p@127.0.0.1:1/acme"}), s}
	entry, err := ws.JobEntry(acmeAddress)
	if err != nil || entry == nil {
		t.Fatal(entry, err)
	}
	s.main = hostctx.WithDB(hostctx.WithMain(t.Context(), ws), d)
	s.acme = hostctx.WithEntry(hostctx.WithDB(t.Context(), s.dbs[acmeAddress]), entry)
	st := store.NewLicenseStore(hostctx.NormalDB(d))
	id, err := st.InstallIdentity(s.main)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	p := payload([]string{"core", "macos", "pmvas", "msp"}, 30)
	p.InstallID, p.Issued, p.NotBefore = id.InstallID, now.Add(-time.Hour), now.Add(-time.Hour)
	p.Expires, p.TermEnd = now.Add(30*24*time.Hour), now.Add(30*24*time.Hour)
	s.token = signOnline(t, priv, p)
	p.Mode = licfmt.ModeOffline
	s.file = sign(t, priv, p)
	t.Setenv("AI_ENCRYPTION_KEY", strings.Repeat("0123456789abcdef", 4))
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	s.svc = NewService(st, kr, nil, Config{ServerURL: s.calls.URL, Online: true, UpgradeURL: "https://main.example.test/upgrade", allowLocalHTTP: true}, nil)
	s.svc.SetDeps(Deps{Enc: enc, Audit: store.NewAuditLogsStore(hostctx.NormalDB(d))})
	s.elsewhere = func(string) (Usage, error) { return Usage{}, nil }
	s.svc.ServeWorkspaces(ws)
	v, err := s.svc.verifyNewMode(s.main, s.token, licfmt.ModeOnline)
	if err != nil || !v.Usable() {
		t.Fatal(v, err)
	}
	if err := s.svc.saveDocument(s.main, storedFrom(v, s.token, SourceOnline)); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *shared) states(t *testing.T) string {
	t.Helper()
	out := ""
	for _, address := range []string{"", acmeAddress} {
		var row string
		if err := s.dbs[address].RawQueryRow(t.Context(), `SELECT to_jsonb(l)::text FROM license_state l`).Scan(&row); err != nil {
			t.Fatal(err)
		}
		out += row + "\n"
	}
	return out
}

func TestMainsLicenceCountsInAWorkspace(t *testing.T) {
	s := newShared(t)
	for name, e := range map[string]Entitlements{"request": s.svc.Entitlements(s.acme), "job": s.svc.ForHost(s.acme, acmeAddress)} {
		if e.Module("macos") != ModuleActive || e.Module("core") != ModuleActive || e.Limits["macos"] != 3 || e.Cloud || !slices.Equal(e.From["core"], []string{"core", "licence"}) {
			t.Errorf("%s: %+v", name, e)
		}
		if e.Module("msp") != ModuleAbsent {
			t.Errorf("%s: the workspace has the module of who runs the server", name)
		}
	}
	if s.svc.Has(s.main, "msp") != ModuleActive || s.svc.ForHost(s.main, "").Module("msp") != ModuleActive {
		t.Error("main lost its module")
	}
	if rev, ok := s.svc.CachedRevision(acmeAddress); !ok || rev < 1 {
		t.Errorf("the revision a workspace's jobs watch: %d %v", rev, ok)
	}

	exec(t, s.dbs[acmeAddress], `UPDATE license_state SET token = $1, source = 'file', revision = revision + 1`, "not main's")
	exec(t, s.dbs[""], `UPDATE license_state SET token = NULL, source = 'none', revision = revision + 1`)
	s.svc.EvictHost("")
	if e := s.svc.Entitlements(s.acme); e.Licence.State != StateUnlicensed || e.Module("macos") != ModuleAbsent {
		t.Errorf("after main's licence is gone: %+v", e)
	}
}

func TestAnOfflineFileOnMainCountsInAWorkspace(t *testing.T) {
	s := newShared(t)
	exec(t, s.dbs[""], `UPDATE license_state SET token = NULL, source = 'none', revision = revision + 1`)
	s.svc.EvictHost("")
	if s.svc.Has(s.acme, "macos") != ModuleAbsent {
		t.Fatal("a licence before the upload")
	}
	if _, err := s.svc.BuildRequestFile(s.main, "main.example.test"); err != nil {
		t.Fatal(err)
	}
	if err := s.svc.Upload(s.main, "", s.file); err != nil {
		t.Fatal(err)
	}
	if s.svc.Has(s.main, "macos") != ModuleActive || s.svc.Has(s.acme, "macos") != ModuleActive {
		t.Error("the file does not count in both contexts")
	}
	st, err := s.svc.Status(s.main)
	if err != nil {
		t.Fatal(err)
	}
	if st.Actions["upload"] != true || st.Actions["request_file"] != true {
		t.Errorf("actions %v", st.Actions)
	}
}

func TestTheOnlineDocumentOfAWorkspaceIsMains(t *testing.T) {
	s := newShared(t)
	doc := s.svc.OnlineDocument(s.main, "", "macos")
	if doc == "" || s.svc.OnlineDocument(s.acme, acmeAddress, "macos") != doc {
		t.Error("a workspace does not use main's online document")
	}
	h := http.Header{}
	h.Set("X-Lookups-Used", "7")
	if err := s.svc.RecordPoolUsage(s.acme, "lookups", h); err != nil {
		t.Fatal(err)
	}
	for address, want := range map[string]int{"": 7, acmeAddress: 0} {
		used, err := store.NewLicenseStore(s.dbs[address]).PoolUsage(t.Context())
		if err != nil || used["lookups"].Used != want {
			t.Errorf("%q: %+v %v, want %d", address, used, err, want)
		}
	}
}

func TestAWorkspaceNeverTouchesALicence(t *testing.T) {
	s := newShared(t)
	if err := s.svc.Activate(s.main, "", testKeyText); err != nil {
		t.Fatal(err)
	}
	exec(t, s.dbs[""], `UPDATE license_state SET next_refresh_at = NOW() - interval '1 hour', trial_request_id = 'trial', trial_request_expires_at = NOW() + interval '1 hour'`)
	exec(t, s.dbs[acmeAddress], `UPDATE license_state SET source = 'online', activation_token_enc = 'x', next_refresh_at = NOW() - interval '1 hour'`)
	before, calls := s.states(t), s.calls.calls.Load()
	code := strings.Repeat("a", 43)
	for name, do := range map[string]func() error{
		"activate":      func() error { return s.svc.Activate(s.acme, "u", testKeyText) },
		"upload":        func() error { return s.svc.Upload(s.acme, "u", s.file) },
		"refresh":       func() error { return s.svc.Refresh(s.acme) },
		"release":       func() error { return s.svc.Release(s.acme, "u", true) },
		"claim":         func() error { return s.svc.RedeemClaim(s.acme, "u", code, true) },
		"inspect":       func() error { _, err := s.svc.InspectClaim(s.acme, code, true); return err },
		"trial":         func() error { _, err := s.svc.StartTrial(s.acme, "u", "a@example.test"); return err },
		"verify trial":  func() error { return s.svc.VerifyTrial(s.acme, "u", "123456") },
		"cancel trial":  func() error { return s.svc.CancelTrial(s.acme, "u") },
		"request file":  func() error { _, err := s.svc.BuildRequestFile(s.acme, acmeAddress); return err },
		"status":        func() error { _, err := s.svc.Status(s.acme); return err },
		"platform":      func() error { return s.svc.PlatformRefresh(s.acme) },
		"platform key":  func() error { return s.svc.Provision(s.acme, testKeyText, "") },
		"unmarked job":  func() error { return s.svc.Upload(t.Context(), "u", s.file) },
		"unmarked read": func() error { _, err := s.svc.Status(t.Context()); return err },
	} {
		var fe *FlowError
		if err := do(); !errors.As(err, &fe) || fe.Status != http.StatusForbidden && fe.Status != http.StatusNotFound {
			t.Errorf("%s: %v", name, err)
		}
	}
	if s.svc.Sweep(s.acme, acmeAddress) {
		t.Error("the sweep of a workspace asks for a renewal")
	}
	s.svc.RefreshIfDue(s.acme)
	if after := s.states(t); after != before {
		t.Errorf("a licence changed:\n%s\n%s", before, after)
	}
	if n := s.calls.calls.Load(); n != calls {
		t.Errorf("%d requests to the licence service", n-calls)
	}
	if !s.svc.Sweep(s.main, "") {
		t.Error("main's renewal is due")
	}
}

func TestWhatAWorkspaceIsTold(t *testing.T) {
	s := newShared(t)
	for _, d := range s.dbs {
		exec(t, d, `UPDATE license_state SET support_tier = 'priority'`)
	}
	if tier, err := s.svc.SupportTier(s.main); err != nil || tier == nil {
		t.Fatalf("main's support: %v %v", tier, err)
	}
	if tier, err := s.svc.SupportTier(s.acme); err != nil || tier != nil {
		t.Errorf("support in a workspace: %v %v", tier, err)
	}
	b, err := json.Marshal(s.svc.View(s.acme, true))
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]any
	if err := json.Unmarshal(b, &keys); err != nil {
		t.Fatal(err)
	}
	if keys["state"] != "" || keys["banner"] != nil || keys["cloud"] != false || keys["plan"] != nil || keys["licence_id"] != nil || strings.Contains(string(b), "Example Ltd") {
		t.Errorf("entitlements: %s", b)
	}
	if modules := keys["modules"].(map[string]any); len(modules) != 3 || modules["macos"] != "active" || modules["core"] != "active" || modules["pmvas"] != "active" {
		t.Errorf("modules: %v", keys["modules"])
	}
	if name := s.svc.Provider(s.acme); name == nil || *name != "Example Ltd" {
		t.Errorf("provided by %v", name)
	}
	refusal := func(ctx context.Context) map[string]any { return s.svc.Refuse(ctx, "nothing").Body }
	if refusal(s.main)["upgrade_url"] == nil || refusal(s.acme)["upgrade_url"] != nil {
		t.Errorf("upgrade address: main %v, workspace %v", refusal(s.main), refusal(s.acme))
	}
	if sum, err := s.svc.ReadOnlySummary(s.acme); err != nil || sum != (ReadOnlySummary{}) {
		t.Errorf("read-only hosts: %+v %v", sum, err)
	}
	if err := s.svc.Release(s.main, "", true); err != nil {
		t.Fatal(err)
	}
	if name := s.svc.Provider(s.acme); name != nil {
		t.Errorf("provided by %q without a licence", *name)
	}
}

func (s *shared) enrol(ctx context.Context, platform string) error {
	mid := "pending-" + uuid.NewString()
	h := &models.Host{MachineID: &mid, FriendlyName: mid, OSType: "unknown", OSVersion: "unknown", Status: "pending", ApiID: uuid.NewString(), ApiKey: uuid.NewString()}
	if platform != "" {
		h.ExpectedPlatform = &platform
	}
	return store.NewHostsStore(&hostctx.DBResolver{}).WithSeatPolicy(s.svc).Create(ctx, h)
}

func TestALimitCountsTheHostsOfAllContexts(t *testing.T) {
	s := newShared(t)
	asked := []string{}
	s.elsewhere = func(own string) (Usage, error) {
		asked = append(asked, own)
		return Usage{Limits: map[string]int{"macos": 2}}, nil
	}
	for name, tc := range map[string]struct {
		ctx     context.Context
		own     string
		numbers bool
	}{"main": {s.main, "", true}, "workspace": {s.acme, acmeID, false}} {
		asked = asked[:0]
		if err := s.enrol(tc.ctx, ""); err != nil || len(asked) != 0 {
			t.Errorf("%s: a host without a limit: %v, asked %v", name, err, asked)
		}
		if err := s.enrol(tc.ctx, "darwin"); err != nil || !slices.Equal(asked, []string{tc.own}) {
			t.Errorf("%s: the third Mac: %v, asked %v", name, err, asked)
		}
		refused, ok := AsRefusal(s.enrol(tc.ctx, "darwin"))
		if !ok || refused.Body["code"] != "module_limit_reached" {
			t.Fatalf("%s: a fourth Mac: %v", name, refused)
		}
		if _, limit := refused.Body["limit"]; limit != tc.numbers || (refused.Body["used"] == 3) != tc.numbers {
			t.Errorf("%s: %v", name, refused.Body)
		}
		id := insertHost(t, hostctx.DBFromContext(tc.ctx), "active", uuid.NewString(), time.Now().UTC())
		mac := "darwin"
		err := s.svc.AdmitHostChange(tc.ctx, &models.Host{ID: id, OSType: "linux", LastUpdate: time.Now().UTC()}, &models.Host{ID: id, ExpectedPlatform: &mac})
		if _, ok := AsRefusal(err); !ok {
			t.Errorf("%s: a host that turns into a fourth Mac: %v", name, err)
		}
	}
	s.elsewhere = func(string) (Usage, error) { return Usage{}, errors.New("no list") }
	exec(t, s.dbs[acmeAddress], `DELETE FROM hosts`)
	if err := s.enrol(s.acme, "darwin"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a Mac while the others cannot be counted: %v", err)
	}
	if err := s.enrol(s.acme, ""); err != nil {
		t.Errorf("a host without a limit: %v", err)
	}
}

func TestTheReportCountsAllContexts(t *testing.T) {
	s := newShared(t)
	insertHost(t, s.dbs[""], "active", uuid.NewString(), time.Now().UTC())
	if err := s.enrol(s.main, "darwin"); err != nil {
		t.Fatal(err)
	}
	own, err := s.svc.usage(s.main)
	if err != nil {
		t.Fatal(err)
	}
	s.elsewhere = func(string) (Usage, error) {
		return Usage{ActiveHosts30d: 10, TotalHosts: 20, ActiveUsers: 30, ByPlatform: map[string]int{"linux": 7, "darwin": 2}, Limits: map[string]int{"macos": 5, "unknown": 9}}, nil
	}
	all, err := s.svc.usage(s.main)
	if err != nil {
		t.Fatal(err)
	}
	if all.ActiveHosts30d != own.ActiveHosts30d+10 || all.TotalHosts != own.TotalHosts+20 || all.ActiveUsers != own.ActiveUsers+30 ||
		all.ByPlatform["linux"] != own.ByPlatform["linux"]+7 || all.ByModule["macos"] != 6 || len(all.ByModule) != 1 {
		t.Errorf("own %+v, all %+v", own, all)
	}
	st, err := s.svc.Status(s.main)
	if err != nil {
		t.Fatal(err)
	}
	if st.Seats["active_hosts_30d"] != own.ActiveHosts30d+10 || st.Seats["macos_agents"] != 6 || len(st.Limits) != 1 || *st.Limits[0].Used != 6 || !st.Limits[0].Over {
		t.Errorf("licence page: %+v %+v", st.Seats, st.Limits)
	}
	if banner := s.svc.View(s.main, true).Banner["message"]; !strings.Contains(banner, "6 in use") {
		t.Errorf("banner: %q", banner)
	}
	s.elsewhere = func(string) (Usage, error) { return Usage{}, errors.New("no list") }
	if _, err := s.svc.usage(s.main); err == nil {
		t.Error("a report without the workspaces")
	}
}

func TestCountUsage(t *testing.T) {
	registerMacs(t)
	d := pgtest.OpenEmpty(t)
	id := insertHost(t, d, "active", uuid.NewString(), time.Now().UTC())
	old := insertHost(t, d, "active", uuid.NewString(), time.Now().UTC().Add(-40*24*time.Hour))
	exec(t, d, `UPDATE hosts SET expected_platform = 'darwin' WHERE id = $1`, id)
	exec(t, d, `INSERT INTO packages (id, name, updated_at) VALUES ('p', 'openssl', NOW()), ('q', 'curl', NOW())`)
	exec(t, d, `INSERT INTO host_packages (id, host_id, package_id, current_version, needs_update, is_security_update) VALUES ('1', $1, 'p', '1', true, true), ('2', $2, 'q', '1', true, false)`, id, old)
	u, err := CountUsage(t.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	if u.ActiveHosts30d != 1 || u.TotalHosts != 2 || u.Outdated != 2 || u.Security != 1 || u.SecurityUpdates != 1 || u.Limits["macos"] != 1 || len(u.Limits) != 1 {
		t.Errorf("%+v", u)
	}
	var sum Usage
	sum.Add(u)
	sum.Add(u)
	if sum.TotalHosts != 4 || sum.Outdated != 4 || sum.Security != 2 || sum.SecurityUpdates != 2 || sum.Limits["macos"] != 2 || u.Limits["macos"] != 1 {
		t.Errorf("twice: %+v, once %+v", sum, u)
	}
}

func TestWithoutWorkspacesNothingElseIsCounted(t *testing.T) {
	u, err := (*Service)(nil).Elsewhere(t.Context())
	if err != nil || u.TotalHosts != 0 {
		t.Error(u, err)
	}
	s := NewService(nil, nil, nil, Config{}, nil)
	s.ServeWorkspaces(nil)
	if _, err := s.Elsewhere(t.Context()); err != nil {
		t.Error(err)
	}
}

type noSharing struct{ hostctx.Workspaces }

func TestAnEngineThatDoesNotShareTheLicenceStopsTheStart(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("each workspace would use a licence of its own")
		}
	}()
	NewService(nil, nil, nil, Config{}, nil).ServeWorkspaces(noSharing{})
}
