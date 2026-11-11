package vuln

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	taskMatch      = "vuln:match"
	queueVuln      = "vuln"
	matchCacheTTL  = 24 * time.Hour
	cveCacheTTL    = 7 * 24 * time.Hour
	staleScanAfter = 30 * time.Minute
)

type matchPayload struct {
	HostID string `json:"host_id"`
	ScanID string `json:"scan_id"`
	Host   string `json:"host,omitempty"`
}

func newMatchTask(hostID, scanID, host string) (*asynq.Task, error) {
	b, err := json.Marshal(matchPayload{HostID: hostID, ScanID: scanID, Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(taskMatch, b, asynq.Queue(queueVuln), asynq.MaxRetry(2), asynq.Timeout(15*time.Minute), asynq.Retention(24*time.Hour)), nil
}

type matcher struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	lic       *license.Service
	api       *cveapiClient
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
	stats, err := m.run(ctx, d, p)
	errMsg := (*string)(nil)
	status := "completed"
	switch {
	case err != nil:
		status = "failed"
		s := err.Error()
		errMsg = &s
	case stats.superseded:
		status = "superseded"
		s := "A newer inventory from this host replaced this scan"
		errMsg = &s
	case stats.unanswered > 0 || stats.truncated > 0:
		status = "partial"
		s := fmt.Sprintf("%d items not answered by the CVE service; %d items had more than %d CVEs and list only the newest %d", stats.unanswered, stats.truncated, maxVulnsPerItem, maxVulnsPerItem)
		errMsg = &s
	}
	if ferr := d.Queries.FinishVulnScan(ctx, db.FinishVulnScanParams{
		ID: p.ScanID, Status: status, ItemsTotal: int32(stats.total), ItemsSent: int32(stats.sent),
		CacheHits: int32(stats.cacheHits), CvesFound: int32(stats.cves), ItemsUnanswered: int32(stats.unanswered), Error: errMsg,
	}); ferr != nil {
		m.log.Warn("vuln: finish scan", "scan_id", p.ScanID, "error", ferr)
	}
	m.log.Info("vuln scan matched", "host_id", p.HostID, "scan_id", p.ScanID, "status", status,
		"items_total", stats.total, "items_sent", stats.sent, "cache_hits", stats.cacheHits, "cves", stats.cves)
	if err != nil && retryable(err) {
		return err
	}
	return nil
}

func retryable(err error) bool {
	if errors.Is(err, errNoCredentials) {
		return false
	}
	var ae *apiError
	if errors.As(err, &ae) {
		return ae.Status >= 500 || ae.Status == http.StatusTooManyRequests
	}
	return errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "cveapi match:")
}

type matchStats struct {
	total, sent, cacheHits, cves, unanswered, truncated int
	superseded                                          bool
}

func (m *matcher) run(ctx context.Context, d *database.DB, p matchPayload) (matchStats, error) {
	var st matchStats
	q := d.Queries
	now := time.Now().UTC()
	_ = q.FailStaleVulnScans(ctx, ts(now.Add(-staleScanAfter)))
	if m.lic != nil && m.lic.ForHost(ctx, p.Host).Module(Module) != license.ModuleActive {
		return st, errors.New("the pmvas module is not active for this context")
	}
	if latest, err := q.GetLatestVulnScanID(ctx, p.HostID); err == nil && latest != p.ScanID {
		st.superseded = true
		return st, nil
	}
	row, err := q.GetVulnInventory(ctx, p.HostID)
	if err != nil {
		return st, fmt.Errorf("load inventory: %w", err)
	}
	var inv Inventory
	if err := json.Unmarshal(row.Inventory, &inv); err != nil {
		return st, fmt.Errorf("decode inventory: %w", err)
	}
	items := planItems(&inv)
	st.total = len(items)
	keys := make([]string, len(items))
	for i, it := range items {
		keys[i] = it.key
	}
	hits, truncated, err := readCache(ctx, q, keys, now)
	if err != nil {
		return st, err
	}
	missing := missingKeys(items, hits)
	st.cacheHits = st.total - len(missing)
	budget := m.lookupBudget(ctx, q, p.Host)
	var cred credential
	var credErr error
	credOnce := false
	getCred := func() (credential, error) {
		if !credOnce {
			cred, credErr = m.api.credential(m.licenceDoc(ctx, p.Host), p.Host)
			credOnce = true
		}
		return cred, credErr
	}
	if len(missing) > 0 {
		if budget >= 0 && len(missing) > budget {
			return st, errLookupsExhausted
		}
		c, err := getCred()
		if err != nil {
			return st, err
		}
		if err := m.fetchMissing(ctx, d, items, hits, truncated, now, c, &st); err != nil {
			return st, err
		}
	}
	if ids := m.unknownChangelogCVEs(ctx, q, items, now); len(ids) > 0 {
		if budget >= 0 {
			ids = ids[:max(0, min(len(ids), budget-st.sent))]
		}
		if c, err := getCred(); err == nil && len(ids) > 0 {
			st.sent += m.enrich(ctx, q, c, ids)
		}
	}
	_ = q.PruneVulnMatchCache(ctx, ts(now.Add(-2*matchCacheTTL)))
	_ = q.PruneVulnScanRequests(ctx)
	_ = q.PruneVulnScans(ctx)
	_ = q.PruneVulnRiskHistory(ctx)
	_ = q.PruneOrphanVulnCves(ctx, ts(now.Add(-30*24*time.Hour)))

	newestVersion := ""
	var ks kernelState
	for _, it := range items {
		if _, ok := hits[it.key]; !ok {
			st.unanswered++
		}
		if truncated[it.key] {
			st.truncated++
		}
		switch it.role {
		case roleKernelNewest:
			newestVersion = it.installed
		case roleKernelRunning:
			ks.running, ks.candidate, ks.runningCVEs = it.installed, it.candidate, len(hits[it.key])
		}
	}
	rows := classify(items, hits, newestVersion)
	st.cves = countDistinct(rows)
	for _, r := range rows {
		if r.Source == "kernel" && r.Status == statusFixable {
			ks.candidateCVEs++
		}
	}
	superseded, err := m.persist(ctx, d, p.HostID, p.ScanID, &inv, rows, ks, now)
	if err != nil {
		return st, err
	}
	st.superseded = superseded
	return st, nil
}

// lookupBudget returns the cveapi items this context may still send this month, or -1 when unlimited.
func (m *matcher) lookupBudget(ctx context.Context, q *db.Queries, host string) int {
	if m.lic == nil {
		return -1
	}
	e := m.lic.ForHost(ctx, host)
	lim, ok := e.Limits["pmvas_lookups_month"]
	if !ok || e.OverLimit != licfmt.OverLimitBlock {
		return -1
	}
	used, err := q.CountVulnLookupsThisMonth(ctx)
	if err != nil {
		return 0
	}
	return max(0, lim-int(used))
}

const (
	maxEnrichPerScan = 2000
	enrichInterval   = 120 * time.Millisecond
)

// unknownChangelogCVEs lists changelog CVE ids that have no fresh vuln_cves row, so their severity is unknown.
func (m *matcher) unknownChangelogCVEs(ctx context.Context, q *db.Queries, items []plannedItem, now time.Time) []string {
	var ids []string
	for _, it := range items {
		if it.candidate == "" {
			continue
		}
		for c := range it.changelogCVEs {
			ids = append(ids, c)
		}
	}
	ids = uniq(ids)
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

// enrich looks up each CVE id through /v1/search (one id per request, cveapi has no id list filter) and stores the projection; ids it cannot find get a stub.
func (m *matcher) enrich(ctx context.Context, q *db.Queries, cred credential, ids []string) int {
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
				doc, err := m.api.searchID(ctx, cred, id)
				var ae *apiError
				if errors.As(err, &ae) && ae.Status == http.StatusTooManyRequests {
					select {
					case <-ctx.Done():
					case <-time.After(5 * time.Second):
					}
					doc, err = m.api.searchID(ctx, cred, id)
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
			case <-ctx.Done():
			case <-pace.C:
			}
			if ctx.Err() != nil {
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
		if err := q.UpsertVulnCve(ctx, cveParams(r.id, r.doc)); err != nil {
			m.log.Warn("vuln: store enriched cve", "cve", r.id, "error", err)
		}
	}
	if len(missing) > 0 {
		_ = q.TouchVulnCveStubs(ctx, missing)
	}
	if n := failed.Load(); n > 0 {
		m.log.Warn("vuln: cve enrichment requests failed", "failed", n, "requested", len(ids))
	}
	return len(ids)
}

func readCache(ctx context.Context, q *db.Queries, keys []string, now time.Time) (map[string][]cachedHit, map[string]bool, error) {
	cached, err := q.GetVulnMatchCache(ctx, db.GetVulnMatchCacheParams{Keys: keys, FreshAfter: ts(now.Add(-matchCacheTTL))})
	if err != nil {
		return nil, nil, fmt.Errorf("read match cache: %w", err)
	}
	hits := map[string][]cachedHit{}
	truncated := map[string]bool{}
	var ids []string
	for _, c := range cached {
		var hs []cachedHit
		if json.Unmarshal(c.Hits, &hs) == nil {
			hits[c.ItemKey] = hs
			truncated[c.ItemKey] = c.Truncated
			for _, h := range hs {
				ids = append(ids, h.ID)
			}
		}
	}
	if len(ids) == 0 {
		return hits, truncated, nil
	}
	fresh, err := q.ListFreshVulnCveIDs(ctx, db.ListFreshVulnCveIDsParams{Ids: uniq(ids), FreshAfter: ts(now.Add(-cveCacheTTL))})
	if err != nil {
		return nil, nil, fmt.Errorf("read cve cache: %w", err)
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
	return hits, truncated, nil
}

func missingKeys(items []plannedItem, hits map[string][]cachedHit) []plannedItem {
	var out []plannedItem
	for _, it := range items {
		if _, ok := hits[it.key]; !ok {
			out = append(out, it)
		}
	}
	return out
}

// fetchMissing serialises cveapi fetches per context and re-reads the cache under the lock, so hosts scanning together send each item once.
func (m *matcher) fetchMissing(ctx context.Context, d *database.DB, items []plannedItem, hits map[string][]cachedHit, truncated map[string]bool, now time.Time, cred credential, st *matchStats) error {
	tx, err := d.BeginLong(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	if err := q.LockVulnFetch(ctx); err != nil {
		return err
	}
	miss := missingKeys(items, hits)
	keys := make([]string, len(miss))
	for i, it := range miss {
		keys[i] = it.key
	}
	again, againTrunc, err := readCache(ctx, q, keys, now)
	if err != nil {
		return err
	}
	for k, v := range again {
		hits[k], truncated[k] = v, againTrunc[k]
		st.cacheHits++
	}
	var missPURL, missCPE []matchItem
	for _, it := range missingKeys(items, hits) {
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
			results, err := m.api.match(ctx, cred, batch.path, chunk)
			if err != nil {
				return fmt.Errorf("cveapi match: %w", err)
			}
			if err := m.storeResults(ctx, q, batch.path, results, hits, truncated); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

func (m *matcher) licenceDoc(ctx context.Context, host string) string {
	if m.lic == nil {
		return ""
	}
	return m.lic.OnlineDocument(ctx, host, Module)
}

func (m *matcher) storeResults(ctx context.Context, q *db.Queries, path string, results []matchResult, hits map[string][]cachedHit, truncated map[string]bool) error {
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
	for _, r := range results {
		if r.Ref == "" || r.Status != "ok" {
			continue
		}
		hs := []cachedHit{}
		seen := map[string]bool{}
		for _, v := range r.Vulnerabilities {
			if v.VersionCheck == "name_only" || v.VersionCheck == "no_range_data" || v.VulnID == "" || seen[v.VulnID] {
				continue
			}
			seen[v.VulnID] = true
			hs = append(hs, cachedHit{ID: v.VulnID, Fixed: v.FixedVersions, Range: v.MatchedRange})
			if len(v.Summary) > 0 {
				docs[v.VulnID] = v.Summary
			} else if _, ok := docs[v.VulnID]; !ok {
				stubs[v.VulnID] = true
			}
		}
		b, err := json.Marshal(hs)
		if err != nil {
			return err
		}
		hits[r.Ref] = hs
		truncated[r.Ref] = r.Truncated
		counts = append(counts, int32(len(hs)))
		truncs = append(truncs, r.Truncated)
		keys = append(keys, r.Ref)
		kinds = append(kinds, kind)
		statuses = append(statuses, r.Status)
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
		if err := q.UpsertVulnCve(ctx, cveParams(id, raw)); err != nil {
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
		Remote     bool `json:"remote"`
		HasExploit bool `json:"has_exploit"`
		InKEV      bool `json:"in_kev"`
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

func (m *matcher) persist(ctx context.Context, d *database.DB, hostID, scanID string, inv *Inventory, rows []vulnRow, ks kernelState, now time.Time) (bool, error) {
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.CVE)
	}
	info, err := loadCVEInfo(ctx, d.Queries, uniq(ids))
	if err != nil {
		return false, err
	}
	findings := buildFindings(inv, rows, now)
	fwOff := firewallOff(inv.Firewall)
	risk := hostRisk(rows, info, fwOff)

	tx, err := d.BeginLong(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	if err := q.LockVulnHost(ctx, hostID); err != nil {
		return false, err
	}
	if latest, err := q.GetLatestVulnScanID(ctx, hostID); err == nil && latest != scanID {
		return true, nil
	}
	seen := ts(now)
	p := db.UpsertHostVulnerabilitiesParams{HostID: hostID, SeenAt: seen}
	for _, r := range rows {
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
	if len(rows) > 0 {
		if err := q.UpsertHostVulnerabilities(ctx, p); err != nil {
			return false, fmt.Errorf("store host vulnerabilities: %w", err)
		}
	}
	if err := q.DeleteStaleHostVulnerabilities(ctx, db.DeleteStaleHostVulnerabilitiesParams{HostID: hostID, SeenAt: seen}); err != nil {
		return false, err
	}
	for _, f := range findings {
		data, _ := json.Marshal(f.Data)
		if err := q.UpsertHostFinding(ctx, db.UpsertHostFindingParams{HostID: hostID, Kind: f.Kind, Ref: f.Ref, Severity: f.Severity, Title: f.Title, Detail: f.Detail, Data: data, SeenAt: seen}); err != nil {
			return false, fmt.Errorf("store finding: %w", err)
		}
	}
	if err := q.DeleteStaleHostFindings(ctx, db.DeleteStaleHostFindingsParams{HostID: hostID, SeenAt: seen}); err != nil {
		return false, err
	}

	counts := map[string]map[string]bool{}
	bump := func(k, cve string) {
		if counts[k] == nil {
			counts[k] = map[string]bool{}
		}
		counts[k][cve] = true
	}
	exposed := false
	for _, r := range rows {
		if r.Status == statusUnconfirmed {
			bump(statusUnconfirmed, r.CVE)
			continue
		}
		ci := info[r.CVE]
		sev := ci.Severity
		if sev == "" {
			sev = "unknown"
		}
		bump(sev, r.CVE)
		bump("all", r.CVE)
		if ci.KEV {
			bump("kev", r.CVE)
		}
		bump(r.Status, r.CVE)
		if r.Exposed {
			exposed = true
		}
	}
	for cve := range counts[statusUnconfirmed] {
		if counts["all"][cve] {
			delete(counts[statusUnconfirmed], cve)
		}
	}
	n := func(k string) int32 { return int32(len(counts[k])) }
	newest := newestKernel(inv.Kernel)
	rebootRequired := inv.Kernel.RebootRequired || (newest != "" && inv.Kernel.Running != "" && newest != inv.Kernel.Running)
	backend := inv.Firewall.Backend
	if backend == "" {
		backend = "none"
	}
	if err := q.UpsertVulnHostState(ctx, db.UpsertVulnHostStateParams{
		HostID: hostID, Risk: float32(risk), Cves: n("all"), Critical: n("critical"), High: n("high"), Medium: n("medium"), Low: n("low"),
		Kev: n("kev"), Fixable: n(statusFixable), NoFix: n(statusNoFix), Reboot: n(statusRebootRequired),
		Exposed: exposed, FirewallBackend: backend, FirewallActive: !fwOff, RebootRequired: rebootRequired, Findings: int32(len(findings)), Unconfirmed: n(statusUnconfirmed),
		KernelRunning: ks.running, KernelCandidate: ks.candidate, KernelCvesRunning: int32(ks.runningCVEs), KernelCvesCandidate: int32(ks.candidateCVEs),
	}); err != nil {
		return false, err
	}
	if err := q.UpsertVulnRiskHistory(ctx, db.UpsertVulnRiskHistoryParams{HostID: hostID, Risk: float32(risk), Critical: n("critical"), High: n("high")}); err != nil {
		return false, err
	}
	return false, tx.Commit(ctx)
}

func loadCVEInfo(ctx context.Context, q *db.Queries, ids []string) (map[string]cveInfo, error) {
	out := map[string]cveInfo{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.ListVulnCveInfo(ctx, ids)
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
	return out, nil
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
