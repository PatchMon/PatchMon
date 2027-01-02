package license

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const testInstall = "6b1d2f0e-8c4a-4e57-9a1b-3c2d4e5f6a7b"

var base = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

func registerEE(t *testing.T) {
	t.Helper()
	resetRegistryForTest()
	t.Cleanup(resetRegistryForTest)
	RegisterModule("macos", "macOS agent", "")
	RegisterModule("pmvas", "CVE scanning", "")
	RegisterLimit(LimitInfo{Key: "macos", Label: "macOS agents", Module: "macos"})
}

func testKey(t *testing.T) (licfmt.Keyring, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kr, err := licfmt.NewKeyring(
		licfmt.Key{Kid: "off-unit", Class: licfmt.ClassOffline, PublicKey: pub},
		licfmt.Key{Kid: "on-unit", Class: licfmt.ClassOnline, PublicKey: pub},
	)
	if err != nil {
		t.Fatal(err)
	}
	return kr, priv
}

func payload(mods []string, days int) *licfmt.Payload {
	hosts := 10
	return &licfmt.Payload{
		Customer: "Example Ltd", CustomerID: "cus_00000000000000000000000001", DocID: "ldoc_00000000000000000000000001",
		LicenceID: "lic_00000000000000000000000001", InstallID: testInstall,
		Issued: base, NotBefore: base, Expires: base.Add(time.Duration(days) * 24 * time.Hour), TermEnd: base.Add(time.Duration(days) * 24 * time.Hour),
		GraceDays: 14, MaxHosts: &hosts, Mode: licfmt.ModeOffline, Modules: mods, Plan: "pro", V: licfmt.Version,
		Limits: map[string]int{"macos": 3}, OverLimit: licfmt.OverLimitBlock,
	}
}

func sign(t *testing.T, priv ed25519.PrivateKey, p *licfmt.Payload) string {
	t.Helper()
	tok, err := licfmt.Sign("off-unit", p, priv)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func signOnline(t *testing.T, priv ed25519.PrivateKey, p *licfmt.Payload) string {
	t.Helper()
	p.Mode = licfmt.ModeOnline
	tok, err := licfmt.Sign("on-unit", p, priv)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestEvaluateStates(t *testing.T) {
	registerEE(t)
	kr, priv := testKey(t)
	tok := sign(t, priv, payload([]string{"core", "macos"}, 30))
	in := verifyInput{token: tok, keyring: kr, installID: testInstall}

	cases := []struct {
		name    string
		now     time.Time
		install string
		clockHW time.Time
		state   State
		reason  string
		mods    []string
	}{
		{"active", base.Add(24 * time.Hour), testInstall, time.Time{}, StateActive, "", []string{"core", "macos"}},
		{"grace", base.Add(35 * 24 * time.Hour), testInstall, time.Time{}, StateGrace, "", []string{"core", "macos"}},
		{"read only past grace keeps only EE keys", base.Add(60 * 24 * time.Hour), testInstall, time.Time{}, StateReadOnly, "", []string{"macos"}},
		{"wrong install", base.Add(24 * time.Hour), "00000000-0000-4000-8000-000000000000", time.Time{}, StateInvalid, "wrong_install", nil},
		{"clock rolled back 49h", base.Add(24 * time.Hour), testInstall, base.Add(73 * time.Hour), StateReadOnly, ReasonClockRollback, []string{"macos"}},
		{"clock behind 47h is fine", base.Add(24 * time.Hour), testInstall, base.Add(71 * time.Hour), StateActive, "", []string{"core", "macos"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := in
			in.now, in.installID, in.clockHighWater = c.now, c.install, c.clockHW
			v := evaluate(in)
			if v.State != c.state || v.Reason != c.reason {
				t.Fatalf("state %s reason %q, want %s %q", v.State, v.Reason, c.state, c.reason)
			}
			if c.mods != nil && !slices.Equal(v.Modules, c.mods) {
				t.Fatalf("modules %v, want %v", v.Modules, c.mods)
			}
		})
	}
}

func TestEvaluateTamperedAndUnknownModules(t *testing.T) {
	registerEE(t)
	kr, priv := testKey(t)
	tok := sign(t, priv, payload([]string{"core", "macos", "future"}, 30))
	v := evaluate(verifyInput{token: tok, keyring: kr, installID: testInstall, now: base.Add(time.Hour)})
	if slices.Contains(v.Modules, "future") {
		t.Fatalf("unknown module granted: %v", v.Modules)
	}
	i := len(tok) - 20
	c := byte('A')
	if tok[i] == 'A' {
		c = 'B'
	}
	bad := tok[:i] + string(c) + tok[i+1:]
	if v := evaluate(verifyInput{token: bad, keyring: kr, installID: testInstall, now: base.Add(time.Hour)}); v.State != StateInvalid {
		t.Fatalf("tampered token state %s", v.State)
	}
	resetRegistryForTest()
	v = evaluate(verifyInput{token: tok, keyring: kr, installID: testInstall, now: base.Add(time.Hour)})
	if slices.Contains(v.Modules, "macos") || v.Limits["macos"] != 0 {
		t.Fatalf("a build without EE registered granted %v %v", v.Modules, v.Limits)
	}
}

func ptr(s string) *string { return &s }

func TestMergeRules(t *testing.T) {
	registerEE(t)
	n5, n50 := 5, 50
	active := Verified{State: StateActive, Modules: []string{"core", "macos"}, Payload: payload(nil, 30), Limits: map[string]int{"macos": 3}}
	active.Payload.MaxHosts = &n50

	e := merge(&hostctx.Entry{Modules: ptr("*"), MaxHosts: &n5}, Verified{State: StateUnlicensed})
	if e.Module("macos") != ModuleAbsent || e.Module("core") != ModuleActive || e.Module("rdp") != ModuleAbsent {
		t.Fatalf("registry * modules: %v", e.Modules)
	}
	e = merge(&hostctx.Entry{Modules: ptr("patching,macos,compliance")}, Verified{State: StateUnlicensed})
	if e.Module("macos") != ModuleAbsent || e.Module("core") != ModuleActive || e.Module("rdp") != ModuleAbsent {
		t.Fatalf("registry may only grant core keys: %v", e.Modules)
	}
	e = merge(&hostctx.Entry{MaxHosts: &n5}, active)
	if e.MaxHosts == nil || *e.MaxHosts != 5 || e.Module("macos") != ModuleActive || e.Limits["macos"] != 3 {
		t.Fatalf("active merge: max %v modules %v limits %v", e.MaxHosts, e.Modules, e.Limits)
	}
	ro := Verified{State: StateReadOnly, Modules: []string{"macos"}, Payload: active.Payload}
	e = merge(nil, ro)
	if e.Module("macos") != ModuleReadOnly || e.MaxHosts != nil || e.Limits != nil {
		t.Fatalf("read-only must drop caps and keep EE read-only: %v %v %v", e.Modules, e.MaxHosts, e.Limits)
	}
	if merge(nil, active).OverLimit != licfmt.OverLimitBlock {
		t.Fatal("over_limit not carried")
	}
	if sh := merge(nil, active); sh.Cloud || sh.MaxHosts != nil || sh.LicenceMaxHosts == nil || *sh.LicenceMaxHosts != 50 {
		t.Fatalf("self-hosted merge: cloud %v max %v licence %v", sh.Cloud, sh.MaxHosts, sh.LicenceMaxHosts)
	}
	if c := merge(&hostctx.Entry{}, active); !c.Cloud || c.MaxHosts == nil || *c.MaxHosts != 50 {
		t.Fatalf("Cloud merge: cloud %v max %v", c.Cloud, c.MaxHosts)
	}
}

func TestRequireModuleMethods(t *testing.T) {
	registerEE(t)
	s := &Service{cfg: Config{UpgradeURL: "https://example.invalid/upgrade"}, cache: map[string]*cacheEntry{}, now: time.Now}
	s.cache[""] = &cacheEntry{v: Verified{State: StateReadOnly, Modules: []string{"macos"}, Recompute: time.Now().Add(time.Hour)}, checkedAt: time.Now()}
	h := s.RequireModule("macos")(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for method, want := range map[string]int{http.MethodGet: http.StatusNoContent, http.MethodPost: http.StatusPaymentRequired} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, "/", nil).WithContext(context.Background()))
		if rec.Code != want {
			t.Fatalf("%s: %d, want %d", method, rec.Code, want)
		}
		if want == http.StatusPaymentRequired {
			var body map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body["code"] != "module_not_available" || body["module"] != "macos" || body["state"] != "read_only" || body["upgrade_url"] == nil {
				t.Fatalf("402 body %v", body)
			}
		}
	}
	rec := httptest.NewRecorder()
	s.RequireModule("pmvas")(h).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("absent module GET: %d", rec.Code)
	}
}

func TestCacheIsPerContext(t *testing.T) {
	registerEE(t)
	s := &Service{cache: map[string]*cacheEntry{}, now: time.Now}
	s.cache["a.example"] = &cacheEntry{v: Verified{State: StateActive, Modules: []string{"macos"}, Recompute: time.Now().Add(time.Hour)}, checkedAt: time.Now()}
	s.cache["b.example"] = &cacheEntry{v: Verified{State: StateUnlicensed, Recompute: time.Now().Add(time.Hour)}, checkedAt: time.Now()}
	a := hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: "a.example"})
	b := hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: "b.example", Modules: ptr("*")})
	if s.Has(a, "macos") != ModuleActive || s.Has(b, "macos") != ModuleAbsent {
		t.Fatalf("a=%s b=%s", s.Has(a, "macos"), s.Has(b, "macos"))
	}
	s.EvictHost("a.example")
	if _, ok := s.cache["b.example"]; !ok {
		t.Fatal("evicting a dropped b")
	}
}

func TestRefuseCarriesStateAndUpgradeURL(t *testing.T) {
	registerEE(t)
	s := &Service{cfg: Config{UpgradeURL: "https://example.invalid/upgrade"}, cache: map[string]*cacheEntry{}, now: time.Now}
	s.cache[""] = &cacheEntry{v: Verified{State: StateReadOnly, Modules: []string{"macos"}, Recompute: time.Now().Add(time.Hour)}, checkedAt: time.Now()}
	ref := s.Refuse(context.Background(), "macos")
	if ref == nil || ref.Body["state"] != "read_only" || ref.Body["upgrade_url"] != "https://example.invalid/upgrade" {
		t.Fatalf("refusal %+v", ref)
	}
	s.cache[""] = &cacheEntry{v: Verified{State: StateActive, Modules: []string{"macos"}, Recompute: time.Now().Add(time.Hour)}, checkedAt: time.Now()}
	if ref := s.Refuse(context.Background(), "macos"); ref != nil {
		t.Fatalf("active module refused: %+v", ref)
	}
}

func TestLimitRowsNeedTheirModule(t *testing.T) {
	registerEE(t)
	RegisterLimit(LimitInfo{Key: "pmvas", Label: CombinedHostsLabel, Module: "pmvas"})
	e := merge(nil, Verified{State: StateActive, Modules: []string{"core", "macos"}, Payload: payload(nil, 30), Limits: map[string]int{"macos": 0, "pmvas": 5}})
	rows, over := limitRows(e, usageView{limits: map[string]int{"macos": 1, "pmvas": 9}})
	if len(rows) != 1 || rows[0].Key != "macos" {
		t.Fatalf("rows %+v, want only the macos row because pmvas is not licensed", rows)
	}
	if rows[0].Limit == nil || *rows[0].Limit != 0 || !over {
		t.Fatalf("a present 0 limit must show and count as over: %+v over=%v", rows[0], over)
	}
}

func TestFlagLimitRowsCarryNoUsage(t *testing.T) {
	registerEE(t)
	RegisterLimit(LimitInfo{Key: "eeflag", Label: "Live updates", Module: "macos", Flag: true})
	e := merge(nil, Verified{State: StateActive, Modules: []string{"core", "macos"}, Payload: payload(nil, 30), Limits: map[string]int{"eeflag": 1}})
	rows, over := limitRows(e, usageView{limits: map[string]int{"eeflag": 5}})
	var flag *StatusLimit
	for i := range rows {
		if rows[i].Key == "eeflag" {
			flag = &rows[i]
		}
	}
	if flag == nil || !flag.Flag || flag.Limit == nil || *flag.Limit != 1 || flag.Used != nil || flag.Over || over {
		t.Fatalf("flag row %+v over=%v", flag, over)
	}
}

func TestFlagIsComingSoonUnlessAnOnlineLicenceHasARunningService(t *testing.T) {
	registerEE(t)
	RegisterLimit(LimitInfo{Key: "eeflag", Label: "Live updates", Module: "macos", Flag: true,
		Running: func(context.Context, store.SeatTx) (bool, error) { return true, nil }})
	for _, tc := range []struct {
		mode      string
		limit     int
		soon, out bool
	}{
		{licfmt.ModeOnline, 1, false, false}, {licfmt.ModeOnline, 1, true, true}, {licfmt.ModeOffline, 1, false, true}, {licfmt.ModeOffline, 0, false, false}, {licfmt.ModeOnline, 0, true, false},
	} {
		p := payload(nil, 30)
		p.Mode = tc.mode
		e := merge(nil, Verified{State: StateActive, Modules: []string{"core", "macos"}, Payload: p, Limits: map[string]int{"eeflag": tc.limit}})
		rows, _ := limitRows(e, usageView{soon: map[string]bool{"eeflag": tc.soon}})
		if got := rows[len(rows)-1]; got.Key != "eeflag" || got.ComingSoon != tc.out {
			t.Errorf("%+v: %+v", tc, got)
		}
	}
}

func TestPoolRowsShowIncludedUsedAndOverage(t *testing.T) {
	registerEE(t)
	RegisterLimit(LimitInfo{Key: "eepool", Label: "Pooled lookups", Module: "macos", Pooled: true})
	e := merge(nil, Verified{State: StateActive, Modules: []string{"core", "macos"}, Payload: payload(nil, 30), Limits: map[string]int{"eepool": 30}})
	rows := poolRows(e, nil)
	if len(rows) != 1 || rows[0].Included == nil || *rows[0].Included != 30 || rows[0].Used != nil {
		t.Fatalf("no usage reported: %+v", rows)
	}
	reset := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	rows = poolRows(e, map[string]store.PoolUsage{"eepool": {Key: "eepool", Used: 42, ResetAt: &reset, ReportedAt: reset}})
	if rows[0].Used == nil || *rows[0].Used != 42 || rows[0].OverBy != 12 || rows[0].ResetAt == nil {
		t.Fatalf("reported usage: %+v", rows[0])
	}
	if limits, _ := limitRows(e, usageView{}); len(limits) != 1 || limits[0].Key != "macos" {
		t.Fatalf("a pooled limit must not show as an enforced limit row: %+v", limits)
	}
	if rows[0].Unlimited {
		t.Fatalf("a pool with an included number shows as unlimited: %+v", rows[0])
	}
	uncapped := merge(nil, Verified{State: StateActive, Modules: []string{"core", "macos"}, Payload: payload(nil, 30)})
	if rows := poolRows(uncapped, nil); rows[0].Unlimited || rows[0].Included != nil {
		t.Fatalf("unreported pool without a limit key: %+v", rows[0])
	}
	rows = poolRows(uncapped, map[string]store.PoolUsage{"eepool": {Key: "eepool", Used: 7, ReportedAt: reset}})
	if !rows[0].Unlimited || rows[0].Included != nil || rows[0].OverBy != 0 {
		t.Fatalf("cveapi reported no number for a licence without the key: %+v", rows[0])
	}
	none := merge(nil, Verified{State: StateActive, Modules: []string{"core"}, Payload: payload(nil, 30), Limits: map[string]int{"eepool": 30}})
	if rows := poolRows(none, nil); len(rows) != 0 {
		t.Fatalf("pool shown without its module: %+v", rows)
	}
}

func TestProductionKeyringParsesAndTrustsTheOnlineKey(t *testing.T) {
	kr, err := CompiledKeyring()
	if err != nil {
		t.Fatal(err)
	}
	k, ok := kr["on-2026a"]
	if !ok || k.Class != licfmt.ClassOnline || len(k.PublicKey) != ed25519.PublicKeySize {
		t.Fatalf("on-2026a not compiled as an online key: %+v", k)
	}
}

func TestDocumentSignedByAnotherKeyUnderTheProductionKidIsRefused(t *testing.T) {
	registerEE(t)
	kr, err := CompiledKeyring()
	if err != nil {
		t.Fatal(err)
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p := payload([]string{"core", "macos"}, 30)
	p.Mode = licfmt.ModeOnline
	tok, err := licfmt.Sign("on-2026a", p, priv)
	if err != nil {
		t.Fatal(err)
	}
	v := evaluate(verifyInput{token: tok, keyring: kr, installID: testInstall, now: base.Add(time.Hour)})
	if v.State != StateInvalid || v.Reason != string(licfmt.CodeBadSignature) {
		t.Fatalf("state %s reason %q, want invalid bad_signature", v.State, v.Reason)
	}
}

func TestLicenceServerURLDefaultsToTheProductionService(t *testing.T) {
	t.Setenv("PATCHMON_LICENSE_SERVER_URL", "")
	if c := ConfigFromEnv(false, false, "2.2.0"); c.ServerURL != "https://license.verify.patchmon.cloud" || !c.OnlineAvailable() {
		t.Fatalf("default config %+v", c)
	}
	t.Setenv("PATCHMON_LICENSE_SERVER_URL", "https://licence.example.invalid/")
	if c := ConfigFromEnv(false, false, "2.2.0"); c.ServerURL != "https://licence.example.invalid" {
		t.Fatalf("override %q", c.ServerURL)
	}
}

func TestEditionAndUIFlags(t *testing.T) {
	registerEE(t)
	RegisterUIFlag("probe", func(e Entitlements) string {
		if e.Module("macos") == ModuleActive {
			return "on"
		}
		return "off"
	})
	cases := []struct {
		name    string
		v       Verified
		edition string
		probe   string
	}{
		{"unlicensed", Verified{State: StateUnlicensed}, "ce", "off"},
		{"core-only licence", Verified{State: StateActive, Modules: []string{"core"}, Payload: payload(nil, 30)}, "ce", "off"},
		{"active PRO module", Verified{State: StateActive, Modules: []string{"core", "macos"}, Payload: payload(nil, 30)}, "pro", "on"},
		{"grace", Verified{State: StateGrace, Modules: []string{"core", "macos"}, Payload: payload(nil, 30)}, "pro", "on"},
		{"read-only PRO module", Verified{State: StateReadOnly, Modules: []string{"macos"}, Payload: payload(nil, 30)}, "pro", "off"},
		{"invalid", Verified{State: StateInvalid}, "ce", "off"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := merge(nil, c.v)
			if got := edition(e); got != c.edition {
				t.Fatalf("edition %s, want %s", got, c.edition)
			}
			if got := uiFlags(e)["probe"]; got != c.probe {
				t.Fatalf("ui flag %s, want %s", got, c.probe)
			}
		})
	}
}

func TestStatusLicenceCarriesTheLabel(t *testing.T) {
	registerEE(t)
	kr, priv := testKey(t)
	status := func(mut func(*licfmt.Payload)) *StatusLicence {
		t.Helper()
		p := payload([]string{"core", "macos"}, 30)
		mut(p)
		v := evaluate(verifyInput{token: sign(t, priv, p), keyring: kr, installID: testInstall, now: base.Add(time.Hour)})
		if v.State != StateActive {
			t.Fatalf("state %s reason %q", v.State, v.Reason)
		}
		return statusLicence(v, "")
	}
	if got := status(func(*licfmt.Payload) {}); got.Label != "" || got.LabelColour != "" || got.Plan != "pro" {
		t.Fatalf("unlabelled licence: %+v", got)
	}
	got := status(func(p *licfmt.Payload) { p.V, p.Label, p.LabelColour = licfmt.VersionLabelled, "Cloud Pro", "teal" })
	if got.Label != "Cloud Pro" || got.LabelColour != "teal" || got.Plan != "pro" {
		t.Fatalf("labelled licence: %+v", got)
	}
	got = status(func(p *licfmt.Payload) { p.V, p.Label, p.LabelColour = licfmt.VersionLabelled, "Pro", "zz_future" })
	if got.Label != "Pro" || got.LabelColour != "" {
		t.Fatalf("a colour this build does not know is dropped: %+v", got)
	}

	p := payload([]string{"core"}, 30)
	p.Label = "Pro"
	if v := evaluate(verifyInput{token: sign(t, priv, p), keyring: kr, installID: testInstall, now: base.Add(time.Hour)}); v.State != StateInvalid || v.Reason != "unknown_field" {
		t.Fatalf("label in a version 1 document: %s %q", v.State, v.Reason)
	}
	body, err := json.Marshal(status(func(*licfmt.Payload) {}))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["label"]; ok {
		t.Fatalf("label must be absent when the licence has none: %s", body)
	}
}

func TestConfigReadsWhichCVEServiceSettingsAreSet(t *testing.T) {
	for _, c := range []struct {
		url, key       string
		urlSet, keySet bool
	}{{"", "", false, false}, {"https://cve.example.test", " ", true, false}, {" ", "k", false, true}, {"https://cve.example.test", "k", true, true}} {
		t.Setenv("CVEAPI_URL", c.url)
		t.Setenv("CVEAPI_API_KEY", c.key)
		if got := ConfigFromEnv(false, false, "2.2.0"); got.CVEAPIURLSet != c.urlSet || got.CVEAPIKeySet != c.keySet {
			t.Errorf("url %q key %q: url set %v, key set %v", c.url, c.key, got.CVEAPIURLSet, got.CVEAPIKeySet)
		}
	}
}

func TestStatusKeepsTheCVEServiceSettingsFromNamedContexts(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	svc := NewService(store.NewLicenseStore(d), licfmt.Keyring{}, nil, Config{CVEAPIKeySet: true, CVEAPIURLSet: true}, nil)
	for _, named := range []bool{false, true} {
		ctx := hostctx.WithDB(t.Context(), d)
		if named {
			ctx = hostctx.WithEntry(ctx, &hostctx.Entry{ID: "a", Host: "a.example"})
		}
		st, err := svc.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.CVEAPIKeySet == named || st.CVEAPIURLSet == named {
			t.Errorf("named context %v: key set %v, url set %v", named, st.CVEAPIKeySet, st.CVEAPIURLSet)
		}
	}
}
