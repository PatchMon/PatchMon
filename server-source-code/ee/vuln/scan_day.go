package vuln

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
)

const (
	maxReturnedScans = 2
	returnedScanWait = 10 * time.Minute
)

const (
	noDataMark       = "cve_no_data"
	unrecognisedMark = "cve_unrecognised"
	failedMark       = "scan_failed"
	listCutMark      = "cve_list_cut"
	cutListsMark     = "cve_cut_lists"
	cutMovedMark     = "cve_cut_moved"
	cutRemovedMark   = "cve_cut_removed"
	gapMark          = "cve_source_gap"
	keptMark         = "cve_results_kept"
	droppedMark      = "cve_results_dropped"
	// systemMark is followed by systemOf, and also written out in the queries.
	systemMark = "cve_system"
	// gapStatus starts the status of a cached answer whose sources are incomplete.
	gapStatus    = "gap:"
	maxGapNames  = 5
	maxGapLength = 40
)

var gapName = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

func gapNames(names []string) string {
	var out []string
	for _, n := range names {
		if len(n) <= maxGapLength && gapName.MatchString(n) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	return strings.Join(out[:min(len(out), maxGapNames)], ",")
}

var oldListCut = regexp.MustCompile(`^(\d+) items had more than \d+ CVEs and list only the newest \d+$`)

// Why a scan brought no complete result.
const (
	problemUnreachable  = "unreachable"
	problemLicence      = "licence"
	problemNoAccess     = "no_access"
	problemInterrupted  = "interrupted"
	problemError        = "error"
	problemNoData       = "no_data"
	problemUnrecognised = "unrecognised"
	problemUnanswered   = "unanswered"
)

const scanUnfinished = "Matching did not finish"

var errModuleInactive = errors.New("the pmvas module is not active for this context")

func scanDay(ctx context.Context, q *db.Queries, hostID string) (db.GetVulnScanDayRow, error) {
	return q.GetVulnScanDay(ctx, db.GetVulnScanDayParams{HostID: hostID, LimitMark: limitMark, NoData: noDataMark, StaleBefore: ts(time.Now().Add(-staleScanAfter))})
}

// dayBlock is why a host with a daily limit cannot scan now, or "", and when it can again.
func dayBlock(d db.GetVulnScanDayRow, limit int) (string, *time.Time) {
	back := min(int(d.Returned), maxReturnedScans)
	if int(d.Used)-back < limit {
		if back == 0 || int(d.Used) < limit {
			return "", nil
		}
		at := d.ReturnedAt.Time.Add(returnedScanWait).UTC()
		if !at.After(d.CheckedAt.Time) {
			return "", nil
		}
		if d.NextDay.Time.Before(at) {
			at = d.NextDay.Time.UTC()
		}
		return skipRetryWait, &at
	}
	if d.Running {
		return skipRunning, nil
	}
	return skipDailyLimit, tsPtr(d.NextDay)
}

func willRetry(ctx context.Context) bool {
	retried, ok := asynq.GetRetryCount(ctx)
	most, _ := asynq.GetMaxRetry(ctx)
	return ok && retried < most
}

func failureNote(err error) string {
	if refusal := lookupsRefusal(err); refusal != nil {
		return limitNote(refusal)
	}
	return failedMark + " " + failureProblem(err)
}

func failureProblem(err error) string {
	var ae *apiError
	switch {
	case errors.Is(err, errModuleInactive):
		return problemLicence
	case errors.Is(err, errNoCredentials):
		return problemNoAccess
	case errors.Is(err, errScanTooSlow):
		return problemInterrupted
	case errors.As(err, &ae):
		switch {
		case ae.Status == http.StatusUnauthorized || ae.Status == http.StatusForbidden:
			return problemLicence
		case ae.Status >= 500 || ae.Status == http.StatusTooManyRequests:
			return problemUnreachable
		}
		return problemError
	case strings.Contains(err.Error(), matchFailed):
		return problemUnreachable
	}
	return problemError
}

type scanOutcome struct {
	status   string
	listsCut int
	lists    []cutList
	// moved are the packages of lists that the host has in another version since, removed those it has no longer.
	moved, removed []string
	gaps           []string
	kept           bool
	problem        string
	resets         *time.Time
	unrecognised   int
	noData         int
	rest           *string
}

func (o scanOutcome) fields() map[string]any {
	return map[string]any{"status": o.status, "items_cut": o.listsCut, "cut_lists": nonNil(o.lists), "missing_sources": nonNil(o.gaps), "results_kept": o.kept, "reason": optionalText(o.problem), "resets_at": o.resets, "error": o.rest, "items_no_data": o.noData, "items_unrecognised": o.unrecognised}
}

func readNames(s string) []string {
	var out []string
	for name := range strings.SplitSeq(s, ",") {
		if pkg, err := url.QueryUnescape(name); err == nil {
			out = append(out, pkg)
		}
	}
	return out
}

// readOutcome reads what is stored about the end of a scan. Text of a failure can be internal, so it stays out.
func readOutcome(status string, note *string, total, unanswered int32) scanOutcome {
	o := scanOutcome{status: status}
	reached, resets, rest := readLimitNote(note)
	var others []string
	dropped := false
	if rest != nil {
		for _, n := range strings.Split(*rest, "; ") {
			if old := oldListCut.FindStringSubmatch(n); old != nil {
				o.listsCut, _ = strconv.Atoi(old[1])
				continue
			}
			mark, value, _ := strings.Cut(n, " ")
			switch mark {
			case noDataMark:
				_, _ = fmt.Sscan(value, &o.noData)
			case unrecognisedMark:
				_, _ = fmt.Sscan(value, &o.unrecognised)
			case gapMark:
				o.gaps = strings.Split(value, ",")
			case keptMark:
				o.kept = true
			case droppedMark:
				dropped = true
			case systemMark:
			case listCutMark:
				_, _ = fmt.Sscan(value, &o.listsCut)
			case cutListsMark:
				o.lists = readCutLists(value)
			case cutMovedMark:
				o.moved = readNames(value)
			case cutRemovedMark:
				o.removed = readNames(value)
			case failedMark:
				o.problem = value
			default:
				others = append(others, n)
			}
		}
	}
	o.kept = o.kept && !dropped
	text := strings.Join(others, "; ")
	switch {
	case reached:
		o.problem, o.resets = limitReason, resets
	case status == "failed":
		if text == scanStopped || text == scanUnfinished {
			o.problem = problemInterrupted
		} else if o.problem == "" {
			o.problem = problemError
		}
	case status != "partial":
	case o.noData > 0:
		o.problem = problemNoData
	case 2*(int(unanswered)-o.unrecognised) > int(total):
		o.problem = problemUnanswered
	case o.unrecognised > 0:
		o.problem = problemUnrecognised
	}
	if status != "failed" && text != "" {
		o.rest = &text
	}
	if status == "partial" && o.problem == "" && o.rest == nil && o.listsCut > 0 {
		o.status = "completed"
	}
	return o
}

// scanState is what the pages say about the scans of a host: whether one can start, whether one is on its way, and how the last one ended.
func (a *api) scanState(r *http.Request, q *db.Queries, s db.ListVulnHostStatesRow, l scanLimits) map[string]any {
	ctx := r.Context()
	out := map[string]any{"scan_block": nil, "scan_progress": nil, "no_coverage": !s.Scanned && !unsupportedOS(s.OsType) && a.lacksCoverage(ctx, s.OsType)}
	reason, at := a.scanBlock(ctx, q, s, l, scanGateReasons(ctx, a.d.VulnScanGate, []string{s.HostID})[s.HostID])
	if reason != "" {
		out["scan_block"] = map[string]any{"reason": reason, "limit": l.value(reason), "next_scan_at": at}
	}
	if p, err := q.GetVulnScanProgress(ctx, db.GetVulnScanProgressParams{HostID: s.HostID, StaleBefore: ts(time.Now().Add(-staleScanAfter))}); err == nil {
		if p.Running {
			out["scan_progress"] = "running"
		} else if p.Requested && reason == "" {
			out["scan_progress"] = "requested"
		}
	}
	return out
}

// hostScan handles GET /vulnerabilities/hosts/{hostId}/scan.
func (a *api) hostScan(w http.ResponseWriter, r *http.Request) {
	ctx, q, hostID := r.Context(), a.q(r), chi.URLParam(r, "hostId")
	states, err := q.ListVulnHostStates(ctx, &hostID)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load the host")
		return
	}
	if len(states) == 0 {
		handler.Error(w, http.StatusNotFound, "Host not found")
		return
	}
	out := a.scanState(r, q, states[0], a.scanLimits(r, q))
	out["os"], out["last_scan"] = strings.TrimSpace(states[0].OsType+" "+states[0].OsVersion), a.lastScan(ctx, q, hostID)
	handler.JSON(w, http.StatusOK, out)
}
