package store

import (
	"context"
	"sort"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/jackc/pgx/v5/pgtype"
)

// Attention item kinds.
const (
	AttentionKindHost     = "host"
	AttentionKindApproval = "approval"
	AttentionKindFailed   = "failed_run"
	AttentionKindAlert    = "alert"
)

// Attention reason codes.
const (
	ReasonOffline             = "offline"
	ReasonHostDownAlert       = "host_down_alert"
	ReasonFailedRun           = "failed_run"
	ReasonApprovalYours       = "approval_yours"
	ReasonApprovalWaiting     = "approval_waiting"
	ReasonSecurityUpdates     = "security_updates"
	ReasonRebootNeeded        = "reboot_needed"
	ReasonCriticalAlert       = "critical_alert"
	ReasonErrorAlert          = "error_alert"
	attentionDefaultCap       = 8
	attentionRowLimit         = 10
	attentionAlertRowLimit    = 50
	attentionStatementTimeout = 3 * time.Second
	attentionRequestTimeout   = 5 * time.Second
)

// AttentionDetailRunes is where the detail of a reason is cut, also in the middle of a word.
const AttentionDetailRunes = 120

// AttentionReason is one fact that puts an item on the list.
type AttentionReason struct {
	Code   string     `json:"code"`
	Count  *int       `json:"count,omitempty"`
	At     *time.Time `json:"at,omitempty"`
	Status string     `json:"status,omitempty"`
	By     string     `json:"by,omitempty"`
	Detail string     `json:"detail,omitempty"`
	DryRun bool       `json:"dry_run,omitempty"`
}

// AttentionItem is one ranked row of the dashboard's Needs attention list.
type AttentionItem struct {
	ID       string            `json:"id"`
	Kind     string            `json:"kind"`
	Severity string            `json:"severity"`
	Rank     int               `json:"rank"`
	Title    string            `json:"title"`
	HostID   string            `json:"host_id,omitempty"`
	RunID    string            `json:"run_id,omitempty"`
	AlertID  string            `json:"alert_id,omitempty"`
	Link     string            `json:"link"`
	Reasons  []AttentionReason `json:"reasons"`
	At       *time.Time        `json:"at,omitempty"`
	weight   int64
}

// AttentionSummary carries the facts the dashboard sentence is built from. Nil fields are not visible to the caller.
type AttentionSummary struct {
	TotalHosts             *int `json:"total_hosts,omitempty"`
	OfflineHosts           *int `json:"offline_hosts,omitempty"`
	SecurityUpdates        *int `json:"security_updates,omitempty"`
	HostsWithSecurity      *int `json:"hosts_with_security_updates,omitempty"`
	HostsNeedingUpdates    *int `json:"hosts_needing_updates,omitempty"`
	HostsAwaitingData      *int `json:"hosts_awaiting_data,omitempty"`
	HostsNeedingReboot     *int `json:"hosts_needing_reboot,omitempty"`
	FailedRuns             *int `json:"failed_runs,omitempty"`
	AwaitingApproval       *int `json:"awaiting_approval,omitempty"`
	UnacknowledgedAlerts   *int `json:"unacknowledged_alerts,omitempty"`
	UnacknowledgedCritical *int `json:"unacknowledged_critical_alerts,omitempty"`
	UnacknowledgedError    *int `json:"unacknowledged_error_alerts,omitempty"`
}

// Attention is the response of GET /dashboard/attention.
type Attention struct {
	Summary     AttentionSummary `json:"summary"`
	Items       []AttentionItem  `json:"items"`
	Total       int              `json:"total"`
	Truncated   bool             `json:"truncated"`
	GeneratedAt time.Time        `json:"generated_at"`
}

// AttentionParams says what the caller may see and how hosts are judged.
type AttentionParams struct {
	Now             time.Time
	StaleBefore     time.Time
	FailedSince     time.Time
	ConnectedAPIIDs []string
	ViewerID        string
	IncludeHosts    bool
	IncludeAlerts   bool
	// OmitPackages and OmitRuns leave out package counts and patch runs of the included hosts.
	OmitPackages bool
	OmitRuns     bool
	// GroupID limits hosts and runs, but not alerts, to one host group; empty means all hosts.
	GroupID    string
	CanApprove bool
	MustDiffer func(ctx context.Context, hostID string) bool
	Cap        int
}

// AttentionStore builds the dashboard's ranked Needs attention list.
type AttentionStore struct {
	db database.DBProvider
}

// NewAttentionStore creates an attention store.
func NewAttentionStore(db database.DBProvider) *AttentionStore {
	return &AttentionStore{db: db}
}

type attentionFacts struct {
	offline  []db.ListAttentionOfflineHostsRow
	security []db.ListAttentionSecurityHostsRow
	reboot   []db.ListAttentionRebootHostsRow
	pending  []attentionApproval
	failed   []db.ListAttentionFailedRunsRow
	alerts   []db.ListAttentionUnacknowledgedAlertsRow
}

type attentionApproval struct {
	row   db.ListAttentionPendingApprovalRunsRow
	yours bool
}

// Get returns the summary facts and the ranked, de-duplicated list for one caller, read in one read-only snapshot.
func (s *AttentionStore) Get(ctx context.Context, p AttentionParams) (*Attention, error) {
	readCtx, cancel := context.WithTimeout(ctx, attentionRequestTimeout)
	out, f, pending, err := s.read(readCtx, p)
	cancel()
	if err != nil {
		return nil, err
	}
	for _, r := range pending {
		f.pending = append(f.pending, attentionApproval{row: r, yours: p.CanApprove && !requesterBlocked(ctx, r, p)})
	}

	limit := p.Cap
	if limit <= 0 {
		limit = attentionDefaultCap
	}
	ranked := rankAttention(f)
	out.Total = len(ranked)
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	out.Items = ranked
	return out, nil
}

func capRows[T any](rows []T, limit int, truncated *bool) []T {
	if len(rows) > limit {
		*truncated = true
		return rows[:limit]
	}
	return rows
}

func (s *AttentionStore) read(ctx context.Context, p AttentionParams) (*Attention, attentionFacts, []db.ListAttentionPendingApprovalRunsRow, error) {
	var f attentionFacts
	tx, err := s.db.DB(ctx).BeginRepeatableRead(ctx, attentionStatementTimeout, "SET TRANSACTION READ ONLY", "SET LOCAL jit = off")
	if err != nil {
		return nil, f, nil, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := s.db.DB(ctx).Queries.WithTx(tx)

	connected := p.ConnectedAPIIDs
	if connected == nil {
		connected = []string{}
	}
	out := &Attention{Items: []AttentionItem{}, GeneratedAt: p.Now}
	var pending []db.ListAttentionPendingApprovalRunsRow
	truncated := false

	if p.IncludeAlerts {
		counts, err := q.CountUnacknowledgedAlerts(ctx)
		if err != nil {
			return nil, f, nil, err
		}
		out.Summary.UnacknowledgedAlerts = intPtr(int(counts.Unacknowledged))
		out.Summary.UnacknowledgedCritical = intPtr(int(counts.Critical))
		out.Summary.UnacknowledgedError = intPtr(int(counts.Error))
		if f.alerts, err = q.ListAttentionUnacknowledgedAlerts(ctx, attentionAlertRowLimit+1); err != nil {
			return nil, f, nil, err
		}
		f.alerts = capRows(f.alerts, attentionAlertRowLimit, &truncated)
	}

	if p.IncludeHosts {
		counts, err := q.CountAttentionHosts(ctx, db.CountAttentionHostsParams{
			StaleBefore: pgtime.From(p.StaleBefore), ConnectedApiIds: connected, IncludeAlerts: p.IncludeAlerts, GroupID: p.GroupID,
		})
		if err != nil {
			return nil, f, nil, err
		}
		out.Summary.TotalHosts = intPtr(int(counts.TotalHosts))
		out.Summary.OfflineHosts = intPtr(int(counts.OfflineHosts))
		out.Summary.HostsNeedingReboot = intPtr(int(counts.RebootHosts))
		if !p.OmitPackages {
			out.Summary.HostsNeedingUpdates = intPtr(int(counts.HostsNeedingUpdates))
			out.Summary.HostsAwaitingData = intPtr(int(counts.HostsAwaitingData))
			out.Summary.HostsWithSecurity = intPtr(int(counts.SecurityHosts))
			out.Summary.SecurityUpdates = intPtr(int(counts.SecurityUpdates))
		}

		if f.offline, err = q.ListAttentionOfflineHosts(ctx, db.ListAttentionOfflineHostsParams{
			StaleBefore: pgtime.From(p.StaleBefore), ConnectedApiIds: connected, IncludeAlerts: p.IncludeAlerts, GroupID: p.GroupID, RowLimit: attentionRowLimit + 1,
		}); err != nil {
			return nil, f, nil, err
		}
		f.offline = capRows(f.offline, attentionRowLimit, &truncated)
		if !p.OmitPackages {
			if f.security, err = q.ListAttentionSecurityHosts(ctx, db.ListAttentionSecurityHostsParams{GroupID: p.GroupID, RowLimit: attentionRowLimit + 1}); err != nil {
				return nil, f, nil, err
			}
			f.security = capRows(f.security, attentionRowLimit, &truncated)
		}
		if f.reboot, err = q.ListAttentionRebootHosts(ctx, db.ListAttentionRebootHostsParams{GroupID: p.GroupID, RowLimit: attentionRowLimit + 1}); err != nil {
			return nil, f, nil, err
		}
		f.reboot = capRows(f.reboot, attentionRowLimit, &truncated)

	}

	if p.IncludeHosts && !p.OmitRuns {
		now := pgtime.From(p.Now)
		runs, err := q.CountAttentionRuns(ctx, db.CountAttentionRunsParams{Now: now, FailedSince: pgtime.From(p.FailedSince), GroupID: p.GroupID})
		if err != nil {
			return nil, f, nil, err
		}
		out.Summary.FailedRuns = intPtr(int(runs.FailedRecent))
		out.Summary.AwaitingApproval = intPtr(int(runs.PendingApproval))
		if f.failed, err = q.ListAttentionFailedRuns(ctx, db.ListAttentionFailedRunsParams{FailedSince: pgtime.From(p.FailedSince), GroupID: p.GroupID, RowLimit: attentionRowLimit + 1}); err != nil {
			return nil, f, nil, err
		}
		f.failed = capRows(f.failed, attentionRowLimit, &truncated)
		if pending, err = q.ListAttentionPendingApprovalRuns(ctx, db.ListAttentionPendingApprovalRunsParams{Now: now, GroupID: p.GroupID, RowLimit: attentionRowLimit + 1}); err != nil {
			return nil, f, nil, err
		}
		pending = capRows(pending, attentionRowLimit, &truncated)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, f, nil, err
	}
	out.Truncated = truncated
	return out, f, pending, nil
}

func requesterBlocked(ctx context.Context, r db.ListAttentionPendingApprovalRunsRow, p AttentionParams) bool {
	requester := ""
	if r.TriggeredByUserID != nil && *r.TriggeredByUserID != "" {
		requester = *r.TriggeredByUserID
	} else if r.RequestedByUserIDSnapshot != nil {
		requester = *r.RequestedByUserIDSnapshot
	}
	if requester == "" || p.ViewerID == "" || requester != p.ViewerID {
		return false
	}
	if r.ApprovalRequiredByPolicy != nil && *r.ApprovalRequiredByPolicy {
		return true
	}
	return p.MustDiffer != nil && p.MustDiffer(ctx, r.HostID)
}

func intPtr(v int) *int { return &v }

func attentionHostName(friendly string, hostname *string) string {
	if friendly != "" {
		return friendly
	}
	if hostname != nil {
		return *hostname
	}
	return ""
}

func rankAttention(f attentionFacts) []AttentionItem {
	var items []AttentionItem
	absorbed := map[string]bool{}

	downAlerts := map[string][]string{}
	failedAlerts := map[string][]string{}
	for _, a := range f.alerts {
		if a.HostID == "" {
			continue
		}
		switch a.Type {
		case "host_down":
			downAlerts[a.HostID] = append(downAlerts[a.HostID], a.ID)
		case "patch_run_failed":
			failedAlerts[a.HostID] = append(failedAlerts[a.HostID], a.ID)
		}
	}

	for _, h := range f.offline {
		reasons := []AttentionReason{{Code: ReasonOffline, At: tsPtr(h.LastUpdate)}}
		rank := 90
		if h.DownAlert {
			rank = 100
			reasons = append(reasons, AttentionReason{Code: ReasonHostDownAlert})
		}
		for _, id := range downAlerts[h.ID] {
			absorbed[id] = true
		}
		items = append(items, AttentionItem{
			ID: "host-" + h.ID, Kind: AttentionKindHost, Severity: "critical", Rank: rank,
			Title: attentionHostName(h.FriendlyName, h.Hostname), HostID: h.ID, Link: "/hosts/" + h.ID,
			Reasons: reasons, At: tsPtr(h.LastUpdate),
		})
	}

	for _, r := range f.failed {
		reason := AttentionReason{Code: ReasonFailedRun, At: tsPtr(r.FinishedAt), Status: r.Status, DryRun: r.DryRun}
		items = append(items, AttentionItem{
			ID: "run-" + r.ID, Kind: AttentionKindFailed, Severity: "error", Rank: 65,
			Title: attentionHostName(r.FriendlyName, r.Hostname), HostID: r.HostID, RunID: r.ID,
			Link: "/patching/runs/" + r.ID, Reasons: []AttentionReason{reason}, At: tsPtr(r.FinishedAt),
			weight: unixOf(r.FinishedAt),
		})
		for _, id := range failedAlerts[r.HostID] {
			absorbed[id] = true
		}
	}

	for _, a := range f.pending {
		code, rank, sev := ReasonApprovalWaiting, 30, "info"
		if a.yours {
			code, rank, sev = ReasonApprovalYours, 80, "warning"
		}
		items = append(items, AttentionItem{
			ID: "run-" + a.row.ID, Kind: AttentionKindApproval, Severity: sev, Rank: rank,
			Title: attentionHostName(a.row.FriendlyName, a.row.Hostname), HostID: a.row.HostID, RunID: a.row.ID,
			Link:    "/patching/runs/" + a.row.ID,
			Reasons: []AttentionReason{{Code: code, At: tsPtr(a.row.CreatedAt), By: a.row.RequestedByUsername}},
			At:      tsPtr(a.row.CreatedAt), weight: unixOf(a.row.CreatedAt),
		})
	}

	for _, h := range f.security {
		n := int(h.SecurityCount)
		items = append(items, AttentionItem{
			ID: "host-" + h.ID, Kind: AttentionKindHost, Severity: "error", Rank: 50,
			Title: attentionHostName(h.FriendlyName, h.Hostname), HostID: h.ID, Link: "/hosts/" + h.ID,
			Reasons: []AttentionReason{{Code: ReasonSecurityUpdates, Count: &n}}, weight: int64(n),
		})
	}

	for _, h := range f.reboot {
		reason := AttentionReason{Code: ReasonRebootNeeded}
		if h.RebootReason != nil {
			reason.Detail = truncateRunes(*h.RebootReason, AttentionDetailRunes)
		}
		items = append(items, AttentionItem{
			ID: "host-" + h.ID, Kind: AttentionKindHost, Severity: "warning", Rank: 40,
			Title: attentionHostName(h.FriendlyName, h.Hostname), HostID: h.ID, Link: "/hosts/" + h.ID,
			Reasons: []AttentionReason{reason},
		})
	}

	for _, a := range f.alerts {
		if absorbed[a.ID] {
			continue
		}
		code, rank, sev := ReasonErrorAlert, 70, "error"
		if a.Severity == "critical" {
			code, rank, sev = ReasonCriticalAlert, 95, "critical"
		}
		items = append(items, AttentionItem{
			ID: "alert-" + a.ID, Kind: AttentionKindAlert, Severity: sev, Rank: rank,
			Title: truncateRunes(a.Title, 120), AlertID: a.ID, Link: "/reporting?tab=alerts&status=unacknowledged&severity=" + a.Severity,
			Reasons: []AttentionReason{{Code: code, At: tsPtr(a.CreatedAt)}}, At: tsPtr(a.CreatedAt),
			weight: unixOf(a.CreatedAt),
		})
	}

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Rank != items[j].Rank {
			return items[i].Rank > items[j].Rank
		}
		if items[i].weight != items[j].weight {
			return items[i].weight > items[j].weight
		}
		return items[i].Title < items[j].Title
	})

	return foldAttentionByHost(items)
}

func foldAttentionByHost(ranked []AttentionItem) []AttentionItem {
	out := make([]AttentionItem, 0, len(ranked))
	row := map[string]int{}
	seen := map[string]bool{}
	for _, it := range ranked {
		if it.HostID == "" {
			if !seen[it.ID] {
				seen[it.ID] = true
				out = append(out, it)
			}
			continue
		}
		if i, ok := row[it.HostID]; ok {
			for _, r := range it.Reasons {
				if !hasReason(out[i].Reasons, r.Code) {
					out[i].Reasons = append(out[i].Reasons, r)
				}
			}
			continue
		}
		row[it.HostID] = len(out)
		out = append(out, it)
	}
	return out
}

func hasReason(rs []AttentionReason, code string) bool {
	for _, r := range rs {
		if r.Code == code {
			return true
		}
	}
	return false
}

func unixOf(t pgtype.Timestamp) int64 {
	if !t.Valid {
		return 0
	}
	return t.Time.Unix()
}
