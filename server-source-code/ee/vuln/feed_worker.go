package vuln

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
)

const (
	taskFeedSweep   = "vuln:feed-sweep"
	taskFeedPoll    = "vuln:feed-poll"
	queueVulnFeed   = "vuln-feed"
	feedTaskTimeout = 8 * time.Minute
	feedPollUnique  = 10 * time.Minute
	feedPollsAtOnce = 2
	feedScanTrigger = "feed"
)

var feedSlots = make(chan struct{}, feedPollsAtOnce)

type feedPayload struct {
	Host string `json:"host"`
}

type dbFeedStore struct {
	d *database.DB
}

func (s dbFeedStore) held(ctx context.Context, ids []string) (map[string]heldCVE, error) {
	rows, err := s.d.Queries.ListHeldVulnCves(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string]heldCVE, len(rows))
	for _, r := range rows {
		out[r.ID] = heldCVE{
			Severity: r.Severity, CVSS: r.Cvss, KEV: r.Kev, KEVRansomware: r.KevRansomware, HasExploit: r.HasExploit, Rejected: r.Rejected,
			ExploitSources: r.ExploitSources, FixedIn: intPtr(r.FixedInCount), WindowsFixes: intPtr(r.WindowsFixesCount), Doc: r.Doc,
		}
	}
	return out, nil
}

func intPtr(v *int32) *int {
	if v == nil {
		return nil
	}
	n := int(*v)
	return &n
}

func int32Ptr(v *int) *int32 {
	if v == nil {
		return nil
	}
	n := int32(min(max(*v, 0), 1<<30))
	return &n
}

func (s dbFeedStore) hostSample(ctx context.Context, ids []string) (map[string]cveHosts, error) {
	rows, err := s.d.Queries.ListVulnCveHostSample(ctx, db.ListVulnCveHostSampleParams{Ids: ids, PerCve: feedHostSample})
	if err != nil {
		return nil, err
	}
	out := map[string]cveHosts{}
	for _, r := range rows {
		h := out[r.CveID]
		h.Total = int(r.Total)
		h.Hosts = append(h.Hosts, feedHost{ID: r.HostID, Name: r.Hostname})
		out[r.CveID] = h
	}
	return out, nil
}

func (s dbFeedStore) hostsFor(ctx context.Context, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return s.d.Queries.ListVulnHostsForCves(ctx, ids)
}

func (s dbFeedStore) commit(ctx context.Context, plan *feedPlan, cursor *string) error {
	tx, err := s.d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := s.d.Queries.WithTx(tx)
	for _, id := range plan.order {
		u := plan.updates[id]
		if err := q.ApplyVulnCveChange(ctx, db.ApplyVulnCveChangeParams{
			ID: id, Severity: u.Severity, Cvss: u.CVSS, Kev: u.KEV, KevRansomware: u.KEVRansomware, HasExploit: u.HasExploit, Rejected: u.Rejected,
			ExploitSources: u.ExploitSources, FixedInCount: int32Ptr(u.FixedIn), WindowsFixesCount: int32Ptr(u.WindowsFixes),
		}); err != nil {
			return fmt.Errorf("apply cve change %s: %w", id, err)
		}
	}
	if len(plan.reject) > 0 {
		if err := q.DeleteHostVulnerabilitiesForCves(ctx, plan.reject); err != nil {
			return fmt.Errorf("close rejected cves: %w", err)
		}
	}
	if len(plan.invalidate) > 0 {
		if err := q.InvalidateVulnMatchCacheForCves(ctx, plan.invalidate); err != nil {
			return fmt.Errorf("invalidate match cache: %w", err)
		}
	}
	if cursor != nil {
		if err := q.SetVulnFeedCursor(ctx, cursor); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s dbFeedStore) setCursor(ctx context.Context, cursor string) error {
	var c *string
	if cursor != "" {
		c = &cursor
	}
	return s.d.Queries.SetVulnFeedCursor(ctx, c)
}

func (s dbFeedStore) setResync(ctx context.Context, active bool, after, cursor string) error {
	var c *string
	if cursor != "" {
		c = &cursor
	}
	return s.d.Queries.SetVulnFeedResync(ctx, db.SetVulnFeedResyncParams{ResyncActive: active, ResyncAfter: after, ResyncCursor: c})
}

func (s dbFeedStore) resetLists(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return s.d.Queries.ResetVulnCveFeedLists(ctx, ids)
}

func (s dbFeedStore) audit(ctx context.Context, event string, meta map[string]any) {
	_ = store.NewAuditLogsStore(s.d).Record(ctx, store.AuditEntry{Event: event, Success: true, Metadata: meta})
}

func (s dbFeedStore) heldIDsAfter(ctx context.Context, after string, n int) ([]string, error) {
	return s.d.Queries.ListVulnCveIDsAfter(ctx, db.ListVulnCveIDsAfterParams{After: after, Lim: int32(n)})
}

func (s dbFeedStore) storeDocs(ctx context.Context, docs map[string]json.RawMessage) error {
	for id, doc := range docs {
		if _, err := s.d.Queries.UpsertVulnCve(ctx, cveParams(id, doc)); err != nil {
			return fmt.Errorf("store cve %s: %w", id, err)
		}
	}
	return nil
}

func loadFeedState(ctx context.Context, d *database.DB) (*feedState, error) {
	r, err := d.Queries.GetVulnFeedState(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st := &feedState{Status: r.Status, Failures: int(r.Failures), LastPolledAt: tsPtr(r.LastPolledAt), LastSuccessAt: tsPtr(r.LastSuccessAt)}
	if r.Cursor != nil {
		st.Cursor = *r.Cursor
	}
	if r.NextPollAt.Valid {
		st.NextPollAt = r.NextPollAt.Time
	}
	if r.StoppedLicence != nil {
		st.StoppedLicence = *r.StoppedLicence
	}
	if r.LastError != nil {
		st.LastError = *r.LastError
	}
	st.ResyncActive, st.ResyncAfter = r.ResyncActive, r.ResyncAfter
	if r.ResyncCursor != nil {
		st.ResyncCursor = *r.ResyncCursor
	}
	return st, nil
}

func saveFeedState(ctx context.Context, d *database.DB, st feedState) error {
	p := db.SaveVulnFeedStateParams{NextPollAt: ts(st.NextPollAt), Status: st.Status, Failures: int32(min(st.Failures, 1<<20))}
	if st.StoppedLicence != "" {
		v := st.StoppedLicence
		p.StoppedLicence = &v
	}
	if st.LastError != "" {
		v := st.LastError
		p.LastError = &v
	}
	if st.LastPolledAt != nil {
		p.LastPolledAt = ts(*st.LastPolledAt)
	}
	if st.LastSuccessAt != nil {
		p.LastSuccessAt = ts(*st.LastSuccessAt)
	}
	return d.Queries.SaveVulnFeedState(ctx, p)
}

type feedFX struct {
	d     *database.DB
	host  string
	emit  *notifications.Emitter
	queue *asynq.Client
	log   *slog.Logger
}

func (f feedFX) alert(ctx context.Context, a feedAlert) {
	if f.emit == nil {
		return
	}
	f.emit.EmitEvent(ctx, f.d, f.host, notifications.Event{
		Type: a.Type, Severity: a.Severity, Title: alertTitle(a), Message: alertMessage(a),
		ReferenceType: "cve", ReferenceID: a.CVE, Metadata: alertMetadata(a),
	})
}

func (f feedFX) rescan(ctx context.Context, hostIDs []string) {
	if f.queue == nil || len(hostIDs) == 0 {
		return
	}
	ids, err := f.d.Queries.ListVulnRescanHosts(ctx, hostIDs)
	if err != nil {
		f.log.Warn("vuln: change feed rescan list failed", "error", err)
		return
	}
	for _, id := range ids {
		scanID := uuid.NewString()
		if err := f.d.Queries.InsertVulnScan(ctx, db.InsertVulnScanParams{ID: scanID, HostID: id, Trigger: feedScanTrigger, Status: "matching"}); err != nil {
			f.log.Warn("vuln: change feed rescan not recorded", "host_id", id, "error", err)
			continue
		}
		t, err := newMatchTask(matchPayload{HostID: id, ScanID: scanID, Host: f.host})
		if err == nil {
			_, err = f.queue.EnqueueContext(ctx, t)
		}
		if err != nil {
			msg := failedMark + " " + problemError
			_ = f.d.Queries.FinishVulnScan(ctx, db.FinishVulnScanParams{ID: scanID, Status: "failed", Error: &msg})
		}
	}
}

func LiveUpdatesRunning(ctx context.Context, tx store.SeatTx) (bool, error) {
	status, answered, err := tx.VulnFeed(ctx)
	if err != nil {
		return false, err
	}
	switch status {
	case feedStatusUnavailable, feedStatusNotLicensed, feedStatusLicence:
		return false, nil
	}
	return answered, nil
}

func liveDocument(ctx context.Context, lic *license.Service, api *cveapiClient, host string) string {
	if lic == nil || !strings.HasPrefix(api.base, "https://") {
		return ""
	}
	e := lic.ForHost(ctx, host)
	if e.Module(Module) != license.ModuleActive || e.Limits[liveLimit] < 1 {
		return ""
	}
	return lic.OnlineDocument(ctx, host, Module)
}

type sweepEntry struct {
	next     time.Time
	revision int64
	known    bool
}

type feedSweeper struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	lic       *license.Service
	api       *cveapiClient
	queue     *asynq.Client
	log       *slog.Logger
	now       func() time.Time

	mu  sync.Mutex
	due map[string]sweepEntry
}

func (s *feedSweeper) ProcessTask(ctx context.Context, _ *asynq.Task) error {
	if s.lic == nil || s.queue == nil {
		return nil
	}
	now := s.now()
	hosts := []string{""}
	if s.poolCache != nil {
		hosts = append(hosts, s.poolCache.ListHosts()...)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.due == nil {
		s.due = map[string]sweepEntry{}
	}
	seen := make(map[string]bool, len(hosts))
	for _, host := range hosts {
		seen[host] = true
		if ctx.Err() != nil {
			return nil
		}
		rev, revOK := s.lic.CachedRevision(host)
		if e, ok := s.due[host]; ok && now.Before(e.next) && (!revOK || (e.known && rev == e.revision)) {
			continue
		}
		s.due[host] = s.check(ctx, host, now)
	}
	for host := range s.due {
		if !seen[host] {
			delete(s.due, host)
		}
	}
	return nil
}

func (s *feedSweeper) check(ctx context.Context, host string, now time.Time) sweepEntry {
	later := sweepEntry{next: now.Add(feedEvery)}
	stamp := func(e sweepEntry) sweepEntry {
		e.revision, e.known = s.lic.CachedRevision(host)
		return e
	}
	hctx, d, err := queue.ResolveDBForHost(ctx, host, s.defaultDB, s.poolCache)
	if err != nil || d == nil {
		return later
	}
	hctx = hostctx.WithDB(hctx, d)
	doc := liveDocument(hctx, s.lic, s.api, host)
	if doc == "" {
		return stamp(later)
	}
	st, err := loadFeedState(hctx, d)
	if err != nil {
		s.log.Warn("vuln: change feed state unreadable", "host", host, "error", err)
		return stamp(sweepEntry{next: now.Add(feedMinGap)})
	}
	if feedDue(st, licenceHash(doc), now) {
		if err := enqueueFeedPoll(hctx, s.queue, host); err != nil {
			s.log.Warn("vuln: change feed poll not queued", "host", host, "error", err)
		}
		return stamp(sweepEntry{next: now.Add(feedMinGap)})
	}
	next := later.next
	if st != nil && st.NextPollAt.Before(next) && (st.Status != feedStatusNotLicensed || st.StoppedLicence != licenceHash(doc)) {
		next = st.NextPollAt
	}
	return stamp(sweepEntry{next: next})
}

func enqueueFeedPoll(ctx context.Context, qc *asynq.Client, host string) error {
	b, err := json.Marshal(feedPayload{Host: host})
	if err != nil {
		return err
	}
	_, err = qc.EnqueueContext(ctx, asynq.NewTask(taskFeedPoll, b),
		asynq.Queue(queueVulnFeed), asynq.Unique(feedPollUnique), asynq.MaxRetry(0),
		asynq.Retention(time.Hour))
	if errors.Is(err, asynq.ErrDuplicateTask) || errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	return err
}

type feedWorker struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	lic       *license.Service
	api       *cveapiClient
	queue     *asynq.Client
	emit      *notifications.Emitter
	log       *slog.Logger
}

func (w *feedWorker) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p feedPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("%w: %v", asynq.SkipRetry, err)
	}
	select {
	case feedSlots <- struct{}{}:
		defer func() { <-feedSlots }()
	default:
		w.log.Info("vuln: change feed poll dropped, both poll slots are busy; the next sweep queues it again", "host", p.Host)
		return nil
	}
	ctx, d, err := queue.ResolveDBForHost(ctx, p.Host, w.defaultDB, w.poolCache)
	if err != nil {
		return err
	}
	ctx = hostctx.WithDB(ctx, d)
	doc := liveDocument(ctx, w.lic, w.api, p.Host)
	if doc == "" {
		return nil
	}
	st, err := loadFeedState(ctx, d)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if !feedDue(st, licenceHash(doc), now) {
		return nil
	}
	if st == nil {
		st = &feedState{}
	}
	runCtx, cancel := context.WithTimeout(ctx, feedTaskTimeout-30*time.Second)
	defer cancel()
	poller := &feedPoller{
		api:    w.api,
		store:  dbFeedStore{d: d},
		fx:     feedFX{d: d, host: p.Host, emit: w.emit, queue: w.queue, log: w.log},
		now:    func() time.Time { return time.Now().UTC() },
		jitter: randomJitter,
		log:    w.log.With("host", p.Host),
	}
	next := poller.poll(runCtx, *st, doc)
	return saveFeedState(context.WithoutCancel(ctx), d, next)
}
