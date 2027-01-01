package vuln

import (
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy/vulngate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var errLookupsExhausted = errors.New("monthly CVE lookup limit reached")

const (
	maxInventoryWire    = 16 << 20
	maxInventoryDecoded = 4 << 20
)

const (
	ingestPerContext = 2
	ingestPerProcess = 8
)

var (
	ingestMu     sync.Mutex
	ingestTotal  int
	ingestByHost = map[string]int{}
)

// acquireIngest caps concurrent inventory decodes per context and per process, so one context cannot take every slot.
func acquireIngest(host string) (func(), bool) {
	ingestMu.Lock()
	defer ingestMu.Unlock()
	if ingestTotal >= ingestPerProcess || ingestByHost[host] >= ingestPerContext {
		return nil, false
	}
	ingestTotal++
	ingestByHost[host]++
	return func() {
		ingestMu.Lock()
		defer ingestMu.Unlock()
		ingestTotal--
		if ingestByHost[host]--; ingestByHost[host] <= 0 {
			delete(ingestByHost, host)
		}
	}, true
}

type api struct {
	d   server.ModuleDeps
	cve *cveapiClient
}

func (a *api) q(r *http.Request) *db.Queries {
	return a.d.DB.DB(r.Context()).Queries
}

func (a *api) limit(r *http.Request, key string) (int, bool) {
	if a.d.License == nil {
		return 0, false
	}
	v, ok := a.d.License.Entitlements(r.Context()).Limits[key]
	return v, ok
}

// ingest handles POST /api/v1/hosts/vuln-inventory from the agent.
func (a *api) ingest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	apiID, apiKey := r.Header.Get("X-API-ID"), r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		handler.Error(w, http.StatusUnauthorized, "API credentials required")
		return
	}
	host := handler.AuthenticateAgentKey(ctx, w, a.d.Hosts, apiID, apiKey)
	if host == nil {
		return
	}
	if a.d.License != nil {
		if ref := a.d.License.Refuse(ctx, Module); ref != nil {
			license.WriteRefusal(w, ref)
			return
		}
	}
	if status, msg := ingestGate(ctx, a.d.VulnScanGate, host.ID); status != 0 {
		if status == http.StatusServiceUnavailable {
			w.Header().Set("Retry-After", "60")
		}
		handler.Error(w, status, msg)
		return
	}
	release, ok := acquireIngest(hostctx.TenantHostKey(ctx))
	if !ok {
		w.Header().Set("Retry-After", "60")
		handler.Error(w, http.StatusServiceUnavailable, "Server is busy, try again later")
		return
	}
	defer release()
	var body io.Reader = http.MaxBytesReader(w, r.Body, maxInventoryWire)
	if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		gz, err := gzip.NewReader(body)
		if err != nil {
			handler.Error(w, http.StatusBadRequest, "Invalid gzip body")
			return
		}
		defer func() { _ = gz.Close() }()
		body = gz
	}
	raw, err := io.ReadAll(io.LimitReader(body, maxInventoryDecoded+1))
	if err != nil {
		handler.Error(w, http.StatusBadRequest, "Could not read request body")
		return
	}
	if len(raw) > maxInventoryDecoded {
		handler.Error(w, http.StatusRequestEntityTooLarge, "Inventory is too large")
		return
	}
	inv, raw, err := decodeInventory(raw)
	if err != nil {
		handler.Error(w, http.StatusBadRequest, "Invalid inventory payload: "+err.Error())
		return
	}
	q := a.q(r)
	if lim, ok := a.limit(r, "pmvas"); ok {
		elsewhere, err := a.d.License.Elsewhere(ctx)
		claimed := false
		if err == nil {
			claimed, err = a.claimHostSlot(r, host.ID, lim-elsewhere.Limits["pmvas"])
		}
		if err != nil {
			handler.Error(w, http.StatusServiceUnavailable, "Could not check the CVE scanning host limit")
			return
		}
		if !claimed && a.overLimitBlocks(r, "pmvas", lim) {
			handler.JSON(w, http.StatusAccepted, limitSkip(skipHostLimit, shownLimit(ctx, lim)))
			return
		}
	}
	collected, err := time.Parse(time.RFC3339, inv.CollectedAt)
	if err != nil {
		collected = time.Now().UTC()
	}
	scanID := uuid.NewString()
	refused, err := a.admitScan(r, scanID, db.UpsertVulnInventoryParams{HostID: host.ID, CollectedAt: ts(collected), AgentVersion: truncate(inv.AgentVersion, 64), Inventory: raw})
	if err != nil {
		if a.d.Log != nil {
			a.d.Log.Warn("vuln: scan not recorded", "host_id", host.ID, "error", err)
		}
		handler.Error(w, http.StatusInternalServerError, "Failed to record scan")
		return
	}
	if refused != nil {
		handler.JSON(w, http.StatusAccepted, refused)
		return
	}
	task, err := newMatchTask(matchPayload{HostID: host.ID, ScanID: scanID, Host: hostctx.TenantHostKey(ctx)})
	if err == nil && a.d.Queue != nil {
		_, err = a.d.Queue.EnqueueContext(ctx, task)
	}
	if err != nil {
		note := failedMark + " " + problemError
		_ = q.FinishVulnScan(ctx, db.FinishVulnScanParams{ID: scanID, Status: "failed", Error: &note})
		handler.Error(w, http.StatusServiceUnavailable, "Failed to queue matching")
		return
	}
	handler.JSON(w, http.StatusAccepted, map[string]any{"scan_id": scanID})
}

// admitScan stores the inventory and starts its scan, or returns the answer for a host that may not scan now. The row of the day is locked
// first, so that uploads at the same time cannot share one scan of the allowance.
func (a *api) admitScan(r *http.Request, scanID string, inv db.UpsertVulnInventoryParams) (refused map[string]any, err error) {
	ctx := r.Context()
	d := a.d.DB.DB(ctx)
	lim, limited := a.limit(r, "pmvas_scans_day")
	blocks := a.refusesOverLimit(r)
	tx, err := d.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	if err := q.LockVulnScanDay(ctx, inv.HostID); err != nil {
		return nil, err
	}
	if limited {
		day, err := scanDay(ctx, q, inv.HostID)
		if err != nil {
			return nil, err
		}
		if reason, at := dayBlock(day, lim); reason != "" {
			if blocks {
				refused = limitSkip(reason, shownLimit(ctx, lim))
				refused["next_scan_at"] = at
				return refused, nil
			}
			a.warnOverLimit("pmvas_scans_day", lim)
		}
	}
	if _, err := q.IncrementVulnScanRequest(ctx, inv.HostID); err != nil {
		return nil, err
	}
	if err := nameResultSystem(ctx, q, inv.HostID); errors.Is(err, errInventoryUnreadable) {
		if a.d.Log != nil {
			a.d.Log.Warn("vuln: the system of the earlier results is not known", "host_id", inv.HostID, "error", err)
		}
	} else if err != nil {
		return nil, err
	}
	if err := q.UpsertVulnInventory(ctx, inv); err != nil {
		return nil, err
	}
	manual, err := q.TakeVulnManualRequest(ctx, inv.HostID)
	if err != nil {
		return nil, err
	}
	trigger := "agent"
	if manual {
		trigger = "manual"
	}
	if err := q.InsertVulnScan(ctx, db.InsertVulnScanParams{ID: scanID, HostID: inv.HostID, Trigger: trigger, Status: "matching"}); err != nil {
		return nil, err
	}
	return nil, tx.Commit(ctx)
}

const (
	skipHostLimit  = "host_limit"
	skipDailyLimit = "daily_limit"
	skipRetryWait  = "retry_wait"
	skipRunning    = "scan_running"
)

func optionalText(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func limitSkip(reason string, lim any) map[string]any {
	return map[string]any{"status": "skipped", "reason": reason, "limit": lim}
}

// shownLimit is nil in a workspace, which is not told the numbers of the licence.
func shownLimit(ctx context.Context, lim int) any {
	if hostctx.KindOf(ctx) == hostctx.KindWorkspace {
		return nil
	}
	return lim
}

type scanLimits struct {
	host, day       int
	hasHost, hasDay bool
	scanned         int64
	hidden          bool
}

func (a *api) scanLimits(r *http.Request, q *db.Queries) scanLimits {
	var l scanLimits
	l.host, l.hasHost = a.limit(r, "pmvas")
	l.day, l.hasDay = a.limit(r, "pmvas_scans_day")
	l.hidden = hostctx.KindOf(r.Context()) == hostctx.KindWorkspace
	if l.hasHost {
		l.scanned, _ = q.CountMacOrVulnHosts(r.Context(), "")
		elsewhere, _ := a.d.License.KnownElsewhere(r.Context())
		l.scanned += int64(elsewhere.Limits["pmvas"])
	}
	return l
}

func (l scanLimits) value(reason string) any {
	switch {
	case l.hidden:
		return nil
	case reason == skipDailyLimit:
		return l.day
	case reason == skipHostLimit:
		return l.host
	}
	return nil
}

func (l scanLimits) hostLimitReason(s db.ListVulnHostStatesRow) string {
	if l.hasHost && !s.HasSlot && !s.Scanned && !s.CountedMac && l.scanned >= int64(l.host) {
		return skipHostLimit
	}
	return ""
}

// scanBlock is why a scan of the host cannot start now, or "", and when it can if that is known.
func (a *api) scanBlock(ctx context.Context, q *db.Queries, s db.ListVulnHostStatesRow, l scanLimits, policyReason string) (string, *time.Time) {
	if unsupportedOS(s.OsType) {
		return "unsupported_os", nil
	}
	if policyReason != "" {
		return policyReason, nil
	}
	if reason := l.hostLimitReason(s); reason != "" {
		return reason, nil
	}
	if l.hasDay {
		if day, err := scanDay(ctx, q, s.HostID); err == nil {
			if reason, at := dayBlock(day, l.day); reason != "" {
				return reason, at
			}
		}
	}
	if a.d.Registry == nil {
		return "offline", nil
	}
	return agentSkipReason(a.d.Registry.Get(s.ApiID), hostctx.TenantHostKey(ctx)), nil
}

// claimHostSlot reports whether the host holds or has just taken one of the licence's pmvas host slots.
func (a *api) claimHostSlot(r *http.Request, hostID string, lim int) (bool, error) {
	ctx := r.Context()
	d := a.d.DB.DB(ctx)
	if scanned, err := d.Queries.IsVulnHostScanned(ctx, hostID); err != nil || scanned {
		return scanned, err
	}
	tx, err := d.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	if err := q.LockVulnHostSlots(ctx); err != nil {
		return false, err
	}
	n, err := q.ClaimVulnHostSlot(ctx, db.ClaimVulnHostSlotParams{HostID: hostID, Lim: int64(lim)})
	if err != nil {
		return false, err
	}
	if n == 0 {
		if scanned, err := q.IsVulnHostScanned(ctx, hostID); err != nil || !scanned {
			return false, err
		}
	}
	return true, tx.Commit(ctx)
}

func (a *api) canManage(r *http.Request) bool {
	allowed := false
	middleware.RequirePermission("can_manage_hosts", a.d.Permissions)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { allowed = true })).ServeHTTP(discardWriter{}, r)
	return allowed
}

type discardWriter struct{}

func (discardWriter) Header() http.Header         { return http.Header{} }
func (discardWriter) Write(b []byte) (int, error) { return len(b), nil }
func (discardWriter) WriteHeader(int)             {}

func (a *api) refusesOverLimit(r *http.Request) bool {
	return a.d.License == nil || a.d.License.Entitlements(r.Context()).OverLimit == licfmt.OverLimitBlock
}

func (a *api) overLimitBlocks(r *http.Request, key string, lim int) bool {
	if a.refusesOverLimit(r) {
		return true
	}
	a.warnOverLimit(key, lim)
	return false
}

func (a *api) warnOverLimit(key string, lim int) {
	if a.d.Log != nil {
		a.d.Log.Warn("licence limit exceeded; allowing because the licence is in warn mode", "limit_key", key, "limit", lim)
	}
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func round1(f float32) float64 {
	return math.Round(float64(f)*10) / 10
}

func tsPtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

func pgDate(t time.Time) pgtype.Date {
	return pgtype.Date{Time: t, Valid: true}
}

// summary handles GET /vulnerabilities/summary.
func (a *api) summary(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	place := a.placeForHostStates(w, r)
	if place == nil {
		return
	}
	defer place.Done()
	q, d := a.q(r), a.d.DB.DB(ctx)
	cves, err := countCVEs(ctx, d)
	ten := 10
	var packages []*packageAgg
	if err == nil {
		packages, err = vulnPackages(ctx, d, &ten)
	}
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load vulnerabilities")
		return
	}
	states, err := q.ListVulnHostStates(ctx, nil)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load hosts")
		return
	}
	atLimit, err := hostsAtLimit(ctx, q, nil)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load scans")
		return
	}
	totals := map[string]int{"hosts_not_checked": 0, "hosts_incomplete": 0, "cves": 0, "critical": 0, "high": 0, "medium": 0, "low": 0, "kev": 0, "fixable": 0, "not_offered": 0, "fix_unknown": 0, "no_fix": 0, "reboot_pending": 0, "hosts_scanned": 0, "hosts_total": len(states), "exposed": 0, "unconfirmed": 0, "unknown": 0}
	fix := map[string]int{"fixable": 0, "not_offered": 0, "fix_unknown": 0, "no_fix": 0, "reboot": 0, "mitigated": 0, "unconfirmed": 0}
	for _, c := range cves {
		if c.Status == statusUnconfirmed {
			totals["unconfirmed"] += c.N
			fix["unconfirmed"] += c.N
			continue
		}
		totals["cves"] += c.N
		if _, ok := totals[c.Severity]; ok {
			totals[c.Severity] += c.N
		}
		if c.KEV {
			totals["kev"] += c.N
		}
		if c.Exposed {
			totals["exposed"] += c.N
		}
		switch c.Status {
		case statusFixable:
			totals["fixable"] += c.N
			fix["fixable"] += c.N
		case statusRebootRequired:
			fix["reboot"] += c.N
		case statusNotOffered:
			totals["not_offered"] += c.N
			fix["not_offered"] += c.N
		case statusUnknown:
			totals["fix_unknown"] += c.N
			fix["fix_unknown"] += c.N
		case statusNoFix:
			totals["no_fix"] += c.N
			fix["no_fix"] += c.N
		}
	}
	var scores []float64
	byHost := []map[string]any{}
	var last, resets *time.Time
	limited := false
	for _, s := range states {
		unknown := atLimit[s.HostID].notChecked()
		if unknown {
			totals["hosts_not_checked"]++
			if l := atLimit[s.HostID]; l.reached && !l.hidden {
				limited = true
				if l.resets != nil && (resets == nil || l.resets.After(*resets)) {
					resets = l.resets
				}
			}
		}
		if s.Scanned && (s.RebootRequired || s.Reboot > 0) {
			totals["reboot_pending"]++
		}
		if !s.Scanned || unknown {
			continue
		}
		totals["hosts_scanned"]++
		if atLimit[s.HostID].lastIncomplete {
			totals["hosts_incomplete"]++
		}
		scores = append(scores, float64(s.Risk))
		byHost = append(byHost, map[string]any{"host_id": s.HostID, "hostname": s.Hostname, "critical": s.Critical, "high": s.High, "medium": s.Medium, "low": s.Low, "unknown": max(0, s.Cves-s.Critical-s.High-s.Medium-s.Low), "kev": s.Kev, "risk": round1(s.Risk), "last_scan_incomplete": atLimit[s.HostID].lastIncomplete, "counts_incomplete": atLimit[s.HostID].fewer(), "items_cut": atLimit[s.HostID].cuts, "results_incomplete": atLimit[s.HostID].partly, "cut_moved": movedPackages(atLimit[s.HostID].moved)})
		if s.LastScanAt.Valid && (last == nil || s.LastScanAt.Time.After(*last)) {
			t := s.LastScanAt.Time
			last = &t
		}
	}
	trendRows, _ := q.ListVulnRiskTrend(ctx, pgDate(time.Now().AddDate(0, 0, -30)))
	trend := []map[string]any{}
	for _, t := range trendRows {
		trend = append(trend, map[string]any{"date": t.Day.Time.Format("2006-01-02"), "score": math.Round(10*(0.6*float64(t.MaxRisk)+0.4*float64(t.AvgRisk))) / 10, "critical": t.Critical, "high": t.High})
	}
	markCut(packages, atLimit)
	top := []map[string]any{}
	for _, p := range packages {
		top = append(top, map[string]any{"name": p.Name, "cves": p.CVEs, "hosts": p.Hosts, "max_severity": p.MaxSeverity, "fix_version": p.FixVersion,
			"offered_fix_version": p.OfferedFix, "fixable": p.Fixable, "reboot": p.Reboot, "not_offered": p.NotOffered, "fix_unknown": p.FixUnknown, "fix_state": p.FixState, "can_patch": p.CanPatch, "no_fix": p.NoFix, "unconfirmed": p.Unconfirmed, "service_total": p.ServiceTotal, "counts_incomplete": p.Incomplete, "version_changed": p.Moved})
	}
	var cveLimit any
	if limited {
		cveLimit = map[string]any{"resets_at": resets}
	}
	place.JSON(map[string]any{
		"counts_incomplete": countsIncomplete(atLimit),
		"cve_limit":         cveLimit,
		"totals":            totals,
		"risk":              map[string]any{"score": fleetRisk(scores), "trend": trend},
		"severity_by_host":  byHost,
		"fixability":        fix,
		"top_packages":      top,
		"last_scan_at":      last,
	})
}

func (a *api) actions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	hosts, ok := scopeHosts(w, r, a.d.DB.DB(ctx))
	if !ok {
		return
	}
	place := a.placeForActions(w, r)
	if place == nil {
		return
	}
	defer place.Done()
	q := a.q(r)
	sum, err := a.sumActions(ctx, hosts)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load vulnerabilities")
		return
	}
	findings, err := actionFindings(ctx, a.d.DB.DB(ctx), hosts)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load findings")
		return
	}
	states, err := q.ListVulnHostStates(ctx, nil)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load hosts")
		return
	}
	items := sum.build(findings, inScope(states, hosts))
	if err := setKernelPackages(ctx, a.d.DB.DB(ctx), items); err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load pending updates")
		return
	}
	earlier, err := earlierResults(ctx, q)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load scans")
		return
	}
	for i := range items {
		items[i].noteAll(items[i].Hosts, earlier)
	}
	atLimit, err := hostsAtLimit(ctx, q, hosts)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load scans")
		return
	}
	place.JSON(map[string]any{"items": items, "counts_incomplete": countsIncomplete(atLimit)})
}

func pageParams(r *http.Request, def int) (int, int) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	size, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 500 {
		size = def
	}
	return page, size
}

func pageOffset(page, size int) int32 {
	return int32(min(page-1, math.MaxInt32/size) * size)
}

func (a *api) listCVEs(w http.ResponseWriter, r *http.Request) {
	ctx, d := r.Context(), a.d.DB.DB(r.Context())
	page, size := pageParams(r, 50)
	qs := r.URL.Query()
	f := cveFilter{Severity: strings.ToLower(qs.Get("severity")), Status: strings.ToLower(strings.ReplaceAll(qs.Get("status"), " ", "")),
		Search: strings.ToLower(strings.TrimSpace(qs.Get("search"))), Limit: size, Offset: int(pageOffset(page, size)), KEV: qs.Get("kev"),
		Package: qs.Get("package"), Exploit: qs.Get("exploit"), Exposed: qs.Get("exposed"), Sort: qs.Get("sort"), Order: qs.Get("order")}
	if id := qs.Get("host_id"); id != "" {
		f.Host = &id
	}
	if id := qs.Get("group_id"); id != "" {
		f.Group = &id
	}
	if ids := qs.Get("ids"); ids != "" {
		f.IDs = strings.Split(ids, ",")
	}
	if v := qs.Get("fixable"); v == "true" || v == "false" {
		f.Fixable = v
	}
	var shown []*cveAgg
	var total int
	var err error
	// Postgres has no text with a zero byte, so nothing matches it.
	nothing := strings.Contains(f.Search+f.Severity+f.Status+f.Package+qs.Get("host_id")+qs.Get("group_id")+qs.Get("ids"), "\x00")
	if nothing {
		f.Host, f.Group = nil, nil
	} else {
		shown, total, err = findCVEs(ctx, d, f)
	}
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load vulnerabilities")
		return
	}
	place := a.placeForCVEs(w, r, cveIDs(shown), f.Host)
	if place == nil {
		return
	}
	defer place.Done()
	if err := fillCVEs(ctx, d, shown, f.Host, f.Group); err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load vulnerabilities")
		return
	}
	earlier, err := earlierResults(ctx, a.q(r))
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load scans")
		return
	}
	for _, c := range shown {
		c.noteAll(c.Hosts, earlier)
	}
	hosts := []string{}
	if !nothing {
		var ok bool
		if hosts, ok = scopeHosts(w, r, d); !ok {
			return
		}
	}
	atLimit, err := hostsAtLimit(ctx, a.q(r), hosts)
	incomplete := false
	if err == nil {
		incomplete, err = f.incomplete(ctx, d, atLimit)
	}
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load scans")
		return
	}
	place.JSON(map[string]any{"items": nonNil(shown), "counts_incomplete": incomplete, "total": total, "page": page, "page_size": size})
}

func (a *api) getCVE(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := strings.ToUpper(chi.URLParam(r, "id"))
	q := a.q(r)
	hosts, ok := scopeHosts(w, r, a.d.DB.DB(ctx))
	if !ok {
		return
	}
	stored, err := q.GetVulnCveSize(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			handler.Error(w, http.StatusNotFound, "CVE not found")
			return
		}
		handler.Error(w, http.StatusInternalServerError, "Failed to load CVE")
		return
	}
	var lookups *lookupUsage
	if r.URL.Query().Get("full") == "1" && !stored.HasFull {
		if !a.canManage(r) {
			handler.Error(w, http.StatusForbidden, "Fetching the full CVE record needs the Manage hosts permission")
			return
		}
		doc, usage, err := a.fetchFull(r, id)
		if hostctx.KindOf(ctx) != hostctx.KindWorkspace {
			lookups = usage
		}
		if errors.Is(err, errLookupsExhausted) {
			handler.JSON(w, http.StatusTooManyRequests, map[string]any{"error": "Licence limit reached: CVE lookups per month", "code": "module_limit_reached", "limit_key": "pmvas_lookups_month"})
			return
		}
		if err != nil {
			if a.d.Log != nil {
				a.d.Log.Warn("vuln: full cve fetch failed", "cve", id, "error", err)
			}
			handler.Error(w, http.StatusBadGateway, "Could not fetch the full CVE record from the CVE service")
			return
		}
		if err := q.SetVulnCveFullDoc(ctx, db.SetVulnCveFullDocParams{ID: id, FullDoc: doc}); err != nil {
			handler.Error(w, http.StatusInternalServerError, "Failed to store the full CVE record")
			return
		}
		stored.TextBytes += int64(len(doc))
	}
	page, size := pageParams(r, 100)
	n, err := q.CountCveAffected(ctx, db.CountCveAffectedParams{CveID: id, HostIds: hosts})
	place := handler.PlaceToRead(w, r, hostVulnSize*min(n.Total, int64(size))+textCopies*(stored.TextBytes+n.RowBytes*min(n.Total, int64(size))), err)
	if place == nil {
		return
	}
	defer place.Done()
	c, err := q.GetVulnCve(ctx, id)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load CVE")
		return
	}
	affected, err := q.ListCveAffected(ctx, db.ListCveAffectedParams{CveID: id, HostIds: hosts, Lim: int32(size), Off: pageOffset(page, size)})
	var fixed []string
	if err == nil {
		fixed, err = q.ListCveFixedVersions(ctx, db.ListCveFixedVersionsParams{CveID: id, HostIds: hosts, Lim: shownFixedVersions + 1})
	}
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load affected hosts")
		return
	}
	earlier, err := earlierResults(ctx, q)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load scans")
		return
	}
	held, err := heldPackages(ctx, a.d.DB.DB(ctx), affected)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load affected hosts")
		return
	}
	aff := make([]map[string]any, 0, len(affected))
	for _, x := range affected {
		aff = append(aff, map[string]any{"host_id": x.HostID, "hostname": x.Hostname, "package": x.PackageName, "source_package": x.SourcePackage,
			"installed_version": x.InstalledVersion, "fixed_version": x.FixedVersion, "candidate_version": x.CandidateVersion,
			"status": x.Status, "fix_state": FixState(x.Status), "fix_note": fixNote(x.Source, x.Status, held[heldPackage{x.HostID, x.PackageName}]), "can_patch": canPatch(x.Source, x.Status), "exposed": x.Exposed, "source": x.Source, "results_from": new(earlierMark).note(x.HostID, earlier)})
	}
	atLimit, err := hostsAtLimit(ctx, q, hosts)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load scans")
		return
	}
	var full json.RawMessage
	if c.FullDoc != nil && page == 1 {
		full = c.FullDoc
	}
	place.JSON(map[string]any{
		"cve": map[string]any{"id": c.ID, "severity": c.Severity, "cvss": c.Cvss, "cvss_vector": c.CvssVector, "epss": c.Epss,
			"epss_percentile": c.EpssPercentile, "kev": c.Kev, "kev_ransomware": c.KevRansomware, "has_exploit": c.HasExploit,
			"remote": c.Remote, "published": tsPtr(c.Published), "summary": c.Summary, "full_fetched_at": tsPtr(c.FullFetchedAt), "full_doc": full},
		"affected":           aff,
		"counts_incomplete":  countsIncomplete(atLimit),
		"total":              n.Total,
		"page":               page,
		"page_size":          size,
		"hosts":              n.Hosts,
		"fixable_hosts":      n.FixableHosts,
		"fixed_versions":     nonNil(fixed[:min(len(fixed), shownFixedVersions)]),
		"fixed_versions_cut": len(fixed) > shownFixedVersions,
		"lookups":            lookups,
	})
}

func (a *api) fetchFull(r *http.Request, id string) (json.RawMessage, *lookupUsage, error) {
	doc := ""
	if a.d.License != nil {
		doc = a.d.License.OnlineDocument(r.Context(), hostctx.TenantHostKey(r.Context()), Module)
	}
	cred, err := a.cve.credential(doc, hostctx.TenantHostKey(r.Context()))
	if err != nil {
		return nil, nil, err
	}
	logID, err := a.reserveLookup(r, id)
	if err != nil {
		return nil, nil, err
	}
	full, usage, err := a.cve.vuln(r.Context(), cred, id)
	if err != nil {
		_ = a.q(r).DeleteVulnLookup(context.WithoutCancel(r.Context()), logID)
	}
	return full, usage, err
}

// reserveLookup records a full fetch in the lookup log under a per-context lock, so parallel fetches cannot all pass the monthly limit.
func (a *api) reserveLookup(r *http.Request, id string) (int64, error) {
	ctx := r.Context()
	d := a.d.DB.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	if err := q.LockVulnLookups(ctx); err != nil {
		return 0, err
	}
	if lim, ok := a.limit(r, "pmvas_lookups_month"); ok {
		n, err := q.CountVulnLookupsThisMonth(ctx)
		if err != nil {
			return 0, err
		}
		if n >= int64(lim) && a.overLimitBlocks(r, "pmvas_lookups_month", lim) {
			return 0, errLookupsExhausted
		}
	}
	logID, err := q.InsertVulnLookup(ctx, id)
	if err != nil {
		return 0, err
	}
	return logID, tx.Commit(ctx)
}

func (a *api) listPackages(w http.ResponseWriter, r *http.Request) {
	place := a.placeForPackages(w, r)
	if place == nil {
		return
	}
	defer place.Done()
	packages, err := vulnPackages(r.Context(), a.d.DB.DB(r.Context()), nil)
	var earlier map[string]time.Time
	if err == nil {
		earlier, err = earlierResults(r.Context(), a.q(r))
	}
	if err == nil {
		err = markPackages(r.Context(), a.d.DB.DB(r.Context()), packages, earlier)
	}
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load vulnerabilities")
		return
	}
	atLimit, err := hostsAtLimit(r.Context(), a.q(r), nil)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load scans")
		return
	}
	markCut(packages, atLimit)
	place.JSON(map[string]any{"items": packages, "counts_incomplete": countsIncomplete(atLimit)})
}

func hostRow(s db.ListVulnHostStatesRow, unknown int32, limitReason string, limitValue any) map[string]any {
	var value any
	if limitReason != "" {
		value = limitValue
	}
	return map[string]any{
		"limit_reason": optionalText(limitReason), "limit_value": value,
		"host_id": s.HostID, "hostname": s.Hostname, "os": strings.TrimSpace(s.OsType + " " + s.OsVersion), "scanned": s.Scanned,
		"risk": round1(s.Risk), "cves": s.Cves, "critical": s.Critical, "high": s.High, "medium": s.Medium, "low": s.Low,
		"kev": s.Kev, "fixable": s.Fixable, "reboot": s.Reboot, "not_offered": notOffered(s, unknown), "fix_unknown": unknown, "no_fix": s.NoFix, "reboot_pending": s.RebootRequired || s.Reboot > 0,
		"exposed": s.Exposed, "firewall": map[string]any{"backend": s.FirewallBackend, "active": s.FirewallActive},
		"findings": s.Findings, "unconfirmed": s.Unconfirmed, "last_scan_at": tsPtr(s.LastScanAt),
	}
}

func (a *api) listHosts(w http.ResponseWriter, r *http.Request) {
	place := a.placeForHostStates(w, r)
	if place == nil {
		return
	}
	defer place.Done()
	q := a.q(r)
	states, err := q.ListVulnHostStates(r.Context(), nil)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load hosts")
		return
	}
	atLimit, err := hostsAtLimit(r.Context(), q, nil)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load scans")
		return
	}
	unknown, err := unknownFixes(r.Context(), a.d.DB.DB(r.Context()), nil)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load vulnerabilities")
		return
	}
	limits := a.scanLimits(r, q)
	out := make([]map[string]any, 0, len(states))
	for _, s := range states {
		reason := ""
		if !clientscope.IsClient(r.Context()) {
			reason = limits.hostLimitReason(s)
		}
		out = append(out, addLimit(hostRow(s, unknown[s.HostID], reason, limits.value(reason)), s, atLimit))
	}
	place.JSON(map[string]any{"items": out, "counts_incomplete": countsIncomplete(atLimit)})
}

func (a *api) getHost(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := a.q(r)
	hostID := chi.URLParam(r, "hostId")
	n, err := q.GetVulnHostPageSize(ctx, hostID)
	place := handler.PlaceToRead(w, r, hostVulnSize*n.RowCount+textCopies*n.TextBytes+inventoryCopies*n.InventoryBytes, err)
	if place == nil {
		return
	}
	defer place.Done()
	states, err := q.ListVulnHostStates(ctx, &hostID)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load hosts")
		return
	}
	atLimit, err := hostsAtLimit(ctx, q, []string{hostID})
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load scans")
		return
	}
	unknown, err := unknownFixes(ctx, a.d.DB.DB(ctx), &hostID)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load vulnerabilities")
		return
	}
	var row map[string]any
	for _, s := range states {
		if s.HostID == hostID {
			limits := a.scanLimits(r, q)
			if clientscope.IsClient(ctx) {
				row = addLimit(hostRow(s, unknown[s.HostID], "", nil), s, atLimit)
				break
			}
			state, shown := a.scanState(r, q, s, limits), ""
			if block, ok := state["scan_block"].(map[string]any); ok && (block["reason"] == skipHostLimit || block["reason"] == skipDailyLimit) {
				shown, _ = block["reason"].(string)
			}
			row = addLimit(hostRow(s, unknown[s.HostID], shown, limits.value(shown)), s, atLimit)
			maps.Copy(row, state)
			break
		}
	}
	if row == nil {
		handler.Error(w, http.StatusNotFound, "Host not found")
		return
	}
	resp := map[string]any{"host": row, "collected_at": nil, "os": nil, "kernel": nil, "vulnerabilities": []any{}, "findings": []any{},
		"no_version": nil, "last_scan": a.lastScan(ctx, q, hostID), "listening": []any{}, "firewall": nil, "users": []any{}, "websites": []any{}, "unmanaged": []any{}, "collector_errors": []any{}}
	held := map[string]bool{}
	if inv, err := q.GetVulnInventory(ctx, hostID); err == nil {
		var parsed Inventory
		if json.Unmarshal(inv.Inventory, &parsed) == nil {
			for _, p := range parsed.Packages {
				if p.Held {
					held[p.Name] = true
				}
			}
			resp["collected_at"] = tsPtr(inv.CollectedAt)
			resp["no_version"] = unversioned(&parsed)
			parsed.Kernel.Fixes = nil
			resp["os"], resp["kernel"], resp["firewall"] = parsed.OS, parsed.Kernel, parsed.Firewall
			resp["listening"], resp["users"], resp["websites"] = nonNil(parsed.Listening), nonNil(parsed.Users), nonNil(parsed.Websites)
			resp["unmanaged"], resp["collector_errors"] = nonNil(readAgentBuilds(ctx).others(parsed.Unmanaged)), nonNil(parsed.CollectorErrors)
		}
	}
	if clientscope.IsClient(ctx) {
		resp["users"], resp["unmanaged"] = nil, nil
	}
	vulns, err := q.ListHostVulnerabilities(ctx, hostID)
	if err == nil {
		summaries := map[string]*string{}
		if rows, err := q.ListHostCveSummaries(ctx, hostID); err == nil {
			for _, s := range rows {
				summaries[s.ID] = s.Summary
			}
		}
		list := make([]map[string]any, 0, len(vulns))
		for _, v := range vulns {
			list = append(list, map[string]any{"cve_id": v.CveID, "severity": v.Severity, "cvss": v.Cvss, "epss": v.Epss, "kev": v.Kev,
				"package": v.PackageName, "source_package": v.SourcePackage, "installed_version": v.InstalledVersion, "fixed_version": v.FixedVersion,
				"candidate_version": v.CandidateVersion, "status": v.Status, "fix_state": FixState(v.Status), "fix_note": fixNote(v.Source, v.Status, held[v.PackageName]), "can_patch": canPatch(v.Source, v.Status), "exposed": v.Exposed, "source": v.Source, "summary": summaries[v.CveID]})
		}
		resp["vulnerabilities"] = list
	}
	if fs, err := q.ListFindings(ctx, db.ListFindingsParams{HostID: &hostID}); err == nil {
		resp["findings"] = findingRows(fs)
	}
	place.JSON(resp)
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func findingRows(fs []db.ListFindingsRow) []map[string]any {
	out := make([]map[string]any, 0, len(fs))
	for _, f := range fs {
		var data json.RawMessage
		if len(f.Data) > 0 {
			data = f.Data
		}
		out = append(out, map[string]any{"host_id": f.HostID, "hostname": f.Hostname, "kind": f.Kind, "ref": f.Ref, "severity": f.Severity,
			"title": f.Title, "detail": f.Detail, "data": data, "first_seen": tsPtr(f.FirstSeen), "last_seen": tsPtr(f.LastSeen)})
	}
	return out
}

// findingCursor names the last row of a page in the order of ListFindings, so that rows which come or go do not move the next page.
func findingCursor(f db.ListFindingsRow) string {
	b, _ := json.Marshal([]string{f.Severity, f.Hostname, f.Kind, f.Ref, f.HostID})
	return base64.RawURLEncoding.EncodeToString(b)
}

func readFindingCursor(s string, p *db.ListFindingsParams) bool {
	b, err := base64.RawURLEncoding.DecodeString(s)
	var v []string
	if err != nil || json.Unmarshal(b, &v) != nil || len(v) != 5 || strings.ContainsRune(strings.Join(v, ""), 0) {
		return false
	}
	rank := int32(4)
	if i := slices.Index([]string{"critical", "high", "medium", "low"}, v[0]); i >= 0 {
		rank = int32(i)
	}
	p.AfterRank, p.AfterName, p.AfterKind, p.AfterRef, p.AfterHost = &rank, v[1], v[2], v[3], v[4]
	return true
}

func (a *api) listFindings(w http.ResponseWriter, r *http.Request) {
	p := db.ListFindingsParams{}
	if k := r.URL.Query().Get("kind"); k != "" {
		p.Kind = &k
	}
	if h := r.URL.Query().Get("host_id"); h != "" {
		p.HostID = &h
	}
	_, size := pageParams(r, 500)
	limit := int32(size + 1)
	p.RowLimit = &limit
	if after := r.URL.Query().Get("after"); after != "" && !readFindingCursor(after, &p) {
		handler.Error(w, http.StatusBadRequest, "Invalid after value")
		return
	}
	total, err := a.q(r).CountFindings(r.Context(), db.CountFindingsParams{Kind: p.Kind, HostID: p.HostID})
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load findings")
		return
	}
	n, err := a.q(r).GetFindingsPageSize(r.Context(), db.GetFindingsPageSizeParams(p))
	place := handler.PlaceToRead(w, r, findingSize*n.RowCount+textCopies*n.TextBytes, err)
	if place == nil {
		return
	}
	defer place.Done()
	fs, err := a.q(r).ListFindings(r.Context(), p)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load findings")
		return
	}
	var next *string
	if len(fs) > size {
		fs = fs[:size]
		cursor := findingCursor(fs[size-1])
		next = &cursor
	}
	place.JSON(map[string]any{"items": findingRows(fs), "total": total, "page_size": size, "next": next})
}

// listServerNames shows all names of the website of a finding, of which a list of findings has only the first.
func (a *api) listServerNames(w http.ResponseWriter, r *http.Request) {
	host, ref := r.URL.Query().Get("host_id"), r.URL.Query().Get("ref")
	if strings.Contains(host+ref, "\x00") {
		handler.Error(w, http.StatusNotFound, "Finding not found")
		return
	}
	total, err := a.q(r).CountFindingServerNames(r.Context(), db.CountFindingServerNamesParams{HostID: host, Ref: ref})
	if errors.Is(err, pgx.ErrNoRows) {
		handler.Error(w, http.StatusNotFound, "Finding not found")
		return
	}
	page, size := pageParams(r, 500)
	var names []string
	if err == nil {
		names, err = a.q(r).ListFindingServerNames(r.Context(), db.ListFindingServerNamesParams{HostID: host, Ref: ref, Lim: int32(size), Off: pageOffset(page, size)})
	}
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load the names")
		return
	}
	handler.JSON(w, http.StatusOK, map[string]any{"items": nonNil(names), "total": total, "page": page, "page_size": size})
}

func (a *api) listScans(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	qs := r.URL.Query()
	page, size := pageParams(r, 50)
	f := scanFilter{Search: strings.TrimSpace(qs.Get("search")), Status: qs.Get("status"), Trigger: qs.Get("trigger"),
		Sort: qs.Get("sort"), Order: qs.Get("order"), Limit: size, Offset: int(pageOffset(page, size))}
	if h := qs.Get("host_id"); h != "" {
		f.Host = &h
	}
	if g := qs.Get("group_id"); g != "" {
		f.Group = &g
	}
	if strings.Contains(f.Search+f.Status+f.Trigger+qs.Get("host_id")+qs.Get("group_id"), "\x00") {
		handler.JSON(w, http.StatusOK, map[string]any{"items": []any{}, "total": 0, "page": page, "page_size": size})
		return
	}
	rows, total, err := findScans(ctx, a.d.DB.DB(ctx), f)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load scans")
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, s := range rows {
		row := readOutcome(s.Status, s.Error, s.ItemsTotal, s.ItemsUnanswered).fields()
		maps.Copy(row, map[string]any{"os": strings.TrimSpace(s.OsType + " " + s.OsVersion), "id": s.ID, "host_id": s.HostID, "hostname": s.Hostname, "trigger": s.Trigger,
			"started_at": tsPtr(s.StartedAt), "finished_at": tsPtr(s.FinishedAt), "items_total": s.ItemsTotal, "items_sent": s.ItemsSent, "items_unanswered": s.ItemsUnanswered,
			"cache_hits": s.CacheHits, "cves_found": s.CvesFound})
		out = append(out, row)
	}
	handler.JSON(w, http.StatusOK, map[string]any{"items": out, "total": total, "page": page, "page_size": size})
}

// AgentCapability is the capability an agent announces on its WebSocket connection when it can collect the inventory.
const AgentCapability = "vuln-inventory"

// agentSkipReason is why a connected agent cannot be asked for an inventory, or "".
func agentSkipReason(info agentregistry.ConnectionInfo, scope string) string {
	switch {
	case !info.Connected || !hostctx.SameContextHost(info.Scope, scope):
		return "offline"
	case !info.HasCapability(AgentCapability):
		return "agent_update_required"
	}
	return ""
}

func unsupportedOS(osType string) bool {
	o := strings.ToLower(osType)
	for _, k := range []string{"windows", "freebsd"} {
		if strings.Contains(o, k) {
			return true
		}
	}
	return false
}

func ingestGate(ctx context.Context, gate vulngate.VulnScanGate, hostID string) (int, string) {
	if gate == nil {
		return 0, ""
	}
	on, err := gate.VulnScanningEnabled(ctx, hostID)
	switch {
	case err != nil:
		return http.StatusServiceUnavailable, "Could not check this host's policy, try again later"
	case !on:
		return http.StatusForbidden, "CVE scanning is turned off in this host's policy"
	}
	return 0, ""
}

func scanGateReasons(ctx context.Context, gate vulngate.VulnScanGate, hostIDs []string) map[string]string {
	out := make(map[string]string, len(hostIDs))
	if gate == nil || len(hostIDs) == 0 {
		return out
	}
	on, err := gate.VulnScanningEnabledFor(ctx, hostIDs)
	for _, id := range hostIDs {
		switch {
		case err != nil:
			out[id] = "policy_error"
		case !on[id]:
			out[id] = "policy_off"
		}
	}
	return out
}

func (a *api) triggerScan(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		HostIDs []string `json:"host_ids"`
		All     bool     `json:"all"`
	}
	if err := handler.DecodeJSON(r, &req); err != nil || (!req.All && len(req.HostIDs) == 0) {
		handler.Error(w, http.StatusBadRequest, "host_ids or all is required")
		return
	}
	q := a.q(r)
	states, err := q.ListVulnHostStates(ctx, nil)
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load hosts")
		return
	}
	want := map[string]bool{}
	for _, id := range req.HostIDs {
		want[id] = true
	}
	limits := a.scanLimits(r, q)
	queued, skipped := []map[string]any{}, []map[string]any{}
	skip := func(s db.ListVulnHostStatesRow, reason string, at *time.Time) {
		entry := map[string]any{"host_id": s.HostID, "hostname": s.Hostname, "reason": reason}
		if reason == skipHostLimit || reason == skipDailyLimit {
			entry["limit"] = limits.value(reason)
		}
		if at != nil {
			entry["next_scan_at"] = at
		}
		if len(req.HostIDs) == 1 && (reason == skipDailyLimit || reason == skipRetryWait) {
			entry["last_scan"] = a.lastScan(ctx, q, s.HostID)
		}
		skipped = append(skipped, entry)
	}
	selected := make([]db.ListVulnHostStatesRow, 0, len(states))
	for _, s := range states {
		if req.All || want[s.HostID] {
			selected = append(selected, s)
		}
	}
	ids := make([]string, 0, len(selected))
	for _, s := range selected {
		ids = append(ids, s.HostID)
	}
	policySkip := scanGateReasons(ctx, a.d.VulnScanGate, ids)
	for _, s := range selected {
		if reason, at := a.scanBlock(ctx, q, s, limits, policySkip[s.HostID]); reason != "" {
			skip(s, reason, at)
			continue
		}
		_ = q.SetVulnManualRequest(ctx, s.HostID)
		if err := a.d.Registry.SendJSONScoped(s.ApiID, hostctx.TenantHostKey(ctx), map[string]any{"type": "vuln_scan"}); err != nil {
			skip(s, "offline", nil)
			continue
		}
		if !s.Scanned && !s.HasSlot && !s.CountedMac {
			limits.scanned++
		}
		queued = append(queued, map[string]any{"host_id": s.HostID, "hostname": s.Hostname})
	}
	handler.JSON(w, http.StatusOK, map[string]any{"queued": queued, "skipped": skipped})
}
