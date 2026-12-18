package license

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

func ssoService(host string, v Verified) *Service {
	s := &Service{cfg: Config{UpgradeURL: "https://example.invalid/upgrade"}, cache: map[string]*cacheEntry{}, now: time.Now}
	v.Recompute = time.Now().Add(time.Hour)
	s.cache[host] = &cacheEntry{v: v, checkedAt: time.Now()}
	return s
}

func entryCtx(host string, modules *string) context.Context {
	return hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: host, Modules: modules})
}

func TestCustomSSOAllowedByRegistryEntry(t *testing.T) {
	registerEE(t)
	const host = "a.example"
	unlicensed := ssoService(host, Verified{State: StateUnlicensed})
	cases := []struct {
		name string
		ctx  context.Context
		want bool
	}{
		{"no registry entry", context.Background(), true},
		{"entry without a module list", entryCtx(host, nil), true},
		{"empty list", entryCtx(host, ptr("")), true},
		{"blank list", entryCtx(host, ptr("  ")), true},
		{"separators only", entryCtx(host, ptr(" , ")), true},
		{"star", entryCtx(host, ptr("*")), true},
		{"list with the key", entryCtx(host, ptr("core,oidc_sso,patching")), true},
		{"list with the key and spaces", entryCtx(host, ptr(" core , oidc_sso ")), true},
		{"list without the key", entryCtx(host, ptr("core,patching")), false},
		{"core only", entryCtx(host, ptr("core")), false},
		{"a longer key is not the key", entryCtx(host, ptr("core,oidc_sso_extra")), false},
		{"key in another case", entryCtx(host, ptr("core,OIDC_SSO")), false},
	}
	for _, c := range cases {
		for name, svc := range map[string]*Service{"service": unlicensed, "nil service": nil} {
			if got := svc.CustomSSOAllowed(c.ctx); got != c.want {
				t.Errorf("%s (%s): allowed %v, want %v", c.name, name, got, c.want)
			}
			if refused := svc.RefuseCustomSSO(c.ctx) != nil; refused == c.want {
				t.Errorf("%s (%s): refused %v, want %v", c.name, name, refused, !c.want)
			}
		}
	}
}

func TestCustomSSOAllowedByLicence(t *testing.T) {
	registerEE(t)
	kr, priv := testKey(t)
	const host = "free.example"
	gated := entryCtx(host, ptr("core"))

	withKey := evaluate(verifyInput{token: sign(t, priv, payload([]string{"core", CustomSSOModule}, 30)), keyring: kr, installID: testInstall, now: base.Add(time.Hour)})
	if !withKey.Usable() {
		t.Fatalf("licence state %s %s", withKey.State, withKey.Reason)
	}
	if slices.Contains(withKey.Modules, CustomSSOModule) {
		t.Fatalf("%s must not become a known module: %v", CustomSSOModule, withKey.Modules)
	}
	s := ssoService(host, withKey)
	if !s.CustomSSOAllowed(gated) {
		t.Error("a usable licence carrying the key did not allow it")
	}
	if s.Has(gated, CustomSSOModule) != ModuleAbsent {
		t.Error("the key surfaced as a module")
	}
	s.cache["other.example"] = &cacheEntry{v: Verified{State: StateUnlicensed, Recompute: time.Now().Add(time.Hour)}, checkedAt: time.Now()}
	if s.CustomSSOAllowed(entryCtx("other.example", ptr("core"))) {
		t.Error("one context's licence allowed another context")
	}

	withoutKey := evaluate(verifyInput{token: sign(t, priv, payload([]string{"core", "macos"}, 30)), keyring: kr, installID: testInstall, now: base.Add(time.Hour)})
	if ssoService(host, withoutKey).CustomSSOAllowed(gated) {
		t.Error("a licence without the key allowed it")
	}
	readOnly := Verified{State: StateReadOnly, Payload: payload([]string{"core", CustomSSOModule}, 30)}
	if ssoService(host, readOnly).CustomSSOAllowed(gated) {
		t.Error("a read-only licence allowed it")
	}
	if ssoService(host, Verified{State: StateInvalid}).CustomSSOAllowed(gated) {
		t.Error("an invalid licence allowed it")
	}
}

func TestCustomSSOKeyIsNotALicensedModule(t *testing.T) {
	for _, m := range Catalogue() {
		if m.Key == CustomSSOModule {
			t.Fatalf("%s is in the module catalogue", CustomSSOModule)
		}
	}
}

func TestCustomSSORefusalBody(t *testing.T) {
	s := ssoService("a.example", Verified{State: StateUnlicensed})
	ref := s.RefuseCustomSSO(entryCtx("a.example", ptr("core")))
	if ref == nil {
		t.Fatal("not refused")
	}
	rec := httptest.NewRecorder()
	WriteRefusal(rec, ref)
	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("status %d", rec.Code)
	}
	b := ref.Body
	if b["code"] != "custom_sso_not_in_plan" || b["module"] != "oidc_sso" || b["state"] != "unlicensed" || b["upgrade_url"] != "https://example.invalid/upgrade" || b["error"] == "" {
		t.Fatalf("body %v", b)
	}
	if ref := (*Service)(nil).RefuseCustomSSO(entryCtx("a.example", ptr("core"))); ref == nil || ref.Body["upgrade_url"] != nil {
		t.Fatalf("nil service refusal %+v", ref)
	}
}

func TestCustomSSOWithoutForwardedHostIsNotGated(t *testing.T) {
	s := ssoService("", Verified{State: StateUnlicensed})
	var sawEntry, allowed bool
	h := hostctx.Middleware(&hostctx.Registry{}, &hostctx.PoolCache{}, nil, nil, nil, "")(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		sawEntry = hostctx.EntryFromContext(r.Context()) != nil
		allowed = s.CustomSSOAllowed(r.Context())
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPut, "/api/v1/auth/oidc/settings", nil))
	if sawEntry || !allowed {
		t.Fatalf("header-less request: entry %v, allowed %v", sawEntry, allowed)
	}
}
