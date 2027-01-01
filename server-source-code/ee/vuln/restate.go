package vuln

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
)

const (
	taskRestateSweep = "vuln:restate-sweep"
	// sweepHosts is how many hosts one sweep queues, so that an upgrade does not fill the queue of a shared server.
	sweepHosts = 100
	// maxRestates is how often one task starts again for a report that came in meanwhile.
	maxRestates = 5
)

// stateCounts counts each CVE of a host once, in its best state.
type stateCounts struct {
	all, kev int32
	severity map[string]int32
	status   map[string]int32
	exposed  bool
}

func countStates(rows []vulnRow, info map[string]cveInfo) stateCounts {
	best := map[string]int{}
	n := stateCounts{severity: map[string]int32{}, status: map[string]int32{}}
	for _, r := range rows {
		best[r.CVE] = max(best[r.CVE], slices.Index(statusByRank, r.Status))
		n.exposed = n.exposed || r.Exposed && r.Status != statusUnconfirmed
	}
	for id, rank := range best {
		status := statusByRank[rank]
		n.status[status]++
		if status == statusUnconfirmed {
			continue
		}
		n.all++
		n.severity[info[id].Severity]++
		if info[id].KEV {
			n.kev++
		}
	}
	return n
}

// notOffered is what remains of a host's CVEs, each of which is counted in one state. unknown is from unknownFixes.
func notOffered(s db.ListVulnHostStatesRow, unknown int32) int32 {
	return max(0, s.Cves-s.Fixable-s.Reboot-s.NoFix-unknown)
}

type rowKey struct{ cve, pkg, source string }

func keyOf(r vulnRow) rowKey { return rowKey{r.CVE, r.Package, r.SourcePkg} }

// restateHost brings the stored CVEs and findings of a host in line with its last package report.
func restateHost(ctx context.Context, d *database.DB, hostID string) error {
	builds := readAgentBuilds(ctx)
	tx, err := d.BeginLong(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	if err := q.LockVulnHost(ctx, hostID); err != nil {
		return err
	}
	stored, err := q.GetVulnInventory(ctx, hostID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load inventory: %w", err)
	}
	inv, err := unmarshalInventory(stored.Inventory)
	if err != nil {
		return fmt.Errorf("decode inventory: %w", err)
	}
	if _, err := inv.bound(); err != nil {
		return fmt.Errorf("bound inventory: %w", err)
	}
	before, err := storedRows(ctx, tx, hostID, nil)
	if err != nil {
		return fmt.Errorf("load host vulnerabilities: %w", err)
	}
	report, err := loadPackageReport(ctx, tx, hostID)
	if err != nil {
		return fmt.Errorf("load package report: %w", err)
	}
	rows := slices.Clone(before)
	builds.mark(inv, rows)
	prior, err := loadPriorKernel(ctx, tx, hostID)
	if err != nil {
		return fmt.Errorf("load the kernel of the last scan: %w", err)
	}
	found := newOffers(inv, report, prior)
	rows = found.restate(rows)
	if err := storeRestated(ctx, tx, hostID, before, rows); err != nil {
		return fmt.Errorf("store host vulnerabilities: %w", err)
	}
	if err := noteCutLists(ctx, q, tx, hostID, found); err != nil {
		return fmt.Errorf("note cut lists: %w", err)
	}
	if report.newer && report.running != "" && inv.Kernel.Running != "" && report.running != inv.Kernel.Running {
		inv.Kernel.Running = report.running
		if !slices.Contains(inv.Kernel.Installed, report.running) {
			inv.Kernel.Installed = append(inv.Kernel.Installed, report.running)
		}
		inv.Kernel.RebootRequired = false
	}
	findings, _ := limitFindings(builds.review(inv, buildFindings(inv, rows, time.Now().UTC())))
	if err := storeFindings(ctx, tx, q, hostID, findings, stored.ReceivedAt.Time); err != nil {
		return fmt.Errorf("store findings: %w", err)
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.CVE)
	}
	info, err := loadCVEInfo(ctx, q, uniq(ids))
	if err != nil {
		return err
	}
	n, risk := countStates(rows, info), float32(hostRisk(rows, info, firewallOff(inv.Firewall)))
	newest := newestKernel(inv)
	reboot := inv.Kernel.RebootRequired || newest != "" && inv.Kernel.Running != "" && newest != inv.Kernel.Running
	checked := false
	if err := tx.QueryRow(ctx, `UPDATE vuln_host_state SET risk = $2, cves = $3, critical = $4, high = $5, medium = $6, low = $7, kev = $8, fixable = $9, no_fix = $10,
			reboot = $11, unconfirmed = $12, exposed = $13, findings = $14, reboot_required = $15 WHERE host_id = $1 RETURNING matched_at IS NOT NULL`,
		hostID, risk, n.all, n.severity["critical"], n.severity["high"], n.severity["medium"], n.severity["low"], n.kev, n.status[statusFixable], n.status[statusNoFix],
		n.status[statusRebootRequired], n.status[statusUnconfirmed], n.exposed, len(findings), reboot).Scan(&checked); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("store host state: %w", err)
	}
	if checked {
		atLimit, err := hostsAtLimit(ctx, q, []string{hostID})
		if err != nil {
			return fmt.Errorf("load scan flags: %w", err)
		}
		checked = !atLimit[hostID].notChecked()
	}
	if !checked {
		return tx.Commit(ctx)
	}
	if err := q.UpsertVulnRiskHistory(ctx, db.UpsertVulnRiskHistoryParams{HostID: hostID, Risk: risk, Critical: n.severity["critical"], High: n.severity["high"]}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// storedRows reads the CVEs of a host, or, unless packages is nil, those of its kernel and of packages.
func storedRows(ctx context.Context, tx pgx.Tx, hostID string, packages []string) ([]vulnRow, error) {
	rows, err := tx.Query(ctx, `SELECT cve_id, package_name, source_package, installed_version, COALESCE(fixed_version, ''), COALESCE(candidate_version, ''), source, status, exposed
		FROM host_vulnerabilities WHERE host_id = $1 AND ($2::text[] IS NULL OR source = 'kernel' OR package_name LIKE 'linux-%' OR package_name = ANY($2))`, hostID, packages)
	if err != nil {
		return nil, err
	}
	var out []vulnRow
	var r vulnRow
	_, err = pgx.ForEachRow(rows, []any{&r.CVE, &r.Package, &r.SourcePkg, &r.Installed, &r.Fixed, &r.Candidate, &r.Source, &r.Status, &r.Exposed}, func() error {
		out = append(out, r)
		return nil
	})
	return out, err
}

// storeRestated writes the rows that changed and deletes those that are gone.
func storeRestated(ctx context.Context, tx pgx.Tx, hostID string, before, after []vulnRow) error {
	old := make(map[rowKey]vulnRow, len(before))
	for _, r := range before {
		old[keyOf(r)] = r
	}
	var changed []vulnRow
	for _, r := range after {
		if old[keyOf(r)] != r {
			changed = append(changed, r)
		}
		delete(old, keyOf(r))
	}
	for batch := range slices.Chunk(changed, rowBatch) {
		var cves, pkgs, sources, installed, fixed, candidates, kinds, statuses []string
		for _, r := range batch {
			cves, pkgs, sources = append(cves, r.CVE), append(pkgs, r.Package), append(sources, r.SourcePkg)
			installed, fixed, candidates = append(installed, r.Installed), append(fixed, r.Fixed), append(candidates, r.Candidate)
			kinds, statuses = append(kinds, r.Source), append(statuses, r.Status)
		}
		if _, err := tx.Exec(ctx, `UPDATE host_vulnerabilities hv SET installed_version = v.installed, fixed_version = NULLIF(v.fixed, ''), candidate_version = NULLIF(v.candidate, ''),
				source = v.source, status = v.status
			FROM unnest($2::text[], $3::text[], $4::text[], $5::text[], $6::text[], $7::text[], $8::text[], $9::text[]) AS v(cve, pkg, source_package, installed, fixed, candidate, source, status)
			WHERE hv.host_id = $1 AND hv.cve_id = v.cve AND hv.package_name = v.pkg AND hv.source_package = v.source_package`,
			hostID, cves, pkgs, sources, installed, fixed, candidates, kinds, statuses); err != nil {
			return err
		}
	}
	var cves, pkgs, sources []string
	for k := range old {
		cves, pkgs, sources = append(cves, k.cve), append(pkgs, k.pkg), append(sources, k.source)
	}
	if len(cves) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `DELETE FROM host_vulnerabilities hv USING unnest($2::text[], $3::text[], $4::text[]) AS v(cve, pkg, source_package)
		WHERE hv.host_id = $1 AND hv.cve_id = v.cve AND hv.package_name = v.pkg AND hv.source_package = v.source_package`, hostID, cves, pkgs, sources)
	return err
}

// storeFindings keeps the time of the inventory as the time the findings were last seen.
func storeFindings(ctx context.Context, tx pgx.Tx, q *db.Queries, hostID string, findings []finding, seen time.Time) error {
	kinds, refs := []string{}, []string{}
	for _, f := range findings {
		data, _ := json.Marshal(f.Data)
		if err := q.UpsertHostFinding(ctx, db.UpsertHostFindingParams{HostID: hostID, Kind: f.Kind, Ref: f.Ref, Severity: f.Severity, Title: f.Title, Detail: f.Detail, Data: data, SeenAt: ts(seen)}); err != nil {
			return err
		}
		kinds, refs = append(kinds, f.Kind), append(refs, f.Ref)
	}
	_, err := tx.Exec(ctx, `DELETE FROM host_security_findings f WHERE f.host_id = $1
		AND NOT EXISTS (SELECT 1 FROM unnest($2::text[], $3::text[]) AS v(kind, ref) WHERE v.kind = f.kind AND v.ref = f.ref)`, hostID, kinds, refs)
	return err
}

type restateWorker struct{ o queue.MuxOpts }

// ProcessTask handles queue.TypeVulnRestate in the context named by the payload.
func (w *restateWorker) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p queue.VulnRestatePayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("vuln restate payload: %v: %w", err, asynq.SkipRetry)
	}
	ctx, d, err := queue.ResolveDBForHost(ctx, p.Host, w.o.DB, w.o.PoolCache)
	if err != nil {
		return err
	}
	if d == nil {
		return fmt.Errorf("no database for vuln restate: %w", asynq.SkipRetry)
	}
	// A report that arrives while the task runs queues no other one.
	for range maxRestates {
		reported, err := reportTime(ctx, d, p.HostID)
		if err != nil {
			return err
		}
		if err := restateHost(ctx, d, p.HostID); err != nil {
			return err
		}
		if now, err := reportTime(ctx, d, p.HostID); err != nil || now.Equal(reported) {
			return err
		}
	}
	return nil
}

func reportTime(ctx context.Context, d *database.DB, hostID string) (time.Time, error) {
	var t time.Time
	err := d.RawQueryRow(ctx, `SELECT COALESCE(MAX(last_checked), 'epoch') FROM host_packages WHERE host_id = $1`, hostID).Scan(&t)
	return t, err
}

// restateSweeper queues the hosts whose stored states are from a release that knew no statusNotOffered, each once in the life of the process.
type restateSweeper struct {
	o     queue.MuxOpts
	mu    sync.Mutex
	asked map[string]map[string]bool
	done  map[string]bool
}

func (s *restateSweeper) ProcessTask(ctx context.Context, _ *asynq.Task) error {
	if s.o.QueueClient == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.asked == nil {
		s.asked, s.done = map[string]map[string]bool{}, map[string]bool{}
	}
	hosts := []string{""}
	if s.o.PoolCache != nil {
		hosts = append(hosts, s.o.PoolCache.ListHosts()...)
	}
	left := sweepHosts
	for _, host := range hosts {
		if s.done[host] || left == 0 {
			continue
		}
		hctx, d, err := queue.ResolveDBForHost(ctx, host, s.o.DB, s.o.PoolCache)
		if err != nil || d == nil {
			continue
		}
		ids, err := outdatedHosts(hctx, d)
		if err != nil {
			s.o.Log.Warn("vuln: could not list hosts with outdated fix states", "host", host, "error", err)
			continue
		}
		if s.asked[host] == nil {
			s.asked[host] = map[string]bool{}
		}
		ids = slices.DeleteFunc(ids, func(id string) bool { return s.asked[host][id] })
		if len(ids) == 0 {
			s.done[host] = true
			delete(s.asked, host)
			continue
		}
		for _, id := range ids[:min(len(ids), left)] {
			t, err := queue.NewVulnRestateTask(host, id)
			if err == nil {
				_, err = s.o.QueueClient.EnqueueContext(hctx, t)
			}
			if err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
				s.o.Log.Warn("vuln: could not queue a host with outdated fix states", "host", host, "host_id", id, "error", err)
				return nil
			}
			s.asked[host][id] = true
			left--
		}
	}
	return nil
}

// outdatedHosts lists the hosts with rows that restate never leaves behind.
func outdatedHosts(ctx context.Context, d *database.DB) ([]string, error) {
	old := make([]string, 0, len(agentPaths))
	for _, p := range agentPaths {
		old = append(old, unmanagedTitle(p))
	}
	rows, err := d.Raw(ctx, `SELECT host_id FROM host_vulnerabilities WHERE status = 'no_fix' AND fixed_version <> '' OR status = 'fixable' AND candidate_version IS NULL
		UNION SELECT host_id FROM host_security_findings WHERE kind = 'unmanaged' AND title = ANY($1::text[]) ORDER BY 1`, old)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
