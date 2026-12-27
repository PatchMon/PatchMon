package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/jackc/pgx/v5"
)

const (
	maxNotReadyHosts      = 200
	maxReadinessHostIDs   = 1000
	maxAuditedNotReadyIDs = 50
)

// GuestReadiness answers whether hosts are ready for a snapshot before patching, in the request's context.
type GuestReadiness struct {
	db     database.DBProvider
	agents *agentregistry.Registry
	now    func() time.Time
}

// NewGuestReadiness creates the check.
func NewGuestReadiness(d database.DBProvider, agents *agentregistry.Registry) *GuestReadiness {
	return &GuestReadiness{db: d, agents: agents, now: func() time.Time { return time.Now().UTC() }}
}

type scopedAgents struct {
	reg   *agentregistry.Registry
	scope string
}

func (a scopedAgents) Online(apiID string) bool {
	return a.reg != nil && apiID != "" && a.reg.IsConnected(apiID) && (!hostctx.MultiContextEnabled() || hostctx.SameContextHost(a.reg.Get(apiID).Scope, a.scope))
}

func (a scopedAgents) HasCapability(apiID, capability string) bool {
	return a.Online(apiID) && a.reg.Get(apiID).HasCapability(capability)
}

func (g *GuestReadiness) reasonsIn(ctx context.Context, q *db.Queries, contextHost string, hostIDs []string) (map[string]hypervisor.Reason, error) {
	return hypervisor.Readiness(ctx, q, scopedAgents{reg: g.agents, scope: contextHost}, g.now(), hostIDs)
}

// byName orders reasons as every list of hosts that are not ready does.
func byName(a, b hypervisor.Reason) int {
	if c := strings.Compare(strings.ToLower(a.HostName), strings.ToLower(b.HostName)); c != 0 {
		return c
	}
	return strings.Compare(a.HostID, b.HostID)
}

// firstReasons keeps the first reasons by name of any number of them, and counts them all.
type firstReasons struct {
	limit, total int
	list         []hypervisor.Reason
}

func (f *firstReasons) add(r hypervisor.Reason) {
	f.total++
	if f.list = append(f.list, r); len(f.list) >= 2*f.limit {
		f.first()
	}
}

func (f *firstReasons) first() []hypervisor.Reason {
	slices.SortFunc(f.list, byName)
	if len(f.list) > f.limit {
		clear(f.list[f.limit:])
		f.list = f.list[:f.limit]
	}
	return f.list
}

// notReadyHosts is what is kept of the hosts that are not ready: how many there are, the ones that are shown, and a check of them all.
type notReadyHosts struct {
	firstReasons
	sum hash.Hash
}

func newNotReadyHosts() *notReadyHosts {
	return &notReadyHosts{firstReasons: firstReasons{limit: maxNotReadyHosts}, sum: sha256.New()}
}

// add takes the hosts in the order of checkKey.
func (n *notReadyHosts) add(r hypervisor.Reason) {
	if n.total > 0 {
		_, _ = io.WriteString(n.sum, "\n")
	}
	_, _ = io.WriteString(n.sum, checkKey(r.HostID)+r.Code+":"+r.Outcome)
	n.firstReasons.add(r)
}

func checkKey(hostID string) string { return hostID + ":" }

// check identifies the list of hosts and reasons, so an answer to an older list is refused.
func (n *notReadyHosts) check() string { return hex.EncodeToString(n.sum.Sum(nil)) }

// eachNotReady calls fn for every host whose policy wants a snapshot that it cannot have now, with what happens instead, in the
// order of checkKey. It holds a few hosts at a time, however long the list is.
func (g *GuestReadiness) eachNotReady(ctx context.Context, q *db.Queries, hostIDs []string, actionsOf func([]string) (map[string]policy.HostActions, error), keep func(string, policy.HostActions) bool, fn func(hypervisor.Reason)) error {
	ids := slices.Clone(hostIDs)
	slices.SortFunc(ids, func(a, b string) int { return strings.Compare(checkKey(a), checkKey(b)) })
	ids = slices.Compact(ids)
	for some := range slices.Chunk(ids, hypervisor.HostsAtATime) {
		actions, err := actionsOf(some)
		if err != nil {
			return err
		}
		wanted := make([]string, 0, len(some))
		for _, id := range some {
			if a, known := actions[id]; known && a.WantsSnapshot() && (keep == nil || keep(id, a)) {
				wanted = append(wanted, id)
			}
		}
		reasons, err := g.reasonsIn(ctx, q, hostctx.TenantHostKey(ctx), wanted)
		if err != nil {
			return err
		}
		for _, id := range wanted {
			if r, notReady := reasons[id]; notReady {
				r.Outcome = actions[id].Outcome()
				fn(r)
			}
		}
	}
	return nil
}

func policyActions(ctx context.Context, q *db.Queries, preview *policy.ActionsPreview) func([]string) (map[string]policy.HostActions, error) {
	return func(ids []string) (map[string]policy.HostActions, error) {
		return policy.ActionsFor(ctx, q, ids, preview)
	}
}

// sameActions gives every host the same actions.
func sameActions(a policy.HostActions) func([]string) (map[string]policy.HostActions, error) {
	return func(ids []string) (map[string]policy.HostActions, error) {
		out := make(map[string]policy.HostActions, len(ids))
		for _, id := range ids {
			out[id] = a
		}
		return out, nil
	}
}

// What a check of many hosts takes in memory: for all of them together, and for each.
const (
	readinessRead     = 1 << 20
	readinessReadHost = 400
)

// placeForReadiness is placeToRead for a check of up to every host. A write takes it before it begins, so that a full server refuses the
// whole write.
func (h *PoliciesHandler) placeForReadiness(w http.ResponseWriter, r *http.Request) *readPlace {
	if h.readiness == nil {
		return placeToRead(w, r, 0, nil)
	}
	hosts, err := h.readiness.db.DB(r.Context()).Queries.CountAllHosts(r.Context())
	return placeToRead(w, r, readinessRead+readinessReadHost*int64(hosts), err)
}

type notReadyFix struct {
	Kind   string `json:"kind"`
	HostID string `json:"host_id"`
}

type notReadyHost struct {
	HostID   string            `json:"host_id"`
	HostName string            `json:"host_name,omitempty"`
	Reason   string            `json:"reason"`
	Message  string            `json:"message"`
	Waits    bool              `json:"waits"`
	Fix      *notReadyFix      `json:"fix"`
	Outcome  string            `json:"outcome"`
	Params   hypervisor.Params `json:"params"`
}

func notReadyJSON(reasons []hypervisor.Reason, names bool) []notReadyHost {
	out := make([]notReadyHost, 0, min(len(reasons), maxNotReadyHosts))
	for _, r := range reasons[:min(len(reasons), maxNotReadyHosts)] {
		h := notReadyHost{HostID: r.HostID, Reason: r.Code, Message: r.Message(names), Waits: r.Waits(), Outcome: r.Outcome, Params: r.Params(names)}
		if kind, id := r.Fix(); kind != "" {
			h.Fix = &notReadyFix{Kind: kind, HostID: id}
		}
		if names {
			h.HostName = r.HostName
		}
		out = append(out, h)
	}
	return out
}

// notReadyFor is why a host is not ready, for the person who starts a run. A client user learns nothing about the hypervisor.
func (h *PatchingHandler) notReadyFor(ctx context.Context, why hypervisor.Reason) []notReadyHost {
	if clientscope.IsClient(ctx) {
		message := "This host needs a snapshot before patching, and none can be taken now. Ask your provider."
		if why.Outcome == hypervisor.OutcomeWithoutSnapshot {
			message = "No snapshot can be taken now. Ask your provider."
		}
		return []notReadyHost{{HostID: why.HostID, Reason: hypervisor.SnapshotNotReady, Outcome: why.Outcome, Message: message}}
	}
	return notReadyJSON([]hypervisor.Reason{why}, h.namesHosts(ctx))
}

// skippedNotReady is a host a bulk trigger left out because it needs a snapshot first.
type skippedNotReady struct {
	Code string `json:"code"`
	notReadyHost
}

func notReadySentence(n int) string {
	if n == 1 {
		return "1 host is not ready for a snapshot before patching"
	}
	return strconv.Itoa(n) + " hosts are not ready for a snapshot before patching"
}

type hostsNotReadyError struct {
	hosts *notReadyHosts
	names bool
}

func (e *hostsNotReadyError) Error() string { return notReadySentence(e.hosts.total) }

func writeHostsNotReady(w http.ResponseWriter, err error) bool {
	var e *hostsNotReadyError
	if !errors.As(err, &e) {
		return false
	}
	JSON(w, http.StatusConflict, map[string]any{"error": e.Error(), "code": hypervisor.HostsNotReady, "check": e.hosts.check(),
		"total": e.hosts.total, "hosts": notReadyJSON(e.hosts.first(), e.names)})
	return true
}

// acknowledgement is how a person answers hosts_not_ready.
type acknowledgement struct {
	Acknowledge     string   `json:"acknowledge"`
	WithoutSnapshot []string `json:"without_snapshot"`
}

// readyCheck refuses a policy write that leaves hosts unpatched, or patched without the snapshot it asks for, until the person answers for exactly those hosts. It
// runs inside the write's transaction, so the answer and the overrides it asks for commit with the change or not at all.
type readyCheck struct {
	inner     store.PolicyWriteCheck
	readiness *GuestReadiness
	hosts     func(ctx context.Context, q *db.Queries) ([]string, error)
	keep      func(string, policy.HostActions) bool
	ack       acknowledgement
	names     bool

	before  map[string]string
	left    firstReasons
	without []string
}

func (c *readyCheck) Before(ctx context.Context, q *db.Queries) error {
	if c.inner != nil {
		if err := c.inner.Before(ctx, q); err != nil {
			return err
		}
	}
	if c.readiness == nil {
		return nil
	}
	ids, err := c.hosts(ctx, q)
	if err != nil || len(ids) == 0 {
		return err
	}
	c.before = map[string]string{}
	for some := range slices.Chunk(ids, hypervisor.HostsAtATime) {
		actions, err := policy.ActionsFor(ctx, q, some, nil)
		if err != nil {
			return err
		}
		for id, a := range actions {
			if a.WantsSnapshot() {
				c.before[id] = a.Outcome()
			}
		}
	}
	return nil
}

func (c *readyCheck) After(ctx context.Context, q *db.Queries) error {
	if c.inner != nil {
		if err := c.inner.After(ctx, q); err != nil {
			return err
		}
	}
	if c.readiness == nil {
		return nil
	}
	ids, err := c.hosts(ctx, q)
	if err != nil {
		return err
	}
	// A host that already had this action with this failure rule is not asked about again, so a rename goes through.
	changed := func(id string, a policy.HostActions) bool {
		return (c.keep == nil || c.keep(id, a)) && c.before[id] != a.Outcome()
	}
	acked := make(map[string]bool, len(c.ack.WithoutSnapshot))
	for _, id := range c.ack.WithoutSnapshot {
		acked[id] = true
	}
	hosts, without := newNotReadyHosts(), []hypervisor.Reason{}
	c.left = firstReasons{limit: maxAuditedNotReadyIDs}
	err = c.readiness.eachNotReady(ctx, q, ids, policyActions(ctx, q, nil), changed, func(r hypervisor.Reason) {
		hosts.add(r)
		if acked[r.HostID] {
			without = append(without, r)
		} else {
			c.left.add(r)
		}
	})
	if err != nil || hosts.total == 0 {
		return err
	}
	if c.ack.Acknowledge != hosts.check() {
		return &hostsNotReadyError{hosts: hosts, names: c.names}
	}
	slices.SortFunc(without, byName)
	for _, r := range without {
		if err := overrideWithoutActions(ctx, q, r.HostID); err != nil {
			return err
		}
		c.without = append(c.without, r.HostID)
	}
	return nil
}

func overrideWithoutActions(ctx context.Context, q *db.Queries, hostID string) error {
	var cur []byte
	row, err := q.GetHostPolicyOverride(ctx, hostID)
	switch {
	case err == nil:
		cur = row.Settings
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	s, err := policy.Parse(cur)
	if err != nil {
		return err
	}
	s.Actions = &[]policy.ActionDoc{}
	raw, err := s.Marshal()
	if err != nil {
		return err
	}
	return q.UpsertHostPolicyOverride(ctx, db.UpsertHostPolicyOverrideParams{HostID: hostID, Settings: raw})
}

// recordReady audits what a person accepted when they saved with hosts that are not ready.
func (h *PoliciesHandler) recordReady(r *http.Request, c *readyCheck, meta map[string]any) {
	if c.left.total > 0 {
		first := c.left.first()
		ids := make([]string, 0, len(first))
		for _, x := range first {
			ids = append(ids, x.HostID)
		}
		m := map[string]any{"hosts": c.left.total, "host_ids": ids}
		for k, v := range meta {
			m[k] = v
		}
		h.record(r, store.AuditPolicySavedHostsNotReady, m)
	}
	for _, id := range c.without {
		h.record(r, auditEventHostOverrideSet, map[string]any{"host_id": id, "without_snapshot": true})
	}
}

// WithReadiness makes policy writes ask about hosts that are not ready for a snapshot.
func (h *PoliciesHandler) WithReadiness(g *GuestReadiness) *PoliciesHandler {
	h.readiness = g
	return h
}

func (h *PoliciesHandler) readyCheck(r *http.Request, inner store.PolicyWriteCheck, ack acknowledgement, hosts func(context.Context, *db.Queries) ([]string, error), keep func(string, policy.HostActions) bool) *readyCheck {
	return &readyCheck{inner: inner, readiness: h.readiness, hosts: hosts, keep: keep, ack: ack, names: h.hasPermission(r, "can_view_hosts")}
}

func hostsUnderPolicy(p *db.Policy) func(context.Context, *db.Queries) ([]string, error) {
	return func(ctx context.Context, q *db.Queries) ([]string, error) {
		if p.IsDefault {
			return q.ListAllHostIDs(ctx)
		}
		return q.ListHostIDsForPolicies(ctx, []string{p.ID})
	}
}

func actionsFrom(policyID string) func(string, policy.HostActions) bool {
	return func(_ string, a policy.HostActions) bool { return a.Source.PolicyID == policyID }
}

// notReadyCount is how many hosts of a policy cannot have its snapshot now.
func (h *PoliciesHandler) notReadyCount(ctx context.Context, p *db.Policy) (int, error) {
	if h.readiness == nil {
		return 0, nil
	}
	q := h.readiness.db.DB(ctx).Queries
	ids, err := hostsUnderPolicy(p)(ctx, q)
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	n := 0
	err = h.readiness.eachNotReady(ctx, q, ids, policyActions(ctx, q, nil), actionsFrom(p.ID), func(hypervisor.Reason) { n++ })
	return n, err
}

// Readiness handles POST /policies/readiness: which hosts would not be patched, for a policy as saved or as edited.
func (h *PoliciesHandler) Readiness(w http.ResponseWriter, r *http.Request) {
	var b struct {
		PolicyID string          `json:"policy_id"`
		Actions  json.RawMessage `json:"actions"`
		HostIDs  []string        `json:"host_ids"`
	}
	if !decodeLimited(w, r, &b) {
		return
	}
	if len(b.HostIDs) > maxReadinessHostIDs {
		writeValidation(w, []policy.FieldError{{Field: "host_ids", Message: "must list at most 1000 hosts"}})
		return
	}
	if b.PolicyID == "" && b.HostIDs == nil {
		writeValidation(w, []policy.FieldError{{Field: "host_ids", Message: "is required without policy_id"}})
		return
	}
	if h.readiness == nil {
		Error(w, http.StatusServiceUnavailable, "The readiness check is not available")
		return
	}
	place := h.placeForReadiness(w, r)
	if place == nil {
		return
	}
	defer place.done()
	var preview *policy.ActionsPreview
	if len(b.Actions) > 0 && string(b.Actions) != "null" {
		s, err := policy.ParseForWrite(append(append([]byte(`{"version":1,"actions":`), b.Actions...), '}'))
		var v *policy.ValidationError
		if errors.As(err, &v) {
			writeValidation(w, v.Fields)
			return
		}
		if err != nil || s.Actions == nil {
			writeValidation(w, []policy.FieldError{{Field: "actions", Message: "is not valid"}})
			return
		}
		preview = &policy.ActionsPreview{PolicyID: b.PolicyID, Actions: *s.Actions}
	}
	ctx := r.Context()
	q := h.readiness.db.DB(ctx).Queries
	ids := b.HostIDs
	var keep func(string, policy.HostActions) bool
	if b.PolicyID != "" {
		p, err := h.store.GetPolicy(ctx, b.PolicyID)
		if err != nil {
			h.writeStoreError(w, err)
			return
		}
		if p == nil {
			Error(w, http.StatusNotFound, "Policy not found")
			return
		}
		if ids == nil {
			if ids, err = hostsUnderPolicy(p)(ctx, q); err != nil {
				h.writeStoreError(w, err)
				return
			}
			keep = actionsFrom(p.ID)
		}
	}
	actionsOf := policyActions(ctx, q, preview)
	if preview != nil && b.PolicyID == "" {
		actionsOf = sameActions(policy.HostActions{Actions: preview.Actions})
	}
	hosts := newNotReadyHosts()
	if err := h.readiness.eachNotReady(ctx, q, ids, actionsOf, keep, hosts.add); err != nil {
		slog.Error("policies: readiness check failed", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to check the hosts")
		return
	}
	place.json(map[string]any{"total": hosts.total, "check": hosts.check(), "hosts": notReadyJSON(hosts.first(), h.hasPermission(r, "can_view_hosts"))})
}

// snapshotPlan is what a host's policy says about a real run that is about to be created.
type snapshotPlan struct {
	actions  []byte
	reason   *hypervisor.Reason
	mayPatch bool
}

func (g *GuestReadiness) plan(ctx context.Context, contextHost, hostID string) (snapshotPlan, error) {
	p := snapshotPlan{mayPatch: true}
	q := g.db.DB(ctx).Queries
	all, err := policy.ActionsFor(ctx, q, []string{hostID}, nil)
	if err != nil {
		return p, err
	}
	a := all[hostID]
	if len(a.Actions) == 0 {
		return p, nil
	}
	if p.actions, err = json.Marshal(a.Actions); err != nil {
		return p, err
	}
	if hypervisor.SnapshotAction(a.Actions) == nil {
		return p, nil
	}
	reasons, err := g.reasonsIn(ctx, q, contextHost, []string{hostID})
	why, notReady := reasons[hostID]
	if err != nil || !notReady {
		return p, err
	}
	why.Outcome = a.Outcome()
	p.reason, p.mayPatch = &why, a.Outcome() == hypervisor.OutcomeWithoutSnapshot
	return p, nil
}

// WithReadiness makes every real run follow the actions of the host's policy.
func (h *PatchingHandler) WithReadiness(g *GuestReadiness) *PatchingHandler {
	h.readiness = g
	return h
}

func (h *PatchingHandler) namesHosts(ctx context.Context) bool {
	role, _ := ctx.Value(middleware.UserRoleKey).(string)
	if role == "" || h.permissions == nil {
		return false
	}
	p, err := h.permissions.GetByRole(ctx, role)
	return err == nil && middleware.HasPermission(p, "can_view_hosts")
}

// snapshotPlan returns the run's plan, or the refusal when the host must have a snapshot and cannot get one.
func (h *PatchingHandler) snapshotPlan(ctx context.Context, contextHost, hostID string, dryRun bool) (snapshotPlan, *runRequestError) {
	if h.readiness == nil || dryRun {
		return snapshotPlan{mayPatch: true}, nil
	}
	p, err := h.readiness.plan(ctx, contextHost, hostID)
	if err != nil {
		h.log.Error("patching: could not check whether the host is ready for a snapshot", "host_id", hostID, "error", err)
		return p, serverRunError("Failed to check whether this host is ready for a snapshot")
	}
	if !p.mayPatch {
		return p, &runRequestError{Status: http.StatusConflict, Body: map[string]any{"error": notReadySentence(1), "code": hypervisor.SnapshotNotReady, "total": 1,
			"hosts": h.notReadyFor(ctx, *p.reason)}, notReady: p.reason}
	}
	return p, nil
}

// addSnapshotWarning says in a success response that the run may patch without a snapshot.
func (h *PatchingHandler) addSnapshotWarning(ctx context.Context, resp map[string]interface{}, why *hypervisor.Reason) {
	if why != nil {
		resp["snapshot_warnings"] = h.notReadyFor(ctx, *why)
	}
}
