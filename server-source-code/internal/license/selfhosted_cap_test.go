package license

import (
	"context"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestSelfHostedLapsedLicenceNeverCapsHosts(t *testing.T) {
	capped := payload([]string{"core", "macos"}, 30)
	fifty := 50
	capped.MaxHosts = &fifty
	for _, st := range []State{StateUnlicensed, StateReadOnly, StateInvalid} {
		e := merge(nil, Verified{State: st, Modules: capped.Modules, Payload: capped})
		if e.MaxHosts != nil || e.BlockingMaxHosts() != nil || e.LicenceMaxHosts != nil {
			t.Fatalf("%s: self-hosted must have no host cap, got max %v blocking %v licence %v", st, e.MaxHosts, e.BlockingMaxHosts(), e.LicenceMaxHosts)
		}
		if err := (&Service{}).admitSeat(context.Background(), store.SeatTx{}, e, &models.Host{}, true); err != nil {
			t.Fatalf("%s: an 11th host must be admitted on a self-hosted install: %v", st, err)
		}
	}
}

func TestCloudLapsedLicenceFallsBackToTheRegistryCap(t *testing.T) {
	ten, five := 10, 5
	capped := payload([]string{"core", "macos"}, 30)
	capped.MaxHosts = &five
	for _, st := range []State{StateUnlicensed, StateReadOnly, StateInvalid} {
		e := merge(&hostctx.Entry{MaxHosts: &ten}, Verified{State: st, Modules: capped.Modules, Payload: capped})
		if got := e.BlockingMaxHosts(); got == nil || *got != 10 || e.LicenceMaxHosts != nil || e.MaxHosts == nil || *e.MaxHosts != 10 {
			t.Fatalf("%s: a Cloud context must fall back to the registry cap of 10, got blocking %v max %v licence %v", st, got, e.MaxHosts, e.LicenceMaxHosts)
		}
	}
}
