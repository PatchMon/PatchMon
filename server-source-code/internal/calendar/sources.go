package calendar

import (
	"container/heap"
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/robfig/cron/v3"
)

const (
	minDuration       = 15 * time.Minute
	runDuration       = 30 * time.Minute
	maxOccurrences    = 500
	maxReportRepeats  = 200
	manualPolicyLabel = "Manual"
)

func hostsLabel(n int) string {
	if n == 1 {
		return "1 host"
	}
	return strconv.Itoa(n) + " hosts"
}

func policyLabel(name string) string {
	if strings.TrimSpace(name) == "" {
		return manualPolicyLabel
	}
	return name
}

func ts(t pgtype.Timestamp) time.Time {
	if !t.Valid {
		return time.Time{}
	}
	return t.Time.UTC()
}

func endOf(start time.Time, completed pgtype.Timestamp, open int32) time.Time {
	if open == 0 && completed.Valid && completed.Time.After(start) {
		return completed.Time.UTC()
	}
	return start.Add(runDuration)
}

func runStatus(statuses []string) Status {
	has := func(vals ...string) bool {
		return slices.ContainsFunc(statuses, func(s string) bool { return slices.Contains(vals, s) })
	}
	switch {
	case has("running"):
		return StatusRunning
	case has("pending_validation", "validated", "pending_approval"):
		return StatusPendingApproval
	case has("scheduled", "queued", "approved"):
		return StatusScheduled
	case has("failed", "timed_out", "agent_disconnected"):
		return StatusFailed
	case len(statuses) > 0 && !slices.ContainsFunc(statuses, func(s string) bool { return s != "cancelled" }):
		return StatusCancelled
	}
	return StatusDone
}

func rebootStatus(statuses []string) Status {
	has := func(vals ...string) bool {
		return slices.ContainsFunc(statuses, func(s string) bool { return slices.Contains(vals, s) })
	}
	switch {
	case has("sent", "rebooting"):
		return StatusRunning
	case has("queued"):
		return StatusScheduled
	case has("failed", "refused", "timed_out"):
		return StatusFailed
	case len(statuses) > 0 && !slices.ContainsFunc(statuses, func(s string) bool { return s != "cancelled" }):
		return StatusCancelled
	}
	return StatusDone
}

func (bd *build) patchRuns() error {
	rows, err := bd.src.PatchRunGroups(bd.ctx, bd.rng)
	if err != nil {
		return err
	}
	bd.noteRows(len(rows))
	for _, r := range rows {
		start := ts(r.StartAt)
		title := fmt.Sprintf("Patch run: %s (%s)", policyLabel(r.PolicyName), hostsLabel(int(r.HostCount)))
		bd.add(Event{UID: bd.uid(string(KindPatchRun), r.GroupID), Kind: KindPatchRun, Title: title, Start: start,
			End: endOf(start, r.CompletedAt, r.OpenCount), Status: runStatus(r.Statuses), Link: "/patching/runs/" + r.FirstRunID,
			Refs: Refs{PolicyID: r.PolicyID, PolicyName: r.PolicyName, HostGroupIDs: r.GroupIds, HostCount: int(r.HostCount),
				HostIDs: r.HostIds, HostNames: r.HostNames, RunID: r.FirstRunID, RolloutID: r.RolloutID},
			Notes: r.ErrorMessage, Updated: ts(r.UpdatedAt)})
	}
	return nil
}

func (bd *build) approvalDeadlines() error {
	rows, err := bd.src.ApprovalDeadlineGroups(bd.ctx, bd.rng)
	if err != nil {
		return err
	}
	bd.noteRows(len(rows))
	for _, r := range rows {
		start := ts(r.DeadlineAt)
		title := fmt.Sprintf("Approval deadline: %s (%s)", policyLabel(r.PolicyName), hostsLabel(int(r.HostCount)))
		bd.add(Event{UID: bd.uid(string(KindApprovalDeadline), r.GroupID), Kind: KindApprovalDeadline, Title: title, Start: start,
			End: start.Add(minDuration), Status: StatusPendingApproval, Link: "/patching/runs/" + r.FirstRunID,
			Refs: Refs{PolicyID: r.PolicyID, PolicyName: r.PolicyName, HostGroupIDs: r.GroupIds, HostCount: int(r.HostCount),
				HostIDs: r.HostIds, HostNames: r.HostNames, RunID: r.FirstRunID},
			Detail: "Runs not approved by this time are not dispatched.", Updated: ts(r.UpdatedAt)})
	}
	return nil
}

func (bd *build) reboots() error {
	rows, err := bd.src.RebootGroups(bd.ctx, bd.rng)
	if err != nil {
		return err
	}
	bd.noteRows(len(rows))
	for _, r := range rows {
		start := ts(r.StartAt)
		link := "/hosts"
		switch {
		case r.PatchRunID != "":
			link = "/patching/runs/" + r.PatchRunID
		case len(r.HostIds) == 1:
			link = "/hosts/" + r.HostIds[0]
		}
		title := fmt.Sprintf("Reboot: %s (%s)", policyLabel(r.PolicyName), hostsLabel(int(r.HostCount)))
		bd.add(Event{UID: bd.uid(string(KindReboot), r.GroupID), Kind: KindReboot, Title: title, Start: start,
			End: endOf(start, r.CompletedAt, r.OpenCount), Status: rebootStatus(r.Statuses), Link: link,
			Refs: Refs{PolicyID: r.PolicyID, PolicyName: r.PolicyName, HostGroupIDs: r.GroupIds, HostCount: int(r.HostCount),
				HostIDs: r.HostIds, HostNames: r.HostNames, RunID: r.PatchRunID},
			Notes: r.ErrorMessage, Updated: ts(r.UpdatedAt)})
	}
	return nil
}

func (bd *build) rolloutRings() error {
	rows, err := bd.src.RolloutRings(bd.ctx, bd.rng)
	if err != nil {
		return err
	}
	bd.noteRows(len(rows))
	for _, r := range rows {
		current := r.RingOrdinal == r.CurrentRing
		var start time.Time
		switch {
		case r.RingOrdinal == 1:
			start = ts(r.CreatedAt)
		case r.RingStartedEventAt.Valid:
			start = ts(r.RingStartedEventAt)
		case current && r.RingStartedAt.Valid:
			start = ts(r.RingStartedAt)
		default:
			continue
		}
		var end time.Time
		status := StatusRunning
		switch {
		case r.RingPassedAt.Valid:
			end, status = ts(r.RingPassedAt), StatusDone
		case r.RingOrdinal < r.CurrentRing || r.RolloutStatus == "completed":
			end, status = ts(r.UpdatedAt), StatusDone
		case r.RolloutStatus == "cancelled":
			end, status = ts(r.UpdatedAt), StatusCancelled
			if r.CompletedAt.Valid {
				end = ts(r.CompletedAt)
			}
		case r.RolloutStatus == "halted":
			end, status = bd.now, StatusHeld
		case r.SoakUntil.Valid && r.SoakUntil.Time.After(bd.now):
			end = ts(r.SoakUntil)
		default:
			end = bd.now
		}
		ord := strconv.Itoa(int(r.RingOrdinal))
		title := fmt.Sprintf("Rollout ring %s: %s (%s)", ord, policyLabel(r.PolicyName), hostsLabel(int(r.HostCount)))
		link := "/policies"
		if r.PolicyID != "" {
			link = "/policies/" + r.PolicyID
		}
		bd.add(Event{UID: bd.uid(string(KindRolloutRing), r.RolloutID, ord), Kind: KindRolloutRing, Title: title, Start: start, End: end,
			Status: status, Link: link,
			Refs: Refs{PolicyID: r.PolicyID, PolicyName: r.PolicyName, HostGroupIDs: r.GroupIds, HostCount: int(r.HostCount),
				HostIDs: r.HostIds, HostNames: r.HostNames, RolloutID: r.RolloutID},
			Updated: ts(r.UpdatedAt)})
	}
	return nil
}

type reportSource interface {
	ScheduledReports(ctx context.Context, r store.CalendarRange) ([]db.CalendarScheduledReportsRow, error)
}

func (bd *build) scheduledReports() error {
	return bd.scheduledReportsFrom(bd.src)
}

func (bd *build) scheduledReportsFrom(src reportSource) error {
	rows, err := src.ScheduledReports(bd.ctx, bd.rng)
	if err != nil {
		return err
	}
	bd.noteRows(len(rows))
	from, to := bd.rng.From, bd.rng.To
	for _, r := range rows {
		title := "Scheduled report: " + r.Name
		emit := func(at time.Time, status Status) {
			bd.add(Event{UID: bd.uid(string(KindScheduledReport), r.ID, strconv.FormatInt(at.Unix(), 10)), Kind: KindScheduledReport,
				Title: title, Start: at, End: at.Add(minDuration), Status: status, Link: "/reporting", Updated: ts(r.UpdatedAt)})
		}
		last := ts(r.LastRunAt)
		if r.LastRunAt.Valid && !last.Before(from) && last.Before(to) {
			emit(last, StatusDone)
		}
		if !r.Enabled || !r.NextRunAt.Valid {
			continue
		}
		next := ts(r.NextRunAt)
		var sched cron.Schedule
		loc := time.UTC
		if s, err := cron.ParseStandard(r.CronExpr); err == nil {
			sched = s
			if l, err := time.LoadLocation(r.Timezone); err == nil {
				loc = l
			}
		}
		if start := maxTime(from, bd.now); sched != nil && next.Before(start) {
			next = sched.Next(start.Add(-time.Second).In(loc)).UTC()
		}
		if sched == nil && next.Before(bd.now) {
			continue
		}
		emitted := 0
		for next.Before(to) {
			if !next.Before(from) && !next.Equal(last) {
				if emitted == maxReportRepeats {
					bd.truncated = true
					break
				}
				emit(next, StatusScheduled)
				emitted++
			}
			if sched == nil {
				break
			}
			n := sched.Next(next.In(loc)).UTC()
			if !n.After(next) {
				break
			}
			next = n
		}
	}
	return nil
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

type cronJob struct {
	name      string
	hour      int
	needAlert bool
}

var dailyServerJobs = []cronJob{
	{name: "Version Update Check", hour: 0},
	{name: "Orphaned Repo Cleanup", hour: 2},
	{name: "Agent Reports Cleanup", hour: 2},
	{name: "Orphaned Package Cleanup", hour: 3},
	{name: "Alert Cleanup", hour: 3, needAlert: true},
	{name: "Docker Inventory Cleanup", hour: 4},
	{name: "SSG Content Update Check", hour: 5},
}

func (bd *build) serverJobs() error {
	rows, err := bd.src.JobHistoryGroups(bd.ctx, bd.rng)
	if err != nil {
		return err
	}
	bd.noteRows(len(rows))
	for _, r := range rows {
		status := StatusDone
		switch {
		case r.OpenCount > 0:
			status = StatusRunning
		case r.FailedCount > 0:
			status = StatusFailed
		}
		count := fmt.Sprintf("%d jobs", r.JobCount)
		if r.JobCount == 1 {
			count = "1 job"
		}
		if r.HostCount > 0 {
			count += ", " + hostsLabel(int(r.HostCount))
		}
		start := ts(r.StartAt)
		bd.add(Event{UID: bd.uid(string(KindServerJob), r.QueueName, r.JobName, strconv.FormatInt(ts(r.HourAt).Unix(), 10)), Kind: KindServerJob,
			Title: fmt.Sprintf("Job: %s (%s)", r.JobName, count), Start: start, End: ts(r.EndAt), Status: status, Link: "/automation",
			Refs: Refs{HostCount: int(r.HostCount), HostIDs: r.HostIds}})
	}
	if len(bd.rng.GroupIDs) > 0 {
		return nil
	}
	byHour := map[int][]string{}
	for _, j := range dailyServerJobs {
		if j.needAlert && !bd.env.AlertsEnabled {
			continue
		}
		byHour[j.hour] = append(byHour[j.hour], j.name)
	}
	hours := make([]int, 0, len(byHour))
	for h := range byHour {
		hours = append(hours, h)
	}
	sort.Ints(hours)
	from := bd.rng.From
	if bd.now.After(from) {
		from = bd.now
	}
	for day := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC); day.Before(bd.rng.To); day = day.AddDate(0, 0, 1) {
		for _, h := range hours {
			at := day.Add(time.Duration(h) * time.Hour)
			if at.Before(from) || !at.Before(bd.rng.To) {
				continue
			}
			bd.add(Event{UID: bd.uid(string(KindServerJob), "daily", strconv.Itoa(h), strconv.FormatInt(at.Unix(), 10)), Kind: KindServerJob,
				Title: "Server jobs: " + strings.Join(byHour[h], ", "), Start: at, End: at.Add(minDuration), Status: StatusScheduled, Link: "/automation"})
		}
	}
	return nil
}

func (bd *build) alerts() error {
	rows, err := bd.src.Alerts(bd.ctx, bd.rng)
	if err != nil {
		return err
	}
	bd.noteRows(len(rows))
	for _, r := range rows {
		status := StatusDone
		if r.IsActive {
			status = StatusRunning
		}
		start := ts(r.CreatedAt)
		detail := ""
		if r.ResolvedAt.Valid {
			detail = "Resolved: " + ts(r.ResolvedAt).Format(time.RFC3339)
		}
		bd.add(Event{UID: bd.uid(string(KindAlert), r.ID), Kind: KindAlert, Title: "Alert: " + r.Title,
			Minimal: fmt.Sprintf("Alert: %s (%s)", strings.ReplaceAll(r.Type, "_", " "), r.Severity),
			Start:   start, End: start.Add(minDuration), Status: status, Link: "/reporting", Detail: detail, Updated: ts(r.UpdatedAt)})
	}
	return nil
}

type windowGroup struct {
	policyID, name string
	sched          policy.ScheduleSettings
	loc            *time.Location
	hosts          []string
}

type windowKey struct {
	policyID string
	start    int64
}

func location(tz *string, org string) *time.Location {
	for _, name := range []string{deref(tz), org} {
		if name == "" {
			continue
		}
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	return time.UTC
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (bd *build) policyWindows() error {
	rows, err := bd.src.ScheduleLayers(bd.ctx)
	if err != nil {
		return err
	}
	defRow, err := bd.src.DefaultPolicySettings(bd.ctx)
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
	members, err := bd.src.HostGroupMemberships(bd.ctx)
	if err != nil {
		return err
	}
	groups := map[string]*windowGroup{}
	var order []string
	for _, row := range rows {
		if row.HostStatus == "pending" {
			continue
		}
		e, policyID, policyName, err := policy.FromScheduleLayers(row, def, defSrc)
		if err != nil || policyID == "" || e.Schedule.Trigger != "recurring" {
			continue
		}
		if len(bd.rng.PolicyIDs) > 0 && !slices.Contains(bd.rng.PolicyIDs, policyID) {
			continue
		}
		if len(bd.rng.GroupIDs) > 0 && !slices.ContainsFunc(members[row.HostID], func(g string) bool { return slices.Contains(bd.rng.GroupIDs, g) }) {
			continue
		}
		loc := location(e.Schedule.Timezone, bd.env.OrgTimezone)
		key, err := windowGroupKey(policyID, loc, e.Schedule)
		if err != nil {
			continue
		}
		g := groups[key]
		if g == nil {
			g = &windowGroup{policyID: policyID, name: policyName, sched: e.Schedule, loc: loc}
			groups[key] = g
			order = append(order, key)
		}
		g.hosts = append(g.hosts, row.HostID)
	}
	for _, g := range groups {
		sort.Strings(g.hosts)
	}
	straddling := map[windowKey]windowFlags{}
	for _, k := range order {
		g := groups[k]
		length := policy.WindowLength(g.sched)
		span := max(length, minDuration)
		for _, at := range policy.WindowOccurrences(g.sched, bd.now.Add(-span-time.Second), bd.now.Add(time.Second), g.loc, maxOccurrences) {
			if at.After(bd.now) || !at.Before(bd.rng.To) || !at.Add(length).After(bd.rng.From) {
				continue
			}
			var f windowFlags
			if !at.Add(span).Before(bd.now) {
				f |= windowCurrent
			}
			if bd.now.Before(at.Add(length)) {
				f |= windowRunning
			}
			if f != 0 {
				straddling[windowKey{g.policyID, at.Unix()}] |= f
			}
		}
	}
	kept := map[windowKey]*windowSlot{}
	h := make(windowHeap, 0, bd.q.Limit)
	for _, k := range order {
		g := groups[k]
		length := policy.WindowLength(g.sched)
		occurrences := policy.WindowOccurrences(g.sched, bd.rng.From, bd.rng.To, g.loc, maxOccurrences+1)
		if len(occurrences) > maxOccurrences {
			occurrences = occurrences[:maxOccurrences]
			bd.truncated = true
		}
		for _, at := range occurrences {
			wk := windowKey{g.policyID, at.Unix()}
			s := kept[wk]
			if s == nil {
				c := windowSlot{key: wk, start: at, current: !at.Before(bd.now) || straddling[wk]&windowCurrent != 0}
				if !bd.windowVisible(&c, straddling[wk]) {
					continue
				}
				if len(h) == bd.q.Limit {
					bd.truncated = true
					if c.current == h[0].current && c.key.start == h[0].key.start {
						bd.windowUID(&c)
					}
					if !c.before(h[0]) {
						continue
					}
					delete(kept, heap.Pop(&h).(*windowSlot).key)
				}
				bd.windowUID(&c)
				c.name, c.loc, c.end, c.groups = g.name, g.loc, at, map[string]bool{}
				s = new(windowSlot)
				*s = c
				kept[wk] = s
				heap.Push(&h, s)
			}
			if end := at.Add(length); end.After(s.end) {
				s.end = end
			}
			s.hosts += len(g.hosts)
			s.hostIDs = firstHosts(s.hostIDs, g.hosts)
			for _, hid := range g.hosts {
				for _, gid := range members[hid] {
					s.groups[gid] = true
				}
			}
		}
	}
	for _, s := range h {
		ev := Event{UID: s.uid, Kind: KindPolicyWindow, Start: s.start, End: s.end, Link: "/policies/" + s.key.policyID,
			Title:  fmt.Sprintf("Patch window: %s (%s)", policyLabel(s.name), hostsLabel(s.hosts)),
			Refs:   Refs{PolicyID: s.key.policyID, PolicyName: s.name, HostCount: s.hosts, HostIDs: s.hostIDs},
			Detail: "Window opens " + s.start.In(s.loc).Format("Mon 2 Jan 2006 15:04") + " " + s.loc.String() + "."}
		switch {
		case bd.now.Before(ev.Start):
			ev.Status = StatusScheduled
		case bd.now.Before(ev.End):
			ev.Status = StatusRunning
		default:
			ev.Status = StatusDone
		}
		for gid := range s.groups {
			ev.Refs.HostGroupIDs = append(ev.Refs.HostGroupIDs, gid)
		}
		sort.Strings(ev.Refs.HostGroupIDs)
		sort.Strings(ev.Refs.HostIDs)
		bd.add(ev)
	}
	return nil
}

type windowFlags uint8

const (
	windowCurrent windowFlags = 1 << iota
	windowRunning
)

type windowSlot struct {
	key     windowKey
	start   time.Time
	current bool
	uid     string
	name    string
	loc     *time.Location
	end     time.Time
	hosts   int
	hostIDs []string
	groups  map[string]bool
}

func (a *windowSlot) before(b *windowSlot) bool {
	if a.current != b.current {
		return a.current
	}
	if a.key.start != b.key.start {
		return (a.key.start < b.key.start) == a.current
	}
	return (a.uid < b.uid) == a.current
}

func (bd *build) windowUID(s *windowSlot) {
	if s.uid == "" {
		s.uid = bd.uid(string(KindPolicyWindow), s.key.policyID, strconv.FormatInt(s.key.start, 10))
	}
}

func (bd *build) windowVisible(s *windowSlot, f windowFlags) bool {
	status := StatusDone
	switch {
	case bd.now.Before(s.start):
		status = StatusScheduled
	case f&windowRunning != 0:
		status = StatusRunning
	}
	if len(bd.q.Statuses) > 0 && !slices.Contains(bd.q.Statuses, status) {
		return false
	}
	if len(bd.q.Hidden) == 0 {
		return true
	}
	if bd.hidesUID {
		bd.windowUID(s)
	}
	return !hidden(Event{UID: s.uid, Kind: KindPolicyWindow, Refs: Refs{PolicyID: s.key.policyID}}, bd.q.Hidden)
}

type windowHeap []*windowSlot

func (h windowHeap) Len() int           { return len(h) }
func (h windowHeap) Less(i, j int) bool { return h[j].before(h[i]) }
func (h windowHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *windowHeap) Push(x any)        { *h = append(*h, x.(*windowSlot)) }
func (h *windowHeap) Pop() any {
	old := *h
	s := old[len(old)-1]
	old[len(old)-1] = nil
	*h = old[:len(old)-1]
	return s
}

func firstHosts(have, more []string) []string {
	more = more[:min(len(more), refHostLimit)]
	if len(have) == 0 {
		return slices.Clone(more)
	}
	merged := make([]string, 0, min(len(have)+len(more), refHostLimit))
	for len(merged) < refHostLimit && (len(have) > 0 || len(more) > 0) {
		if len(more) == 0 || (len(have) > 0 && have[0] <= more[0]) {
			merged, have = append(merged, have[0]), have[1:]
		} else {
			merged, more = append(merged, more[0]), more[1:]
		}
	}
	return merged
}
