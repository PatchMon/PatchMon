package handler

import (
	"encoding/json"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

type macOSScope struct {
	Formulae      *bool `json:"formulae"`
	Casks         *bool `json:"casks"`
	AppStore      *bool `json:"app_store"`
	SystemUpdates *bool `json:"system_updates"`
}

type resolvedMacOSScope struct {
	Formulae      bool `json:"formulae"`
	Casks         bool `json:"casks"`
	AppStore      bool `json:"app_store"`
	SystemUpdates bool `json:"system_updates"`
}

// resolveMacOSScope returns the scope to persist for a run, or nil when the run takes none.
func resolveMacOSScope(host *models.Host, patchType string, scope *macOSScope) ([]byte, *runRequestError) {
	if !isMacOSHost(host) || patchType != "patch_all" {
		if scope != nil {
			return nil, badRunRequest("macos_scope is only accepted for patch_all runs on macOS hosts")
		}
		return nil, nil
	}
	r := resolvedMacOSScope{Formulae: true, Casks: true, AppStore: true, SystemUpdates: true}
	if scope != nil {
		pick := func(v *bool, dst *bool) {
			if v != nil {
				*dst = *v
			}
		}
		pick(scope.Formulae, &r.Formulae)
		pick(scope.Casks, &r.Casks)
		pick(scope.AppStore, &r.AppStore)
		pick(scope.SystemUpdates, &r.SystemUpdates)
	}
	if !r.Formulae && !r.Casks && !r.AppStore && !r.SystemUpdates {
		return nil, badRunRequest("select at least one category")
	}
	b, err := json.Marshal(r)
	if err != nil {
		return nil, badRunRequest("invalid macos_scope")
	}
	return b, nil
}

func macOSScopeResponse(raw []byte) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	return json.RawMessage(raw)
}
