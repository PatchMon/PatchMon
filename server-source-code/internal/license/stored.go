package license

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const storedReadTimeout = 10 * time.Second

// StoredModule reports whether the stored licence is in force and includes module. It works before the Service and its modules exist.
// An error means that nobody can tell.
func StoredModule(ctx context.Context, st *store.LicenseStore, kr licfmt.Keyring, module string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, storedReadTimeout)
	defer cancel()
	e, err := (&Service{store: st, keyring: kr}).compute(ctx, time.Now().UTC())
	if err != nil {
		return false, err
	}
	v := e.v
	if v.State == StateInvalid {
		return false, fmt.Errorf("the licence is not valid here: %s", v.Reason)
	}
	// The payload and not v.Modules: that list leaves out every module that is not registered yet.
	if v.Payload == nil || !slices.Contains(v.Payload.Modules, module) {
		return false, nil
	}
	if v.Reason == ReasonClockRollback {
		return false, errors.New("the server clock is behind the last licence check")
	}
	return v.Usable(), nil
}
