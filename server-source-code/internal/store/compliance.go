package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// ComplianceStore provides compliance data access.
type ComplianceStore struct {
	db database.DBProvider
}

// NewComplianceStore creates a new compliance store.
func NewComplianceStore(db database.DBProvider) *ComplianceStore {
	return &ComplianceStore{db: db}
}

// Valid result statuses and severities (match legacy)
var (
	ValidResultStatuses = []string{"pass", "fail", "warn", "skip", "notapplicable", "skipped", "error"}
	ValidSeverities     = []string{"low", "medium", "high", "critical", "unknown"}
	ValidProfileTypes   = []string{"openscap", "docker-bench", "oscap-docker", BenchmarkMSCP, BenchmarkWindows, "all"}
)

// IsOSBenchmarkProfileType reports whether scans of this type are governed by the
// compliance_openscap_enabled toggle.
func IsOSBenchmarkProfileType(t string) bool {
	return t == BenchmarkOpenSCAP || t == BenchmarkMSCP || t == BenchmarkWindows
}

// Status priority for deduplication: fail > warn > pass > skip > notapplicable > error
var statusPriority = map[string]int{
	"fail": 6, "failed": 6, "failure": 6,
	"warn": 5, "warning": 5, "warned": 5,
	"pass": 4, "passed": 4,
	"skip": 3, "skipped": 3,
	"notapplicable": 2, "not_applicable": 2, "na": 2,
	"error": 1,
}

func normalizeResultStatus(s string) string {
	if s == "" {
		return s
	}
	switch s {
	case "fail", "failed", "failure":
		return "fail"
	case "pass", "passed":
		return "pass"
	case "warn", "warning", "warned":
		return "warn"
	case "skip", "skipped":
		return "skip"
	case "notapplicable", "not_applicable", "na":
		return "notapplicable"
	case "error":
		return "error"
	}
	return s
}

// ListProfiles returns all compliance profiles.
func (s *ComplianceStore) ListProfiles(ctx context.Context) ([]models.ComplianceProfile, error) {
	d := s.db.DB(ctx)
	rows, err := d.Queries.ListComplianceProfiles(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]models.ComplianceProfile, len(rows))
	for i, r := range rows {
		out[i] = models.ComplianceProfile{
			ID:          r.ID,
			Name:        r.Name,
			Type:        r.Type,
			OSFamily:    r.OsFamily,
			Version:     r.Version,
			Description: r.Description,
			CreatedAt:   pgTime(r.CreatedAt),
			UpdatedAt:   pgTime(r.UpdatedAt),
		}
	}
	return out, nil
}

// GetOrCreateProfile returns a profile by name, creating it if it doesn't exist.
// Must not be called inside an open transaction: it resolves its own pool
// connection. Use q.UpsertComplianceProfile on the transaction instead.
func (s *ComplianceStore) GetOrCreateProfile(ctx context.Context, name, profileType string) (*models.ComplianceProfile, error) {
	d := s.db.DB(ctx)
	if profileType == "" {
		profileType = "openscap"
	}
	created, err := d.Queries.UpsertComplianceProfile(ctx, db.UpsertComplianceProfileParams{
		ID:          uuid.New().String(),
		Name:        name,
		Type:        profileType,
		OsFamily:    nil,
		Version:     nil,
		Description: nil,
	})
	if err != nil {
		return nil, err
	}
	if isWindowsProfile(created.Name) && created.Type != BenchmarkWindows {
		if err := d.Queries.SetComplianceProfileType(ctx, db.SetComplianceProfileTypeParams{ID: created.ID, Type: BenchmarkWindows}); err != nil {
			return nil, err
		}
		created.Type = BenchmarkWindows
	}
	return &models.ComplianceProfile{
		ID:          created.ID,
		Name:        created.Name,
		Type:        created.Type,
		OSFamily:    created.OsFamily,
		Version:     created.Version,
		Description: created.Description,
		CreatedAt:   pgTime(created.CreatedAt),
		UpdatedAt:   pgTime(created.UpdatedAt),
	}, nil
}

// SubmittedScanResult represents a single result from the agent.
type SubmittedScanResult struct {
	RuleRef     string
	Title       string
	Description string
	Severity    string
	Section     string
	Remediation string
	Status      string
	Finding     string
	Actual      string
	Expected    string
}

// SubmittedScan represents a scan from the agent.
type SubmittedScan struct {
	ProfileName   string
	ProfileType   string
	Results       []SubmittedScanResult
	StartedAt     *time.Time
	CompletedAt   *time.Time
	Status        string
	Score         *float64
	TotalRules    *int
	Passed        *int
	Failed        *int
	Warnings      *int
	Skipped       *int
	NotApplicable *int
	Error         string
}

// ProcessedScan represents a successfully processed scan.
type ProcessedScan struct {
	ScanID        string
	ProfileName   string
	Score         *float64
	Stats         map[string]int
	ResultsStored int
}

// What an agent says about a scan that it sends: it was asked for, or it ran by the agent's own schedule.
const (
	ScanOnDemand  = "on-demand"
	scanScheduled = "scheduled"
)

const (
	// StaleScanAfter is when the hourly clean-up ends a scan without an answer.
	StaleScanAfter = 3 * time.Hour
	// scanBlocksFor is how long a scan without an answer keeps another scan of the host from starting. An agent gives a scan 25 minutes.
	scanBlocksFor = 45 * time.Minute
	// givenUpScanMayAnswer is how long the results of a cancelled or unanswered scan can still arrive.
	givenUpScanMayAnswer = 30 * time.Minute
)

// beganAfter reports whether the scans began after asked. It uses only how long they took by the agent's clock, which can be wrong.
// An agent sends no end for an OpenSCAP scan that failed. Without any end they count as the scan that was asked for last.
func beganAfter(scans []SubmittedScan, asked, now time.Time) bool {
	var first, last time.Time
	for _, s := range scans {
		if s.StartedAt != nil && !s.StartedAt.IsZero() && (first.IsZero() || s.StartedAt.Before(first)) {
			first = *s.StartedAt
		}
		if s.CompletedAt != nil && s.CompletedAt.After(last) {
			last = *s.CompletedAt
		}
	}
	if last.IsZero() {
		return true
	}
	if first.IsZero() {
		first = last
	}
	return !now.Add(first.Sub(last)).Before(asked.Add(-time.Second))
}

const (
	scanUnansweredMessage = "The agent sent no result within 45 minutes"
	scanLostMessage       = "The agent stopped during the scan"
)

// ErrScanRunning means a scan of the host is queued or running.
var ErrScanRunning = errors.New("a scan is already queued or running on this host")

// StartScan calls start while no other caller can start a scan of the host, or returns ErrScanRunning. queued looks in the queue first,
// because a scan leaves the queue only after it is recorded as running. Neither may use the database: this holds a connection.
func (s *ComplianceStore) StartScan(ctx context.Context, hostID string, queued func() (bool, error), start func() error) error {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	if locked, err := q.TryLockScansOfHost(ctx, hostID); err != nil {
		return err
	} else if !locked {
		return ErrScanRunning
	}
	if live, err := queued(); err != nil {
		return err
	} else if live {
		return ErrScanRunning
	}
	msg := scanUnansweredMessage
	stalled, err := q.FailStalledComplianceScansOfHost(ctx, db.FailStalledComplianceScansOfHostParams{
		HostID: hostID, ErrorMessage: &msg, Before: pgtime.From(time.Now().Add(-scanBlocksFor)),
	})
	if err != nil {
		return err
	}
	running, err := q.HostHasRunningComplianceScan(ctx, hostID)
	if err != nil {
		return err
	}
	startErr := ErrScanRunning
	if !running {
		startErr = start()
	}
	if stalled == 0 {
		return startErr
	}
	if err := tx.Commit(context.WithoutCancel(ctx)); err != nil {
		slog.Warn("compliance: could not end the scans without an answer", "host_id", hostID, "error", err)
		return startErr
	}
	invalidateDashboardCache(ctx)
	return startErr
}

// endedScan returns the running records that results of scanType end, and the credential that asked for that scan. An agent does not
// say which request its results answer. So with more than one scan of the host running, the results end the oldest record of each
// scanner and name no credential. unclear then says that the records left over cannot name one either.
func endedScan(running []db.ListRunningComplianceScansOfHostRow, scanType string, scans []SubmittedScan) (ids []string, unclear bool, credentialID, credentialName *string) {
	ids = []string{}
	if scanType == scanScheduled || len(running) == 0 {
		return ids, false, nil, nil
	}
	scanners, askers := map[string]bool{}, map[string]bool{}
	several := false
	for _, r := range running {
		several = several || scanners[r.ProfileType]
		scanners[r.ProfileType], askers[deref(r.ApiCredentialID)] = true, true
	}
	if !several && len(askers) == 1 {
		for _, r := range running {
			ids = append(ids, r.ID)
		}
		if scanType == ScanOnDemand {
			credentialID, credentialName = running[0].ApiCredentialID, running[0].ApiCredentialName
		}
		return ids, false, credentialID, credentialName
	}
	sent := map[string]bool{}
	for _, s := range scans {
		scanner := s.ProfileType
		if scanner == "" {
			scanner = BenchmarkOpenSCAP
		}
		sent[scanner] = true
	}
	for _, r := range running {
		if sent[r.ProfileType] {
			ids = append(ids, r.ID)
			delete(sent, r.ProfileType)
		}
	}
	return ids, true, nil, nil
}

// SubmitScan processes and stores scan results from an agent.
// All DB writes are wrapped in a transaction to prevent partial/orphaned data.
func (s *ComplianceStore) SubmitScan(ctx context.Context, hostID string, scanType string, openscapEnabled, dockerBenchEnabled bool, scans []SubmittedScan) ([]ProcessedScan, error) {
	// Strip NUL before anything touches a query parameter. The handler has
	// already run the canonical compliance-hash check by this point, so
	// cleaning here cannot cause a hash mismatch.
	sanitizeComplianceScans(scans)

	d := s.db.DB(ctx)

	tx, err := d.BeginLong(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() {
		rollbackCtx := context.WithoutCancel(ctx)
		_ = tx.Rollback(rollbackCtx)
	}()
	q := d.Queries.WithTx(tx)

	running, err := q.ListRunningComplianceScansOfHost(ctx, hostID)
	if err != nil {
		return nil, fmt.Errorf("read the running scans: %w", err)
	}
	if len(running) > 0 && scanType != scanScheduled {
		now, err := q.DatabaseClock(ctx)
		if err != nil {
			return nil, err
		}
		givenUp, err := q.HostHasGivenUpComplianceScan(ctx, db.HostHasGivenUpComplianceScanParams{HostID: hostID, Since: pgtime.From(now.Time.Add(-givenUpScanMayAnswer)), Messages: []string{scanUnansweredMessage, scanLostMessage}})
		if err != nil {
			return nil, fmt.Errorf("read the scans that were given up: %w", err)
		}
		if givenUp && !beganAfter(scans, running[0].StartedAt.Time, now.Time) {
			running = nil
		}
	}
	ended, unclear, credentialID, credentialName := endedScan(running, scanType, scans)
	if err := q.DeleteRunningComplianceScans(ctx, ended); err != nil {
		return nil, err
	}
	if unclear {
		if err := q.ForgetCredentialOfRunningScans(ctx, hostID); err != nil {
			return nil, err
		}
	}

	var processed []ProcessedScan
	for _, scanData := range scans {
		if scanData.ProfileName == "" {
			continue
		}
		// On the transaction's queries, not the pool: GetOrCreateProfile would
		// check out a second connection while this one is pinned, which
		// deadlocks the pool at DB_CONNECTION_LIMIT concurrent submissions.
		profileType := scanData.ProfileType
		if profileType == "" {
			profileType = "openscap"
		}
		profileRow, err := q.UpsertComplianceProfile(ctx, db.UpsertComplianceProfileParams{
			ID:          uuid.New().String(),
			Name:        scanData.ProfileName,
			Type:        profileType,
			OsFamily:    nil,
			Version:     nil,
			Description: nil,
		})
		if err != nil {
			return nil, fmt.Errorf("upsert compliance profile %q: %w", scanData.ProfileName, err)
		}
		profile := &models.ComplianceProfile{
			ID:   profileRow.ID,
			Name: profileRow.Name,
			Type: profileRow.Type,
		}
		if isWindowsProfile(profile.Name) && profile.Type != BenchmarkWindows {
			if err := q.SetComplianceProfileType(ctx, db.SetComplianceProfileTypeParams{ID: profile.ID, Type: BenchmarkWindows}); err != nil {
				return nil, fmt.Errorf("set compliance profile type: %w", err)
			}
			profile.Type = BenchmarkWindows
		}
		// An existing profile keeps its stored type.
		if profile.Type != "" {
			profileType = profile.Type
		}
		// Filter by scanner toggles
		if (IsOSBenchmarkProfileType(profileType) && !openscapEnabled) || (profileType == "docker-bench" && !dockerBenchEnabled) {
			continue
		}
		// Compute stats
		stats := map[string]int{
			"total_rules": 0, "passed": 0, "failed": 0, "warnings": 0,
			"skipped": 0, "not_applicable": 0,
		}
		if scanData.Results != nil {
			stats["total_rules"] = len(scanData.Results)
			for _, r := range scanData.Results {
				switch normalizeResultStatus(r.Status) {
				case "pass":
					stats["passed"]++
				case "fail":
					stats["failed"]++
				case "warn":
					stats["warnings"]++
				case "skip":
					stats["skipped"]++
				case "notapplicable":
					stats["not_applicable"]++
				}
			}
		}
		if scanData.TotalRules != nil {
			stats["total_rules"] = *scanData.TotalRules
		}
		if scanData.Passed != nil {
			stats["passed"] = *scanData.Passed
		}
		if scanData.Failed != nil {
			stats["failed"] = *scanData.Failed
		}
		if scanData.Warnings != nil {
			stats["warnings"] = *scanData.Warnings
		}
		if scanData.Skipped != nil {
			stats["skipped"] = *scanData.Skipped
		}
		if scanData.NotApplicable != nil {
			stats["not_applicable"] = *scanData.NotApplicable
		}
		score := scanData.Score
		if score == nil && stats["total_rules"] > 0 {
			applicable := stats["total_rules"] - stats["not_applicable"] - stats["skipped"]
			if applicable > 0 {
				sc := float64(stats["passed"]) / float64(applicable) * 100
				score = &sc
			}
		}
		if err := q.DeletePreviousFinishedScansByHostAndProfile(ctx, db.DeletePreviousFinishedScansByHostAndProfileParams{
			HostID:    hostID,
			ProfileID: profile.ID,
		}); err != nil {
			return nil, err
		}
		// Create scan
		startedAt := time.Now()
		if scanData.StartedAt != nil {
			startedAt = *scanData.StartedAt
		}
		completedAt := time.Now()
		if scanData.CompletedAt != nil {
			completedAt = *scanData.CompletedAt
		}
		status := "completed"
		if scanData.Status == "failed" {
			status = "failed"
		}
		scan, err := q.CreateComplianceScan(ctx, db.CreateComplianceScanParams{
			ID:            uuid.New().String(),
			HostID:        hostID,
			ProfileID:     profile.ID,
			StartedAt:     pgtime.From(startedAt),
			CompletedAt:   pgtime.From(completedAt),
			Status:        status,
			TotalRules:    int32(stats["total_rules"]),
			Passed:        int32(stats["passed"]),
			Failed:        int32(stats["failed"]),
			Warnings:      int32(stats["warnings"]),
			Skipped:       int32(stats["skipped"]),
			NotApplicable: int32(stats["not_applicable"]),
			Score:         score,
			ErrorMessage:  complianceStrPtr(scanData.Error),
			RawOutput:     nil,

			ApiCredentialID:   credentialID,
			ApiCredentialName: credentialName,
		})
		if err != nil {
			return nil, err
		}
		// Deduplicate and create rules + results
		resultsStored := 0
		if len(scanData.Results) > 0 {
			deduped := make(map[string]SubmittedScanResult)
			for _, r := range scanData.Results {
				ruleRef := r.RuleRef
				if ruleRef == "" {
					continue
				}
				existing, ok := deduped[ruleRef]
				if !ok {
					deduped[ruleRef] = r
					continue
				}
				ep := statusPriority[normalizeResultStatus(existing.Status)]
				np := statusPriority[normalizeResultStatus(r.Status)]
				if np > ep {
					deduped[ruleRef] = r
				}
			}
			// Delete existing results for this scan
			if err := q.DeleteComplianceResultsByScan(ctx, scan.ID); err != nil {
				return nil, err
			}
			// Sorted so concurrent scans of the same profile take row locks in
			// the same order. Map iteration is randomised and would deadlock.
			ruleRefs := make([]string, 0, len(deduped))
			for ref := range deduped {
				ruleRefs = append(ruleRefs, ref)
			}
			slices.Sort(ruleRefs)
			// Rule texts are shared by all hosts, and this scanner has no remediation texts.
			if profileType == BenchmarkWindows {
				if err := q.ClearComplianceRuleRemediation(ctx, profile.ID); err != nil {
					return nil, fmt.Errorf("clear rule remediation: %w", err)
				}
			}

			for _, ruleRef := range ruleRefs {
				r := deduped[ruleRef]
				if profileType == BenchmarkWindows {
					r.Remediation = ""
				}
				ruleID, err := q.UpsertComplianceRule(ctx, db.UpsertComplianceRuleParams{
					ID:        uuid.New().String(),
					ProfileID: profile.ID,
					RuleRef:   ruleRef,
					// nil when omitted, so the conflict branch keeps the stored
					// title; the query's INSERT arm supplies the NOT NULL default.
					Title:       complianceStrPtr(r.Title),
					Description: complianceStrPtr(r.Description),
					Rationale:   nil,
					Severity:    complianceStrPtr(r.Severity),
					Section:     complianceStrPtr(r.Section),
					Remediation: complianceStrPtr(r.Remediation),
				})
				if err != nil {
					return nil, fmt.Errorf("upsert compliance rule %q: %w", ruleRef, err)
				}
				statusVal := normalizeResultStatus(r.Status)
				if !slices.Contains(ValidResultStatuses, statusVal) {
					statusVal = "error"
				}
				_, err = q.CreateComplianceResult(ctx, db.CreateComplianceResultParams{
					ID:          uuid.New().String(),
					ScanID:      scan.ID,
					RuleID:      ruleID,
					Status:      statusVal,
					Finding:     complianceStrPtr(r.Finding),
					Actual:      complianceStrPtr(r.Actual),
					Expected:    complianceStrPtr(r.Expected),
					Remediation: complianceStrPtr(r.Remediation),
				})
				if err != nil {
					return nil, err
				}
				resultsStored++
			}
		}
		processed = append(processed, ProcessedScan{
			ScanID:        scan.ID,
			ProfileName:   scanData.ProfileName,
			Score:         score,
			Stats:         stats,
			ResultsStored: resultsStored,
		})
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return processed, nil
}

func complianceStrPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ListScansByHost returns paginated scans for a host.
func (s *ComplianceStore) ListScansByHost(ctx context.Context, hostID string, limit, offset int32) ([]db.ListComplianceScansByHostRow, int64, error) {
	d := s.db.DB(ctx)
	scans, err := d.Queries.ListComplianceScansByHost(ctx, db.ListComplianceScansByHostParams{
		HostID: hostID,
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		return nil, 0, err
	}
	total, err := d.Queries.CountComplianceScansByHost(ctx, hostID)
	if err != nil {
		return nil, 0, err
	}
	return scans, total, nil
}

// GetLatestScan returns the latest completed scan for a host, optionally filtered by profile type.
// Returns (nil, nil) when no matching scan exists.
func (s *ComplianceStore) GetLatestScan(ctx context.Context, hostID string, profileType *string) (*db.GetLatestComplianceScanByHostRow, error) {
	d := s.db.DB(ctx)
	if profileType != nil && *profileType != "" {
		row, err := d.Queries.GetLatestComplianceScanByHostAndType(ctx, db.GetLatestComplianceScanByHostAndTypeParams{
			HostID: hostID,
			Type:   *profileType,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, nil
			}
			return nil, err
		}
		return &db.GetLatestComplianceScanByHostRow{
			ID: row.ID, HostID: row.HostID, ProfileID: row.ProfileID,
			StartedAt: row.StartedAt, CompletedAt: row.CompletedAt, Status: row.Status,
			TotalRules: row.TotalRules, Passed: row.Passed, Failed: row.Failed,
			Warnings: row.Warnings, Skipped: row.Skipped, NotApplicable: row.NotApplicable,
			Score: row.Score, ErrorMessage: row.ErrorMessage, RawOutput: row.RawOutput,
			CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
			ApiCredentialID: row.ApiCredentialID, ApiCredentialName: row.ApiCredentialName,
			ProfileName: row.ProfileName, ProfileType: row.ProfileType,
		}, nil
	}
	row, err := d.Queries.GetLatestComplianceScanByHost(ctx, hostID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

// GetFirstProfileByType returns the first profile of a given type (for creating placeholder scans).
func (s *ComplianceStore) GetFirstProfileByType(ctx context.Context, profileType string) (*models.ComplianceProfile, error) {
	d := s.db.DB(ctx)
	prof, err := d.Queries.GetFirstComplianceProfileByType(ctx, profileType)
	if err != nil {
		return nil, err
	}
	return &models.ComplianceProfile{
		ID: prof.ID, Name: prof.Name, Type: prof.Type,
		OSFamily: prof.OsFamily, Version: prof.Version, Description: prof.Description,
		CreatedAt: pgTime(prof.CreatedAt), UpdatedAt: pgTime(prof.UpdatedAt),
	}, nil
}

// ListScansHistory returns paginated scan history with optional filters.
func (s *ComplianceStore) ListScansHistory(ctx context.Context, limit, offset int32, status, hostID, profileType, search *string) ([]db.ListComplianceScansHistoryRow, int64, error) {
	d := s.db.DB(ctx)
	params := db.ListComplianceScansHistoryParams{
		Limit:       limit,
		Offset:      offset,
		Status:      status,
		HostID:      hostID,
		ProfileType: profileType,
		Search:      search,
	}
	rows, err := d.Queries.ListComplianceScansHistory(ctx, params)
	if err != nil {
		return nil, 0, err
	}
	total, err := d.Queries.CountComplianceScansHistory(ctx, db.CountComplianceScansHistoryParams{
		Status: status, HostID: hostID, ProfileType: profileType, Search: search,
	})
	if err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// ListActiveScans returns currently running scans.
func (s *ComplianceStore) ListActiveScans(ctx context.Context) ([]db.ListActiveComplianceScansRow, error) {
	d := s.db.DB(ctx)
	return d.Queries.ListActiveComplianceScans(ctx)
}

// ListStalledScans returns scans running over the threshold.
func (s *ComplianceStore) ListStalledScans(ctx context.Context, threshold time.Time) ([]db.ListStalledComplianceScansWithDetailsRow, error) {
	d := s.db.DB(ctx)
	return d.Queries.ListStalledComplianceScansWithDetails(ctx, pgtime.From(threshold))
}

// ResultsReadSize returns the bytes of text in the page that ListResultsByScan reads.
func (s *ComplianceStore) ResultsReadSize(ctx context.Context, scanID string, statusFilter, severityFilter *string, limit, offset int32) (int64, error) {
	return s.db.DB(ctx).Queries.GetComplianceResultsReadSize(ctx, db.GetComplianceResultsReadSizeParams{
		ScanID: scanID, StatusFilter: statusFilter, SeverityFilter: severityFilter, Limit: limit, Offset: offset,
	})
}

// ListResultsByScan returns paginated results for a scan with optional filters.
func (s *ComplianceStore) ListResultsByScan(ctx context.Context, scanID string, statusFilter, severityFilter *string, limit, offset int32) ([]db.ListComplianceResultsByScanRow, int64, map[string]interface{}, error) {
	d := s.db.DB(ctx)

	// Get total count via dedicated count query
	total, err := d.Queries.CountComplianceResultsByScan(ctx, db.CountComplianceResultsByScanParams{
		ScanID:         scanID,
		StatusFilter:   statusFilter,
		SeverityFilter: severityFilter,
	})
	if err != nil {
		return nil, 0, nil, err
	}

	// Fetch only the requested page from the database
	rows, err := d.Queries.ListComplianceResultsByScan(ctx, db.ListComplianceResultsByScanParams{
		ScanID:         scanID,
		Limit:          limit,
		Offset:         offset,
		StatusFilter:   statusFilter,
		SeverityFilter: severityFilter,
	})
	if err != nil {
		return nil, 0, nil, err
	}

	// Severity breakdown (when offset=0)
	var severityBreakdown map[string]interface{}
	if offset == 0 {
		sevRows, _ := d.Queries.GetComplianceResultSeverityBreakdown(ctx, scanID)
		statusRows, _ := d.Queries.GetComplianceResultStatusBreakdown(ctx, scanID)
		bySeverity := make(map[string]int)
		for _, r := range sevRows {
			sev := "unknown"
			if r.Severity != nil {
				sev = *r.Severity
			}
			bySeverity[sev] = int(r.Count)
		}
		byStatus := make(map[string]int)
		for _, r := range statusRows {
			byStatus[r.Status] = int(r.Count)
		}
		severityBreakdown = map[string]interface{}{
			"by_status":   byStatus,
			"by_severity": bySeverity,
		}
	}
	return rows, total, severityBreakdown, nil
}

// LatestScansByType is the response for GetLatestScansByType (map of profile type to scan summary).
type LatestScansByType map[string]LatestScanByTypeSummary

// LatestScanByTypeSummary is the summary for one profile type.
type LatestScanByTypeSummary struct {
	ID                string
	ProfileName       *string
	ProfileType       string
	Score             *float64
	TotalRules        int
	Passed            int
	Failed            int
	Warnings          int
	Skipped           int
	CompletedAt       *time.Time
	SeverityBreakdown []SeverityCount
	SectionBreakdown  []SectionCount
	APICredentialID   *string
	APICredentialName *string
}

type SeverityCount struct {
	Severity string
	Count    int
}

type SectionCount struct {
	Section string
	Count   int
}

// GetLatestScansByType returns the latest scan per profile type for a host.
func (s *ComplianceStore) GetLatestScansByType(ctx context.Context, hostID string) (LatestScansByType, error) {
	d := s.db.DB(ctx)
	scans, err := d.Queries.GetLatestCompletedScansByHostAllTypes(ctx, hostID)
	if err != nil {
		return nil, err
	}
	result := make(LatestScansByType)
	for _, sc := range scans {
		var completedAt *time.Time
		if sc.CompletedAt.Valid {
			completedAt = &sc.CompletedAt.Time
		}
		summary := LatestScanByTypeSummary{
			ID:          sc.ID,
			ProfileName: &sc.ProfileName,
			ProfileType: sc.ProfileType,
			Score:       sc.Score,
			TotalRules:  int(sc.TotalRules),
			Passed:      int(sc.Passed),
			Failed:      int(sc.Failed),
			Warnings:    int(sc.Warnings),
			Skipped:     int(sc.Skipped),
			CompletedAt: completedAt,

			APICredentialID:   sc.ApiCredentialID,
			APICredentialName: sc.ApiCredentialName,
		}
		if IsOSBenchmarkProfileType(sc.ProfileType) {
			sevRows, _ := d.Queries.GetComplianceResultSeverityBreakdown(ctx, sc.ID)
			for _, r := range sevRows {
				sev := "unknown"
				if r.Severity != nil {
					sev = *r.Severity
				}
				summary.SeverityBreakdown = append(summary.SeverityBreakdown, SeverityCount{Severity: sev, Count: int(r.Count)})
			}
		}
		if sc.ProfileType == "docker-bench" {
			// Get section breakdown for warnings
			sections, _ := d.Queries.CountComplianceWarningsBySection(ctx, sc.ID)
			for _, r := range sections {
				summary.SectionBreakdown = append(summary.SectionBreakdown, SectionCount{Section: r.Section, Count: int(r.Count)})
			}
		}
		result[sc.ProfileType] = summary
	}
	return result, nil
}

// GetTrends returns compliance score trends for a host over time.
func (s *ComplianceStore) GetTrends(ctx context.Context, hostID string, days int) ([]db.GetComplianceScansForTrendsRow, error) {
	d := s.db.DB(ctx)
	since := time.Now().AddDate(0, 0, -days)
	return d.Queries.GetComplianceScansForTrends(ctx, db.GetComplianceScansForTrendsParams{
		HostID:      hostID,
		CompletedAt: pgtime.From(since),
	})
}

// RecordRunningScans records a scan that an agent is about to get, one record per profile, and returns their IDs. Only one scan of a
// host can be on its way, so records that are there already are from an earlier attempt to send this one.
func (s *ComplianceStore) RecordRunningScans(ctx context.Context, hostID string, profileIDs []string, credentialID, credentialName *string) ([]string, error) {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	if err := q.DeleteRunningComplianceScansOfHost(ctx, hostID); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(profileIDs))
	for _, profileID := range profileIDs {
		id := uuid.New().String()
		if err := q.CreateRunningComplianceScan(ctx, db.CreateRunningComplianceScanParams{
			ID: id, HostID: hostID, ProfileID: profileID,
			ApiCredentialID: credentialID, ApiCredentialName: credentialName,
		}); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, tx.Commit(ctx)
}

// RemoveRunningScans removes the records of a scan that its agent did not get, also when EndLostScans ended them. Cancelled ones stay.
func (s *ComplianceStore) RemoveRunningScans(ctx context.Context, ids []string) error {
	return s.db.DB(ctx).Queries.DeleteUnsentComplianceScans(ctx, db.DeleteUnsentComplianceScansParams{Ids: ids, Lost: scanLostMessage})
}

// EndLostScans ends the scans of a host that began before its agent connected and said that it runs none. Servers' clocks differ, so
// connected only says how long ago that was by this server's own clock.
func (s *ComplianceStore) EndLostScans(ctx context.Context, hostID string, connected time.Time) error {
	q := s.db.DB(ctx).Queries
	now, err := q.DatabaseClock(ctx)
	if err != nil {
		return err
	}
	msg := scanLostMessage
	n, err := q.FailStalledComplianceScansOfHost(ctx, db.FailStalledComplianceScansOfHostParams{
		HostID: hostID, ErrorMessage: &msg, Before: pgtime.From(now.Time.Add(-time.Since(connected))),
	})
	if n > 0 {
		invalidateDashboardCache(ctx)
	}
	return err
}

// KeepSentScans keeps the records of a scan that its agent has now. The agent may have connected after they were made, and then
// EndLostScans takes, or took, the scan for one from before the connection. sending is when the send began by this server's own clock:
// the send can wait for an answer while the agent scans already.
func (s *ComplianceStore) KeepSentScans(ctx context.Context, ids []string, sending time.Time) error {
	return s.db.DB(ctx).Queries.KeepSentComplianceScans(ctx, db.KeepSentComplianceScansParams{Ids: ids, Lost: scanLostMessage, SentSecondsAgo: time.Since(sending).Seconds()})
}

// ScanTimedOutMessage is the error_message of a scan that had no answer for StaleScanAfter.
const ScanTimedOutMessage = "Scan terminated automatically after running for more than 3 hours"

// ScanCancelledMessage is the error_message recorded on scans the user cancels.
const ScanCancelledMessage = "Scan cancelled by user"

// CancelActiveScans moves every running scan for a host to the cancelled state.
func (s *ComplianceStore) CancelActiveScans(ctx context.Context, hostID, msg string) (int64, error) {
	d := s.db.DB(ctx)
	n, err := d.Queries.CancelActiveComplianceScansByHost(ctx, db.CancelActiveComplianceScansByHostParams{
		HostID:       hostID,
		ErrorMessage: &msg,
	})
	if err != nil {
		return 0, err
	}
	if n > 0 {
		invalidateDashboardCache(ctx)
	}
	return n, nil
}

// GetRemediationProfileName returns the agent-reported OpenSCAP profile of the
// host's latest scan, preferring one that evaluated ruleRef; "" if none.
func (s *ComplianceStore) GetRemediationProfileName(ctx context.Context, hostID, ruleRef string) (string, error) {
	d := s.db.DB(ctx)
	name, err := d.Queries.GetRemediationProfileNameByHost(ctx, db.GetRemediationProfileNameByHostParams{
		HostID:  hostID,
		RuleRef: ruleRef,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return name, err
}

// RecordQueuedScan notes that a run_scan was queued for the host now.
func (s *ComplianceStore) RecordQueuedScan(ctx context.Context, hostID, profileType string) error {
	_, err := s.db.DB(ctx).Queries.UpsertComplianceQueuedScan(ctx, db.UpsertComplianceQueuedScanParams{
		HostID: hostID, ProfileType: profileType, QueuedAt: pgtime.Now(),
	})
	return err
}

// RecordQueuedScanIfAbsent notes a run_scan already in the queue without moving an existing record's time.
func (s *ComplianceStore) RecordQueuedScanIfAbsent(ctx context.Context, hostID, profileType string, queuedAt time.Time) error {
	return s.db.DB(ctx).Queries.InsertComplianceQueuedScanIfAbsent(ctx, db.InsertComplianceQueuedScanIfAbsentParams{
		HostID: hostID, ProfileType: profileType, QueuedAt: pgtime.From(queuedAt),
	})
}

// ListQueuedScans returns the run_scans this database has queued and not yet seen start or end.
func (s *ComplianceStore) ListQueuedScans(ctx context.Context) ([]db.ListComplianceQueuedScansRow, error) {
	return s.db.DB(ctx).Queries.ListComplianceQueuedScans(ctx)
}

// ClearQueuedScan forgets the host's queued run_scan.
func (s *ComplianceStore) ClearQueuedScan(ctx context.Context, hostID string) error {
	return s.db.DB(ctx).Queries.DeleteComplianceQueuedScan(ctx, hostID)
}

// ClearQueuedScanIfUnchanged forgets the host's queued run_scan unless it was queued again after queuedAt was read.
func (s *ComplianceStore) ClearQueuedScanIfUnchanged(ctx context.Context, hostID string, queuedAt pgtype.Timestamp) error {
	return s.db.DB(ctx).Queries.DeleteComplianceQueuedScanIfUnchanged(ctx, db.DeleteComplianceQueuedScanIfUnchangedParams{
		HostID: hostID, QueuedAt: queuedAt,
	})
}
