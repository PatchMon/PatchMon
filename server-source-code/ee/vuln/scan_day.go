package vuln

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/hibiken/asynq"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

const (
	maxReturnedScans = 2
	returnedScanWait = 10 * time.Minute
)

const (
	noDataMark       = "cve_no_data"
	unrecognisedMark = "cve_unrecognised"
	failedMark       = "scan_failed"
)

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
	problem      string
	resets       *time.Time
	unrecognised int
	noData       int
	rest         *string
}

func (o scanOutcome) fields() map[string]any {
	return map[string]any{"reason": optionalText(o.problem), "resets_at": o.resets, "error": o.rest, "items_no_data": o.noData, "items_unrecognised": o.unrecognised}
}

// readOutcome reads what is stored about the end of a scan. Text of a failure can be internal, so it stays out.
func readOutcome(status string, note *string, total, unanswered int32) scanOutcome {
	var o scanOutcome
	reached, resets, rest := readLimitNote(note)
	var others []string
	if rest != nil {
		for _, n := range strings.Split(*rest, "; ") {
			mark, value, _ := strings.Cut(n, " ")
			switch mark {
			case noDataMark:
				_, _ = fmt.Sscan(value, &o.noData)
			case unrecognisedMark:
				_, _ = fmt.Sscan(value, &o.unrecognised)
			case failedMark:
				o.problem = value
			default:
				others = append(others, n)
			}
		}
	}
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
	return o
}
