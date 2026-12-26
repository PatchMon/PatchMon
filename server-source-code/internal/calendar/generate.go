package calendar

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"sync"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/robfig/cron/v3"
)

const (
	MaterialisedPast     = 100 * 24 * time.Hour
	MaterialisedFuture   = 180 * 24 * time.Hour
	RebuildBudgetWindow  = 5 * time.Minute
	maxReportOccurrences = 1000
	bulkDeleteSets       = 64
)

var (
	maxWindowRows       int64 = 2_000_000
	resumeWindowRows    int64 = 1_800_000
	rebuildBudgetRows   int64 = 200_000
	windowWriteChunk          = 24 * time.Hour
	timezoneExemptEvery       = 15 * time.Minute
)

type RebuildCooldownError struct{ RetryAfter time.Duration }

func (e *RebuildCooldownError) Error() string {
	return fmt.Sprintf("calendar rebuild budget spent, next rebuild in %s", e.RetryAfter)
}

type RebuildStats struct {
	Full        bool
	Skipped     bool
	Capped      bool
	Cost        int64
	Sets        int64
	SetsUpdated int64
	SetsDeleted int64
	Hosts       int64
	Windows     int64
	Reports     int64
}

type Generator struct {
	st        *store.CalendarStore
	resolveTZ func(context.Context, *string) string
	now       func() time.Time
	log       *slog.Logger
	refusals  sync.Map
}

func NewGenerator(st *store.CalendarStore, resolveTZ func(context.Context, *string) string, log *slog.Logger) *Generator {
	if log == nil {
		log = slog.Default()
	}
	return &Generator{st: st, resolveTZ: resolveTZ, now: time.Now, log: log}
}

func (g *Generator) WithClock(now func() time.Time) *Generator {
	g.now = now
	return g
}

func budgetTokens(st *store.CalendarBuildState, now time.Time) int64 {
	if st == nil || st.BudgetAt.IsZero() {
		return rebuildBudgetRows
	}
	elapsed := max(now.Sub(st.BudgetAt), 0)
	refill := int64(float64(rebuildBudgetRows) * elapsed.Seconds() / RebuildBudgetWindow.Seconds())
	return min(rebuildBudgetRows, st.BudgetTokens+refill)
}

func budgetWaitFor(tokens, need int64) *RebuildCooldownError {
	missing := need - tokens
	wait := time.Duration(float64(missing) / float64(rebuildBudgetRows) * float64(RebuildBudgetWindow))
	return &RebuildCooldownError{RetryAfter: max(wait.Round(time.Second), time.Second)}
}

func (g *Generator) refusedUntil(ctx context.Context, now time.Time) (time.Duration, bool) {
	v, ok := g.refusals.Load(hostctx.TenantHostKey(ctx))
	if !ok {
		return 0, false
	}
	until := v.(time.Time)
	if !now.Before(until) {
		g.refusals.Delete(hostctx.TenantHostKey(ctx))
		return 0, false
	}
	return until.Sub(now), true
}

func (g *Generator) Rebuild(ctx context.Context, daily bool) (RebuildStats, error) {
	return g.rebuild(ctx, daily, false)
}

func (g *Generator) FirstBuild(ctx context.Context) (RebuildStats, error) {
	return g.rebuild(ctx, true, true)
}

func (g *Generator) rebuild(ctx context.Context, daily, onlyIfMissing bool) (RebuildStats, error) {
	now := g.now().UTC().Truncate(time.Second)
	if !daily {
		if wait, refused := g.refusedUntil(ctx, now); refused {
			if st, err := g.st.BuildState(ctx); err != nil || st != nil {
				return RebuildStats{}, &RebuildCooldownError{RetryAfter: wait}
			}
			g.refusals.Delete(hostctx.TenantHostKey(ctx))
		}
	}
	var stats RebuildStats
	err := g.st.Rebuild(ctx, func(tx *store.CalendarRebuildTx) error {
		stats = RebuildStats{}
		prev, err := tx.State(ctx)
		if err != nil {
			return err
		}
		if onlyIfMissing && prev != nil {
			stats.Skipped = true
			return nil
		}
		raw, err := tx.SettingsTimezone(ctx)
		if err != nil {
			return err
		}
		tz := g.resolveTZ(ctx, raw)
		scopes, err := tx.ChangeScopes(ctx)
		if err != nil {
			return err
		}
		tzChanged := prev != nil && prev.OrgTimezone != tz
		full := daily || prev == nil || tzChanged
		if !full && len(scopes) == 0 {
			stats.Skipped = true
			return nil
		}
		tzExempt := tzChanged && (prev.TZExemptAt.IsZero() || now.Sub(prev.TZExemptAt) >= timezoneExemptEvery)
		exempt := daily || prev == nil || tzExempt
		tokens := budgetTokens(prev, now)
		if !exempt && tokens <= 0 {
			return budgetWaitFor(tokens, 1)
		}
		stats.Full = full
		next := store.CalendarBuildState{OrgTimezone: tz}
		if prev != nil {
			next = *prev
			next.OrgTimezone = tz
		}
		if tzExempt {
			next.TZExemptAt = now
		}
		if full {
			next.BuiltFrom, next.BuiltThrough, next.LastFullBuildAt = now.Add(-MaterialisedPast), now.Add(MaterialisedFuture), now
		}
		var wp *windowPlan
		if full || slices.ContainsFunc(scopes, func(s db.ListCalendarChangeScopesRow) bool { return s.Scope != "report" }) {
			if wp, err = g.planWindows(ctx, tx, prev, &next); err != nil {
				return err
			}
		}
		var rp *reportPlan
		if full {
			rp, err = planReports(ctx, tx, nil, now, next.BuiltThrough)
		} else {
			var ids []string
			for _, s := range scopes {
				if s.Scope == "report" {
					ids = append(ids, s.SourceID)
				}
			}
			if len(ids) > 0 {
				rp, err = planReports(ctx, tx, ids, now, next.BuiltThrough)
			}
		}
		if err != nil {
			return err
		}
		cost := wp.costRows() + rp.costRows()
		stats.Cost = cost
		if !exempt {
			if need := min(cost, rebuildBudgetRows); tokens < need {
				return budgetWaitFor(tokens, need)
			}
			next.BudgetAt, next.BudgetTokens = now, tokens-cost
			if !tzChanged {
				next.BudgetTokens = max(next.BudgetTokens, -rebuildBudgetRows)
			}
		}
		if wp != nil {
			if err := g.applyWindows(ctx, tx, wp, prev, &next, &stats); err != nil {
				return err
			}
		}
		if rp != nil {
			if err := rp.apply(ctx, tx, &stats); err != nil {
				return err
			}
		}
		if err := tx.SaveState(ctx, next); err != nil {
			return err
		}
		return tx.ClearChanges(ctx)
	})
	if cool, ok := errors.AsType[*RebuildCooldownError](err); ok {
		g.refusals.Store(hostctx.TenantHostKey(ctx), now.Add(cool.RetryAfter))
	} else if err == nil {
		g.refusals.Delete(hostctx.TenantHostKey(ctx))
	}
	return stats, err
}

type windowSet struct {
	id, policyID, name string
	timing             []byte
	sched              policy.ScheduleSettings
	loc                *time.Location
	length             time.Duration
	hosts              []string
	groups             map[string]struct{}
}

func (s *windowSet) stored() store.CalendarStoredSet {
	ids := s.hosts[:min(len(s.hosts), refHostLimit)]
	groups := make([]string, 0, len(s.groups))
	for g := range s.groups {
		groups = append(groups, g)
	}
	sort.Strings(groups)
	return store.CalendarStoredSet{ID: s.id, PolicyID: s.policyID, PolicyName: s.name, Timezone: s.loc.String(), Timing: s.timing, FirstHostID: s.hosts[0],
		HostCount: len(s.hosts), HostIDs: ids, GroupIDs: groups}
}

type windowTiming struct {
	Recurrence    *string     `json:"r"`
	Weekdays      []int32     `json:"wd"`
	Monthday      *int32      `json:"md"`
	WindowStart   *string     `json:"ws"`
	WindowMinutes *int32      `json:"wm"`
	Nth           *policy.Nth `json:"n"`
	Weekday       *int32      `json:"w"`
	OffsetDays    *int32      `json:"o"`
}

func timingOf(sc policy.ScheduleSettings) ([]byte, error) {
	return json.Marshal(windowTiming{Recurrence: sc.Recurrence, Weekdays: sc.Weekdays, Monthday: sc.Monthday, WindowStart: sc.WindowStart,
		WindowMinutes: sc.WindowMinutes, Nth: sc.Nth, Weekday: sc.Weekday, OffsetDays: sc.OffsetDays})
}

func (w windowTiming) schedule() policy.ScheduleSettings {
	return policy.ScheduleSettings{Trigger: "recurring", Recurrence: w.Recurrence, Weekdays: w.Weekdays, Monthday: w.Monthday, WindowStart: w.WindowStart,
		WindowMinutes: w.WindowMinutes, Nth: w.Nth, Weekday: w.Weekday, OffsetDays: w.OffsetDays}
}

func windowGroupKey(policyID string, loc *time.Location, sc policy.ScheduleSettings) (string, error) {
	sig, err := timingOf(sc)
	if err != nil {
		return "", err
	}
	return policyID + "\x00" + loc.String() + "\x00" + string(sig), nil
}

type resolvedSchedule struct {
	ok             bool
	policyID, name string
	sched          policy.ScheduleSettings
	loc            *time.Location
	key            string
	timing         []byte
}

type scheduleMemo map[string]map[string]map[string]*resolvedSchedule

func (m scheduleMemo) get(row db.ListPolicyScheduleLayersRow) (*resolvedSchedule, func(*resolvedSchedule)) {
	byTarget := m[row.PolicyID]
	if byTarget == nil {
		byTarget = map[string]map[string]*resolvedSchedule{}
		m[row.PolicyID] = byTarget
	}
	byOverride := byTarget[row.TargetType]
	if byOverride == nil {
		byOverride = map[string]*resolvedSchedule{}
		byTarget[row.TargetType] = byOverride
	}
	if r, ok := byOverride[string(row.OverrideSettings)]; ok {
		return r, nil
	}
	return nil, func(r *resolvedSchedule) { byOverride[string(row.OverrideSettings)] = r }
}

func resolveSchedule(row db.ListPolicyScheduleLayersRow, def *policy.Settings, defSrc policy.Source, orgTZ string) *resolvedSchedule {
	e, policyID, policyName, err := policy.FromScheduleLayers(row, def, defSrc)
	if err != nil || policyID == "" || e.Schedule.Trigger != "recurring" {
		return &resolvedSchedule{}
	}
	loc := policy.Location(e.Schedule.Timezone, orgTZ)
	timing, err := timingOf(e.Schedule)
	if err != nil {
		return &resolvedSchedule{}
	}
	return &resolvedSchedule{ok: true, policyID: policyID, name: policyName, sched: e.Schedule, loc: loc, timing: timing,
		key: policyID + "\x00" + loc.String() + "\x00" + string(timing)}
}

func planWindowSets(rows []db.ListPolicyScheduleLayersRow, def *policy.Settings, defSrc policy.Source, orgTZ string, members map[string][]string) []*windowSet {
	memo := scheduleMemo{}
	byKey := map[string]*windowSet{}
	var sets []*windowSet
	for _, row := range rows {
		if row.HostStatus == "pending" {
			continue
		}
		r, save := memo.get(row)
		if save != nil {
			r = resolveSchedule(row, def, defSrc, orgTZ)
			save(r)
		}
		if !r.ok {
			continue
		}
		s := byKey[r.key]
		if s == nil {
			sum := sha256.Sum256([]byte(r.key))
			s = &windowSet{id: hex.EncodeToString(sum[:12]), policyID: r.policyID, name: r.name, timing: r.timing, sched: r.sched, loc: r.loc,
				length: policy.WindowLength(r.sched), groups: map[string]struct{}{}}
			byKey[r.key] = s
			sets = append(sets, s)
		}
		s.hosts = append(s.hosts, row.HostID)
		for _, g := range members[row.HostID] {
			s.groups[g] = struct{}{}
		}
	}
	for _, s := range sets {
		sort.Strings(s.hosts)
	}
	return sets
}

type windowPlan struct {
	plan        []*windowSet
	fresh, kept []*windowSet
	gone        []store.CalendarStoredSet
	stored      map[string]store.CalendarStoredSet
	storedHosts map[string][]string
	capped      bool
	wasCapped   bool
	horizon     bool
	cost        int64
}

func (wp *windowPlan) costRows() int64 {
	if wp == nil {
		return 0
	}
	return wp.cost
}

func (g *Generator) planWindows(ctx context.Context, tx *store.CalendarRebuildTx, prev, next *store.CalendarBuildState) (*windowPlan, error) {
	rows, err := tx.ScheduleLayers(ctx)
	if err != nil {
		return nil, err
	}
	defRow, err := tx.DefaultPolicySettings(ctx)
	if err != nil {
		return nil, err
	}
	var def *policy.Settings
	defSrc := policy.Source{Kind: policy.SourceDefault}
	if defRow != nil {
		s, err := policy.Parse(defRow.Settings)
		if err != nil {
			return nil, fmt.Errorf("default policy: %w", err)
		}
		def, defSrc = &s, policy.Source{Kind: policy.SourceDefault, PolicyID: defRow.ID, PolicyName: defRow.Name}
	}
	members, err := tx.HostGroupMemberships(ctx)
	if err != nil {
		return nil, err
	}
	wp := &windowPlan{plan: planWindowSets(rows, def, defSrc, next.OrgTimezone, members)}
	days := int64(next.BuiltThrough.Sub(next.BuiltFrom)/(24*time.Hour)) + 2
	planned := int64(len(wp.plan)) * days
	wp.wasCapped = prev != nil && prev.WindowsCapped
	wp.capped = planned > maxWindowRows || (wp.wasCapped && planned > resumeWindowRows)
	if wp.stored, err = tx.StoredSets(ctx); err != nil {
		return nil, err
	}
	if wp.storedHosts, err = tx.StoredSetHosts(ctx); err != nil {
		return nil, err
	}
	inPlan := make(map[string]bool, len(wp.plan))
	for _, s := range wp.plan {
		inPlan[s.id] = true
		if _, ok := wp.stored[s.id]; ok && !wp.capped {
			wp.kept = append(wp.kept, s)
		} else if !wp.capped {
			wp.fresh = append(wp.fresh, s)
		}
	}
	for id, s := range wp.stored {
		if wp.capped || !inPlan[id] {
			wp.gone = append(wp.gone, s)
		}
	}
	wp.horizon = prev != nil && !wp.wasCapped && (!prev.BuiltFrom.Equal(next.BuiltFrom) || !prev.BuiltThrough.Equal(next.BuiltThrough))
	wp.cost = int64(len(wp.gone)+len(wp.fresh)) * days
	if wp.horizon {
		moved := int64(next.BuiltThrough.Sub(prev.BuiltThrough)/(24*time.Hour)) + 1
		wp.cost += 2 * int64(len(wp.kept)) * max(moved, 1)
	}
	for _, s := range wp.kept {
		if !sameStoredSet(wp.stored[s.id], s.stored()) {
			wp.cost++
		}
	}
	return wp, nil
}

func (g *Generator) applyWindows(ctx context.Context, tx *store.CalendarRebuildTx, wp *windowPlan, prev, next *store.CalendarBuildState, stats *RebuildStats) error {
	if wp.capped {
		if !wp.wasCapped {
			g.log.Warn("calendar: too many distinct patch windows to pre-generate, serving them on request", "context", hostctx.TenantHostKey(ctx),
				"sets", len(wp.plan), "limit_rows", maxWindowRows)
		}
		next.WindowsCapped, next.MaxWindow, stats.Capped = true, 0, true
		stats.SetsDeleted = int64(len(wp.gone))
		return tx.DeleteAllWindows(ctx)
	}
	next.WindowsCapped = false
	var maxLen time.Duration
	for _, s := range wp.plan {
		maxLen = max(maxLen, s.length)
	}
	next.MaxWindow = maxLen
	if len(wp.gone) > 0 {
		ids := make([]string, 0, len(wp.gone))
		for _, s := range wp.gone {
			ids = append(ids, s.ID)
		}
		switch {
		case prev == nil || wp.wasCapped:
		case len(wp.gone) > bulkDeleteSets:
			if err := tx.DeleteWindowsOfSets(ctx, ids); err != nil {
				return err
			}
		default:
			for _, s := range wp.gone {
				starts, err := storedSetStarts(s, prev.BuiltFrom, prev.BuiltThrough)
				if err != nil {
					return err
				}
				if err := tx.DeleteSetWindows(ctx, s.PolicyID, s.ID, starts); err != nil {
					return err
				}
			}
		}
		if err := tx.DeleteSetRows(ctx, ids); err != nil {
			return err
		}
	}
	stats.SetsDeleted = int64(len(wp.gone))
	var dropSets, dropHosts []string
	var addPairs [][2]string
	for _, s := range wp.kept {
		want := s.stored()
		if have := wp.stored[s.id]; !sameStoredSet(have, want) {
			if err := tx.UpdateSet(ctx, want); err != nil {
				return err
			}
			stats.SetsUpdated++
		}
		have := wp.storedHosts[s.id]
		i, j := 0, 0
		for i < len(have) || j < len(s.hosts) {
			switch {
			case j == len(s.hosts) || (i < len(have) && have[i] < s.hosts[j]):
				dropSets, dropHosts = append(dropSets, s.id), append(dropHosts, have[i])
				i++
			case i == len(have) || s.hosts[j] < have[i]:
				addPairs = append(addPairs, [2]string{s.id, s.hosts[j]})
				j++
			default:
				i, j = i+1, j+1
			}
		}
	}
	if err := tx.DeleteSetHosts(ctx, dropSets, dropHosts); err != nil {
		return err
	}
	if len(wp.fresh) > 0 {
		n, err := tx.CopyWindowSets(ctx, &setRows{sets: wp.fresh, i: -1})
		if err != nil {
			return fmt.Errorf("copy window sets: %w", err)
		}
		stats.Sets = n
	}
	for _, s := range wp.fresh {
		for _, h := range s.hosts {
			addPairs = append(addPairs, [2]string{s.id, h})
		}
	}
	if len(addPairs) > 0 {
		n, err := tx.CopyWindowSetHosts(ctx, &pairRows{pairs: addPairs, i: -1})
		if err != nil {
			return fmt.Errorf("copy window set hosts: %w", err)
		}
		stats.Hosts = n
	}
	jobs := make([]occurrenceJob, 0, len(wp.fresh)+len(wp.kept))
	for _, s := range wp.fresh {
		jobs = append(jobs, occurrenceJob{set: s, from: next.BuiltFrom, to: next.BuiltThrough})
	}
	if wp.horizon {
		if err := tx.PruneWindows(ctx, next.BuiltFrom, next.BuiltThrough); err != nil {
			return err
		}
		if err := tx.DeleteOrphanWindows(ctx); err != nil {
			return err
		}
		for _, s := range wp.kept {
			if next.BuiltFrom.Before(prev.BuiltFrom) {
				jobs = append(jobs, occurrenceJob{set: s, from: next.BuiltFrom, to: minTime(prev.BuiltFrom, next.BuiltThrough), oldFrom: prev.BuiltFrom, oldTo: prev.BuiltThrough})
			}
			if next.BuiltThrough.After(prev.BuiltThrough) {
				jobs = append(jobs, occurrenceJob{set: s, from: maxTime(prev.BuiltThrough, next.BuiltFrom), to: next.BuiltThrough, oldFrom: prev.BuiltFrom, oldTo: prev.BuiltThrough})
			}
		}
	}
	if len(jobs) > 0 {
		n, err := tx.CopyOccurrences(ctx, newOccurrenceRows(jobs))
		if err != nil {
			return fmt.Errorf("copy window occurrences: %w", err)
		}
		stats.Windows = n
	}
	return nil
}

func storedSetStarts(s store.CalendarStoredSet, from, to time.Time) ([]time.Time, error) {
	var w windowTiming
	if err := json.Unmarshal(s.Timing, &w); err != nil {
		return nil, fmt.Errorf("stored window set %s: %w", s.ID, err)
	}
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		loc = time.UTC
	}
	var starts []time.Time
	policy.EachWindowOccurrence(w.schedule(), from, to, loc, func(at time.Time) bool {
		starts = append(starts, at)
		return true
	})
	return starts, nil
}

func sameStoredSet(a, b store.CalendarStoredSet) bool {
	return a.PolicyID == b.PolicyID && a.PolicyName == b.PolicyName && a.Timezone == b.Timezone && a.FirstHostID == b.FirstHostID &&
		a.HostCount == b.HostCount && slices.Equal(a.HostIDs, b.HostIDs) && slices.Equal(a.GroupIDs, b.GroupIDs)
}

type copyText struct{ s *string }

func (c copyText) TextValue() (pgtype.Text, error) {
	return pgtype.Text{String: *c.s, Valid: true}, nil
}

type copyTime struct{ t *time.Time }

func (c copyTime) TimestampValue() (pgtype.Timestamp, error) {
	return pgtype.Timestamp{Time: *c.t, Valid: true}, nil
}

type copyBool struct{ b *bool }

func (c copyBool) BoolValue() (pgtype.Bool, error) { return pgtype.Bool{Bool: *c.b, Valid: true}, nil }

type setRows struct {
	sets []*windowSet
	i    int
}

func (r *setRows) Next() bool {
	r.i++
	return r.i < len(r.sets)
}

func (r *setRows) Values() ([]any, error) {
	s := r.sets[r.i].stored()
	return []any{s.ID, s.PolicyID, s.PolicyName, s.Timezone, string(s.Timing), s.FirstHostID, int32(s.HostCount), s.HostIDs, s.GroupIDs}, nil
}

func (r *setRows) Err() error { return nil }

type pairRows struct {
	pairs     [][2]string
	i         int
	set, host string
	vals      []any
}

func (r *pairRows) Next() bool {
	r.i++
	if r.i >= len(r.pairs) {
		return false
	}
	r.set, r.host = r.pairs[r.i][0], r.pairs[r.i][1]
	return true
}

func (r *pairRows) Values() ([]any, error) {
	if r.vals == nil {
		r.vals = []any{copyText{&r.set}, copyText{&r.host}}
	}
	return r.vals, nil
}

func (r *pairRows) Err() error { return nil }

type occurrenceJob struct {
	set            *windowSet
	from, to       time.Time
	oldFrom, oldTo time.Time
}

type occurrenceRows struct {
	kind, source, set  string
	start, until, end  time.Time
	capped             bool
	vals               []any
	jobs               []occurrenceJob
	chunkFrom, chunkTo time.Time
	last               time.Time
	i, j               int
	buf                []time.Time
	collect            func(time.Time) bool
}

func newOccurrenceRows(jobs []occurrenceJob) *occurrenceRows {
	o := &occurrenceRows{kind: string(KindPolicyWindow), jobs: jobs, i: len(jobs), buf: make([]time.Time, 0, 8)}
	for k, job := range jobs {
		if k == 0 || job.from.Before(o.chunkTo) {
			o.chunkTo = job.from
		}
		o.last = maxTime(o.last, job.to)
	}
	o.chunkFrom = o.chunkTo
	o.vals = []any{copyText{&o.kind}, copyText{&o.source}, copyText{&o.set}, copyTime{&o.start}, copyTime{&o.until}, copyTime{&o.end}, copyBool{&o.capped}}
	o.collect = func(at time.Time) bool {
		job := o.jobs[o.i]
		if at.Before(o.chunkFrom) && o.chunkFrom.After(job.from) {
			return true
		}
		if !job.oldTo.IsZero() && at.Before(job.oldTo) && at.Add(job.set.length).After(job.oldFrom) {
			return true
		}
		o.buf = append(o.buf, at)
		return true
	}
	return o
}

func (o *occurrenceRows) Next() bool {
	for {
		if o.i < len(o.jobs) && o.j+1 < len(o.buf) {
			o.j++
			s := o.jobs[o.i].set
			o.start = o.buf[o.j]
			o.until = o.start.Add(s.length)
			o.end = o.until
			if o.end.Sub(o.start) < minDuration {
				o.end = o.start.Add(minDuration)
			}
			return true
		}
		o.i++
		if o.i >= len(o.jobs) {
			if !o.chunkTo.Before(o.last) {
				return false
			}
			o.chunkFrom, o.chunkTo, o.i = o.chunkTo, o.chunkTo.Add(windowWriteChunk), 0
		}
		job := o.jobs[o.i]
		o.source, o.set, o.buf, o.j = job.set.policyID, job.set.id, o.buf[:0], -1
		from, to := maxTime(job.from, o.chunkFrom), minTime(job.to, o.chunkTo)
		if !o.chunkTo.After(job.from) || !o.chunkFrom.Before(job.to) || !from.Before(to) {
			continue
		}
		policy.EachWindowOccurrence(job.set.sched, from, to, job.set.loc, o.collect)
	}
}

func (o *occurrenceRows) Values() ([]any, error) { return o.vals, nil }

func (o *occurrenceRows) Err() error { return nil }

type reportRows struct {
	kind, source, set string
	start, until, end time.Time
	capped            bool
	vals              []any
	times             []time.Time
	cappedAt          int
	i                 int
}

func (r *reportRows) Next() bool {
	r.i++
	if r.i >= len(r.times) {
		return false
	}
	r.start = r.times[r.i]
	r.until, r.end = r.start.Add(minDuration), r.start.Add(minDuration)
	r.capped = r.i == r.cappedAt
	return true
}

func (r *reportRows) Values() ([]any, error) { return r.vals, nil }

func (r *reportRows) Err() error { return nil }

type plannedReport struct {
	id       string
	times    []time.Time
	cappedAt int
}

type reportPlan struct {
	only    []string
	reports []plannedReport
	rows    int64
}

func (rp *reportPlan) costRows() int64 {
	if rp == nil {
		return 0
	}
	return 2 * rp.rows
}

func planReports(ctx context.Context, tx *store.CalendarRebuildTx, only []string, now, to time.Time) (*reportPlan, error) {
	rp := &reportPlan{only: only}
	var schedules []db.ListCalendarReportSchedulesRow
	if only == nil {
		all, err := tx.ReportSchedules(ctx, nil)
		if err != nil {
			return nil, err
		}
		schedules = all
	} else {
		for _, id := range only {
			one, err := tx.ReportSchedules(ctx, &id)
			if err != nil {
				return nil, err
			}
			schedules = append(schedules, one...)
		}
	}
	for _, s := range schedules {
		if !s.Enabled {
			continue
		}
		sched, err := cron.ParseStandard(s.CronExpr)
		if err != nil {
			continue
		}
		loc, err := time.LoadLocation(s.Timezone)
		if err != nil {
			loc = time.UTC
		}
		r := plannedReport{id: s.ID, cappedAt: -1}
		for next := sched.Next(now.Add(-time.Second).In(loc)).UTC(); next.Before(to) && !next.IsZero(); {
			if len(r.times) == maxReportOccurrences {
				r.cappedAt = len(r.times) - 1
				break
			}
			r.times = append(r.times, next)
			n := sched.Next(next.In(loc)).UTC()
			if !n.After(next) {
				break
			}
			next = n
		}
		if len(r.times) > 0 {
			rp.reports = append(rp.reports, r)
			rp.rows += int64(len(r.times))
		}
	}
	return rp, nil
}

func (rp *reportPlan) apply(ctx context.Context, tx *store.CalendarRebuildTx, stats *RebuildStats) error {
	if rp.only == nil {
		if err := tx.DeleteReports(ctx, nil); err != nil {
			return err
		}
	} else {
		for _, id := range rp.only {
			if err := tx.DeleteReports(ctx, &id); err != nil {
				return err
			}
		}
	}
	r := &reportRows{kind: string(KindScheduledReport)}
	r.vals = []any{copyText{&r.kind}, copyText{&r.source}, copyText{&r.set}, copyTime{&r.start}, copyTime{&r.until}, copyTime{&r.end}, copyBool{&r.capped}}
	for _, p := range rp.reports {
		r.times, r.cappedAt, r.i, r.source = p.times, p.cappedAt, -1, p.id
		n, err := tx.CopyOccurrences(ctx, r)
		if err != nil {
			return fmt.Errorf("copy report occurrences: %w", err)
		}
		stats.Reports += n
	}
	return nil
}
