package store

import (
	"context"
	"errors"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type CalendarBuildState struct {
	BuiltFrom, BuiltThrough time.Time
	LastFullBuildAt         time.Time
	MaxWindow               time.Duration
	OrgTimezone             string
	Version                 int64
	Pending                 bool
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

func emptyIfNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (s *CalendarStore) BuildState(ctx context.Context) (*CalendarBuildState, error) {
	r, err := s.q(ctx).GetCalendarBuildState(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &CalendarBuildState{BuiltFrom: r.BuiltFrom.Time.UTC(), BuiltThrough: r.BuiltThrough.Time.UTC(), LastFullBuildAt: r.LastFullBuildAt.Time.UTC(),
		MaxWindow: time.Duration(r.MaxWindowMinutes) * time.Minute, OrgTimezone: r.OrgTimezone, Version: r.Version, Pending: r.Pending}, nil
}

func (s *CalendarStore) HasChanges(ctx context.Context) (bool, error) {
	return s.q(ctx).CalendarHasChanges(ctx)
}

func (s *CalendarStore) WindowSetIDs(ctx context.Context, policyIDs, hiddenPolicies, groupIDs []string) ([]string, error) {
	ids, err := s.q(ctx).CalendarWindowSetIDs(ctx, db.CalendarWindowSetIDsParams{PolicyIds: policyIDs, HiddenPolicies: emptyIfNil(hiddenPolicies), GroupIds: groupIDs})
	return emptyIfNil(ids), err
}

func (s *CalendarStore) WindowRows(ctx context.Context, p CalendarWindowScan) ([]CalendarWindowOccurrence, error) {
	if p.Desc {
		rows, err := s.q(ctx).CalendarWindowRowsDesc(ctx, db.CalendarWindowRowsDescParams{LowAt: pgtime.From(p.Low), HighAt: pgtime.From(p.High), FromAt: pgtime.From(p.From),
			AfterAt: pgtime.From(p.AfterStart), AfterSource: p.AfterPolicy, AfterSet: p.AfterSet, SetIds: p.SetIDs, MaxRows: p.MaxRows})
		if err != nil {
			return nil, err
		}
		out := make([]CalendarWindowOccurrence, len(rows))
		for i, r := range rows {
			out[i] = CalendarWindowOccurrence{PolicyID: r.PolicyID, SetID: r.SetID, Start: r.StartsAt.Time.UTC(), ActiveUntil: r.ActiveUntil.Time.UTC(), End: r.EndsAt.Time.UTC()}
		}
		return out, nil
	}
	rows, err := s.q(ctx).CalendarWindowRowsAsc(ctx, db.CalendarWindowRowsAscParams{LowAt: pgtime.From(p.Low), HighAt: pgtime.From(p.High), FromAt: pgtime.From(p.From),
		AfterAt: pgtime.From(p.AfterStart), AfterSource: p.AfterPolicy, AfterSet: p.AfterSet, SetIds: p.SetIDs, MaxRows: p.MaxRows})
	if err != nil {
		return nil, err
	}
	out := make([]CalendarWindowOccurrence, len(rows))
	for i, r := range rows {
		out[i] = CalendarWindowOccurrence{PolicyID: r.PolicyID, SetID: r.SetID, Start: r.StartsAt.Time.UTC(), ActiveUntil: r.ActiveUntil.Time.UTC(), End: r.EndsAt.Time.UTC()}
	}
	return out, nil
}

func (s *CalendarStore) WindowSets(ctx context.Context, ids, groupIDs []string) (map[string]CalendarWindowSet, error) {
	out := make(map[string]CalendarWindowSet, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.q(ctx).CalendarWindowSets(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.ID] = CalendarWindowSet{PolicyName: r.PolicyName, Timezone: r.Timezone, FirstHostID: r.FirstHostID, HostCount: int(r.HostCount), HostIDs: r.HostIds, GroupIDs: r.GroupIds}
	}
	if len(groupIDs) == 0 {
		return out, nil
	}
	filtered, err := s.q(ctx).CalendarWindowSetsInGroups(ctx, db.CalendarWindowSetsInGroupsParams{SetIds: ids, GroupIds: groupIDs})
	if err != nil {
		return nil, err
	}
	for id, set := range out {
		set.HostCount, set.HostIDs, set.GroupIDs = 0, nil, nil
		out[id] = set
	}
	for _, r := range filtered {
		set := out[r.ID]
		set.HostCount, set.HostIDs, set.GroupIDs, set.FirstHostID = int(r.HostCount), r.HostIds, r.GroupIds, r.FirstHostID
		out[r.ID] = set
	}
	return out, nil
}

func (s *CalendarStore) ReportOccurrences(ctx context.Context, r CalendarRange, perReport int32) ([]db.CalendarReportOccurrencesRow, error) {
	return s.q(ctx).CalendarReportOccurrences(ctx, db.CalendarReportOccurrencesParams{PerReport: perReport, MaxRows: r.MaxRows,
		ToAt: pgtime.From(r.To), FromAt: pgtime.From(r.From), NowAt: r.nowAt()})
}

func (s *CalendarStore) ReportCoverageShort(ctx context.Context, to time.Time) (bool, error) {
	return s.q(ctx).CalendarReportCoverageShort(ctx, pgtime.From(to))
}

type CalendarRebuildTx struct {
	tx pgx.Tx
	q  *db.Queries
}

const calendarRebuildStatementTimeout = 10 * time.Minute

func (s *CalendarStore) Rebuild(ctx context.Context, fn func(*CalendarRebuildTx) error) error {
	var err error
	for attempt := 0; attempt < 4; attempt++ {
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
	return errors.As(err, &pgErr) && (pgErr.Code == "40001" || pgErr.Code == "40P01" || pgErr.Code == "23505")
}

func (s *CalendarStore) rebuildOnce(ctx context.Context, fn func(*CalendarRebuildTx) error) error {
	tx, err := s.db.DB(ctx).BeginRepeatableRead(ctx, calendarRebuildStatementTimeout)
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
	r, err := t.q.GetCalendarBuildState(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &CalendarBuildState{BuiltFrom: r.BuiltFrom.Time.UTC(), BuiltThrough: r.BuiltThrough.Time.UTC(), LastFullBuildAt: r.LastFullBuildAt.Time.UTC(),
		MaxWindow: time.Duration(r.MaxWindowMinutes) * time.Minute, OrgTimezone: r.OrgTimezone, Version: r.Version, Pending: r.Pending}, nil
}

func (t *CalendarRebuildTx) ChangeScopes(ctx context.Context) ([]db.ListCalendarChangeScopesRow, error) {
	return t.q.ListCalendarChangeScopes(ctx)
}

func (t *CalendarRebuildTx) ClearChanges(ctx context.Context) error {
	return t.q.DeleteCalendarChanges(ctx)
}

func (t *CalendarRebuildTx) SaveState(ctx context.Context, st CalendarBuildState) error {
	return t.q.SaveCalendarBuildState(ctx, db.SaveCalendarBuildStateParams{BuiltFrom: pgtime.From(st.BuiltFrom), BuiltThrough: pgtime.From(st.BuiltThrough),
		MaxWindowMinutes: int32(st.MaxWindow / time.Minute), OrgTimezone: st.OrgTimezone, LastFullBuildAt: pgtime.From(st.LastFullBuildAt)})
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

func (t *CalendarRebuildTx) ReportSchedules(ctx context.Context, reportID *string) ([]db.ListCalendarReportSchedulesRow, error) {
	return t.q.ListCalendarReportSchedules(ctx, reportID)
}

func (t *CalendarRebuildTx) DeleteWindows(ctx context.Context, policyID *string) error {
	if err := t.q.DeleteCalendarWindowOccurrences(ctx, policyID); err != nil {
		return err
	}
	return t.q.DeleteCalendarWindowSets(ctx, policyID)
}

func (t *CalendarRebuildTx) DeleteReports(ctx context.Context, reportID *string) error {
	return t.q.DeleteCalendarReportOccurrences(ctx, reportID)
}

func (t *CalendarRebuildTx) CopyWindowSets(ctx context.Context, src pgx.CopyFromSource) (int64, error) {
	return t.tx.CopyFrom(ctx, pgx.Identifier{"calendar_window_sets"},
		[]string{"id", "policy_id", "policy_name", "timezone", "first_host_id", "host_count", "host_ids", "group_ids"}, src)
}

func (t *CalendarRebuildTx) CopyWindowSetHosts(ctx context.Context, src pgx.CopyFromSource) (int64, error) {
	return t.tx.CopyFrom(ctx, pgx.Identifier{"calendar_window_set_hosts"}, []string{"set_id", "host_id"}, src)
}

func (t *CalendarRebuildTx) CopyOccurrences(ctx context.Context, src pgx.CopyFromSource) (int64, error) {
	return t.tx.CopyFrom(ctx, pgx.Identifier{"calendar_occurrences"},
		[]string{"kind", "source_id", "set_id", "starts_at", "active_until", "ends_at", "capped"}, src)
}
