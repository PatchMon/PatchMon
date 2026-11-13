package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
)

// Limits on coordination rules.
const (
	maxCoordinationName    = 100
	maxCoordinationLimit   = 1000
	maxCoordinationWait    = 10080
	maxCoordinationTargets = 200
)

const (
	auditEventCoordinationRuleCreated = "coordination_rule_created"
	auditEventCoordinationRuleUpdated = "coordination_rule_updated"
	auditEventCoordinationRuleDeleted = "coordination_rule_deleted"
)

// CoordinationHandler serves /coordination-rules.
type CoordinationHandler struct {
	store *store.CoordinationStore
	audit *store.AuditLogsStore
	perms *store.PermissionsStore
}

// NewCoordinationHandler creates the handler.
func NewCoordinationHandler(s *store.CoordinationStore, audit *store.AuditLogsStore, perms *store.PermissionsStore) *CoordinationHandler {
	return &CoordinationHandler{store: s, audit: audit, perms: perms}
}

type coordinationBody struct {
	Name        string                     `json:"name"`
	Kind        string                     `json:"kind"`
	LimitCount  *int32                     `json:"limit_count"`
	RebootsOnly bool                       `json:"reboots_only"`
	WaitMinutes *int32                     `json:"wait_minutes"`
	Enabled     *bool                      `json:"enabled"`
	Targets     []store.CoordinationTarget `json:"targets"`
}

func coordinationInput(b coordinationBody) (store.CoordinationRuleInput, []policy.FieldError) {
	var errs []policy.FieldError
	bad := func(field, msg string) { errs = append(errs, policy.FieldError{Field: field, Message: msg}) }
	in := store.CoordinationRuleInput{Name: strings.TrimSpace(b.Name), Kind: b.Kind, LimitCount: b.LimitCount, RebootsOnly: b.RebootsOnly,
		WaitMinutes: b.WaitMinutes, Enabled: b.Enabled == nil || *b.Enabled}
	if in.Name == "" || utf8.RuneCountInString(in.Name) > maxCoordinationName {
		bad("name", "is required and at most 100 characters")
	} else if !utf8.ValidString(in.Name) || strings.ContainsFunc(in.Name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		bad("name", "must not contain control characters")
	}
	switch b.Kind {
	case "max_concurrent":
		if b.LimitCount == nil || *b.LimitCount < 1 || *b.LimitCount > maxCoordinationLimit {
			bad("limit_count", "must be between 1 and 1000")
		}
	case "mutually_exclusive", "after":
		if b.LimitCount != nil {
			bad("limit_count", "is only for max_concurrent")
		}
	default:
		bad("kind", "must be max_concurrent, mutually_exclusive or after")
	}
	if b.WaitMinutes != nil && (*b.WaitMinutes < 1 || *b.WaitMinutes > maxCoordinationWait) {
		bad("wait_minutes", "must be between 1 and 10080")
	}
	if len(b.Targets) == 0 || len(b.Targets) > maxCoordinationTargets {
		bad("targets", "must list 1 to 200 groups or hosts")
	}
	members, preds := 0, 0
	seen := map[store.CoordinationTarget]bool{}
	roles := map[[2]string]string{}
	for i, t := range b.Targets {
		f := "targets[" + strconv.Itoa(i) + "]"
		t.ID = strings.TrimSpace(t.ID)
		if t.Role == "" {
			t.Role = "member"
		}
		switch {
		case t.Type != "group" && t.Type != "host":
			bad(f+".type", "must be group or host")
		case t.ID == "":
			bad(f+".id", "is required")
		case t.Role != "member" && t.Role != "predecessor":
			bad(f+".role", "must be member or predecessor")
		case seen[t]:
			bad(f, "is listed twice")
		case roles[[2]string{t.Type, t.ID}] != "" && roles[[2]string{t.Type, t.ID}] != t.Role:
			bad(f, "is listed as both a member and a predecessor")
		}
		seen[t] = true
		roles[[2]string{t.Type, t.ID}] = t.Role
		if t.Role == "member" {
			members++
		} else {
			preds++
		}
		in.Targets = append(in.Targets, t)
	}
	if members == 0 {
		bad("targets", "must include at least one member")
	}
	if b.Kind == "after" && preds == 0 {
		bad("targets", "an after rule needs at least one predecessor")
	}
	if b.Kind != "after" && preds > 0 {
		bad("targets", "only an after rule has predecessors")
	}
	return in, errs
}

func coordinationJSON(r *store.CoordinationRule) map[string]any {
	return map[string]any{"id": r.ID, "name": r.Name, "kind": r.Kind, "limit_count": r.LimitCount, "reboots_only": r.RebootsOnly,
		"wait_minutes": r.WaitMinutes, "enabled": r.Enabled, "targets": r.Targets,
		"created_at": tsPtr(r.CreatedAt.Time, r.CreatedAt.Valid), "updated_at": tsPtr(r.UpdatedAt.Time, r.UpdatedAt.Valid)}
}

func (h *CoordinationHandler) writeError(w http.ResponseWriter, err error) {
	var cycle *store.CoordinationCycleError
	switch {
	case errors.Is(err, store.ErrCoordinationRuleNotFound):
		Error(w, http.StatusNotFound, "Coordination rule not found")
	case errors.Is(err, store.ErrPolicyTargetNotFound):
		Error(w, http.StatusNotFound, "Host or host group not found")
	case errors.Is(err, store.ErrCoordinationGraphTooLarge):
		JSON(w, http.StatusBadRequest, map[string]any{"error": "The after rules cover too many host links to check for loops; narrow the groups they use", "code": "coordination_graph_too_large"})
	case errors.Is(err, store.ErrCoordinationRuleLimit):
		JSON(w, http.StatusBadRequest, map[string]any{"error": "A context can have at most " + strconv.Itoa(store.MaxCoordinationRules) + " coordination rules", "code": "coordination_rule_limit"})
	case errors.As(err, &cycle):
		JSON(w, http.StatusBadRequest, map[string]any{"error": "These after rules would make hosts wait on each other in a loop", "code": "coordination_cycle", "cycle": cycle.Cycle})
	default:
		slog.Error("coordination: store error", "error", err)
		Error(w, http.StatusInternalServerError, "Coordination rule change failed")
	}
}

func (h *CoordinationHandler) record(r *http.Request, event string, meta map[string]any) {
	if h.audit == nil {
		return
	}
	actor, _ := r.Context().Value(middleware.UserIDKey).(string)
	if err := h.audit.Record(context.WithoutCancel(r.Context()), newAuditEntry(r, event, actor, "", true, meta)); err != nil {
		slog.Warn("coordination: audit write failed", "event", event, "error", err)
	}
}

// canWrite needs can_manage_patching on top of the route's can_manage_policies, since a rule holds patch runs back.
func (h *CoordinationHandler) canWrite(w http.ResponseWriter, r *http.Request) bool {
	if !roleHasPermission(r, h.perms, "can_manage_patching") {
		writePolicyPermissionError(w, errAutoPatchPermission)
		return false
	}
	return true
}

// withLoopWarning adds cycle_warning: whether the rule is in a loop that group memberships closed after it was
// saved, or null when the rules are too large to check.
func withLoopWarning(m map[string]any, r *store.CoordinationRule, loops *store.CoordinationLoops) map[string]any {
	m["cycle_warning"] = nil
	if loops != nil {
		m["cycle_warning"] = loops.Rules[r.ID]
	}
	return m
}

func (h *CoordinationHandler) loops(r *http.Request) *store.CoordinationLoops {
	l, err := h.store.Loops(r.Context())
	if err != nil {
		if !errors.Is(err, store.ErrCoordinationGraphTooLarge) {
			slog.Warn("coordination: loop check failed", "error", err)
		}
		return nil
	}
	return l
}

// List handles GET /coordination-rules.
func (h *CoordinationHandler) List(w http.ResponseWriter, r *http.Request) {
	rules, err := h.store.List(r.Context())
	if err != nil {
		h.writeError(w, err)
		return
	}
	loops := h.loops(r)
	out := make([]map[string]any, 0, len(rules))
	for i := range rules {
		out = append(out, withLoopWarning(coordinationJSON(&rules[i]), &rules[i], loops))
	}
	JSON(w, http.StatusOK, map[string]any{"rules": out})
}

// Get handles GET /coordination-rules/{ruleId}.
func (h *CoordinationHandler) Get(w http.ResponseWriter, r *http.Request) {
	rule, err := h.store.Get(r.Context(), chi.URLParam(r, "ruleId"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	JSON(w, http.StatusOK, withLoopWarning(coordinationJSON(rule), rule, h.loops(r)))
}

func (h *CoordinationHandler) decode(w http.ResponseWriter, r *http.Request) (store.CoordinationRuleInput, bool) {
	var b coordinationBody
	if !decodeLimited(w, r, &b) {
		return store.CoordinationRuleInput{}, false
	}
	in, errs := coordinationInput(b)
	if len(errs) > 0 {
		writeValidation(w, errs)
		return in, false
	}
	return in, true
}

// Create handles POST /coordination-rules.
func (h *CoordinationHandler) Create(w http.ResponseWriter, r *http.Request) {
	if !h.canWrite(w, r) {
		return
	}
	in, ok := h.decode(w, r)
	if !ok {
		return
	}
	rule, err := h.store.Create(r.Context(), in)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.record(r, auditEventCoordinationRuleCreated, map[string]any{"rule": coordinationJSON(rule)})
	JSON(w, http.StatusCreated, coordinationJSON(rule))
}

// Update handles PUT /coordination-rules/{ruleId}: the rule and its targets are replaced.
func (h *CoordinationHandler) Update(w http.ResponseWriter, r *http.Request) {
	if !h.canWrite(w, r) {
		return
	}
	in, ok := h.decode(w, r)
	if !ok {
		return
	}
	before, after, err := h.store.Update(r.Context(), chi.URLParam(r, "ruleId"), in)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.record(r, auditEventCoordinationRuleUpdated, map[string]any{"before": coordinationJSON(before), "after": coordinationJSON(after)})
	JSON(w, http.StatusOK, coordinationJSON(after))
}

// Delete handles DELETE /coordination-rules/{ruleId}.
func (h *CoordinationHandler) Delete(w http.ResponseWriter, r *http.Request) {
	if !h.canWrite(w, r) {
		return
	}
	before, err := h.store.Delete(r.Context(), chi.URLParam(r, "ruleId"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.record(r, auditEventCoordinationRuleDeleted, map[string]any{"rule": coordinationJSON(before)})
	w.WriteHeader(http.StatusNoContent)
}

const auditEventCoordinationLoopDetected = "coordination_loop_detected"

// CoordinationLoopNotifier records a coordination_loop_detected audit row when a group membership write puts
// one of its hosts in a loop of after rules. The write itself is never refused.
type CoordinationLoopNotifier struct {
	store *store.CoordinationStore
	audit *store.AuditLogsStore
}

// NewCoordinationLoopNotifier creates the notifier.
func NewCoordinationLoopNotifier(s *store.CoordinationStore, audit *store.AuditLogsStore) *CoordinationLoopNotifier {
	return &CoordinationLoopNotifier{store: s, audit: audit}
}

// Note checks the hosts that just joined groupIDs; e carries who made the change, if anyone. Only a group an
// enabled after rule targets can close a loop, so nothing else is loaded.
func (n *CoordinationLoopNotifier) Note(ctx context.Context, e store.AuditEntry, hostIDs, groupIDs []string) {
	if n == nil || n.store == nil || n.audit == nil || len(hostIDs) == 0 {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if ruled, err := n.store.GroupsInAfterRules(ctx, groupIDs); err != nil || !ruled {
		return
	}
	loops, err := n.store.Loops(ctx)
	if err != nil {
		if !errors.Is(err, store.ErrCoordinationGraphTooLarge) {
			slog.Warn("coordination: loop check after a membership change failed", "error", err)
		}
		return
	}
	var hosts []string
	rules := map[string]bool{}
	for _, id := range hostIDs {
		if rs, ok := loops.Hosts[id]; ok {
			hosts = append(hosts, id)
			for _, r := range rs {
				rules[r] = true
			}
		}
	}
	if len(hosts) == 0 {
		return
	}
	names := make([]string, 0, len(rules))
	for r := range rules {
		names = append(names, r)
	}
	slices.Sort(names)
	e.Event, e.Success = auditEventCoordinationLoopDetected, true
	e.Metadata = map[string]any{"host_ids": capIDs(hosts), "rules": names}
	if err := n.audit.Record(ctx, e); err != nil {
		slog.Warn("coordination: loop audit write failed", "error", err)
	}
}

func capIDs(ids []string) []string {
	if len(ids) > bulkApplyListLimit {
		ids = ids[:bulkApplyListLimit]
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = truncateForLog(id, 64)
	}
	return out
}
