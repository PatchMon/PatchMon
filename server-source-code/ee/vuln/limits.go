package vuln

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// What one scan may take. A Debian 12 host with its 5,000 most used packages, never updated, has about 35,000 rows, and one with 10,000 has 59,000.
// The longest real changelog, of Chromium, names 6,700 CVEs.
const (
	maxIDsPerSource = 10000
	maxScanItems    = 20000
	maxHostRows     = 60000
	maxHostFindings = 5000
	// maxFindingNames is how many server names of a website a finding stores. The pages show them in parts.
	maxFindingNames = 1000
	// maxScanCVEs is more than there are CVEs.
	maxScanCVEs = 500000

	maxVulnIDLength  = 64
	maxVersionLength = 128
	maxFixedVersions = 30
	maxCVEDoc        = 64 << 10

	readBatch  = 50
	fetchBatch = 5 * maxMatchItems
	rowBatch   = 5000
	idBatch    = 10000

	tasksInFlight  = 2
	largeScanItems = 6000
	maxSlowScans   = 3
	// maxRereads is how often a scan asks again for answers that a live update took out of the cache.
	maxRereads = 2
)

// fetchPause lets the other scans of a context have the fetch lock between two parts of a long one.
var (
	maxScanTime = 10 * time.Minute
	fetchPause  = 500 * time.Millisecond
)

var (
	errLargeScanBusy = errors.New("another large scan is running")
	errServerStops   = errors.New("the server is stopping")
	errScanTooSlow   = errors.New("the scan did not finish in its time")
)

// scanStopped is stored as the error of a scan during which the server stopped. That inventory is not scanned again.
const scanStopped = "The server stopped while it matched this host. The next inventory from this host starts a new scan"

func (m *matcher) stopped(ctx context.Context, q *db.Queries, p matchPayload) bool {
	stopped, err := q.VulnScanStopped(ctx, db.VulnScanStoppedParams{ID: p.ScanID, HostID: p.HostID, Message: scanStopped})
	if err != nil || !stopped {
		return false
	}
	msg := scanStopped
	_ = q.FinishVulnScan(ctx, db.FinishVulnScanParams{ID: p.ScanID, Status: "failed", Error: &msg})
	m.log.Warn("vuln: the server stopped during a scan of this inventory, waiting for the next one", "host_id", p.HostID, "scan_id", p.ScanID)
	return true
}

// scanSlots caps the scans of the process at tasksInFlight, so they never hold more of the slow pool's workers, and the large ones at one. A
// context gets a second slot only while no other context waits for one.
type scanSlots struct {
	mu      sync.Mutex
	running int
	large   bool
	held    map[string]int
	waited  map[string]time.Time
}

var slots = newScanSlots()

func newScanSlots() *scanSlots {
	return &scanSlots{held: map[string]int{}, waited: map[string]time.Time{}}
}

func (s *scanSlots) enter(host string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	othersWait := false
	for h, at := range s.waited {
		if now.Sub(at) > 4*deferDelay {
			delete(s.waited, h)
		} else if h != host {
			othersWait = true
		}
	}
	if s.running >= tasksInFlight || (s.held[host] > 0 && othersWait) {
		s.waited[host] = now
		return false
	}
	delete(s.waited, host)
	s.running++
	s.held[host]++
	return true
}

func (s *scanSlots) leave(host string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running--
	if s.held[host]--; s.held[host] == 0 {
		delete(s.held, host)
	}
}

func (s *scanSlots) enterLarge() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	free := !s.large
	s.large = true
	return free
}

func (s *scanSlots) leaveLarge() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.large = false
}

// newerCVE orders CVE ids from the newest to the oldest.
func newerCVE(a, b string) int {
	year := func(id string) string { return id[:min(len(id), len("CVE-2006"))] }
	return cmp.Or(strings.Compare(year(b), year(a)), cmp.Compare(len(b), len(a)), strings.Compare(b, a))
}

// limitChangelogs keeps the newest maxIDsPerSource CVE ids of each source and returns how many it dropped.
func limitChangelogs(inv *Inventory) int {
	source := map[string]string{}
	for _, p := range inv.Packages {
		if p.Source != "" {
			source[p.Name] = p.Source
		}
	}
	named := map[string]map[string]bool{}
	for _, p := range inv.PendingFixCVEs {
		src := cmp.Or(source[p.Package], p.Package)
		if named[src] == nil {
			named[src] = map[string]bool{}
		}
		for _, c := range p.CVEs {
			named[src][c] = true
		}
	}
	dropped := 0
	for src, ids := range named {
		if len(ids) <= maxIDsPerSource {
			delete(named, src)
			continue
		}
		dropped += len(ids) - maxIDsPerSource
		all := make([]string, 0, len(ids))
		for id := range ids {
			all = append(all, id)
		}
		slices.SortFunc(all, newerCVE)
		for _, id := range all[maxIDsPerSource:] {
			delete(ids, id)
		}
	}
	if dropped == 0 {
		return 0
	}
	for i := range inv.PendingFixCVEs {
		p := &inv.PendingFixCVEs[i]
		if keep := named[cmp.Or(source[p.Package], p.Package)]; keep != nil {
			p.CVEs = slices.DeleteFunc(p.CVEs, func(id string) bool { return !keep[id] })
		}
	}
	return dropped
}

// limitItems keeps maxScanItems items, those that are exposed or have an update first, and returns how many it left out.
func limitItems(items []plannedItem) ([]plannedItem, int) {
	if len(items) <= maxScanItems {
		return items, 0
	}
	first := func(it plannedItem) int {
		if it.exposed || it.candidate != "" || it.role == roleKernelRunning || it.role == roleKernelNewest {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(items, func(a, b plannedItem) int { return first(a) - first(b) })
	return slices.Clone(items[:maxScanItems]), len(items) - maxScanItems
}

func limitFindings(fs []finding) ([]finding, int) {
	if len(fs) <= maxHostFindings {
		return fs, 0
	}
	slices.SortStableFunc(fs, func(a, b finding) int { return severityRank[b.Severity] - severityRank[a.Severity] })
	return fs[:maxHostFindings], len(fs) - maxHostFindings
}

func shortVersions(in []string) []string {
	out := make([]string, 0, min(len(in), maxFixedVersions))
	for _, v := range in[:min(len(in), maxFixedVersions)] {
		if len(v) <= maxVersionLength {
			out = append(out, v)
		}
	}
	return out
}

// itemAnswer is what the CVE service said about an item. The hits themselves stay in the cache.
type itemAnswer struct {
	hits      int
	truncated bool
	// total is how many the service knows for it, which a cut list does not show.
	total int
	// gap names the sources that the CVE service lacks for the item, separated by commas.
	gap string
}

func itemKeys(items []plannedItem) []string {
	keys := make([]string, len(items))
	for i := range items {
		keys[i] = items[i].key
	}
	return keys
}

func readAnswers(ctx context.Context, q *db.Queries, items []plannedItem, now time.Time, answers map[string]itemAnswer) (missing []plannedItem, err error) {
	for part := range slices.Chunk(items, readBatch) {
		hits, truncated, gaps, err := readCache(ctx, q, itemKeys(part), now)
		if err != nil {
			return nil, err
		}
		for _, it := range part {
			if hs, ok := hits[it.key]; ok {
				answers[it.key] = itemAnswer{hits: len(hs), truncated: truncated[it.key] > 0, total: truncated[it.key], gap: gaps[it.key]}
			} else {
				missing = append(missing, it)
			}
		}
	}
	return missing, nil
}

// answer makes sure that the cache has every item, and returns what it knows about each. Only one scan of a context fetches at a time, so hosts
// that scan together send each item once; it takes turns with the others after each fetchBatch.
func (m *matcher) answer(ctx context.Context, d *database.DB, host string, items []plannedItem, now time.Time, st *matchStats) (map[string]itemAnswer, error) {
	answers := make(map[string]itemAnswer, len(items))
	missing, err := readAnswers(ctx, d.Queries, items, now, answers)
	if err != nil {
		return nil, err
	}
	for i := 0; i < len(missing); i += fetchBatch {
		if i > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(fetchPause):
			}
		}
		if err := m.fetchPart(ctx, d, host, missing[i:min(i+fetchBatch, len(missing))], now, answers, st); err != nil {
			return nil, err
		}
	}
	st.cacheHits = len(items) - st.sent
	return answers, nil
}

func (m *matcher) fetchPart(ctx context.Context, d *database.DB, host string, items []plannedItem, now time.Time, answers map[string]itemAnswer, st *matchStats) error {
	lock, err := acquireFetchLock(ctx, d, fetchLockWait)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Rollback(context.WithoutCancel(ctx)) }()
	missing, err := readAnswers(ctx, d.Queries, items, now, answers)
	if err != nil || len(missing) == 0 {
		return err
	}
	c, err := m.api.credential(m.licenceDoc(ctx, host), host)
	if err != nil {
		return err
	}
	return m.fetchMissing(ctx, d.Queries, missing, answers, c, st)
}

// readHits returns the hits in the cache for keys, also those that have grown old since the scan began. ids holds each id once.
func readHits(ctx context.Context, q *db.Queries, keys []string, now time.Time, ids map[string]string) (map[string][]cachedHit, error) {
	rows, err := q.GetVulnMatchCache(ctx, db.GetVulnMatchCacheParams{Keys: keys, FreshAfter: ts(now.Add(-matchCacheTTL - time.Hour))})
	if err != nil {
		return nil, fmt.Errorf("read match cache: %w", err)
	}
	hits := make(map[string][]cachedHit, len(rows))
	for _, r := range rows {
		var hs []cachedHit
		if json.Unmarshal(r.Hits, &hs) != nil {
			continue
		}
		for i := range hs {
			id, ok := ids[hs[i].ID]
			if !ok {
				id = hs[i].ID
				ids[id] = id
			}
			hs[i].ID = id
		}
		hits[r.ItemKey] = hs
	}
	return hits, nil
}

// answerAgain asks again for items whose answers have left the cache. Those the service does not answer now count as unanswered.
func (m *matcher) answerAgain(ctx context.Context, d *database.DB, host string, lost []plannedItem, now time.Time, answers map[string]itemAnswer, st *matchStats) error {
	for _, it := range lost {
		delete(answers, it.key)
	}
	var again matchStats
	got, err := m.answer(ctx, d, host, lost, now, &again)
	if err != nil {
		return err
	}
	maps.Copy(answers, got)
	st.sent += again.sent
	st.unanswered += len(lost) - len(got)
	return nil
}

// eachPart reads the hits of the items part by part, so that they are never in memory together. It returns the items whose hits are gone.
func eachPart(ctx context.Context, q *db.Queries, items []plannedItem, answers map[string]itemAnswer, now time.Time, do func([]plannedItem, map[string][]cachedHit)) (lost []plannedItem, err error) {
	ids := map[string]string{}
	for part := range slices.Chunk(items, readBatch) {
		keys := slices.DeleteFunc(itemKeys(part), func(k string) bool { return answers[k].hits == 0 })
		hits := map[string][]cachedHit{}
		if len(keys) > 0 {
			if hits, err = readHits(ctx, q, keys, now, ids); err != nil {
				return nil, err
			}
		}
		for _, it := range part {
			if _, ok := hits[it.key]; !ok && answers[it.key].hits > 0 {
				lost = append(lost, it)
			}
		}
		do(part, hits)
	}
	return lost, nil
}

// rowCount counts the rows each CVE will have, without making them.
type rowCount struct {
	perCVE map[string]int
	// sharing is how many items the ids of a source count for, alone the same for ids that only a changelog of the item's own name has.
	sharing map[*idSet]int
	alone   map[changelogSet]int
	known   map[string]bool
	more    int
}

func (c *rowCount) count(id string, n int) {
	if _, ok := c.perCVE[id]; !ok && len(c.perCVE) >= maxScanCVEs {
		c.more += n
		return
	}
	c.perCVE[id] += n
}

func (c *rowCount) add(items []plannedItem, hits map[string][]cachedHit) {
	for i := range items {
		it := &items[i]
		if it.role == roleKernelNewest {
			continue
		}
		owners := max(len(it.owners), 1)
		for j := range hits[it.key] {
			h := &hits[it.key][j]
			if skipHit(it, h) {
				continue
			}
			n := owners
			if it.candidate != "" && c.known[h.ID] && it.changelog.has(h.ID) {
				n--
			}
			c.count(h.ID, n)
		}
		if it.candidate != "" {
			if it.changelog.source != nil {
				c.sharing[it.changelog.source]++
			}
			if it.changelog.own != nil {
				c.alone[it.changelog]++
			}
		}
	}
}

func (c *rowCount) total() int {
	for set, n := range c.sharing {
		for id := range set.ids {
			if c.known[id] {
				c.count(id, n)
			}
		}
	}
	for log, n := range c.alone {
		for id := range log.own.ids {
			if c.known[id] && !log.source.has(id) {
				c.count(id, n)
			}
		}
	}
	c.sharing, c.alone = nil, nil
	total := c.more
	for _, n := range c.perCVE {
		total += n
	}
	return total
}

// mostSevere returns the CVEs whose rows fit into limit: known exploited ones first, then by severity, then the newest.
func mostSevere(perCVE map[string]int, info map[string]cveInfo, limit int) map[string]bool {
	ids := make([]string, 0, len(perCVE))
	for id := range perCVE {
		ids = append(ids, id)
	}
	rank := func(id string) int {
		r := severityRank[info[id].Severity]
		if info[id].KEV {
			r += len(severityRank)
		}
		return r
	}
	slices.SortFunc(ids, func(a, b string) int { return cmp.Or(rank(b)-rank(a), newerCVE(a, b)) })
	keep := map[string]bool{}
	for _, id := range ids {
		if limit -= perCVE[id]; limit < 0 {
			break
		}
		keep[id] = true
	}
	return keep
}

// hostRows returns the rows of a host, at most maxHostRows of them, about how many it left out, and the items whose answers are gone.
func hostRows(ctx context.Context, q *db.Queries, items []plannedItem, answers map[string]itemAnswer, newestKernel string, known map[string]bool, now time.Time) (rows []vulnRow, left int, lost []plannedItem, err error) {
	n := &rowCount{perCVE: map[string]int{}, sharing: map[*idSet]int{}, alone: map[changelogSet]int{}, known: known}
	if lost, err = eachPart(ctx, q, items, answers, now, n.add); err != nil {
		return nil, 0, nil, err
	}
	c := &classifier{newestKernel: newestKernel, known: known, max: maxHostRows}
	total := n.total()
	if total > maxHostRows {
		info, err := loadCVEInfo(ctx, q, slices.Collect(maps.Keys(n.perCVE)))
		if err != nil {
			return nil, 0, nil, err
		}
		c.keep = mostSevere(n.perCVE, info, maxHostRows)
	}
	gone, err := eachPart(ctx, q, items, answers, now, c.add)
	if err != nil {
		return nil, 0, nil, err
	}
	if len(gone) > len(lost) {
		lost = gone
	}
	if c.keep != nil || c.full {
		left = max(total-len(c.rows), 1)
	}
	return c.sorted(), left, lost, nil
}

// lastScan is how the last scan of a host ended, or nil. Its error says what the host's page leaves out; a client login does not get it.
func (a *api) lastScan(ctx context.Context, q *db.Queries, hostID string) map[string]any {
	client := clientscope.IsClient(ctx)
	q, hosts, err := scansInReach(ctx, q, []string{hostID})
	if err != nil || len(hosts) == 0 {
		return nil
	}
	s, err := q.GetLastVulnScanResult(ctx, hostID)
	if err != nil {
		return nil
	}
	o := readOutcome(s.Status, s.Error, s.ItemsTotal, s.ItemsUnanswered)
	if client {
		o.rest, o.resets = nil, nil
		switch o.problem {
		case limitReason, problemLicence, problemNoAccess:
			o.problem = ""
		}
	}
	out := o.fields()
	out["finished_at"], out["items_total"], out["items_unanswered"], out["cves_found"] = tsPtr(s.FinishedAt), s.ItemsTotal, s.ItemsUnanswered, s.CvesFound
	return out
}

type hostAtLimit struct {
	resets     *time.Time
	incomplete bool
	hidden     bool
	// reached is the monthly limit; unanswered is a stored result without answers for most of the host; stored is that a scan stored one.
	reached, unanswered, stored, lastIncomplete bool
	// earlier is the date of results that the last scan left as they were, checked when a scan last brought good ones.
	earlier, checked *time.Time
	// cut says for which packages the results behind the counts list fewer CVEs than the service knows, cuts how many there are: cut names the largest.
	cut []cutList
	// moved are the lists of packages that the host has in another version since: nobody has asked about that one yet.
	moved []cutList
	cuts  int
	// partly means that the scan behind the counts left something out itself.
	partly bool
	// stale means that the earlier results are over a week old.
	stale bool
}

// fewer is whether the counts of a host are a lower limit.
func (l hostAtLimit) fewer() bool { return l.cuts > 0 || l.partly }

// scansInReach returns what reads the scans of hosts, nil for every host, and which hosts it may read. Client logins do not see scans, so the
// normal connection reads them: only for hosts that their own connection shows. Every read of scans for an answer starts here.
func scansInReach(ctx context.Context, q *db.Queries, hosts []string) (*db.Queries, []string, error) {
	client, groups := clientscope.IsClient(ctx), apiscope.Groups(ctx)
	if !client && groups == nil {
		return q, hosts, nil
	}
	ids, err := q.ListHostIDsInReach(ctx, db.ListHostIDsInReachParams{Groups: groups, HostIds: hosts})
	if err != nil {
		return nil, nil, err
	}
	if normal := clientscope.Normal(ctx); client && normal != nil {
		q = normal.Queries
	}
	return q, nonNil(ids), nil
}

// hostsAtLimit has the scan marks of hosts, nil for every host, as far as the request may see them.
func hostsAtLimit(ctx context.Context, q *db.Queries, hosts []string) (map[string]hostAtLimit, error) {
	client := clientscope.IsClient(ctx)
	scans, ids, err := scansInReach(ctx, q, hosts)
	if err != nil {
		return nil, err
	}
	rows, err := scans.ListVulnHostsAtCveLimit(ctx, db.ListVulnHostsAtCveLimitParams{Mark: limitMark, HostIds: ids})
	if err != nil {
		return nil, err
	}
	out := make(map[string]hostAtLimit, len(rows))
	for _, r := range rows {
		_, resets, _ := readLimitNote(r.Error)
		out[r.HostID] = hostAtLimit{resets: resets, incomplete: r.Status == "partial", hidden: client, reached: true}
	}
	flags, err := scanFlags(ctx, q, hosts)
	if err != nil {
		return nil, err
	}
	for _, f := range flags {
		l := out[f.HostID]
		l.unanswered, l.stored, l.checked, l.stale = f.Unanswered, f.MatchedAt.Valid, tsPtr(f.CheckedAt), f.Stale
		if f.Earlier {
			l.earlier = tsPtr(f.MatchedAt)
		}
		if f.ResultStatus != "" {
			result := readOutcome(f.ResultStatus, f.ResultError, 0, 0)
			l.cut, l.moved = result.split()
			l.cuts = len(l.cut) + len(l.moved) + max(0, result.listsCut-len(result.lists))
			l.partly = result.status != "completed" || result.problem != "" || len(result.gaps) > 0
		}
		l.lastIncomplete = readOutcome(f.Status, f.Error, f.ItemsTotal, f.ItemsUnanswered).status != "completed"
		out[f.HostID] = l
	}
	return out, nil
}

// notChecked is whether nothing is known about the CVEs of a host. No CVEs alone do not say that: they may be patched.
func (l hostAtLimit) notChecked() bool {
	return l.unanswered || l.reached && !l.stored
}

func (l hostAtLimit) uncheckedSince() *time.Time {
	if l.notChecked() || l.stale {
		return l.checked
	}
	return nil
}

// hostMarks are the hosts that are not checked, those whose last scan was incomplete, and those whose counts are a lower limit, with the packages
// whose list the CVE service cut, as "host/package".
type hostMarks struct {
	unchecked, incomplete, fewer, cut []string
	cutLists, since                   string
}

func markHosts(ctx context.Context, q *db.Queries) (hostMarks, error) {
	atLimit, err := hostsAtLimit(ctx, q, nil)
	m := hostMarks{unchecked: []string{}, incomplete: []string{}, fewer: []string{}, cut: []string{}}
	cutLists, since := map[string][]cutList{}, map[string]time.Time{}
	for id, l := range atLimit {
		if l.notChecked() {
			m.unchecked = append(m.unchecked, id)
		}
		if l.lastIncomplete {
			m.incomplete = append(m.incomplete, id)
		}
		if l.fewer() {
			m.fewer = append(m.fewer, id)
		}
		for c := range l.short() {
			m.cut = append(m.cut, id+"/"+c.Package, id+"/"+c.key)
		}
		if len(l.cut) > 0 {
			cutLists[id] = l.cut
		}
		if at := l.uncheckedSince(); at != nil {
			since[id] = *at
		}
	}
	if err != nil {
		return m, err
	}
	lists, err := json.Marshal(cutLists)
	if err != nil {
		return m, err
	}
	times, err := json.Marshal(since)
	m.cutLists, m.since = string(lists), string(times)
	return m, err
}

func addLimit(row map[string]any, s db.ListVulnHostStatesRow, atLimit map[string]hostAtLimit) map[string]any {
	unchecked := atLimit[s.HostID].notChecked()
	row["not_checked"], row["not_checked_since"], row["cve_limit"] = unchecked, nil, nil
	l := atLimit[s.HostID]
	row["counts_incomplete"], row["cut_lists"], row["items_cut"], row["results_incomplete"] = l.fewer(), nonNil(l.cut), l.cuts, l.partly
	row["cut_moved"] = movedPackages(l.moved)
	row["last_scan_incomplete"], row["results_from"] = atLimit[s.HostID].lastIncomplete, atLimit[s.HostID].earlier
	if at := l.uncheckedSince(); at != nil {
		row["not_checked_since"] = at
	}
	if l, at := atLimit[s.HostID]; at && l.reached && !l.hidden {
		row["cve_limit"] = map[string]any{"resets_at": l.resets, "incomplete": l.incomplete}
	}
	return row
}
