package handler

import (
	"context"
	"errors"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// WithPolicies makes the old compliance fields of PATCH /settings write the default policy.
func (h *SettingsHandler) WithPolicies(p *store.PoliciesStore, perms *store.PermissionsStore, audit *store.AuditLogsStore, flips *VulnScanFlips) *SettingsHandler {
	h.policies, h.permissions, h.audit, h.flips = p, perms, audit, flips
	return h
}

// complianceDefaults are the old fields a request holds, as the default policy stores them.
type complianceDefaults struct {
	mode    *string
	minutes *int32
}

func (c complianceDefaults) Empty() bool { return c.mode == nil && c.minutes == nil }

// takeComplianceDefaults reads the old fields. As before, an interval out of range is left out without an error.
func takeComplianceDefaults(req map[string]interface{}) (c complianceDefaults, refusal string) {
	if v, ok := getReqString(req, "default_compliance_mode", "defaultComplianceMode"); ok {
		mode, known := map[string]string{"disabled": "off", "on-demand": "on_demand", "enabled": "scheduled"}[v]
		if !known {
			return c, "default_compliance_mode must be disabled, on-demand or enabled"
		}
		c.mode = &mode
	}
	if v, ok := getReqFloat64(req, "compliance_scan_interval", "complianceScanInterval"); ok && v >= policy.MinScanIntervalMinutes && v <= policy.MaxScanIntervalMinutes {
		minutes := int32(v)
		c.minutes = &minutes
	}
	return c, ""
}

// apply returns the document with the fields set, or nil when it already has them.
func (c complianceDefaults) apply(raw []byte) ([]byte, error) {
	s, err := policy.Parse(raw)
	if err != nil {
		return nil, err
	}
	if s.Integrations == nil {
		s.Integrations = &policy.IntegrationsDoc{}
	}
	was := integrationsJSON(&s)
	if c.mode != nil {
		s.Integrations.ComplianceMode = c.mode
	}
	if c.minutes != nil {
		s.Integrations.ComplianceScanIntervalMinutes = c.minutes
	}
	if integrationsJSON(&s) == was {
		return nil, nil
	}
	return s.Marshal()
}

// compliancePolicyRefused answers 403 before anything is saved when the caller may not change the default policy's integrations.
func (h *SettingsHandler) compliancePolicyRefused(w http.ResponseWriter, r *http.Request, c complianceDefaults) bool {
	if h.policies == nil || roleHasPermission(r, h.permissions, "can_manage_hosts") {
		return false
	}
	def, err := h.policies.DefaultPolicy(r.Context())
	if err == nil && def != nil {
		p, err := h.policies.PolicySettings(r.Context(), def.ID)
		if err == nil && p != nil {
			if next, err := c.apply(p.Settings); err == nil && next == nil {
				return false
			}
		}
	}
	return writePolicyPermissionError(w, errIntegrationsPermission)
}

func (h *SettingsHandler) writeComplianceDefaults(r *http.Request, c complianceDefaults) error {
	if h.policies == nil {
		return errors.New("policies store not configured")
	}
	def, err := h.policies.DefaultPolicy(r.Context())
	if err != nil {
		return err
	}
	if def == nil {
		return store.ErrPolicyNotFound
	}
	var before, after []byte
	err = h.policies.EditDefaultPolicy(r.Context(), func(cur []byte) ([]byte, error) {
		before = cur
		var err error
		after, err = c.apply(cur)
		return after, err
	}, NewPolicyGuard(h.permissions).WithAudit(h.audit).For(r, nil))
	if err != nil || after == nil {
		return err
	}
	h.flips.After(r, nil)
	if h.audit != nil {
		actor, _ := r.Context().Value(middleware.UserIDKey).(string)
		_ = h.audit.Record(context.WithoutCancel(r.Context()), newAuditEntry(r, auditEventPolicyUpdated, actor, "", true, map[string]any{"policy_id": def.ID, "name": def.Name, "path": r.URL.Path,
			"settings_before": settingsJSON(before), "settings_after": settingsJSON(after)}))
	}
	return nil
}
