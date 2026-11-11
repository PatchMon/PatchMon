package vuln

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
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
	if err != nil {
		status = "failed"
		s := err.Error()
		errMsg = &s
	}
	if ferr := d.Queries.FinishVulnScan(ctx, db.FinishVulnScanParams{
		ID: p.ScanID, Status: status, ItemsTotal: int32(stats.total), ItemsSent: int32(stats.sent),
		CacheHits: int32(stats.cacheHits), CvesFound: int32(stats.cves), Error: errMsg,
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
	total, sent, cacheHits, cves int
}

func (m *matcher) run(ctx context.Context, d *database.DB, p matchPayload) (matchStats, error) {
	var st matchStats
	q := d.Queries
	now := time.Now().UTC()
	_ = q.FailStaleVulnScans(ctx, ts(now.Add(-staleScanAfter)))
	if m.lic != nil && m.lic.ForHost(ctx, p.Host).Module(Module) != license.ModuleActive {
		return st, errors.New("the pmvas module is not active for this context")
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
	cached, err := q.GetVulnMatchCache(ctx, db.GetVulnMatchCacheParams{Keys: keys, FreshAfter: ts(now.Add(-matchCacheTTL))})
	if err != nil {
		return st, fmt.Errorf("read match cache: %w", err)
	}
	hits := map[string][]cachedHit{}
	totals := map[string]int{}
	for _, c := range cached {
		var hs []cachedHit
		if json.Unmarshal(c.Hits, &hs) == nil {
			hits[c.ItemKey] = hs
			totals[c.ItemKey] = int(c.Total)
		}
	}
	var cachedCVEs []string
	for _, hs := range hits {
		for _, h := range hs {
			cachedCVEs = append(cachedCVEs, h.ID)
		}
	}
	if len(cachedCVEs) > 0 {
		fresh, err := q.ListFreshVulnCveIDs(ctx, db.ListFreshVulnCveIDsParams{Ids: uniq(cachedCVEs), FreshAfter: ts(now.Add(-cveCacheTTL))})
		if err != nil {
			return st, fmt.Errorf("read cve cache: %w", err)
		}
		have := map[string]bool{}
		for _, id := range fresh {
			have[id] = true
		}
		for k, hs := range hits {
			for _, h := range hs {
				if !have[h.ID] {
					delete(hits, k)
					break
				}
			}
		}
	}

	var missPURL, missCPE []matchItem
	for _, it := range items {
		if _, ok := hits[it.key]; ok {
			st.cacheHits++
			continue
		}
		if it.kind == "cpe" {
			missCPE = append(missCPE, matchItem{Ref: it.key, CPE: it.key})
		} else {
			missPURL = append(missPURL, matchItem{Ref: it.key, PURL: it.key})
		}
	}
	if len(missPURL)+len(missCPE) > 0 {
		cred, err := m.api.credential(m.licenceDoc(ctx, p.Host))
		if err != nil {
			return st, err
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
					return st, fmt.Errorf("cveapi match: %w", err)
				}
				if err := m.storeResults(ctx, q, batch.path, results, hits, totals); err != nil {
					return st, err
				}
			}
		}
	}
	_ = q.PruneVulnMatchCache(ctx, ts(now.Add(-2*matchCacheTTL)))
	_ = q.PruneVulnScanRequests(ctx)
	_ = q.PruneVulnScans(ctx)
	_ = q.PruneVulnRiskHistory(ctx)
	_ = q.PruneOrphanVulnCves(ctx, ts(now.Add(-30*24*time.Hour)))

	newestVersion := ""
	for _, it := range items {
		if it.role == roleKernelNewest {
			newestVersion = it.installed
		}
	}
	rows := classify(items, hits, newestVersion)
	st.cves = countDistinct(rows)
	var ks kernelState
	for _, it := range items {
		switch it.role {
		case roleKernelRunning:
			ks.running, ks.runningCVEs = it.installed, totals[it.key]
		case roleKernelCandidate:
			ks.candidate, ks.candidateCVEs = it.installed, totals[it.key]
		}
	}
	if err := m.persist(ctx, d, p.HostID, &inv, rows, ks, now); err != nil {
		return st, err
	}
	return st, nil
}

func (m *matcher) licenceDoc(ctx context.Context, host string) string {
	if m.lic == nil {
		return ""
	}
	return m.lic.OnlineDocument(ctx, host, Module)
}

func (m *matcher) storeResults(ctx context.Context, q *db.Queries, path string, results []matchResult, hits map[string][]cachedHit, totals map[string]int) error {
	var keys, kinds, statuses []string
	var counts []int32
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
		totals[r.Ref] = max(r.Total, len(hs))
		counts = append(counts, int32(totals[r.Ref]))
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
	if err := q.UpsertVulnMatchCache(ctx, db.UpsertVulnMatchCacheParams{Keys: keys, Kinds: kinds, Statuses: statuses, Hits: blobs, Totals: counts}); err != nil {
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

func (m *matcher) persist(ctx context.Context, d *database.DB, hostID string, inv *Inventory, rows []vulnRow, ks kernelState, now time.Time) error {
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.CVE)
	}
	info, err := loadCVEInfo(ctx, d.Queries, uniq(ids))
	if err != nil {
		return err
	}
	findings := buildFindings(inv, rows, now)
	fwOff := firewallOff(inv.Firewall)
	risk := hostRisk(rows, info, fwOff)

	tx, err := d.BeginLong(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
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
			return fmt.Errorf("store host vulnerabilities: %w", err)
		}
	}
	if err := q.DeleteStaleHostVulnerabilities(ctx, db.DeleteStaleHostVulnerabilitiesParams{HostID: hostID, SeenAt: seen}); err != nil {
		return err
	}
	for _, f := range findings {
		data, _ := json.Marshal(f.Data)
		if err := q.UpsertHostFinding(ctx, db.UpsertHostFindingParams{HostID: hostID, Kind: f.Kind, Ref: f.Ref, Severity: f.Severity, Title: f.Title, Detail: f.Detail, Data: data, SeenAt: seen}); err != nil {
			return fmt.Errorf("store finding: %w", err)
		}
	}
	if err := q.DeleteStaleHostFindings(ctx, db.DeleteStaleHostFindingsParams{HostID: hostID, SeenAt: seen}); err != nil {
		return err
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
		Exposed: exposed, FirewallBackend: backend, FirewallActive: !fwOff, RebootRequired: rebootRequired, Findings: int32(len(findings)),
		KernelRunning: ks.running, KernelCandidate: ks.candidate, KernelCvesRunning: int32(ks.runningCVEs), KernelCvesCandidate: int32(ks.candidateCVEs),
	}); err != nil {
		return err
	}
	if err := q.UpsertVulnRiskHistory(ctx, db.UpsertVulnRiskHistoryParams{HostID: hostID, Risk: float32(risk), Critical: n("critical"), High: n("high")}); err != nil {
		return err
	}
	return tx.Commit(ctx)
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
