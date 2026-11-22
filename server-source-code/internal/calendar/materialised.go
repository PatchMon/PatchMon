package calendar

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	staleRebuildAfter = 10 * time.Minute
	staleFeedLimit    = 15 * time.Minute
)

var staleLog = struct {
	sync.Mutex
	last map[string]time.Time
}{last: map[string]time.Time{}}

func logStaleRebuild(contextHost string, oldest, now time.Time) {
	staleLog.Lock()
	defer staleLog.Unlock()
	if last, ok := staleLog.last[contextHost]; ok && now.Sub(last) < staleRebuildAfter {
		return
	}
	staleLog.last[contextHost] = now
	slog.Error("calendar: pre-generated calendar has not caught up; serving windows and reports on request", "context", contextHost,
		"pending_since", oldest)
}

func (b *Builder) useMaterialised(ctx context.Context, bd *build, kinds []Kind) error {
	m, ok := b.src.(Materialised)
	if !ok || !slices.ContainsFunc(kinds, func(k Kind) bool { return k == KindPolicyWindow || k == KindScheduledReport }) {
		return nil
	}
	snap, err := m.Snapshot(ctx)
	if err != nil {
		return fmt.Errorf("calendar snapshot: %w", err)
	}
	st, err := snap.BuildState(ctx)
	if err != nil {
		snap.Close(ctx)
		return fmt.Errorf("calendar state: %w", err)
	}
	tzChanged := st != nil && st.OrgTimezone != bd.env.OrgTimezone
	stale := bd.q.AllowStale && st != nil && (st.OldestPending.IsZero() || bd.now.Sub(st.OldestPending) <= staleFeedLimit)
	if st == nil || tzChanged {
		snap.Close(ctx)
		b.requestRebuild(ctx)
		return nil
	}
	if st.PendingWindows || st.PendingReports {
		bd.rebuildAfter = true
		if !st.OldestPending.IsZero() && bd.now.Sub(st.OldestPending) > staleRebuildAfter {
			logStaleRebuild(bd.env.ContextHost, st.OldestPending, bd.now)
		}
	}
	inRange := !bd.rng.From.Before(st.BuiltFrom) && !bd.rng.To.After(st.BuiltThrough)
	bd.matWindows = inRange && !st.WindowsCapped && (stale || !st.PendingWindows)
	bd.matReports = inRange && (stale || !st.PendingReports)
	if !bd.matWindows && !bd.matReports {
		snap.Close(ctx)
		return nil
	}
	bd.snap, bd.state = snap, st
	return nil
}

type windowGroupRows struct {
	policyID   string
	start      time.Time
	until, end time.Time
	sets       []string
}

func (bd *build) windowStatus(start, until time.Time) Status {
	switch {
	case bd.now.Before(start):
		return StatusScheduled
	case bd.now.Before(until):
		return StatusRunning
	}
	return StatusDone
}

func (bd *build) scanWindows(desc bool, low, high time.Time, setIDs []string, known, hiddenUIDs map[string]bool, want int) ([]windowGroupRows, error) {
	var out []windowGroupRows
	if want <= 0 || !low.Before(high) {
		return out, nil
	}
	scan := store.CalendarWindowScan{Low: low, High: high, From: bd.rng.From, SetIDs: setIDs, Desc: desc, MaxRows: 256}
	if desc {
		scan.AfterStart = high
	}
	var cur *windowGroupRows
	flush := func() bool {
		if cur == nil {
			return false
		}
		g := cur
		cur = nil
		if g.end.Before(bd.now) != desc {
			return false
		}
		if len(bd.q.Statuses) > 0 && !slices.Contains(bd.q.Statuses, bd.windowStatus(g.start, g.until)) {
			return false
		}
		if len(hiddenUIDs) > 0 && hiddenUIDs[string(KindPolicyWindow)+"-"+g.policyID+"-"+strconv.FormatInt(g.start.Unix(), 10)] {
			return false
		}
		if known != nil && !slices.ContainsFunc(g.sets, func(id string) bool { return known[id] }) {
			return false
		}
		out = append(out, *g)
		return len(out) >= want
	}
	for {
		rows, err := bd.snap.WindowRows(bd.ctx, scan)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if cur != nil && (r.PolicyID != cur.policyID || !r.Start.Equal(cur.start)) && flush() {
				return out, nil
			}
			if cur == nil {
				cur = &windowGroupRows{policyID: r.PolicyID, start: r.Start, until: r.ActiveUntil, end: r.End}
			}
			cur.until, cur.end = maxTime(cur.until, r.ActiveUntil), maxTime(cur.end, r.End)
			cur.sets = append(cur.sets, r.SetID)
		}
		if len(rows) < int(scan.MaxRows) {
			flush()
			return out, nil
		}
		last := rows[len(rows)-1]
		scan.AfterStart, scan.AfterPolicy, scan.AfterSet = last.Start, last.PolicyID, last.SetID
		scan.MaxRows = min(scan.MaxRows*2, 4096)
	}
}

func (bd *build) policyWindowsMaterialised() error {
	limit := bd.q.Limit
	var hiddenPolicies []string
	hiddenUIDs := map[string]bool{}
	suffix := "@" + bd.env.ContextHost
	for _, h := range bd.q.Hidden {
		switch h.Type {
		case HideByPolicy:
			if h.Value != "" {
				hiddenPolicies = append(hiddenPolicies, h.Value)
			}
		case HideByUID:
			if base, ok := strings.CutSuffix(h.Value, suffix); ok {
				hiddenUIDs[base] = true
			}
		}
	}
	var setIDs []string
	var known map[string]bool
	filtered := len(bd.rng.PolicyIDs) > 0 || len(bd.rng.GroupIDs) > 0 || len(hiddenPolicies) > 0
	eligible, err := bd.snap.WindowSetIDs(bd.ctx, bd.rng.PolicyIDs, hiddenPolicies, bd.rng.GroupIDs)
	if err != nil {
		return err
	}
	if len(eligible) == 0 {
		return nil
	}
	if filtered {
		setIDs = eligible
	} else {
		known = make(map[string]bool, len(eligible))
		for _, id := range eligible {
			known[id] = true
		}
	}
	wants := func(s Status) bool { return len(bd.q.Statuses) == 0 || slices.Contains(bd.q.Statuses, s) }
	scanFrom := bd.rng.From.Add(-bd.state.MaxWindow - time.Second)
	low := maxTime(scanFrom, bd.now.Add(-max(bd.state.MaxWindow, minDuration)-time.Second))
	high := bd.rng.To
	if !wants(StatusScheduled) {
		high = minTime(high, bd.now.Add(time.Millisecond))
	}
	groups, err := bd.scanWindows(false, low, high, setIDs, known, hiddenUIDs, limit+1)
	if err != nil {
		return err
	}
	full := len(groups) > limit
	if full {
		groups, bd.truncated = groups[:limit], true
	}
	if rest := limit - len(groups); !full && wants(StatusDone) {
		past, err := bd.scanWindows(true, scanFrom, minTime(bd.rng.To, bd.now.Add(time.Millisecond)), setIDs, known, hiddenUIDs, rest+1)
		if err != nil {
			return err
		}
		if len(past) > rest {
			past, bd.truncated = past[:rest], true
		}
		groups = append(groups, past...)
	}
	var ids []string
	seen := map[string]bool{}
	for _, g := range groups {
		for _, id := range g.sets {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	sets, err := bd.snap.WindowSets(bd.ctx, ids, bd.rng.GroupIDs)
	if err != nil {
		return err
	}
	locs := map[string]*time.Location{}
	for _, g := range groups {
		g.sets = slices.DeleteFunc(g.sets, func(id string) bool {
			_, ok := sets[id]
			return !ok
		})
		if len(g.sets) == 0 {
			continue
		}
		sort.Slice(g.sets, func(i, j int) bool {
			a, b := sets[g.sets[i]], sets[g.sets[j]]
			if a.FirstHostID != b.FirstHostID {
				return a.FirstHostID < b.FirstHostID
			}
			return g.sets[i] < g.sets[j]
		})
		first := sets[g.sets[0]]
		loc := locs[first.Timezone]
		if loc == nil {
			if loc, err = time.LoadLocation(first.Timezone); err != nil {
				loc = time.UTC
			}
			locs[first.Timezone] = loc
		}
		ev := Event{UID: bd.uid(string(KindPolicyWindow), g.policyID, strconv.FormatInt(g.start.Unix(), 10)), Kind: KindPolicyWindow,
			Start: g.start, End: g.until, Link: "/policies/" + g.policyID, Refs: Refs{PolicyID: g.policyID, PolicyName: first.PolicyName},
			Detail: "Window opens " + g.start.In(loc).Format("Mon 2 Jan 2006 15:04") + " " + loc.String() + ".", Status: bd.windowStatus(g.start, g.until)}
		groupIDs := map[string]bool{}
		for _, id := range g.sets {
			s := sets[id]
			ev.Refs.HostCount += s.HostCount
			ev.Refs.HostIDs = firstHosts(ev.Refs.HostIDs, s.HostIDs)
			for _, gid := range s.GroupIDs {
				groupIDs[gid] = true
			}
		}
		if ev.Refs.HostCount == 0 {
			continue
		}
		for gid := range groupIDs {
			ev.Refs.HostGroupIDs = append(ev.Refs.HostGroupIDs, gid)
		}
		sort.Strings(ev.Refs.HostGroupIDs)
		sort.Strings(ev.Refs.HostIDs)
		ev.Title = fmt.Sprintf("Patch window: %s (%s)", policyLabel(first.PolicyName), hostsLabel(ev.Refs.HostCount))
		bd.add(ev)
	}
	return nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (bd *build) scheduledReportsMaterialised() error {
	short, err := bd.snap.ReportCoverageShort(bd.ctx, bd.rng.To)
	if err != nil {
		return err
	}
	if short {
		return bd.scheduledReportsFrom(bd.snap)
	}
	rows, err := bd.snap.ScheduledReports(bd.ctx, bd.rng)
	if err != nil {
		return err
	}
	bd.noteRows(len(rows))
	for _, r := range rows {
		if last := ts(r.LastRunAt); r.LastRunAt.Valid && !last.Before(bd.rng.From) && last.Before(bd.rng.To) {
			bd.add(Event{UID: bd.uid(string(KindScheduledReport), r.ID, strconv.FormatInt(last.Unix(), 10)), Kind: KindScheduledReport,
				Title: "Scheduled report: " + r.Name, Start: last, End: last.Add(minDuration), Status: StatusDone, Link: "/reporting", Updated: ts(r.UpdatedAt)})
		}
	}
	occ, err := bd.snap.ReportOccurrences(bd.ctx, bd.rng, maxReportRepeats+1)
	if err != nil {
		return err
	}
	bd.noteRows(len(occ))
	for i, r := range occ {
		if i == int(bd.rng.MaxRows)-1 {
			break
		}
		if r.Rn > maxReportRepeats {
			bd.truncated = true
			continue
		}
		at := ts(r.StartsAt)
		bd.add(Event{UID: bd.uid(string(KindScheduledReport), r.ID, strconv.FormatInt(at.Unix(), 10)), Kind: KindScheduledReport,
			Title: "Scheduled report: " + r.Name, Start: at, End: at.Add(minDuration), Status: StatusScheduled, Link: "/reporting", Updated: ts(r.UpdatedAt)})
	}
	return nil
}
