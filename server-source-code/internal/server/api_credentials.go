package server

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
)

// apiModuleReason says why a scope of a licence module cannot be given in the request's context.
func apiModuleReason(lic *license.Service) handler.ModuleReason {
	return func(ctx context.Context, module string, writes bool) string {
		mounted := false
		for _, m := range moduleRoutes {
			mounted = mounted || (m.API != nil && m.APIModule == module)
		}
		if !mounted {
			return "This server does not have this module"
		}
		if lic == nil {
			return ""
		}
		switch lic.Has(ctx, module) {
		case license.ModuleActive:
			return ""
		case license.ModuleReadOnly:
			if !writes {
				return ""
			}
			return "The licence for this module has run out, so it can only be read"
		}
		return "Your licence does not include this module"
	}
}
