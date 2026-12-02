package calendar

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	MaxPageSpan  = 100 * 24 * time.Hour
	FeedPast     = 30 * 24 * time.Hour
	FeedFuture   = 90 * 24 * time.Hour
	MaxEvents    = 2000
	refHostLimit = 50
)

var ErrInvalidRange = errors.New("invalid_range")

type Source interface {
	PatchRunGroups(ctx context.Context, r store.CalendarRange) ([]db.CalendarPatchRunGroupsRow, error)
	ApprovalDeadlineGroups(ctx context.Context, r store.CalendarRange) ([]db.CalendarApprovalDeadlineGroupsRow, error)
	RebootGroups(ctx context.Context, r store.CalendarRange) ([]db.CalendarRebootGroupsRow, error)
	RolloutRings(ctx context.Context, r store.CalendarRange) ([]db.CalendarRolloutRingsRow, error)
	ScheduledReports(ctx context.Context, r store.CalendarRange) ([]db.CalendarScheduledReportsRow, error)
	JobHistoryGroups(ctx context.Context, r store.CalendarRange) ([]db.CalendarJobHistoryGroupsRow, error)
	Alerts(ctx context.Context, r store.CalendarRange) ([]db.CalendarAlertsRow, error)
	ScheduleLayers(ctx context.Context) ([]db.ListPolicyScheduleLayersRow, error)
	DefaultPolicySettings(ctx context.Context) (*db.GetDefaultPolicySettingsRow, error)
	HostGroupMemberships(ctx context.Context) (map[string][]string, error)
	HostNames(ctx context.Context, ids []string) (map[string]string, error)
}

type Query struct {
	From, To     time.Time
	Kinds        []Kind
	HostGroupIDs []string
	PolicyIDs    []string
	Statuses     []Status
	Hidden       []Hidden
	Limit        int
	BusyWait     time.Duration
	AllowStale   bool
}

type Result struct {
	Events         []Event `json:"events"`
	KindsAvailable []Kind  `json:"kinds_available"`
	Truncated      bool    `json:"truncated"`
	fromTable      []Kind
}

type Materialised interface {
	Snapshot(ctx context.Context) (*store.CalendarSnapshot, error)
}

type Builder struct {
	src       Source
	now       func() time.Time
	rebuild   func(context.Context)
	gate      *ExpansionGate
	buildGate *ExpansionGate
	admit     func(context.Context) error
}

func NewBuilder(src Source) *Builder {
	return &Builder{src: src, now: time.Now, gate: DefaultExpansionGate, buildGate: DefaultBuildGate}
}

func (b *Builder) WithClock(now func() time.Time) *Builder {
	b.now = now
	return b
}

func (b *Builder) WithGate(g *ExpansionGate) *Builder {
	b.gate = g
	return b
}

func (b *Builder) WithExpansionAdmission(fn func(context.Context) error) *Builder {
	b.admit = fn
	return b
}

func (b *Builder) WithBuildGate(g *ExpansionGate) *Builder {
	b.buildGate = g
	return b
}

func busyWait(q Query) time.Duration {
	if q.BusyWait > 0 {
		return q.BusyWait
	}
	return defaultExpansionWait
}

func (b *Builder) WithRebuildRequest(fn func(context.Context)) *Builder {
	b.rebuild = fn
	return b
}

func (b *Builder) gated(bd *build, step func() error) func() error {
	return func() error {
		key := hostctx.TenantHostKey(bd.ctx)
		if b.admit != nil {
			if err := b.admit(bd.ctx); err != nil {
				return err
			}
		}
		release, ok := b.gate.TryAcquire(key)
		if !ok {
			(*bd.buildRelease)()
			*bd.buildRelease = func() {}
			var err error
			if release, err = b.gate.Acquire(bd.ctx, key, max(time.Until(bd.deadline), 0)); err != nil {
				return err
			}
			buildRelease, err := b.buildGate.Acquire(bd.ctx, key, max(time.Until(bd.deadline), 0))
			if err != nil {
				release()
				return err
			}
			*bd.buildRelease = buildRelease
		}
		defer release()
		return step()
	}
}

func (bd *build) closeSnapshot() {
	if bd.snap != nil {
		bd.snap.Close(bd.ctx)
		bd.snap = nil
	}
}

func (b *Builder) requestRebuild(ctx context.Context) {
	if b.rebuild != nil {
		b.rebuild(ctx)
	}
}

type build struct {
	ctx          context.Context
	src          Source
	env          Env
	q            Query
	rng          store.CalendarRange
	now          time.Time
	truncated    bool
	events       []Event
	hidesUID     bool
	snap         *store.CalendarSnapshot
	state        *store.CalendarBuildState
	matWindows   bool
	matReports   bool
	rebuildAfter bool
	deadline     time.Time
	buildRelease *func()
}

func (b *Builder) Build(ctx context.Context, v Viewer, env Env, q Query) (Result, error) {
	permitted := Permitted(v, env)
	res := Result{Events: []Event{}, KindsAvailable: permitted}
	if !q.To.After(q.From) {
		return res, ErrInvalidRange
	}
	deadline := time.Now().Add(busyWait(q))
	release, err := b.buildGate.Acquire(ctx, hostctx.TenantHostKey(ctx), busyWait(q))
	if err != nil {
		return res, err
	}
	held := &release
	defer func() { (*held)() }()
	if q.Limit <= 0 || q.Limit > MaxEvents {
		q.Limit = MaxEvents
	}
	kinds := selectKinds(permitted, q.Kinds)
	for _, h := range q.Hidden {
		if h.Type == HideByKind {
			kinds = slices.DeleteFunc(kinds, func(k Kind) bool { return string(k) == h.Value })
		}
	}
	now := b.now().UTC()
	bd := &build{deadline: deadline, buildRelease: held, ctx: ctx, src: b.src, env: env, q: q, now: now,
		rng:      store.CalendarRange{From: q.From.UTC(), To: q.To.UTC(), Now: now, PolicyIDs: nilIfEmpty(q.PolicyIDs), GroupIDs: nilIfEmpty(q.HostGroupIDs), MaxRows: int32(q.Limit + 1)},
		hidesUID: slices.ContainsFunc(q.Hidden, func(h Hidden) bool { return h.Type == HideByUID })}
	if err := b.useMaterialised(ctx, bd, kinds); err != nil {
		return res, err
	}
	if bd.snap != nil {
		defer bd.closeSnapshot()
	}
	steps := map[Kind]func() error{
		KindPolicyWindow:     b.gated(bd, bd.policyWindows),
		KindPatchRun:         bd.patchRuns,
		KindApprovalDeadline: bd.approvalDeadlines,
		KindReboot:           bd.reboots,
		KindRolloutRing:      bd.rolloutRings,
		KindScheduledReport:  bd.scheduledReports,
		KindServerJob:        bd.serverJobs,
		KindAlert:            bd.alerts,
	}
	fromTable := map[Kind]func() error{}
	if bd.matWindows {
		fromTable[KindPolicyWindow] = bd.policyWindowsMaterialised
	}
	if bd.matReports {
		fromTable[KindScheduledReport] = bd.scheduledReportsMaterialised
	}
	for _, k := range kinds {
		if step, ok := fromTable[k]; ok && bd.applies(k) {
			if err := step(); err != nil {
				return res, fmt.Errorf("calendar %s: %w", k, err)
			}
			res.fromTable = append(res.fromTable, k)
		}
	}
	bd.closeSnapshot()
	if bd.rebuildAfter {
		b.requestRebuild(ctx)
	}
	for _, k := range kinds {
		if _, ok := fromTable[k]; ok || !bd.applies(k) {
			continue
		}
		if err := steps[k](); err != nil {
			return res, fmt.Errorf("calendar %s: %w", k, err)
		}
	}
	events := bd.filter(bd.events)
	sort.SliceStable(events, func(i, j int) bool { return eventLess(events[i], events[j]) })
	if len(events) > q.Limit {
		events = keepNearFuture(events, bd.now, q.Limit)
		bd.truncated = true
	}
	if v.Perms != nil && v.Perms.CanViewHosts {
		if err := bd.fillHostNames(events); err != nil {
			return res, err
		}
	} else {
		for i := range events {
			events[i].Refs.HostIDs, events[i].Refs.HostNames = nil, nil
		}
	}
	res.Events = events
	res.Truncated = bd.truncated
	return res, nil
}

func current(e Event, now time.Time) bool {
	if e.End.IsZero() {
		return !e.Start.Before(now)
	}
	return !e.End.Before(now)
}

func keepNearFuture(sorted []Event, now time.Time, limit int) []Event {
	var past, future []Event
	for _, e := range sorted {
		if current(e, now) {
			future = append(future, e)
		} else {
			past = append(past, e)
		}
	}
	if len(future) >= limit {
		return future[:limit]
	}
	return mergeByStart(past[len(past)-(limit-len(future)):], future)
}

func mergeByStart(a, b []Event) []Event {
	out := make([]Event, 0, len(a)+len(b))
	for len(a) > 0 && len(b) > 0 {
		if eventLess(b[0], a[0]) {
			out, b = append(out, b[0]), b[1:]
		} else {
			out, a = append(out, a[0]), a[1:]
		}
	}
	return append(append(out, a...), b...)
}

func eventLess(a, b Event) bool {
	if !a.Start.Equal(b.Start) {
		return a.Start.Before(b.Start)
	}
	return a.UID < b.UID
}

func selectKinds(permitted, requested []Kind) []Kind {
	if requested == nil {
		return slices.DeleteFunc(slices.Clone(permitted), func(k Kind) bool { return k == KindAlert || k == KindServerJob })
	}
	var out []Kind
	for _, k := range permitted {
		if slices.Contains(requested, k) {
			out = append(out, k)
		}
	}
	return out
}

func (bd *build) applies(k Kind) bool {
	byPolicy := len(bd.rng.PolicyIDs) > 0
	byGroup := len(bd.rng.GroupIDs) > 0
	switch k {
	case KindScheduledReport, KindAlert:
		return !byPolicy && !byGroup
	case KindServerJob:
		return !byPolicy
	}
	return true
}

func (bd *build) filter(in []Event) []Event {
	out := in[:0]
	for _, e := range in {
		if len(bd.q.Statuses) > 0 && !slices.Contains(bd.q.Statuses, e.Status) {
			continue
		}
		if hidden(e, bd.q.Hidden) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func hidden(e Event, list []Hidden) bool {
	for _, h := range list {
		switch h.Type {
		case HideByPolicy:
			if h.Value != "" && e.Refs.PolicyID == h.Value {
				return true
			}
		case HideByKind:
			if string(e.Kind) == h.Value {
				return true
			}
		case HideByUID:
			if e.UID == h.Value {
				return true
			}
		}
	}
	return false
}

func (bd *build) add(e Event) {
	if e.End.Sub(e.Start) < minDuration {
		e.End = e.Start.Add(minDuration)
	}
	e.Start, e.End = e.Start.UTC(), e.End.UTC()
	if e.Minimal == "" {
		e.Minimal = e.Title
	}
	bd.events = append(bd.events, e)
}

func (bd *build) noteRows(n int) {
	if n > int(bd.rng.MaxRows)-1 {
		bd.truncated = true
	}
}

func (bd *build) uid(parts ...string) string {
	return strings.Join(parts, "-") + "@" + bd.env.ContextHost
}

func (bd *build) fillHostNames(events []Event) error {
	var missing []string
	seen := map[string]bool{}
	for _, e := range events {
		if len(e.Refs.HostIDs) > 0 && len(e.Refs.HostNames) == 0 {
			for _, id := range e.Refs.HostIDs {
				if !seen[id] {
					seen[id] = true
					missing = append(missing, id)
				}
			}
		}
	}
	if len(missing) == 0 {
		return nil
	}
	names, err := bd.src.HostNames(bd.ctx, missing)
	if err != nil {
		return fmt.Errorf("calendar host names: %w", err)
	}
	for i := range events {
		if len(events[i].Refs.HostIDs) == 0 || len(events[i].Refs.HostNames) > 0 {
			continue
		}
		ns := make([]string, 0, len(events[i].Refs.HostIDs))
		for _, id := range events[i].Refs.HostIDs {
			if n, ok := names[id]; ok {
				ns = append(ns, n)
			} else {
				ns = append(ns, id)
			}
		}
		events[i].Refs.HostNames = ns
	}
	return nil
}

func nilIfEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}
