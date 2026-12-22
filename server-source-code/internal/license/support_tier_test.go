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
	check := func(name, want string) {
		t.Helper()
		tier, err := svc.SupportTier(ctx)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		status, err := svc.Status(ctx)
		if err != nil {
			t.Fatalf("%s: status: %v", name, err)
		}
		if got, shown := strOrNone(tier), strOrNone(status.SupportTier); got != want || shown != want {
			t.Fatalf("%s: SupportTier %q, Status %q, want %q", name, got, shown, want)
		}
	}
	check("no licence", "none")
	f.tier.Store("priority")
	if err := svc.RedeemClaim(ctx, "", testClaimCode, false); err != nil {
		t.Fatal(err)
	}
	check("usable licence", "priority")
	if err := st.Clear(ctx, ""); err != nil {
		t.Fatal(err)
	}
	svc.EvictHost("")
	check("licence removed", "none")
}

func strOrNone(p *string) string {
	if p == nil {
		return "none"
	}
	return *p
}
