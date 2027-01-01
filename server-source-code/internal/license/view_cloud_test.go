package license

import (
	"context"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
)

func TestViewCarriesTheCloudFlagAndTheLicenceLabel(t *testing.T) {
	registerEE(t)
	const host = "a.example"
	labelled := payload([]string{"core", "pmvas"}, 30)
	labelled.Label = "Cloud Pro"

	v := ssoService(host, Verified{State: StateActive, Payload: labelled}).View(entryCtx(host, nil), false)
	if !v.Cloud || v.Label != "Cloud Pro" {
		t.Fatalf("cloud context with a labelled licence: cloud %v label %q", v.Cloud, v.Label)
	}

	v = ssoService(host, Verified{State: StateUnlicensed}).View(entryCtx(host, nil), false)
	if !v.Cloud || v.Label != "" {
		t.Fatalf("cloud context without a licence: cloud %v label %q", v.Cloud, v.Label)
	}

	v = ssoService("", Verified{State: StateActive, Payload: labelled}).View(context.Background(), false)
	if v.Cloud || v.Label != "Cloud Pro" {
		t.Fatalf("self-hosted with a labelled licence: cloud %v label %q", v.Cloud, v.Label)
	}

	v = ssoService(host, Verified{State: StateInvalid, Payload: labelled}).View(entryCtx(host, nil), false)
	if v.Label != "" {
		t.Fatalf("an unusable licence must not lend its label: %q", v.Label)
	}

	if v.LicenceID != "" {
		t.Fatalf("the licence id is only for licence managers: %q", v.LicenceID)
	}
	v = ssoService(host, Verified{State: StateInvalid, Payload: labelled}).View(entryCtx(host, nil), true)
	if v.LicenceID != labelled.LicenceID {
		t.Fatalf("licence managers get the stored licence id: %q", v.LicenceID)
	}
}

func TestViewCarriesThePlanOfAUsableLicence(t *testing.T) {
	registerEE(t)
	community := payload([]string{"core", "pmvas"}, 30)
	community.Plan = "community"
	v := ssoService("", Verified{State: StateActive, Payload: community}).View(context.Background(), false)
	if v.Plan != "community" || v.Label != "" {
		t.Fatalf("plan %q label %q", v.Plan, v.Label)
	}
	v = ssoService("", Verified{State: StateInvalid, Payload: community}).View(context.Background(), false)
	if v.Plan != "" {
		t.Fatalf("an unusable licence must not lend its plan: %q", v.Plan)
	}
	if v = ssoService("", Verified{State: StateUnlicensed}).View(context.Background(), false); v.Plan != "" {
		t.Fatalf("unlicensed plan %q", v.Plan)
	}
}

func TestViewCarriesTheModeOfAUsableLicence(t *testing.T) {
	registerEE(t)
	for _, mode := range []string{licfmt.ModeOnline, licfmt.ModeOffline} {
		p := payload([]string{"core"}, 30)
		p.Mode = mode
		if v := ssoService("", Verified{State: StateActive, Payload: p}).View(context.Background(), false); v.Mode != mode {
			t.Errorf("mode %q, want %q", v.Mode, mode)
		}
		if v := ssoService("", Verified{State: StateInvalid, Payload: p}).View(context.Background(), false); v.Mode != "" {
			t.Errorf("an unusable licence must not lend its mode: %q", v.Mode)
		}
	}
}
