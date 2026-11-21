package calendar

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"sort"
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
	FullRebuildCooldown  = 5 * time.Minute
	maxReportOccurrences = 1000
)

var maxWindowRows int64 = 2_000_000

type RebuildCooldownError struct{ RetryAfter time.Duration }

func (e *RebuildCooldownError) Error() string {
	return fmt.Sprintf("calendar full rebuild cooling down for %s", e.RetryAfter)
}

type RebuildStats struct {
	Full        bool
	Skipped     bool
	Capped      bool
	Sets        int64
	SetsUpdated int64
	SetsDeleted int64
	Hosts       int64
	Windows     int64
	Reports     int64
}

type Generator struct {
	st        *store.CalendarStore
	resolveTZ func(*string) string
	now       func() time.Time
	log       *slog.Logger
}

func NewGenerator(st *store.CalendarStore, resolveTZ func(*string) string, log *slog.Logger) *Generator {
	if log == nil {
		log = slog.Default()
	}
	return &Generator{st: st, resolveTZ: resolveTZ, now: time.Now, log: log}
}

func (g *Generator) WithClock(now func() time.Time) *Generator {
	g.now = now
	return g
}

func (g *Generator) Rebuild(ctx context.Context, daily bool) (RebuildStats, error) {
	now := g.now().UTC().Truncate(time.Second)
	var stats RebuildStats
	err := g.st.Rebuild(ctx, func(tx *store.CalendarRebuildTx) error {
		stats = RebuildStats{}
		prev, err := tx.State(ctx)
		if err != nil {
			return err
		}
		raw, err := tx.SettingsTimezone(ctx)
		if err != nil {
			return err
		}
		tz := g.resolveTZ(raw)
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
		if tzChanged && !daily {
			if since := now.Sub(prev.LastFullBuildAt); since >= 0 && since < FullRebuildCooldown {
				return &RebuildCooldownError{RetryAfter: FullRebuildCooldown - since}
			}
		}
		stats.Full = full
		next := store.CalendarBuildState{OrgTimezone: tz}
		if prev != nil {
			next = *prev
			next.OrgTimezone = tz
		}
		if full {
			next.BuiltFrom, next.BuiltThrough, next.LastFullBuildAt = now.Add(-MaterialisedPast), now.Add(MaterialisedFuture), now
		}
		if full || slices.ContainsFunc(scopes, func(s db.ListCalendarChangeScopesRow) bool { return s.Scope != "report" }) {
			if err := g.windows(ctx, tx, prev, &next, &stats); err != nil {
				return err
			}
		}
		if full {
			if err := g.reports(ctx, tx, nil, now, next.BuiltThrough, &stats); err != nil {
				return err
			}
		} else {
			for _, s := range scopes {
				if s.Scope == "report" {
					id := s.SourceID
					if err := g.reports(ctx, tx, &id, now, next.BuiltThrough, &stats); err != nil {
						return err
					}
				}
			}
		}
		if err := tx.SaveState(ctx, next); err != nil {
			return err
		}
		return tx.ClearChanges(ctx)
	})
	return stats, err
}

type windowSet struct {
	id, policyID, name string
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
	return store.CalendarStoredSet{ID: s.id, PolicyID: s.policyID, PolicyName: s.name, Timezone: s.loc.String(), FirstHostID: s.hosts[0],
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

func windowGroupKey(policyID string, loc *time.Location, sc policy.ScheduleSettings) (string, error) {
	sig, err := json.Marshal(windowTiming{Recurrence: sc.Recurrence, Weekdays: sc.Weekdays, Monthday: sc.Monthday, WindowStart: sc.WindowStart,
		WindowMinutes: sc.WindowMinutes, Nth: sc.Nth, Weekday: sc.Weekday, OffsetDays: sc.OffsetDays})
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
}

type scheduleMemo map[string]map[string]map[string]map[string]*resolvedSchedule

func (m scheduleMemo) get(row db.ListPolicyScheduleLayersRow) (*resolvedSchedule, func(*resolvedSchedule)) {
	byTarget := m[row.PolicyID]
	if byTarget == nil {
		byTarget = map[string]map[string]map[string]*resolvedSchedule{}
		m[row.PolicyID] = byTarget
	}
	byOverride := byTarget[row.TargetType]
	if byOverride == nil {
		byOverride = map[string]map[string]*resolvedSchedule{}
		byTarget[row.TargetType] = byOverride
	}
	byPerms := byOverride[string(row.OverrideSettings)]
	if byPerms == nil {
		byPerms = map[string]*resolvedSchedule{}
		byOverride[string(row.OverrideSettings)] = byPerms
	}
	if r, ok := byPerms[string(row.AgentPermissions)]; ok {
		return r, nil
	}
	return nil, func(r *resolvedSchedule) { byPerms[string(row.AgentPermissions)] = r }
}

func resolveSchedule(row db.ListPolicyScheduleLayersRow, def *policy.Settings, defSrc policy.Source, orgTZ string) *resolvedSchedule {
	e, policyID, policyName, err := policy.FromScheduleLayers(row, def, defSrc)
	if err != nil || policyID == "" || e.Schedule.Trigger != "recurring" {
		return &resolvedSchedule{}
	}
	loc := location(e.Schedule.Timezone, orgTZ)
	key, err := windowGroupKey(policyID, loc, e.Schedule)
	if err != nil {
		return &resolvedSchedule{}
	}
	return &resolvedSchedule{ok: true, policyID: policyID, name: policyName, sched: e.Schedule, loc: loc, key: key}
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
			s = &windowSet{id: hex.EncodeToString(sum[:12]), policyID: r.policyID, name: r.name, sched: r.sched, loc: r.loc,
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

func (g *Generator) windows(ctx context.Context, tx *store.CalendarRebuildTx, prev, next *store.CalendarBuildState, stats *RebuildStats) error {
	rows, err := tx.ScheduleLayers(ctx)
	if err != nil {
		return err
	}
	defRow, err := tx.DefaultPolicySettings(ctx)
	if err != nil {
		return err
	}
	var def *policy.Settings
	defSrc := policy.Source{Kind: policy.SourceDefault}
	if defRow != nil {
		s, err := policy.Parse(defRow.Settings)
		if err != nil {
			return fmt.Errorf("default policy: %w", err)
		}
		def, defSrc = &s, policy.Source{Kind: policy.SourceDefault, PolicyID: defRow.ID, PolicyName: defRow.Name}
	}
	members, err := tx.HostGroupMemberships(ctx)
	if err != nil {
		return err
	}
	plan := planWindowSets(rows, def, defSrc, next.OrgTimezone, members)
	days := int64(next.BuiltThrough.Sub(next.BuiltFrom)/(24*time.Hour)) + 2
	if int64(len(plan))*days > maxWindowRows {
		if prev == nil || !prev.WindowsCapped {
			g.log.Warn("calendar: too many distinct patch windows to pre-generate, serving them on request", "context", hostctx.TenantHostKey(ctx),
				"sets", len(plan), "limit_rows", maxWindowRows)
		}
		next.WindowsCapped, next.MaxWindow, stats.Capped = true, 0, true
		return tx.DeleteAllWindows(ctx)
	}
	next.WindowsCapped = false
	var maxLen time.Duration
	for _, s := range plan {
		maxLen = max(maxLen, s.length)
	}
	next.MaxWindow = maxLen
	stored, err := tx.StoredSets(ctx)
	if err != nil {
		return err
	}
	storedHosts, err := tx.StoredSetHosts(ctx)
	if err != nil {
		return err
	}
	planned := make(map[string]bool, len(plan))
	var fresh, kept []*windowSet
	for _, s := range plan {
		planned[s.id] = true
		if _, ok := stored[s.id]; ok {
			kept = append(kept, s)
		} else {
			fresh = append(fresh, s)
		}
	}
	var gonePolicies, goneSets []string
	for id, s := range stored {
		if !planned[id] {
			gonePolicies, goneSets = append(gonePolicies, s.PolicyID), append(goneSets, id)
		}
	}
	if err := tx.DeleteSets(ctx, gonePolicies, goneSets); err != nil {
		return err
	}
	stats.SetsDeleted = int64(len(goneSets))
	var dropSets, dropHosts []string
	var addPairs [][2]string
	for _, s := range kept {
		want := s.stored()
		if have := stored[s.id]; !sameStoredSet(have, want) {
			if err := tx.UpdateSet(ctx, want); err != nil {
				return err
			}
			stats.SetsUpdated++
		}
		have := storedHosts[s.id]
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
	if len(fresh) > 0 {
		n, err := tx.CopyWindowSets(ctx, &setRows{sets: fresh, i: -1})
		if err != nil {
			return fmt.Errorf("copy window sets: %w", err)
		}
		stats.Sets = n
	}
	for _, s := range fresh {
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
	jobs := make([]occurrenceJob, 0, len(fresh)+len(kept))
	for _, s := range fresh {
		jobs = append(jobs, occurrenceJob{set: s, from: next.BuiltFrom, to: next.BuiltThrough})
	}
	if prev != nil && !prev.WindowsCapped && (!prev.BuiltFrom.Equal(next.BuiltFrom) || !prev.BuiltThrough.Equal(next.BuiltThrough)) {
		if err := tx.PruneWindows(ctx, next.BuiltFrom, next.BuiltThrough); err != nil {
			return err
		}
		for _, s := range kept {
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
	return []any{s.ID, s.PolicyID, s.PolicyName, s.Timezone, s.FirstHostID, int32(s.HostCount), s.HostIDs, s.GroupIDs}, nil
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
	kind, source, set string
	start, until, end time.Time
	capped            bool
	vals              []any
	jobs              []occurrenceJob
	i, j              int
	buf               []time.Time
	collect           func(time.Time) bool
}

func newOccurrenceRows(jobs []occurrenceJob) *occurrenceRows {
	o := &occurrenceRows{kind: string(KindPolicyWindow), jobs: jobs, i: -1, buf: make([]time.Time, 0, 256)}
	o.vals = []any{copyText{&o.kind}, copyText{&o.source}, copyText{&o.set}, copyTime{&o.start}, copyTime{&o.until}, copyTime{&o.end}, copyBool{&o.capped}}
	o.collect = func(at time.Time) bool {
		job := o.jobs[o.i]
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
		if o.i >= 0 && o.j+1 < len(o.buf) {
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
			return false
		}
		job := o.jobs[o.i]
		o.source, o.set, o.buf, o.j = job.set.policyID, job.set.id, o.buf[:0], -1
		if job.from.Before(job.to) {
			policy.EachWindowOccurrence(job.set.sched, job.from, job.to, job.set.loc, o.collect)
		}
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

func (g *Generator) reports(ctx context.Context, tx *store.CalendarRebuildTx, onlyReport *string, now, to time.Time, stats *RebuildStats) error {
	if err := tx.DeleteReports(ctx, onlyReport); err != nil {
		return err
	}
	schedules, err := tx.ReportSchedules(ctx, onlyReport)
	if err != nil {
		return err
	}
	r := &reportRows{kind: string(KindScheduledReport), times: make([]time.Time, 0, 64)}
	r.vals = []any{copyText{&r.kind}, copyText{&r.source}, copyText{&r.set}, copyTime{&r.start}, copyTime{&r.until}, copyTime{&r.end}, copyBool{&r.capped}}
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
		r.times, r.cappedAt, r.i, r.source = r.times[:0], -1, -1, s.ID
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
		if len(r.times) == 0 {
			continue
		}
		n, err := tx.CopyOccurrences(ctx, r)
		if err != nil {
			return fmt.Errorf("copy report occurrences: %w", err)
		}
		stats.Reports += n
	}
	return nil
}
