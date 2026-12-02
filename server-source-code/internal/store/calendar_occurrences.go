package store

import (
	"context"
	"errors"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

type CalendarBuildState struct {
	BuiltFrom, BuiltThrough time.Time
	LastFullBuildAt         time.Time
	MaxWindow               time.Duration
	OrgTimezone             string
	WindowsCapped           bool
	BudgetAt                time.Time
	BudgetTokens            int64
	TZExemptAt              time.Time
	Version                 int64
	PendingWindows          bool
	PendingReports          bool
	OldestPending           time.Time
}

type CalendarWindowScan struct {
	Low, High, From time.Time
	SetIDs          []string
	Desc            bool
	AfterStart      time.Time
	AfterPolicy     string
	AfterSet        string
	MaxRows         int32
}

type CalendarWindowOccurrence struct {
	PolicyID, SetID         string
	Start, ActiveUntil, End time.Time
}

type CalendarWindowSet struct {
	PolicyName  string
	Timezone    string
	FirstHostID string
	HostCount   int
	HostIDs     []string
	GroupIDs    []string
}

type CalendarStoredSet struct {
	ID, PolicyID, PolicyName, Timezone, FirstHostID string
	Timing                                          []byte
	HostCount                                       int
	HostIDs, GroupIDs                               []string
}

func emptyIfNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func buildState(ctx context.Context, q *db.Queries) (*CalendarBuildState, error) {
	r, err := q.GetCalendarBuildState(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st := &CalendarBuildState{BuiltFrom: r.BuiltFrom.Time.UTC(), BuiltThrough: r.BuiltThrough.Time.UTC(), LastFullBuildAt: r.LastFullBuildAt.Time.UTC(),
		MaxWindow: time.Duration(r.MaxWindowMinutes) * time.Minute, OrgTimezone: r.OrgTimezone, WindowsCapped: r.WindowsCapped, Version: r.Version,
		PendingWindows: r.PendingWindows, PendingReports: r.PendingReports}
	if r.OldestPending.Valid {
		st.OldestPending = r.OldestPending.Time.UTC()
	}
	if r.BudgetAt.Valid {
		st.BudgetAt = r.BudgetAt.Time.UTC()
	}
	if r.TzExemptAt.Valid {
		st.TZExemptAt = r.TzExemptAt.Time.UTC()
	}
	st.BudgetTokens = r.BudgetTokens
	return st, nil
}

func (s *CalendarStore) BuildState(ctx context.Context) (*CalendarBuildState, error) {
	return buildState(ctx, s.q(ctx))
}

type CalendarSnapshot struct {
	tx pgx.Tx
	q  *db.Queries
}

func (s *CalendarStore) Snapshot(ctx context.Context) (*CalendarSnapshot, error) {
	tx, err := s.db.DB(ctx).BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	return &CalendarSnapshot{tx: tx, q: s.q(ctx).WithTx(tx)}, nil
}

func (r *CalendarSnapshot) Close(ctx context.Context) {
	_ = r.tx.Rollback(context.WithoutCancel(ctx))
}

func (r *CalendarSnapshot) BuildState(ctx context.Context) (*CalendarBuildState, error) {
	return buildState(ctx, r.q)
}

func (r *CalendarSnapshot) WindowSetIDs(ctx context.Context, policyIDs, hiddenPolicies, groupIDs []string) ([]string, error) {
	ids, err := r.q.CalendarWindowSetIDs(ctx, db.CalendarWindowSetIDsParams{PolicyIds: policyIDs, HiddenPolicies: emptyIfNil(hiddenPolicies), GroupIds: groupIDs})
	return emptyIfNil(ids), err
}

func (r *CalendarSnapshot) WindowRows(ctx context.Context, p CalendarWindowScan) ([]CalendarWindowOccurrence, error) {
	if p.Desc {
		rows, err := r.q.CalendarWindowRowsDesc(ctx, db.CalendarWindowRowsDescParams{LowAt: pgtime.From(p.Low), HighAt: pgtime.From(p.High), FromAt: pgtime.From(p.From),
			AfterAt: pgtime.From(p.AfterStart), AfterSource: p.AfterPolicy, AfterSet: p.AfterSet, SetIds: p.SetIDs, MaxRows: p.MaxRows})
		if err != nil {
			return nil, err
		}
		out := make([]CalendarWindowOccurrence, len(rows))
		for i, w := range rows {
			out[i] = CalendarWindowOccurrence{PolicyID: w.PolicyID, SetID: w.SetID, Start: w.StartsAt.Time.UTC(), ActiveUntil: w.ActiveUntil.Time.UTC(), End: w.EndsAt.Time.UTC()}
		}
		return out, nil
	}
	rows, err := r.q.CalendarWindowRowsAsc(ctx, db.CalendarWindowRowsAscParams{LowAt: pgtime.From(p.Low), HighAt: pgtime.From(p.High), FromAt: pgtime.From(p.From),
		AfterAt: pgtime.From(p.AfterStart), AfterSource: p.AfterPolicy, AfterSet: p.AfterSet, SetIds: p.SetIDs, MaxRows: p.MaxRows})
	if err != nil {
		return nil, err
	}
	out := make([]CalendarWindowOccurrence, len(rows))
	for i, w := range rows {
		out[i] = CalendarWindowOccurrence{PolicyID: w.PolicyID, SetID: w.SetID, Start: w.StartsAt.Time.UTC(), ActiveUntil: w.ActiveUntil.Time.UTC(), End: w.EndsAt.Time.UTC()}
	}
	return out, nil
}

func (r *CalendarSnapshot) WindowSets(ctx context.Context, ids, groupIDs []string) (map[string]CalendarWindowSet, error) {
	out := make(map[string]CalendarWindowSet, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.q.CalendarWindowSets(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, w := range rows {
		out[w.ID] = CalendarWindowSet{PolicyName: w.PolicyName, Timezone: w.Timezone, FirstHostID: w.FirstHostID, HostCount: int(w.HostCount), HostIDs: w.HostIds, GroupIDs: w.GroupIds}
	}
	if len(groupIDs) == 0 {
		return out, nil
	}
	filtered, err := r.q.CalendarWindowSetsInGroups(ctx, db.CalendarWindowSetsInGroupsParams{SetIds: ids, GroupIds: groupIDs})
	if err != nil {
		return nil, err
	}
	for id, set := range out {
		set.HostCount, set.HostIDs, set.GroupIDs = 0, nil, nil
		out[id] = set
	}
	for _, w := range filtered {
		set := out[w.ID]
		set.HostCount, set.HostIDs, set.GroupIDs, set.FirstHostID = int(w.HostCount), w.HostIds, w.GroupIds, w.FirstHostID
		out[w.ID] = set
	}
	return out, nil
}

func (r *CalendarSnapshot) ReportOccurrences(ctx context.Context, rng CalendarRange, perReport int32) ([]db.CalendarReportOccurrencesRow, error) {
	return r.q.CalendarReportOccurrences(ctx, db.CalendarReportOccurrencesParams{PerReport: perReport, MaxRows: rng.MaxRows,
		ToAt: pgtime.From(rng.To), FromAt: pgtime.From(rng.From), NowAt: rng.nowAt()})
}

func (r *CalendarSnapshot) ScheduledReports(ctx context.Context, rng CalendarRange) ([]db.CalendarScheduledReportsRow, error) {
	return r.q.CalendarScheduledReports(ctx, db.CalendarScheduledReportsParams{MaxRows: rng.MaxRows, FromAt: pgtime.From(rng.From), ToAt: pgtime.From(rng.To)})
}

func (r *CalendarSnapshot) ReportCoverageShort(ctx context.Context, to time.Time) (bool, error) {
	return r.q.CalendarReportCoverageShort(ctx, pgtime.From(to))
}

type CalendarRebuildTx struct {
	tx pgx.Tx
	q  *db.Queries
}

const calendarRebuildStatementTimeout = 10 * time.Minute

var ErrCalendarRebuildBusy = errors.New("calendar rebuild already running for this context")

func (s *CalendarStore) Rebuild(ctx context.Context, fn func(*CalendarRebuildTx) error) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		if err = s.rebuildOnce(ctx, fn); !lostRebuildRace(err) {
			return err
		}
	}
	return err
}

func lostRebuildRace(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "40001" || pgErr.Code == "40P01")
}

func (s *CalendarStore) rebuildOnce(ctx context.Context, fn func(*CalendarRebuildTx) error) error {
	tx, err := s.db.DB(ctx).BeginRepeatableRead(ctx, calendarRebuildStatementTimeout, "LOCK TABLE calendar_build_state IN SHARE ROW EXCLUSIVE MODE NOWAIT")
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "55P03" {
		return ErrCalendarRebuildBusy
	}
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(&CalendarRebuildTx{tx: tx, q: s.q(ctx).WithTx(tx)}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (t *CalendarRebuildTx) State(ctx context.Context) (*CalendarBuildState, error) {
	return buildState(ctx, t.q)
}

func (t *CalendarRebuildTx) SettingsTimezone(ctx context.Context) (*string, error) {
	tz, err := t.q.CalendarSettingsTimezone(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return tz, err
}

func (t *CalendarRebuildTx) ChangeScopes(ctx context.Context) ([]db.ListCalendarChangeScopesRow, error) {
	return t.q.ListCalendarChangeScopes(ctx)
}

func (t *CalendarRebuildTx) ClearChanges(ctx context.Context) error {
	return t.q.DeleteCalendarChanges(ctx)
}

func (t *CalendarRebuildTx) SaveState(ctx context.Context, st CalendarBuildState) error {
	p := db.SaveCalendarBuildStateParams{BuiltFrom: pgtime.From(st.BuiltFrom), BuiltThrough: pgtime.From(st.BuiltThrough),
		MaxWindowMinutes: int32(st.MaxWindow / time.Minute), OrgTimezone: st.OrgTimezone, WindowsCapped: st.WindowsCapped, LastFullBuildAt: pgtime.From(st.LastFullBuildAt)}
	if !st.BudgetAt.IsZero() {
		p.BudgetAt = pgtime.From(st.BudgetAt)
	}
	if !st.TZExemptAt.IsZero() {
		p.TzExemptAt = pgtime.From(st.TZExemptAt)
	}
	p.BudgetTokens = st.BudgetTokens
	return t.q.SaveCalendarBuildState(ctx, p)
}

func (t *CalendarRebuildTx) ScheduleLayers(ctx context.Context) ([]db.ListPolicyScheduleLayersRow, error) {
	return t.q.ListPolicyScheduleLayers(ctx, nil)
}

func (t *CalendarRebuildTx) DefaultPolicySettings(ctx context.Context) (*db.GetDefaultPolicySettingsRow, error) {
	row, err := t.q.GetDefaultPolicySettings(ctx)
	return nilIfNoRows(&row, err)
}

func (t *CalendarRebuildTx) HostGroupMemberships(ctx context.Context) (map[string][]string, error) {
	rows, err := t.q.CalendarHostGroupMemberships(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]string, len(rows))
	for _, r := range rows {
		out[r.HostID] = append(out[r.HostID], r.HostGroupID)
	}
	return out, nil
}

func (t *CalendarRebuildTx) StoredSets(ctx context.Context) (map[string]CalendarStoredSet, error) {
	rows, err := t.q.ListCalendarWindowSetsAll(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]CalendarStoredSet, len(rows))
	for _, r := range rows {
		out[r.ID] = CalendarStoredSet{ID: r.ID, PolicyID: r.PolicyID, PolicyName: r.PolicyName, Timezone: r.Timezone, Timing: r.Timing, FirstHostID: r.FirstHostID,
			HostCount: int(r.HostCount), HostIDs: r.HostIds, GroupIDs: r.GroupIds}
	}
	return out, nil
}

func (t *CalendarRebuildTx) StoredSetHosts(ctx context.Context) (map[string][]string, error) {
	rows, err := t.q.ListCalendarWindowSetHosts(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, r := range rows {
		out[r.SetID] = append(out[r.SetID], r.HostID)
	}
	return out, nil
}

func (t *CalendarRebuildTx) DeleteAllWindows(ctx context.Context) error {
	if err := t.q.DeleteCalendarWindowOccurrences(ctx, nil); err != nil {
		return err
	}
	return t.q.DeleteCalendarWindowSets(ctx, nil)
}

func (t *CalendarRebuildTx) DeleteSetWindows(ctx context.Context, policyID, setID string, starts []time.Time) error {
	if len(starts) == 0 {
		return nil
	}
	ts := make([]pgtype.Timestamp, len(starts))
	for i, at := range starts {
		ts[i] = pgtime.From(at)
	}
	return t.q.DeleteCalendarWindowOccurrencesForSet(ctx, db.DeleteCalendarWindowOccurrencesForSetParams{Starts: ts, PolicyID: policyID, SetID: setID})
}

func (t *CalendarRebuildTx) DeleteWindowsOfSets(ctx context.Context, setIDs []string) error {
	return t.q.DeleteCalendarWindowOccurrencesForSets(ctx, setIDs)
}

func (t *CalendarRebuildTx) DeleteSetRows(ctx context.Context, setIDs []string) error {
	if len(setIDs) == 0 {
		return nil
	}
	return t.q.DeleteCalendarWindowSetsByID(ctx, setIDs)
}

func (t *CalendarRebuildTx) DeleteOrphanWindows(ctx context.Context) error {
	return t.q.DeleteCalendarOrphanWindows(ctx)
}

func (t *CalendarRebuildTx) UpdateSet(ctx context.Context, s CalendarStoredSet) error {
	return t.q.UpdateCalendarWindowSet(ctx, db.UpdateCalendarWindowSetParams{ID: s.ID, PolicyName: s.PolicyName, Timezone: s.Timezone, FirstHostID: s.FirstHostID,
		HostCount: int32(s.HostCount), HostIds: emptyIfNil(s.HostIDs), GroupIds: emptyIfNil(s.GroupIDs)})
}

func (t *CalendarRebuildTx) DeleteSetHosts(ctx context.Context, setIDs, hostIDs []string) error {
	if len(hostIDs) == 0 {
		return nil
	}
	pairs := make([]string, len(hostIDs))
	for i := range hostIDs {
		pairs[i] = setIDs[i] + "\x1f" + hostIDs[i]
	}
	return t.q.DeleteCalendarWindowSetHostPairs(ctx, db.DeleteCalendarWindowSetHostPairsParams{HostIds: hostIDs, Pairs: pairs})
}

func (t *CalendarRebuildTx) PruneWindows(ctx context.Context, before, after time.Time) error {
	return t.q.PruneCalendarWindowOccurrences(ctx, db.PruneCalendarWindowOccurrencesParams{BeforeAt: pgtime.From(before), AfterAt: pgtime.From(after)})
}

func (t *CalendarRebuildTx) ReportSchedules(ctx context.Context, reportID *string) ([]db.ListCalendarReportSchedulesRow, error) {
	return t.q.ListCalendarReportSchedules(ctx, reportID)
}

func (t *CalendarRebuildTx) DeleteReports(ctx context.Context, reportID *string) error {
	return t.q.DeleteCalendarReportOccurrences(ctx, reportID)
}

func (t *CalendarRebuildTx) CopyWindowSets(ctx context.Context, src pgx.CopyFromSource) (int64, error) {
	return t.tx.CopyFrom(ctx, pgx.Identifier{"calendar_window_sets"},
		[]string{"id", "policy_id", "policy_name", "timezone", "timing", "first_host_id", "host_count", "host_ids", "group_ids"}, src)
}

func (t *CalendarRebuildTx) CopyWindowSetHosts(ctx context.Context, src pgx.CopyFromSource) (int64, error) {
	return t.tx.CopyFrom(ctx, pgx.Identifier{"calendar_window_set_hosts"}, []string{"set_id", "host_id"}, src)
}

func (t *CalendarRebuildTx) CopyOccurrences(ctx context.Context, src pgx.CopyFromSource) (int64, error) {
	return t.tx.CopyFrom(ctx, pgx.Identifier{"calendar_occurrences"},
		[]string{"kind", "source_id", "set_id", "starts_at", "active_until", "ends_at", "capped"}, src)
}
