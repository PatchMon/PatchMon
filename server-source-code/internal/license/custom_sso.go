package license

import (
	"context"
	"slices"
	"strings"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

const CustomSSOModule = "oidc_sso"

const customSSORefusedCode = "custom_sso_not_in_plan"

func customSSOInPlan(entry *hostctx.Entry) bool {
	if entry == nil || entry.Modules == nil {
		return true
	}
	mods := strings.TrimSpace(*entry.Modules)
	if mods == "" || mods == "*" {
		return true
	}
	listed := false
	for _, m := range strings.Split(mods, ",") {
		m = strings.TrimSpace(m)
		if m == CustomSSOModule {
			return true
		}
		listed = listed || m != ""
	}
	return !listed
}

func (s *Service) CustomSSOAllowed(ctx context.Context) bool {
	entry := hostctx.EntryFromContext(ctx)
	if customSSOInPlan(entry) {
		return true
	}
	if s == nil {
		return false
	}
	// Read the signed payload: Has drops keys that are not registered modules, and this key must stay unregistered.
	v := s.verified(ctx, entry.Host)
	return v.Usable() && v.Payload != nil && slices.Contains(v.Payload.Modules, CustomSSOModule)
}

func (s *Service) CustomSSOUpgradeURL() string {
	if s == nil {
		return ""
	}
	return s.cfg.UpgradeURL
}

func (s *Service) RefuseCustomSSO(ctx context.Context) *Refusal {
	if s.CustomSSOAllowed(ctx) {
		return nil
	}
	body := map[string]any{
		"error":  "Single sign-on with your own identity provider is not included in your plan",
		"code":   customSSORefusedCode,
		"module": CustomSSOModule,
		"state":  "unlicensed",
	}
	if u := s.CustomSSOUpgradeURL(); u != "" {
		body["upgrade_url"] = u
	}
	return &Refusal{Body: body}
}
