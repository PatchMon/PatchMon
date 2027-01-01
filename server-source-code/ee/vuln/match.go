package vuln

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"math/rand/v2"
	"net/http"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	taskMatch      = "vuln:match"
	queueVuln      = "vuln"
	matchCacheTTL  = 24 * time.Hour
	cveCacheTTL    = 7 * 24 * time.Hour
	unscoredTTL    = 20 * time.Hour
	staleScanAfter = 2 * time.Hour
	fetchLockWait  = 30 * time.Second
	// A waiting scan looks for a slot again after deferDelay to twice that, for about half an hour.
	deferDelay   = 5 * time.Second
	maxDeferrals = 240
)

const detailsNote = "CVE details could not all be loaded, so CVEs can be missing here"

var enrichRetryWait = 5 * time.Second

var errScanPanicked = errors.New("the scan stopped with an internal error")

var errFetchBusy = errors.New("another scan in this context is fetching from the CVE service")

type matchPayload struct {
	HostID    string `json:"host_id"`
	ScanID    string `json:"scan_id"`
	Host      string `json:"host,omitempty"`
	Deferrals int    `json:"deferrals,omitempty"`
	// Slow is how often the scan reached maxScanTime.
	Slow int `json:"slow,omitempty"`
}

func newMatchTask(p matchPayload, opts ...asynq.Option) (*asynq.Task, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	opts = append([]asynq.Option{asynq.Queue(queueVuln), asynq.MaxRetry(2), asynq.Timeout(15 * time.Minute), asynq.Retention(24 * time.Hour)}, opts...)
	return asynq.NewTask(taskMatch, b, opts...), nil
}

type matcher struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	lic       *license.Service
	api       *cveapiClient
	queue     *asynq.Client
	log       *slog.Logger
}

func (m *matcher) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p matchPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("%w: %v", asynq.SkipRetry, err)
	}
	ctx, d, err := queue.ResolveDBForHost(ctx, p.Host, m.defaultDB, m.poolCache)
	if err != nil {
		return err
	}
	ctx = hostctx.WithDB(ctx, d)
	ctx, rejected := withRejectCounter(ctx)
	defer func() {
		if n := rejected.Load(); n > 0 {
			_ = store.NewAuditLogsStore(d).Record(context.WithoutCancel(ctx), store.AuditEntry{
				Event: auditCVEsRejected, Success: true,
				Metadata: map[string]any{"source": "scan", "count": n, "host_id": p.HostID, "scan_id": p.ScanID},
			})
		}
	}()
	if m.stopped(ctx, d.Queries, p) {
		m.settle(ctx, d, p.HostID)
		return nil
	}
	if !slots.enter(p.Host, time.Now()) {
		return m.deferScan(ctx, d, p)
	}
	stats, err := func() (matchStats, error) {
		defer slots.leave(p.Host)
		scanCtx, end := context.WithCancelCause(ctx)
		defer end(nil)
		scanCtx, cancel := context.WithTimeoutCause(scanCtx, maxScanTime, errScanTooSlow)
		defer cancel()
		defer context.AfterFunc(ctx, func() { end(errServerStops) })()
		stopping := queue.Stopping(ctx)
		go func() {
			select {
			case <-stopping:
				end(errServerStops)
			case <-scanCtx.Done():
			}
		}()
		st, err := func() (st matchStats, err error) {
			defer func() {
				if r := recover(); r != nil {
					m.log.Error("vuln scan panicked", "host_id", p.HostID, "scan_id", p.ScanID, "panic", r, "stack", string(debug.Stack()))
					err = errScanPanicked
				}
			}()
			return m.run(scanCtx, d, p)
		}()
		if cause := context.Cause(scanCtx); err != nil && (errors.Is(cause, errScanTooSlow) || errors.Is(cause, errServerStops)) {
			err = cause
		}
		return st, err
	}()
	if errors.Is(err, errServerStops) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return m.deferScan(ctx, d, p)
	}
	if errors.Is(err, errFetchBusy) || errors.Is(err, errLargeScanBusy) {
		return m.deferScan(ctx, d, p)
	}
	if errors.Is(err, errScanTooSlow) && p.Slow < maxSlowScans {
		p.Slow++
		return m.deferScan(ctx, d, p)
	}
	if err != nil && retryable(err) && willRetry(ctx) {
		touchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = d.Queries.TouchVulnScan(touchCtx, p.ScanID)
		m.log.Warn("vuln scan will be tried again", "host_id", p.HostID, "scan_id", p.ScanID, "error", err)
		return err
	}
	errMsg := (*string)(nil)
	status := "completed"
	switch {
	case err != nil:
		status = "failed"
		s := failureNote(err)
		errMsg = &s
	case stats.superseded:
		status = "superseded"
		s := "A newer inventory from this host replaced this scan"
		errMsg = &s
	default:
		notes := stats.incomplete()
		if notes != "" {
			status = "partial"
		}
		if len(stats.cutTotals) > 0 {
			notes = strings.TrimPrefix(fmt.Sprintf("%s; %s %d", notes, listCutMark, len(stats.cutTotals)), "; ")
			if lists := writeCutLists(stats.lists); lists != "" {
				notes += "; " + cutListsMark + " " + lists
			}
		}
		if len(stats.gaps) > 0 {
			notes = strings.TrimPrefix(fmt.Sprintf("%s; %s %s", notes, gapMark, gapNames(slices.Collect(maps.Keys(stats.gaps)))), "; ")
		}
		if stats.kept {
			notes += "; " + keptMark
		}
		notes = strings.TrimPrefix(notes+"; "+systemMark+" "+stats.system, "; ")
		errMsg = &notes
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if ferr := d.Queries.FinishVulnScan(ctx, db.FinishVulnScanParams{
		ID: p.ScanID, Status: status, ItemsTotal: int32(stats.total), ItemsSent: int32(stats.sent),
		CacheHits: int32(stats.cacheHits), CvesFound: int32(stats.cves), ItemsUnanswered: int32(stats.unanswered), Error: errMsg,
	}); ferr != nil {
		m.log.Warn("vuln: finish scan", "scan_id", p.ScanID, "error", ferr)
	}
	m.settle(ctx, d, p.HostID)
	m.log.Info("vuln scan matched", "host_id", p.HostID, "scan_id", p.ScanID, "status", status,
		"items_total", stats.total, "items_sent", stats.sent, "cache_hits", stats.cacheHits, "cves", stats.cves, "unanswered", stats.unanswered, "error", err)
	if err != nil && retryable(err) {
		return err
	}
	return nil
}

func (m *matcher) settle(ctx context.Context, d *database.DB, hostID string) {
	if err := settle(ctx, d, hostID); err != nil {
		m.log.Warn("vuln: the earlier results of a host were not settled", "host_id", hostID, "error", err)
	}
}

// deferScan re-queues the scan with a delay instead of waiting inside a worker; the scan stays "matching".
func (m *matcher) deferScan(ctx context.Context, d *database.DB, p matchPayload) error {
	if p.Deferrals >= maxDeferrals {
		msg := failedMark + " " + problemInterrupted
		_ = d.Queries.FinishVulnScan(ctx, db.FinishVulnScanParams{ID: p.ScanID, Status: "failed", Error: &msg})
		m.settle(ctx, d, p.HostID)
		return nil
	}
	_ = d.Queries.TouchVulnScan(ctx, p.ScanID)
	delay := deferDelay + rand.N(deferDelay)
	p.Deferrals++
	t, err := newMatchTask(p, asynq.ProcessIn(delay), asynq.Retention(0))
	if err == nil && m.queue != nil {
		_, err = m.queue.EnqueueContext(ctx, t)
	} else if err == nil {
		err = errors.New("no queue client")
	}
	if err != nil {
		return fmt.Errorf("defer scan: %v: %w", err, queue.ErrRetryLater)
	}
	return nil
}

func retryable(err error) bool {
	if errors.Is(err, errNoCredentials) || lookupsRefusal(err) != nil {
		return false
	}
	if errors.Is(err, errFetchBusy) || errors.Is(err, queue.ErrRetryLater) {
		return true
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.Code {
		case "57014", "55P03", "40001", "40P01":
			return true
		}
	}
	var ae *apiError
	if errors.As(err, &ae) {
		return ae.Status >= 500 || ae.Status == http.StatusTooManyRequests
	}
	return errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), matchFailed)
}

const (
	limitMark   = "cve_limit_reached"
	limitReason = "cve_limit"
	maxResetIn  = 62 * 24 * time.Hour
	matchFailed = "cveapi match:"
)

func limitNote(refusal *apiError) string {
	if t, err := time.Parse(time.RFC3339, refusal.reset); err == nil && time.Until(t) <= maxResetIn {
		return limitMark + " " + t.UTC().Format(time.RFC3339)
	}
	return limitMark
}

func readLimitNote(note *string) (reached bool, resets *time.Time, rest *string) {
	if note == nil {
		return false, nil, nil
	}
	first, others, more := strings.Cut(*note, "; ")
	mark, at, _ := strings.Cut(first, " ")
	if mark != limitMark {
		return false, nil, note
	}
	if t, err := time.Parse(time.RFC3339, at); err == nil {
		resets = &t
	}
	if more {
		rest = &others
	}
	return true, resets, rest
}

type matchStats struct {
	// cutTotals is how many CVEs the service knows for each package whose list it cut, lists what the host shows of them.
	cutTotals map[string]int
	lists     []cutList
	// cutKeys is under which name the lists of packages show each of cutTotals.
	cutKeys map[string]string
	// kernelAnswered is whether the service answered for the kernel that runs.
	kernelAnswered                           bool
	total, sent, cacheHits, cves, unanswered int
	superseded                               bool
	limit                                    string
	cut                                      []string
	// refused holds the items the CVE service answered without looking them up, and whether it has no data for them.
	refused              map[string]bool
	noData, unrecognised int
	gaps                 map[string]bool
	// kept means that the earlier results of the host stayed.
	kept   bool
	system string
}

// empty reports whether the CVE service left the scan without a usable result.
func (st *matchStats) empty() bool { return 2*st.unanswered > st.total || st.noData > 0 }

// noteGaps collects the sources the CVE service lacks. A macOS item has no source but NVD, so without it the item has no data.
func (st *matchStats) noteGaps(items []plannedItem, answers map[string]itemAnswer) {
	for i := range items {
		it := &items[i]
		a := answers[it.key]
		if a.gap == "" {
			continue
		}
		if it.macOS && it.kind == "cpe" && a.hits == 0 {
			delete(answers, it.key)
			st.refuse(it.key, true)
		}
		for name := range strings.SplitSeq(a.gap, ",") {
			if st.gaps == nil {
				st.gaps = map[string]bool{}
			}
			st.gaps[name] = true
		}
	}
}

func (st *matchStats) refuse(key string, noData bool) {
	if st.refused == nil {
		st.refused = map[string]bool{}
	}
	st.refused[key] = noData
}

// ofSystem reports whether an item belongs to the operating system itself, which the CVE service either covers or not.
func (it *plannedItem) ofSystem() bool {
	return it.role != roleUnmanaged && it.role != roleWebsite && (it.kind == "purl" || it.macOS)
}

func (st *matchStats) countRefused(items []plannedItem, answers map[string]itemAnswer) {
	covered := false
	for i := range items {
		noData, refused := st.refused[items[i].key]
		if _, ok := answers[items[i].key]; ok {
			covered = covered || items[i].ofSystem()
		} else if refused && noData && items[i].ofSystem() {
			st.noData++
		} else if refused {
			st.unrecognised++
		}
	}
	if covered {
		st.unrecognised += st.noData
		st.noData = 0
	}
}

// incomplete says what a finished scan leaves out, or "".
func (st *matchStats) incomplete() string {
	var notes []string
	if st.limit != "" {
		notes = append(notes, st.limit)
	}
	if st.noData > 0 {
		notes = append(notes, fmt.Sprintf("%s %d", noDataMark, st.noData))
	}
	if st.unrecognised > 0 {
		notes = append(notes, fmt.Sprintf("%s %d", unrecognisedMark, st.unrecognised))
	}
	if left := st.unanswered - st.noData - st.unrecognised; left > 0 {
		notes = append(notes, fmt.Sprintf("%d items not answered by the CVE service", left))
	}
	return strings.Join(append(notes, st.cut...), "; ")
}

func (m *matcher) run(ctx context.Context, d *database.DB, p matchPayload) (matchStats, error) {
	var st matchStats
	q := d.Queries
	now := time.Now().UTC()
	_ = q.RestartVulnScan(ctx, p.ScanID)
	_ = q.FailStaleVulnScans(ctx, db.FailStaleVulnScansParams{Before: ts(now.Add(-staleScanAfter)), Stopped: scanStopped})
	if m.lic != nil && m.lic.ForHost(ctx, p.Host).Module(Module) != license.ModuleActive {
		return st, errModuleInactive
	}
	if latest, err := q.GetLatestVulnScanID(ctx, p.HostID); err == nil && latest != p.ScanID {
		st.superseded = true
		return st, nil
	}
	row, err := q.GetVulnInventory(ctx, p.HostID)
	if err != nil {
		return st, fmt.Errorf("load inventory: %w", err)
	}
	inv, err := unmarshalInventory(row.Inventory)
	if err != nil {
		return st, fmt.Errorf("decode inventory: %w", err)
	}
	if _, err := inv.bound(); err != nil {
		return st, fmt.Errorf("bound inventory: %w", err)
	}
	if n := limitChangelogs(inv); n > 0 {
		st.cut = append(st.cut, fmt.Sprintf("the changelogs of one source name more than %d CVEs, and the %d oldest are left out", maxIDsPerSource, n))
	}
	items, left := limitItems(planItems(inv))
	if left > 0 {
		st.cut = append(st.cut, fmt.Sprintf("the host has more than %d packages, and %d of them were not looked up", maxScanItems, left))
	}
	if len(items) > largeScanItems {
		if !slots.enterLarge() {
			return st, errLargeScanBusy
		}
		defer slots.leaveLarge()
	}
	st.total, st.system = len(items), systemOf(inv)
	answers, err := m.answer(ctx, d, p.Host, items, now, &st)
	if err != nil {
		return st, err
	}
	if len(m.changelogCVEsToAsk(ctx, q, items, now)) > 0 {
		c, err := m.api.credential(m.licenceDoc(ctx, p.Host), p.Host)
		if err == nil {
			var n int
			n, err = m.enrichLocked(ctx, d, c, items, now)
			st.sent += n
		}
		if refusal := lookupsRefusal(err); refusal != nil {
			st.limit = limitNote(refusal)
		} else if left := len(m.unknownChangelogCVEs(ctx, q, items, now)); left > 0 {
			m.log.Warn("vuln: cve details not all loaded", "host_id", p.HostID, "scan_id", p.ScanID, "missing", left, "error", err)
			st.cut = append(st.cut, detailsNote)
		}
	}
	_ = q.PruneVulnMatchCache(ctx, ts(now.Add(-2*matchCacheTTL)))
	_ = q.PruneVulnScanRequests(ctx)
	_ = q.PruneVulnScans(ctx, db.PruneVulnScansParams{Kept: keptMark, Dropped: droppedMark})
	_ = q.PruneVulnRiskHistory(ctx)
	_ = q.PruneOrphanVulnCves(ctx, ts(now.Add(-30*24*time.Hour)))
	_ = q.PruneVulnLookupLog(ctx)

	st.noteGaps(items, answers)
	newestVersion := ""
	var ks kernelState
	for _, it := range items {
		a, ok := answers[it.key]
		if !ok {
			st.unanswered++
		}
		if a.truncated && it.role != roleKernelNewest {
			if st.cutTotals == nil {
				st.cutTotals, st.cutKeys = map[string]int{}, map[string]string{}
			}
			st.cutTotals[it.pkg] = max(st.cutTotals[it.pkg], a.total)
			st.cutKeys[it.pkg] = it.pkg
			if it.role == rolePackage || it.role == roleKernelRunning {
				st.cutKeys[it.pkg] = it.sourcePkg
			}
		}
		switch it.role {
		case roleKernelNewest:
			newestVersion = it.installed
		case roleKernelRunning:
			ks.running, ks.candidate, ks.runningCVEs = it.installed, it.candidate, a.hits
		}
	}
	st.countRefused(items, answers)
	known := map[string]bool{}
	if ids := changelogIDs(items); len(ids) > 0 {
		got, err := q.ListKnownVulnCveIDs(ctx, ids)
		if err != nil {
			return st, fmt.Errorf("load known cves: %w", err)
		}
		for _, id := range got {
			known[id] = true
		}
	}
	items = slices.DeleteFunc(items, func(it plannedItem) bool {
		_, ok := answers[it.key]
		return !ok && it.candidate == ""
	})
	var rows []vulnRow
	var lost []plannedItem
	for try := 0; ; try++ {
		if rows, left, lost, err = hostRows(ctx, q, items, answers, newestVersion, known, now); err != nil {
			return st, err
		}
		if len(lost) == 0 {
			break
		}
		if try == maxRereads {
			st.unanswered += len(lost)
			break
		}
		if err := m.answerAgain(ctx, d, p.Host, lost, now, answers, &st); err != nil {
			return st, err
		}
	}
	isRunning := func(it plannedItem) bool { return it.role == roleKernelRunning }
	if i := slices.IndexFunc(items, isRunning); i >= 0 {
		a, answered := answers[items[i].key]
		st.kernelAnswered = answered && a.gap == "" && !slices.ContainsFunc(lost, isRunning)
	}
	if left > 0 {
		st.cut = append(st.cut, fmt.Sprintf("the host has more than %d entries of a CVE in a package, and about %d of the less severe and older ones are left out", maxHostRows, left))
	}
	if rows, err = dropRejected(ctx, q, rows); err != nil {
		return st, err
	}
	st.cves = countDistinct(rows)
	builds := readAgentBuilds(ctx)
	builds.mark(inv, rows)
	findings, left := limitFindings(builds.review(inv, buildFindings(inv, rows, now)))
	if left > 0 {
		st.cut = append(st.cut, fmt.Sprintf("the host has more than %d other findings, and the %d least severe are left out", maxHostFindings, left))
	}
	st.superseded, st.kept, err = m.persist(ctx, d, p.HostID, p.ScanID, inv, rows, findings, ks, now, st.empty(), &st)
	if err != nil {
		return st, err
	}
	return st, nil
}

// acquireFetchLock polls a transaction-level advisory lock, so the wait never runs inside a statement and cannot hit statement_timeout.
// The returned transaction only holds the lock; roll it back to release.
func acquireFetchLock(ctx context.Context, d *database.DB, wait time.Duration) (pgx.Tx, error) {
	deadline := time.Now().Add(wait)
	delay := 200 * time.Millisecond
	tx, err := d.BeginApart(ctx)
	if err != nil {
		return nil, err
	}
	for {
		ok, err := d.Queries.WithTx(tx).TryLockVulnFetch(ctx)
		if err == nil && ok {
			return tx, nil
		}
		if err == nil && time.Now().Add(delay).After(deadline) {
			err = errFetchBusy
		}
		if err == nil {
			select {
			case <-ctx.Done():
				err = ctx.Err()
			case <-time.After(delay):
			}
		}
		if err != nil {
			_ = tx.Rollback(context.WithoutCancel(ctx))
			return nil, err
		}
		delay = min(2*delay, 2*time.Second)
	}
}

const (
	maxEnrichPerScan = 2000
	enrichInterval   = 120 * time.Millisecond
)

func changelogIDs(items []plannedItem) []string {
	done := map[*idSet]bool{}
	var ids []string
	for _, it := range items {
		if it.loaded != nil {
			ids = slices.AppendSeq(ids, maps.Keys(it.loaded.ids))
		}
		if it.candidate == "" {
			continue
		}
		for _, set := range it.changelog.sets() {
			if !done[set] {
				done[set] = true
				ids = slices.AppendSeq(ids, maps.Keys(set.ids))
			}
		}
	}
	return uniq(ids)
}

// unknownChangelogCVEs lists changelog CVE ids that have no fresh vuln_cves row, so their severity is unknown.
func (m *matcher) unknownChangelogCVEs(ctx context.Context, q *db.Queries, items []plannedItem, now time.Time) []string {
	ids := changelogIDs(items)
	if len(ids) == 0 {
		return nil
	}
	fresh, err := q.ListFreshVulnCveIDs(ctx, db.ListFreshVulnCveIDsParams{Ids: ids, FreshAfter: ts(now.Add(-cveCacheTTL))})
	if err != nil {
		return nil
	}
	have := map[string]bool{}
	for _, id := range fresh {
		have[id] = true
	}
	var out []string
	for _, id := range ids {
		if !have[id] {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	if len(out) > maxEnrichPerScan {
		out = out[:maxEnrichPerScan]
	}
	return out
}

// changelogCVEsToAsk lists the unknown changelog CVEs, then those without a severity, which the CVE service can have by now.
func (m *matcher) changelogCVEsToAsk(ctx context.Context, q *db.Queries, items []plannedItem, now time.Time) []string {
	out := m.unknownChangelogCVEs(ctx, q, items, now)
	ids := changelogIDs(items)
	if len(ids) == 0 || len(out) >= maxEnrichPerScan {
		return out
	}
	unscored, err := q.ListUnscoredVulnCveIDs(ctx, db.ListUnscoredVulnCveIDsParams{Ids: ids, Before: ts(now.Add(-unscoredTTL))})
	if err != nil {
		return out
	}
	slices.Sort(unscored)
	for _, id := range unscored {
		if len(out) < maxEnrichPerScan && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// enrichLocked takes the context's enrichment lock without waiting and skips when another scan holds it;
// the next scan picks up whatever is still missing. Matching never waits on this lock.
func (m *matcher) enrichLocked(ctx context.Context, d *database.DB, cred credential, items []plannedItem, now time.Time) (int, error) {
	tx, err := d.BeginApart(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin enrichment lock: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if ok, err := d.Queries.WithTx(tx).TryLockVulnEnrich(ctx); err != nil || !ok {
		return 0, err
	}
	ids := m.changelogCVEsToAsk(ctx, d.Queries, items, now)
	if len(ids) == 0 {
		return 0, nil
	}
	return m.enrich(ctx, d.Queries, cred, ids)
}

type cveStore interface {
	UpsertVulnCve(ctx context.Context, arg db.UpsertVulnCveParams) (bool, error)
	TouchVulnCveStubs(ctx context.Context, ids []string) error
}

// enrich looks up ids in batches of maxSearchIDs and falls back to one search per id on a cveapi without the ids filter.
func (m *matcher) enrich(ctx context.Context, q cveStore, cred credential, ids []string) (int, error) {
	valid := make([]string, 0, len(ids))
	for _, id := range ids {
		if cveIDPattern.MatchString(id) {
			valid = append(valid, id)
		}
	}
	var failed error
	for start := 0; start < len(valid) && ctx.Err() == nil; start += maxSearchIDs {
		chunk := valid[start:min(start+maxSearchIDs, len(valid))]
		err := m.enrichBatch(ctx, q, cred, chunk)
		if errors.Is(err, errIDsUnsupported) {
			return len(ids), errors.Join(failed, m.enrichEach(ctx, q, cred, valid[start:]))
		}
		if lookupsRefusal(err) != nil {
			return len(ids), err
		}
		if err != nil {
			m.log.Warn("vuln: cve batch enrichment failed", "ids", len(chunk), "error", err)
			failed = err
		}
	}
	return len(ids), errors.Join(failed, ctx.Err())
}

// enrichBatch stores each answer as it arrives and halves a batch whose answer is over the response cap.
func (m *matcher) enrichBatch(ctx context.Context, q cveStore, cred credential, ids []string) error {
	docs, err := m.api.searchIDs(ctx, cred, ids)
	if tryAgainSoon(err) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(enrichRetryWait):
		}
		docs, err = m.api.searchIDs(ctx, cred, ids)
	}
	if errors.Is(err, errResponseTooLarge) {
		if len(ids) == 1 {
			m.log.Warn("vuln: cveapi answer for one cve is over the response cap", "cve", ids[0])
			return err
		}
		half := len(ids) / 2
		first := m.enrichBatch(ctx, q, cred, ids[:half])
		if lookupsRefusal(first) != nil {
			return first
		}
		return errors.Join(first, m.enrichBatch(ctx, q, cred, ids[half:]))
	}
	if err != nil {
		return err
	}
	return m.storeEnriched(ctx, q, ids, docs)
}

func (m *matcher) storeEnriched(ctx context.Context, q cveStore, ids []string, docs map[string]json.RawMessage) (failed error) {
	var missing []string
	for _, id := range ids {
		doc, ok := docs[id]
		if !ok || len(doc) > maxCVEDoc {
			missing = append(missing, id)
			continue
		}
		if err := upsertCVE(ctx, q, cveParams(id, doc)); err != nil {
			m.log.Warn("vuln: store enriched cve", "cve", id, "error", err)
			failed = err
		}
	}
	if len(missing) > 0 {
		if err := q.TouchVulnCveStubs(ctx, missing); err != nil {
			m.log.Warn("vuln: store cve stubs", "error", err)
		}
	}
	return failed
}

func (m *matcher) enrichOne(ctx context.Context, cred credential, id string) (doc json.RawMessage, err error) {
	defer func() {
		if p := recover(); p != nil {
			m.log.Error("vuln: cve enrichment panicked", "cve", id, "panic", p, "stack", string(debug.Stack()))
			err = fmt.Errorf("enrich %s: %v", id, p)
		}
	}()
	doc, err = m.api.searchID(ctx, cred, id)
	if tryAgainSoon(err) {
		select {
		case <-ctx.Done():
		case <-time.After(enrichRetryWait):
		}
		doc, err = m.api.searchID(ctx, cred, id)
	}
	return doc, err
}

// enrichEach is the per-id fallback for a cveapi without the ids filter.
func (m *matcher) enrichEach(ctx context.Context, q cveStore, cred credential, ids []string) error {
	asking, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	type res struct {
		id  string
		doc json.RawMessage
	}
	jobs := make(chan string)
	out := make(chan res)
	var wg sync.WaitGroup
	var failed atomic.Int32
	pace := time.NewTicker(enrichInterval)
	defer pace.Stop()
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range jobs {
				doc, err := m.enrichOne(asking, cred, id)
				if lookupsRefusal(err) != nil {
					stop(err)
				}
				if err != nil {
					failed.Add(1)
					continue
				}
				out <- res{id, doc}
			}
		}()
	}
	go func() {
		for _, id := range ids {
			select {
			case <-asking.Done():
			case <-pace.C:
			}
			if asking.Err() != nil {
				break
			}
			jobs <- id
		}
		close(jobs)
		wg.Wait()
		close(out)
	}()
	var missing []string
	for r := range out {
		if r.doc == nil {
			missing = append(missing, r.id)
			continue
		}
		if err := upsertCVE(ctx, q, cveParams(r.id, r.doc)); err != nil {
			m.log.Warn("vuln: store enriched cve", "cve", r.id, "error", err)
			failed.Add(1)
		}
	}
	if len(missing) > 0 {
		_ = q.TouchVulnCveStubs(ctx, missing)
	}
	if n := failed.Load(); n > 0 {
		m.log.Warn("vuln: cve enrichment requests failed", "failed", n, "requested", len(ids))
	}
	if err := context.Cause(asking); err != nil {
		return err
	}
	if n := failed.Load(); n > 0 {
		return fmt.Errorf("%d of %d cve lookups failed", n, len(ids))
	}
	return nil
}

func readCache(ctx context.Context, q *db.Queries, keys []string, now time.Time) (hits map[string][]cachedHit, truncated map[string]int, gaps map[string]string, err error) {
	cached, err := q.GetVulnMatchCache(ctx, db.GetVulnMatchCacheParams{Keys: keys, FreshAfter: ts(now.Add(-matchCacheTTL))})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("read match cache: %w", err)
	}
	hits, truncated, gaps = map[string][]cachedHit{}, map[string]int{}, map[string]string{}
	var ids []string
	for _, c := range cached {
		var hs []cachedHit
		if json.Unmarshal(c.Hits, &hs) == nil {
			hits[c.ItemKey] = hs
			if c.Truncated {
				truncated[c.ItemKey] = max(int(c.Total), len(hs), 1)
			}
			if gap, ok := strings.CutPrefix(c.Status, gapStatus); ok {
				gaps[c.ItemKey] = gap
			}
			for _, h := range hs {
				ids = append(ids, h.ID)
			}
		}
	}
	if len(ids) == 0 {
		return hits, truncated, gaps, nil
	}
	fresh, err := q.ListFreshVulnCveIDs(ctx, db.ListFreshVulnCveIDsParams{Ids: uniq(ids), FreshAfter: ts(now.Add(-cveCacheTTL))})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("read cve cache: %w", err)
	}
	have := map[string]bool{}
	for _, id := range fresh {
		have[id] = true
	}
	for k, hs := range hits {
		for _, h := range hs {
			if !have[h.ID] {
				delete(hits, k)
				delete(truncated, k)
				break
			}
		}
	}
	return hits, truncated, gaps, nil
}

// fetchMissing sends the items the cache lacks to cveapi in batches and stores each batch as it arrives.
func (m *matcher) fetchMissing(ctx context.Context, q *db.Queries, miss []plannedItem, answers map[string]itemAnswer, cred credential, st *matchStats) error {
	var missPURL, missCPE []matchItem
	for _, it := range miss {
		if it.kind == "cpe" {
			missCPE = append(missCPE, matchItem{Ref: it.key, CPE: it.key})
		} else {
			missPURL = append(missPURL, matchItem{Ref: it.key, PURL: it.key})
		}
	}
	for _, batch := range []struct {
		path  string
		items []matchItem
	}{{"/v1/match/packages", missPURL}, {"/v1/match/cpe", missCPE}} {
		for start := 0; start < len(batch.items); start += maxMatchItems {
			end := min(start+maxMatchItems, len(batch.items))
			chunk := batch.items[start:end]
			st.sent += len(chunk)
			results, err := m.matchSplit(ctx, cred, batch.path, chunk)
			if err != nil {
				return fmt.Errorf(matchFailed+" %w", err)
			}
			if err := m.storeResults(ctx, q, batch.path, chunk, results, answers, st); err != nil {
				return err
			}
		}
	}
	return nil
}

// matchSplit halves a batch whose answer is over the response cap; a single item that is still too large stays unanswered.
func (m *matcher) matchSplit(ctx context.Context, cred credential, path string, chunk []matchItem) ([]matchResult, error) {
	results, err := m.api.match(ctx, cred, path, chunk)
	if !errors.Is(err, errResponseTooLarge) {
		return results, err
	}
	if len(chunk) == 1 {
		m.log.Warn("vuln: cveapi answer for one item is over the response cap", "item", chunk[0].Ref)
		return nil, nil
	}
	half := len(chunk) / 2
	a, err := m.matchSplit(ctx, cred, path, chunk[:half])
	if err != nil {
		return nil, err
	}
	b, err := m.matchSplit(ctx, cred, path, chunk[half:])
	if err != nil {
		return nil, err
	}
	return append(a, b...), nil
}

func (m *matcher) licenceDoc(ctx context.Context, host string) string {
	if m.lic == nil {
		return ""
	}
	return m.lic.OnlineDocument(ctx, host, Module)
}

func (m *matcher) storeResults(ctx context.Context, q *db.Queries, path string, asked []matchItem, results []matchResult, answers map[string]itemAnswer, st *matchStats) error {
	var keys, kinds, statuses []string
	var counts []int32
	var truncs []bool
	var blobs [][]byte
	kind := "purl"
	if strings.HasSuffix(path, "/cpe") {
		kind = "cpe"
	}
	docs := map[string]json.RawMessage{}
	stubs := map[string]bool{}
	waiting := make(map[string]bool, len(asked))
	for _, it := range asked {
		waiting[it.Ref] = true
	}
	for _, r := range results {
		if !waiting[r.Ref] {
			continue
		}
		if r.Status != "ok" {
			if r.Status != "" {
				st.refuse(r.Ref, r.Status == "unsupported_ecosystem")
			}
			continue
		}
		gap, status := gapNames(r.CoverageGap), r.Status
		if gap != "" {
			status = gapStatus + gap
		}
		delete(waiting, r.Ref)
		hs := []cachedHit{}
		seen := map[string]bool{}
		for _, v := range r.Vulnerabilities {
			if v.VersionCheck == "name_only" || v.VersionCheck == "no_range_data" || v.VulnID == "" || len(v.VulnID) > maxVulnIDLength || seen[v.VulnID] {
				continue
			}
			if len(hs) >= maxVulnsPerItem {
				r.Truncated = true
				break
			}
			seen[v.VulnID] = true
			hs = append(hs, cachedHit{ID: v.VulnID, Fixed: shortVersions(v.FixedVersions), Range: store.CutText(v.MatchedRange, maxVersionLength), NotMacOS: kind == "cpe" && notMacOS(v)})
			if len(v.Summary) > 0 && len(v.Summary) <= maxCVEDoc {
				docs[v.VulnID] = v.Summary
			} else if _, ok := docs[v.VulnID]; !ok {
				stubs[v.VulnID] = true
			}
		}
		b, err := json.Marshal(hs)
		if err != nil {
			return err
		}
		total := len(hs)
		if r.Truncated {
			total = min(max(len(r.Vulnerabilities), r.Total), math.MaxInt32)
		}
		answers[r.Ref] = itemAnswer{hits: len(hs), truncated: r.Truncated, total: total, gap: gap}
		counts = append(counts, int32(total))
		truncs = append(truncs, r.Truncated)
		keys = append(keys, r.Ref)
		kinds = append(kinds, kind)
		statuses = append(statuses, status)
		blobs = append(blobs, b)
	}
	var stubIDs []string
	for id := range stubs {
		if _, ok := docs[id]; !ok {
			stubIDs = append(stubIDs, id)
		}
	}
	if len(stubIDs) > 0 {
		if err := q.TouchVulnCveStubs(ctx, stubIDs); err != nil {
			return fmt.Errorf("store advisory stubs: %w", err)
		}
	}
	for id, raw := range docs {
		if err := upsertCVE(ctx, q, cveParams(id, raw)); err != nil {
			return fmt.Errorf("store cve %s: %w", id, err)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	if err := q.UpsertVulnMatchCache(ctx, db.UpsertVulnMatchCacheParams{Keys: keys, Kinds: kinds, Statuses: statuses, Hits: blobs, Totals: counts, Truncated: truncs}); err != nil {
		return fmt.Errorf("store match cache: %w", err)
	}
	return nil
}

type cveSummaryDoc struct {
	Published *time.Time `json:"published"`
	Summary   *string    `json:"summary"`
	CVSS      *struct {
		Score    float64 `json:"score"`
		Vector   string  `json:"vector"`
		Severity string  `json:"severity"`
	} `json:"cvss"`
	Enrichment struct {
		EPSS *struct {
			Score      float64 `json:"score"`
			Percentile float64 `json:"percentile"`
		} `json:"epss"`
		KEV *struct {
			Listed          bool `json:"listed"`
			KnownRansomware bool `json:"known_ransomware"`
		} `json:"kev"`
	} `json:"enrichment"`
	Flags *struct {
		Remote     bool    `json:"remote"`
		HasExploit bool    `json:"has_exploit"`
		InKEV      bool    `json:"in_kev"`
		Status     *string `json:"status"`
	} `json:"flags"`
}

func normSeverity(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "critical":
		return "critical"
	case "high":
		return "high"
	case "medium", "moderate":
		return "medium"
	case "low", "none":
		return "low"
	}
	return "unknown"
}

func cveParams(id string, raw json.RawMessage) db.UpsertVulnCveParams {
	var d cveSummaryDoc
	_ = json.Unmarshal(raw, &d)
	p := db.UpsertVulnCveParams{ID: id, Severity: "unknown", Doc: raw}
	if d.CVSS != nil {
		score := float32(d.CVSS.Score)
		p.Cvss = &score
		if d.CVSS.Vector != "" {
			v := d.CVSS.Vector
			p.CvssVector = &v
		}
		p.Severity = normSeverity(d.CVSS.Severity)
	}
	if e := d.Enrichment.EPSS; e != nil {
		s, pc := float32(e.Score), float32(e.Percentile)
		p.Epss, p.EpssPercentile = &s, &pc
	}
	if k := d.Enrichment.KEV; k != nil && k.Listed {
		p.Kev, p.KevRansomware = true, k.KnownRansomware
	}
	if f := d.Flags; f != nil {
		p.Remote, p.HasExploit = f.Remote, f.HasExploit
		p.Kev = p.Kev || f.InKEV
		if f.Status != nil {
			rej := strings.EqualFold(strings.TrimSpace(*f.Status), "rejected")
			p.Rejected = &rej
		}
	}
	if d.Published != nil {
		p.Published = ts(*d.Published)
	}
	if d.Summary != nil && *d.Summary != "" {
		s := *d.Summary
		if len(s) > 4000 {
			s = s[:4000]
		}
		p.Summary = &s
	}
	return p
}

type kernelState struct {
	running, candidate         string
	runningCVEs, candidateCVEs int
}

// persist stores the result of a scan. An empty one stores nothing when the host has a good result, and never counts in the risk history.
func (m *matcher) persist(ctx context.Context, d *database.DB, hostID, scanID string, inv *Inventory, rows []vulnRow, findings []finding, ks kernelState, now time.Time, empty bool, st *matchStats) (superseded, kept bool, err error) {
	fwOff := firewallOff(inv.Firewall)

	tx, err := d.BeginLong(ctx)
	if err != nil {
		return false, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	if err := q.LockVulnHost(ctx, hostID); err != nil {
		return false, false, err
	}
	if latest, err := q.GetLatestVulnScanID(ctx, hostID); err == nil && latest != scanID {
		return true, false, nil
	}
	before, err := q.GetVulnResult(ctx, db.GetVulnResultParams{HostID: hostID, NoData: noDataMark, Kept: keptMark, Dropped: droppedMark})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, false, err
	}
	changed := otherSystem(before.System, systemOf(inv))
	if empty && before.Good && !changed {
		return false, true, nil
	}
	report, err := loadPackageReport(ctx, tx, hostID)
	if err != nil {
		return false, false, fmt.Errorf("load package report: %w", err)
	}
	prior, err := loadPriorKernel(ctx, tx, hostID)
	if err != nil {
		return false, false, fmt.Errorf("load the kernel of the last scan: %w", err)
	}
	earlier, err := storedRows(ctx, tx, hostID, slices.AppendSeq([]string{}, maps.Keys(st.cutTotals)))
	if err != nil {
		return false, false, fmt.Errorf("load earlier vulnerabilities: %w", err)
	}
	if earlier, err = dropRejected(ctx, q, earlier); err != nil {
		return false, false, err
	}
	found := newOffers(inv, report, prior)
	fixes, err := installedFixes(ctx, q, inv, &found.kernels)
	if err != nil {
		return false, false, fmt.Errorf("load the fixes of the installed kernel: %w", err)
	}
	if fixes, err = dropRejected(ctx, q, fixes); err != nil {
		return false, false, err
	}
	rows = merge(found.restate(rows), found.kernelRows(earlier, st.cutTotals, st.kernelAnswered))
	if !changed {
		rows = merge(rows, found.cutRows(earlier, st.cutTotals))
	}
	rows = merge(rows, found.kernelRows(fixes, nil, true))
	st.cves, st.lists = countDistinct(rows), countCutLists(rows, st.cutTotals)
	for i := range st.lists {
		name := st.lists[i].Package
		st.lists[i].version, st.lists[i].key = found.askedVersion(name), st.cutKeys[name]
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.CVE)
	}
	info, err := loadCVEInfo(ctx, q, uniq(ids))
	if err != nil {
		return false, false, err
	}
	risk := hostRisk(rows, info, fwOff)
	for _, r := range rows {
		if r.Source == "kernel" && r.Status == statusFixable {
			ks.candidateCVEs++
		}
	}
	seen := ts(now)
	for batch := range slices.Chunk(rows, rowBatch) {
		p := db.UpsertHostVulnerabilitiesParams{HostID: hostID, SeenAt: seen}
		for _, r := range batch {
			p.CveIds = append(p.CveIds, r.CVE)
			p.PackageNames = append(p.PackageNames, r.Package)
			p.SourcePackages = append(p.SourcePackages, r.SourcePkg)
			p.InstalledVersions = append(p.InstalledVersions, r.Installed)
			p.FixedVersions = append(p.FixedVersions, r.Fixed)
			p.CandidateVersions = append(p.CandidateVersions, r.Candidate)
			p.Sources = append(p.Sources, r.Source)
			p.Statuses = append(p.Statuses, r.Status)
			p.Exposed = append(p.Exposed, r.Exposed)
		}
		if err := q.UpsertHostVulnerabilities(ctx, p); err != nil {
			return false, false, fmt.Errorf("store host vulnerabilities: %w", err)
		}
	}
	if err := q.DeleteStaleHostVulnerabilities(ctx, db.DeleteStaleHostVulnerabilitiesParams{HostID: hostID, SeenAt: seen}); err != nil {
		return false, false, err
	}
	for _, f := range findings {
		data, _ := json.Marshal(f.Data)
		if err := q.UpsertHostFinding(ctx, db.UpsertHostFindingParams{HostID: hostID, Kind: f.Kind, Ref: f.Ref, Severity: f.Severity, Title: f.Title, Detail: f.Detail, Data: data, SeenAt: seen}); err != nil {
			return false, false, fmt.Errorf("store finding: %w", err)
		}
	}
	if err := q.DeleteStaleHostFindings(ctx, db.DeleteStaleHostFindingsParams{HostID: hostID, SeenAt: seen}); err != nil {
		return false, false, err
	}

	n := countStates(rows, info)
	newest := newestKernel(inv)
	rebootRequired := inv.Kernel.RebootRequired || (newest != "" && inv.Kernel.Running != "" && newest != inv.Kernel.Running)
	backend := inv.Firewall.Backend
	if backend == "" {
		backend = "none"
	}
	if err := q.UpsertVulnHostState(ctx, db.UpsertVulnHostStateParams{
		HostID: hostID, Risk: float32(risk), Cves: n.all, Critical: n.severity["critical"], High: n.severity["high"], Medium: n.severity["medium"], Low: n.severity["low"],
		Kev: n.kev, Fixable: n.status[statusFixable], NoFix: n.status[statusNoFix], Reboot: n.status[statusRebootRequired],
		Exposed: n.exposed, FirewallBackend: backend, FirewallActive: !fwOff, RebootRequired: rebootRequired, Findings: int32(len(findings)), Unconfirmed: n.status[statusUnconfirmed],
		KernelRunning: ks.running, KernelCandidate: ks.candidate, KernelCvesRunning: int32(ks.runningCVEs), KernelCvesCandidate: int32(ks.candidateCVEs),
	}); err != nil {
		return false, false, err
	}
	if empty {
		return false, false, tx.Commit(ctx)
	}
	if err := q.UpsertVulnRiskHistory(ctx, db.UpsertVulnRiskHistoryParams{HostID: hostID, Risk: float32(risk), Critical: n.severity["critical"], High: n.severity["high"]}); err != nil {
		return false, false, err
	}
	return false, false, tx.Commit(ctx)
}

func loadCVEInfo(ctx context.Context, q *db.Queries, ids []string) (map[string]cveInfo, error) {
	out := map[string]cveInfo{}
	for part := range slices.Chunk(ids, idBatch) {
		rows, err := q.ListVulnCveInfo(ctx, part)
		if err != nil {
			return nil, fmt.Errorf("load cve info: %w", err)
		}
		for _, c := range rows {
			ci := cveInfo{Severity: c.Severity, KEV: c.Kev}
			if c.Epss != nil {
				ci.EPSS = float64(*c.Epss)
			}
			out[c.ID] = ci
		}
	}
	return out, nil
}

type rejectCounterKey struct{}

func withRejectCounter(ctx context.Context) (context.Context, *atomic.Int64) {
	c := &atomic.Int64{}
	return context.WithValue(ctx, rejectCounterKey{}, c), c
}

func upsertCVE(ctx context.Context, q cveStore, p db.UpsertVulnCveParams) error {
	newly, err := q.UpsertVulnCve(ctx, p)
	if err == nil && newly {
		if c, ok := ctx.Value(rejectCounterKey{}).(*atomic.Int64); ok {
			c.Add(1)
		}
	}
	return err
}

func dropRejected(ctx context.Context, q *db.Queries, rows []vulnRow) ([]vulnRow, error) {
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.CVE)
	}
	if len(ids) == 0 {
		return rows, nil
	}
	rejected, err := q.ListRejectedVulnCveIDs(ctx, uniq(ids))
	if err != nil {
		return nil, fmt.Errorf("load rejected cves: %w", err)
	}
	if len(rejected) == 0 {
		return rows, nil
	}
	drop := make(map[string]bool, len(rejected))
	for _, id := range rejected {
		drop[id] = true
	}
	return slices.DeleteFunc(rows, func(r vulnRow) bool { return drop[r.CVE] }), nil
}

func countDistinct(rows []vulnRow) int {
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.CVE] = true
	}
	return len(seen)
}

func uniq(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func ts(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t, Valid: true}
}

var otherOSTargets = map[string]bool{"windows": true, "android": true, "iphone_os": true, "ipados": true, "linux": true, "linux_kernel": true, "chrome_os": true, "freebsd": true}

// cveapi caps the criteria and platforms it lists per hit, so a full list may have lost the macOS entry.
const (
	cveapiMaxCriteria  = 10
	cveapiMaxPlatforms = 10
)

// notMacOS reports a CPE hit that applies only elsewhere: every matched criterion targets another OS, or its configuration requires a platform that is not macOS.
func notMacOS(h matchHit) bool {
	if len(h.Criteria) > 0 && len(h.Criteria) < cveapiMaxCriteria {
		applies := false
		for _, c := range h.Criteria {
			f := strings.Split(c, ":")
			if len(f) < 11 || !otherOSTargets[strings.ToLower(f[10])] {
				applies = true
				break
			}
		}
		if !applies {
			return true
		}
	}
	if !h.RequiresOS || len(h.Platforms) == 0 || len(h.Platforms) >= cveapiMaxPlatforms {
		return false
	}
	for _, p := range h.Platforms {
		f := strings.Split(strings.ToLower(p), ":")
		if len(f) < 5 || f[2] != "o" || (f[3] == "apple" && strings.HasPrefix(f[4], "mac")) {
			return false
		}
	}
	return true
}
