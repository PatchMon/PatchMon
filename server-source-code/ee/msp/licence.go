package msp

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
)

// ClientLoginsLicensed reports whether clients may be managed and client users may sign in.
func ClientLoginsLicensed(ctx context.Context, lic *license.Service) bool {
	return lic != nil && (lic.Has(ctx, Module) == license.ModuleActive || lic.Has(ctx, "msp_clients") == license.ModuleActive)
}
