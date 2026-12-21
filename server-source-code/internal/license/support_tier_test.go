package license

import (
	"errors"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestVisibleSupportTierNeedsAUsableLicence(t *testing.T) {
	for _, c := range []struct {
		tier  string
		state State
		want  string
	}{
		{"community", StateActive, "community"},
		{"standard", StateActive, "standard"},
		{"priority", StateGrace, "priority"},
		{"priority", StateReadOnly, ""},
		{"priority", StateInvalid, ""},
		{"priority", StateUnlicensed, ""},
		{"", StateActive, ""},
		{"gold", StateActive, ""},
	} {
		got := visibleSupportTier(&store.LicenseState{SupportTier: c.tier}, Verified{State: c.state})
		if (got == nil) != (c.want == "") || (got != nil && *got != c.want) {
			t.Errorf("tier %q, state %s: got %v, want %q", c.tier, c.state, got, c.want)
		}
	}
}

func TestSupportTierReturnsTheStoreError(t *testing.T) {
	down := errors.New("database down")
	svc := NewService(store.NewLicenseStore(pgtest.Failing(down)), licfmt.Keyring{}, nil, Config{}, nil)
	if tier, err := svc.SupportTier(t.Context()); !errors.Is(err, down) || tier != nil {
		t.Fatalf("got %v, %v", tier, err)
	}
}

func TestSupportTierReturnsAnErrorWhenTheLicenceCannotBeVerified(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	if _, err := store.NewLicenseStore(d).State(t.Context()); err != nil {
		t.Fatal(err)
	}
	down := errors.New("database down")
	svc := NewService(store.NewLicenseStore(pgtest.FailingAfter(d, 1, down)), licfmt.Keyring{}, nil, Config{}, nil)
	if tier, err := svc.SupportTier(t.Context()); !errors.Is(err, down) || tier != nil {
		t.Fatalf("got %v, %v", tier, err)
	}
}

func TestSupportTierMatchesTheStatus(t *testing.T) {
	svc, ctx, st, _, f := claimFixture(t)
	f.tier.Store("priority")
	if err := svc.RedeemClaim(ctx, "", testClaimCode, false); err != nil {
		t.Fatal(err)
	}
	tier, err := svc.SupportTier(ctx)
	if err != nil || tier == nil || *tier != "priority" {
		t.Fatalf("with a usable licence: %v, %v", tier, err)
	}
	if err := st.Clear(ctx, ""); err != nil {
		t.Fatal(err)
	}
	svc.EvictHost("")
	if tier, err := svc.SupportTier(ctx); err != nil || tier != nil {
		t.Fatalf("after the licence was removed: %v, %v", tier, err)
	}
}
