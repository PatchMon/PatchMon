package calendar

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/robfig/cron/v3"
)

const (
	MaterialisedPast     = 100 * 24 * time.Hour
	MaterialisedFuture   = 180 * 24 * time.Hour
	maxReportOccurrences = 1000
)

type RebuildStats struct {
	Full    bool
	Skipped bool
	Sets    int64
	Hosts   int64
	Windows int64
	Reports int64
}

type Generator struct {
	st    *store.CalendarStore
	orgTZ func(context.Context) (string, error)
	now   func() time.Time
}

func NewGenerator(st *store.CalendarStore, orgTZ func(context.Context) (string, error)) *Generator {
	return &Generator{st: st, orgTZ: orgTZ, now: time.Now}
}

func (g *Generator) WithClock(now func() time.Time) *Generator {
	g.now = now
	return g
}

func (g *Generator) Rebuild(ctx context.Context, full bool) (RebuildStats, error) {
	tz, err := g.orgTZ(ctx)
	if err != nil {
		return RebuildStats{}, fmt.Errorf("calendar rebuild: org timezone: %w", err)
	}
	now := g.now().UTC().Truncate(time.Second)
	var stats RebuildStats
	err = g.st.Rebuild(ctx, func(tx *store.CalendarRebuildTx) error {
		stats = RebuildStats{}
		st, err := tx.State(ctx)
		if err != nil {
			return err
		}
		scopes, err := tx.ChangeScopes(ctx)
		if err != nil {
			return err
		}
		full := full || st == nil || st.OrgTimezone != tz
		if !full && len(scopes) == 0 {
			stats.Skipped = true
			return nil
		}
		stats.Full = full
		next := store.CalendarBuildState{OrgTimezone: tz}
		if full {
			next.BuiltFrom, next.BuiltThrough, next.LastFullBuildAt = now.Add(-MaterialisedPast), now.Add(MaterialisedFuture), now
			if next.MaxWindow, err = g.windows(ctx, tx, nil, next.BuiltFrom, next.BuiltThrough, tz, &stats); err != nil {
				return err
			}
			if err := g.reports(ctx, tx, nil, now, next.BuiltThrough, &stats); err != nil {
				return err
			}
		} else {
			next = *st
			allWindows := slices.ContainsFunc(scopes, func(s db.ListCalendarChangeScopesRow) bool { return s.Scope == "windows" })
			if allWindows {
				if next.MaxWindow, err = g.windows(ctx, tx, nil, next.BuiltFrom, next.BuiltThrough, tz, &stats); err != nil {
					return err
				}
			}
			for _, s := range scopes {
				switch {
				case s.Scope == "policy" && !allWindows:
					id := s.SourceID
					m, err := g.windows(ctx, tx, &id, next.BuiltFrom, next.BuiltThrough, tz, &stats)
					if err != nil {
						return err
					}
					next.MaxWindow = max(next.MaxWindow, m)
				case s.Scope == "report":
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
	sc := e.Schedule
	sig, err := json.Marshal(windowTiming{Recurrence: sc.Recurrence, Weekdays: sc.Weekdays, Monthday: sc.Monthday, WindowStart: sc.WindowStart,
		WindowMinutes: sc.WindowMinutes, Nth: sc.Nth, Weekday: sc.Weekday, OffsetDays: sc.OffsetDays})
	if err != nil {
		return &resolvedSchedule{}
	}
	return &resolvedSchedule{ok: true, policyID: policyID, name: policyName, sched: e.Schedule, loc: loc,
		key: policyID + "\x00" + loc.String() + "\x00" + string(sig)}
}

func planWindowSets(rows []db.ListPolicyScheduleLayersRow, def *policy.Settings, defSrc policy.Source, orgTZ string, members map[string][]string, onlyPolicy *string) []*windowSet {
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
		if !r.ok || (onlyPolicy != nil && r.policyID != *onlyPolicy) {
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
	return sets
}

func (g *Generator) windows(ctx context.Context, tx *store.CalendarRebuildTx, onlyPolicy *string, from, to time.Time, orgTZ string, stats *RebuildStats) (time.Duration, error) {
	rows, err := tx.ScheduleLayers(ctx)
	if err != nil {
		return 0, err
	}
	defRow, err := tx.DefaultPolicySettings(ctx)
	if err != nil {
		return 0, err
	}
	var def *policy.Settings
	defSrc := policy.Source{Kind: policy.SourceDefault}
	if defRow != nil {
		s, err := policy.Parse(defRow.Settings)
		if err != nil {
			return 0, fmt.Errorf("default policy: %w", err)
		}
		def, defSrc = &s, policy.Source{Kind: policy.SourceDefault, PolicyID: defRow.ID, PolicyName: defRow.Name}
	}
	members, err := tx.HostGroupMemberships(ctx)
	if err != nil {
		return 0, err
	}
	sets := planWindowSets(rows, def, defSrc, orgTZ, members, onlyPolicy)
	if err := tx.DeleteWindows(ctx, onlyPolicy); err != nil {
		return 0, err
	}
	var maxLen time.Duration
	for _, s := range sets {
		maxLen = max(maxLen, s.length)
	}
	n, err := tx.CopyWindowSets(ctx, &setRows{sets: sets, i: -1})
	if err != nil {
		return 0, fmt.Errorf("copy window sets: %w", err)
	}
	stats.Sets += n
	if n, err = tx.CopyWindowSetHosts(ctx, &setHostRows{sets: sets, i: 0, j: -1}); err != nil {
		return 0, fmt.Errorf("copy window set hosts: %w", err)
	}
	stats.Hosts += n
	occ := newOccurrenceRows(sets, from, to)
	if n, err = tx.CopyOccurrences(ctx, occ); err != nil {
		return 0, fmt.Errorf("copy window occurrences: %w", err)
	}
	stats.Windows += n
	return maxLen, nil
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
	s := r.sets[r.i]
	ids := s.hosts
	if len(ids) > refHostLimit {
		ids = ids[:refHostLimit]
	}
	groups := make([]string, 0, len(s.groups))
	for g := range s.groups {
		groups = append(groups, g)
	}
	sort.Strings(groups)
	return []any{s.id, s.policyID, s.name, s.loc.String(), s.hosts[0], int32(len(s.hosts)), ids, groups}, nil
}

func (r *setRows) Err() error { return nil }

type setHostRows struct {
	sets []*windowSet
	i, j int
	set  string
	host string
	vals []any
}

func (r *setHostRows) Next() bool {
	for r.i < len(r.sets) {
		r.j++
		if r.j < len(r.sets[r.i].hosts) {
			r.set, r.host = r.sets[r.i].id, r.sets[r.i].hosts[r.j]
			return true
		}
		r.i, r.j = r.i+1, -1
	}
	return false
}

func (r *setHostRows) Values() ([]any, error) {
	if r.vals == nil {
		r.vals = []any{copyText{&r.set}, copyText{&r.host}}
	}
	return r.vals, nil
}

func (r *setHostRows) Err() error { return nil }

type occurrenceRows struct {
	kind, source, set string
	start, until, end time.Time
	capped            bool
	vals              []any
	sets              []*windowSet
	i, j              int
	buf               []time.Time
	from, to          time.Time
	collect           func(time.Time) bool
}

func newOccurrenceRows(sets []*windowSet, from, to time.Time) *occurrenceRows {
	o := &occurrenceRows{kind: string(KindPolicyWindow), sets: sets, i: -1, from: from, to: to, buf: make([]time.Time, 0, 256)}
	o.vals = []any{copyText{&o.kind}, copyText{&o.source}, copyText{&o.set}, copyTime{&o.start}, copyTime{&o.until}, copyTime{&o.end}, copyBool{&o.capped}}
	o.collect = func(at time.Time) bool {
		o.buf = append(o.buf, at)
		return true
	}
	return o
}

func (o *occurrenceRows) Next() bool {
	for {
		if o.i >= 0 && o.j+1 < len(o.buf) {
			o.j++
			s := o.sets[o.i]
			o.start = o.buf[o.j]
			o.until = o.start.Add(s.length)
			o.end = o.until
			if o.end.Sub(o.start) < minDuration {
				o.end = o.start.Add(minDuration)
			}
			return true
		}
		o.i++
		if o.i >= len(o.sets) {
			return false
		}
		s := o.sets[o.i]
		o.source, o.set, o.buf, o.j = s.policyID, s.id, o.buf[:0], -1
		policy.EachWindowOccurrence(s.sched, o.from, o.to, s.loc, o.collect)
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
