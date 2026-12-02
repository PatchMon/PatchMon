package handler

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
)

const codeWindowIncomplete = "recurring_window_incomplete"

var windowParts = map[string]string{
	"schedule.recurrence":   "how often it repeats",
	"schedule.weekdays":     "at least one day",
	"schedule.monthday":     "a day of the month",
	"schedule.window_start": "a start time",
}

func joinParts(parts []string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

func prefixSettings(errs []policy.FieldError) []policy.FieldError {
	out := make([]policy.FieldError, len(errs))
	for i, f := range errs {
		out[i] = policy.FieldError{Field: "settings." + f.Field, Message: f.Message}
	}
	return out
}

func writeWindowIncomplete(w http.ResponseWriter, errs []policy.FieldError, where string) {
	parts := make([]string, 0, len(errs))
	for _, f := range errs {
		if p, ok := windowParts[f.Field]; ok {
			parts = append(parts, p)
		}
	}
	them := "them"
	if len(parts) == 1 {
		them = "it"
	}
	msg := fmt.Sprintf("A recurring window needs %s. Set %s %s, or choose another trigger.", joinParts(parts), them, where)
	JSON(w, http.StatusBadRequest, map[string]any{"error": msg, "code": codeWindowIncomplete, "fields": prefixSettings(errs)})
}

func (h *PoliciesHandler) defaultSettings(ctx context.Context) (*policy.Settings, error) {
	d, err := h.store.DefaultPolicy(ctx)
	if err != nil || d == nil {
		return nil, err
	}
	row, err := h.store.PolicySettings(ctx, d.ID)
	if err != nil || row == nil {
		return nil, err
	}
	s, err := policy.Parse(row.Settings)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// refuseIncompleteWindow refuses settings whose recurring window, combined with the Default policy, can never
// open. A Default policy change is also refused when it would leave another policy's inherited window so.
func (h *PoliciesHandler) refuseIncompleteWindow(w http.ResponseWriter, r *http.Request, raw []byte, isDefault bool, before *policy.Settings) bool {
	s, err := policy.Parse(raw)
	if err != nil {
		writeValidation(w, []policy.FieldError{{Field: "settings", Message: err.Error()}})
		return true
	}
	if isDefault {
		if errs := policy.CheckWindow(&s); len(errs) > 0 {
			writeWindowIncomplete(w, errs, "on this policy")
			return true
		}
		return h.refuseInheritedWindowBreak(w, r, &s, before)
	}
	def, err := h.defaultSettings(r.Context())
	if err != nil {
		h.writeStoreError(w, err)
		return true
	}
	if errs := policy.CheckWindow(&s, def); len(errs) > 0 {
		writeWindowIncomplete(w, errs, "on this policy or on the Default policy")
		return true
	}
	return false
}

func (h *PoliciesHandler) refuseInheritedWindowBreak(w http.ResponseWriter, r *http.Request, next, before *policy.Settings) bool {
	rows, err := h.store.ListPolicies(r.Context())
	if err != nil {
		h.writeStoreError(w, err)
		return true
	}
	for _, row := range rows {
		if row.IsDefault {
			continue
		}
		p, err := policy.Parse(row.Settings)
		if err != nil {
			slog.Warn("policies: stored settings do not parse", "policy_id", row.ID, "error", err)
			continue
		}
		errs := policy.CheckWindow(&p, next)
		if len(errs) == 0 || len(policy.CheckWindow(&p, before)) > 0 {
			continue
		}
		fields := make([]policy.FieldError, len(errs))
		for i, f := range errs {
			fields[i] = policy.FieldError{Field: "settings." + f.Field, Message: fmt.Sprintf("is used by the recurring window of %q", row.Name)}
		}
		JSON(w, http.StatusBadRequest, map[string]any{
			"error": fmt.Sprintf("Policy %q uses the recurring window set here, and this change would leave it with a window that can never open. Set its schedule on %q first.",
				row.Name, row.Name),
			"code":   codeWindowIncomplete,
			"fields": fields,
		})
		return true
	}
	return false
}

// touchesWindow reports whether a host override sets the trigger or any part of a recurring window.
func touchesWindow(s *policy.Settings) bool {
	sc := s.Schedule
	return sc != nil && (sc.Trigger != nil || sc.Recurrence != nil || sc.Weekdays != nil || sc.Monthday != nil || sc.WindowStart != nil)
}
