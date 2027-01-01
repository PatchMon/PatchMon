package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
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

// refuseIncompleteSchedule refuses settings that, combined with the Default policy, have a recurring window that
// can never open or a manual start without its delay or time. What the change does to the windows other policies and host overrides inherit is checked by windowCheck.
func (h *PoliciesHandler) refuseIncompleteSchedule(w http.ResponseWriter, r *http.Request, raw []byte, isDefault bool) bool {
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
		if errs := policy.CheckManualStart(&s); len(errs) > 0 {
			writeValidation(w, prefixSettings(errs))
			return true
		}
		return false
	}
	def, err := h.defaultSettings(r.Context())
	if err != nil {
		h.writeStoreError(w, err)
		return true
	}
	if errs := policy.CheckWindow(&s, def); len(errs) > 0 {
		writeWindowIncomplete(w, errs, whereOnPolicy)
		return true
	}
	if policy.TouchesManualStart(&s) {
		if errs := policy.CheckManualStart(&s, def); len(errs) > 0 {
			writeValidation(w, prefixSettings(errs))
			return true
		}
	}
	return false
}

const (
	whereOnPolicy = "on this policy or on the Default policy"
	whereOnHost   = "on this host or on its policy"
	namedHostsMax = 3
)

// windowCheck refuses a write that newly leaves a policy or a host override with a recurring window that can
// never open. It must stay inside the write's transaction: two writes can each be complete on their own.
type windowCheck struct {
	inner     store.PolicyWriteCheck
	own       string
	ownAll    bool
	where     string
	showHosts bool
	before    map[string]bool
}

func gapKey(g policy.WindowGap) string {
	if g.Host {
		return "host:" + g.ID
	}
	return "policy:" + g.ID
}

func (c *windowCheck) Before(ctx context.Context, q *db.Queries) error {
	if c.inner != nil {
		if err := c.inner.Before(ctx, q); err != nil {
			return err
		}
	}
	gaps, err := policy.IncompleteWindows(ctx, q)
	if err != nil {
		return err
	}
	c.before = make(map[string]bool, len(gaps))
	for _, g := range gaps {
		c.before[gapKey(g)] = true
	}
	return nil
}

func (c *windowCheck) After(ctx context.Context, q *db.Queries) error {
	if c.inner != nil {
		if err := c.inner.After(ctx, q); err != nil {
			return err
		}
	}
	gaps, err := policy.IncompleteWindows(ctx, q)
	if err != nil {
		return err
	}
	e := &windowGapError{where: c.where, showHosts: c.showHosts}
	for _, g := range gaps {
		switch {
		case c.before[gapKey(g)]:
		case c.ownAll || gapKey(g) == c.own:
			e.own = g.Missing
		case g.Host:
			e.hosts = append(e.hosts, g)
		default:
			e.policies = append(e.policies, g)
		}
	}
	if e.own == nil && len(e.policies) == 0 && len(e.hosts) == 0 {
		return nil
	}
	return e
}

type windowGapError struct {
	own       []policy.FieldError
	where     string
	policies  []policy.WindowGap
	hosts     []policy.WindowGap
	showHosts bool
}

func (e *windowGapError) Error() string {
	return "the change leaves a recurring window that can never open"
}

func usedByFields(missing []policy.FieldError, who string) []policy.FieldError {
	fields := make([]policy.FieldError, len(missing))
	for i, f := range missing {
		fields[i] = policy.FieldError{Field: "settings." + f.Field, Message: "is used by the recurring window of " + who}
	}
	return fields
}

func writeWindowGapError(w http.ResponseWriter, err error) bool {
	var e *windowGapError
	if !errors.As(err, &e) {
		return false
	}
	var msg string
	var fields []policy.FieldError
	switch {
	case e.own != nil:
		writeWindowIncomplete(w, e.own, e.where)
		return true
	case len(e.policies) > 0:
		p := e.policies[0]
		msg = fmt.Sprintf("Policy %q uses the recurring window set here, and this change would leave it with a window that can never open. Set its schedule on %q first.", p.Name, p.Name)
		fields = usedByFields(p.Missing, strconv.Quote(p.Name))
	case !e.showHosts && len(e.hosts) == 1:
		msg = "1 host uses the recurring window set here, and this change would leave it with a window that can never open. Set its schedule in its host override first."
		fields = usedByFields(e.hosts[0].Missing, "a host override")
	case !e.showHosts:
		msg = fmt.Sprintf("%d hosts use the recurring window set here, and this change would leave them with a window that can never open. Set their schedules in their host overrides first.", len(e.hosts))
		fields = usedByFields(e.hosts[0].Missing, "a host override")
	case len(e.hosts) == 1:
		h := e.hosts[0]
		msg = fmt.Sprintf("Host %q uses the recurring window set here, and this change would leave it with a window that can never open. Set its schedule in its host override first.", h.Name)
		fields = usedByFields(h.Missing, "host "+strconv.Quote(h.Name))
	default:
		names := make([]string, 0, namedHostsMax)
		for _, h := range e.hosts[:min(len(e.hosts), namedHostsMax)] {
			names = append(names, strconv.Quote(h.Name))
		}
		list := joinParts(names)
		if more := len(e.hosts) - len(names); more > 0 {
			list = fmt.Sprintf("%s and %d more", strings.Join(names, ", "), more)
		}
		msg = fmt.Sprintf("Hosts %s use the recurring window set here, and this change would leave them with a window that can never open. Set their schedules in their host overrides first.", list)
		fields = usedByFields(e.hosts[0].Missing, "host "+strconv.Quote(e.hosts[0].Name))
	}
	JSON(w, http.StatusBadRequest, map[string]any{"error": msg, "code": codeWindowIncomplete, "fields": fields})
	return true
}
