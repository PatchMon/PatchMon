package vuln

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	liveLimit          = "pmvas_live"
	feedEvery          = 15 * time.Minute
	feedJitter         = 5 * time.Minute
	feedMinGap         = time.Minute
	feedPageLimit      = 500
	feedMaxPages       = 20
	feedNotFoundWait   = 24 * time.Hour
	feedLicenceWait    = 6 * time.Hour
	feedMaxBackoff     = time.Hour
	feedHostSample     = 20
	feedMaxRejects     = 50
	feedMaxSources     = 10
	feedMaxCursorBytes = 256

	feedStatusOK          = "ok"
	feedStatusMore        = "paging"
	feedStatusNotLicensed = "not_licensed"
	feedStatusLicence     = "licence_error"
	feedStatusUnavailable = "unavailable"
	feedStatusBackoff     = "backoff"
	feedStatusReset       = "reset"

	eventEscalated    = "vuln_cve_escalated"
	eventFixAvailable = "vuln_fix_available"

	auditCVEsRejected        = "vuln_cves_rejected"
	auditCVERejectionSkipped = "vuln_cve_rejections_skipped"
)

var (
	feedCursorPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	feedSourcePattern = regexp.MustCompile(`^[A-Za-z0-9 ._:-]{1,64}$`)
)

type feedChange struct {
	ID        string                     `json:"id"`
	ChangedAt time.Time                  `json:"changed_at"`
	Kinds     []string                   `json:"kinds"`
	Before    map[string]json.RawMessage `json:"before"`
	After     map[string]json.RawMessage `json:"after"`
}

type feedPage struct {
	Changes []feedChange `json:"changes"`
	Cursor  string       `json:"cursor"`
	More    bool         `json:"more"`
}

type feedError struct {
	Status     int
	Code       string
	Field      string
	Cursor     string
	RetryAfter time.Duration
}

func (e *feedError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("cveapi change feed returned %d", e.Status)
	}
	return fmt.Sprintf("cveapi change feed returned %d %s", e.Status, e.Code)
}

func validCursor(c string) bool {
	return len(c) <= feedMaxCursorBytes && feedCursorPattern.MatchString(c)
}

func (c *cveapiClient) changes(ctx context.Context, cred credential, cursor string, limit int) (*feedPage, error) {
	q := url.Values{}
	q.Set("limit", strconv.Itoa(limit))
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var out feedPage
	h, err := c.doH(ctx, cred, http.MethodGet, "/v1/changes?"+q.Encode(), nil, &out)
	if err == nil {
		return &out, nil
	}
	var ae *apiError
	if !errors.As(err, &ae) {
		return nil, err
	}
	fe := &feedError{Status: ae.Status, RetryAfter: retryAfter(h)}
	var body struct {
		Error  string `json:"error"`
		Field  string `json:"field"`
		Cursor string `json:"cursor"`
	}
	if json.Unmarshal(ae.full, &body) == nil {
		fe.Code, fe.Field, fe.Cursor = body.Error, body.Field, body.Cursor
	}
	return nil, fe
}

func retryAfter(h http.Header) time.Duration {
	if h == nil {
		return 0
	}
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

type feedState struct {
	Cursor         string
	NextPollAt     time.Time
	Status         string
	StoppedLicence string
	Failures       int
	LastError      string
	LastPolledAt   *time.Time
	LastSuccessAt  *time.Time
	ResyncActive   bool
	ResyncAfter    string
	ResyncCursor   string
}

func licenceHash(doc string) string {
	sum := sha256.Sum256([]byte(doc))
	return hex.EncodeToString(sum[:])
}

func feedDue(st *feedState, hash string, now time.Time) bool {
	if st == nil {
		return true
	}
	if st.StoppedLicence != "" {
		if st.StoppedLicence != hash {
			return true
		}
		if st.Status == feedStatusNotLicensed {
			return false
		}
	}
	return !now.Before(st.NextPollAt)
}

type heldCVE struct {
	Severity       string
	CVSS           *float32
	KEV            bool
	KEVRansomware  bool
	HasExploit     bool
	Rejected       bool
	ExploitSources []string
	FixedIn        *int
	WindowsFixes   *int
	Doc            json.RawMessage
}

type feedHost struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type cveHosts struct {
	Total int
	Hosts []feedHost
}

type feedAlert struct {
	Type     string
	CVE      string
	Severity string
	Reasons  []string
	Sources  []string
	Before   heldCVE
	After    heldCVE
	Hosts    cveHosts
}

type feedPlan struct {
	order      []string
	updates    map[string]heldCVE
	reject     []string
	invalidate []string
	rescan     []string
	refresh    []string
	alerts     []feedAlert
}

type feedAPI interface {
	changes(ctx context.Context, cred credential, cursor string, limit int) (*feedPage, error)
	searchIDs(ctx context.Context, cred credential, ids []string) (map[string]json.RawMessage, error)
}

type feedStore interface {
	held(ctx context.Context, ids []string) (map[string]heldCVE, error)
	hostSample(ctx context.Context, ids []string) (map[string]cveHosts, error)
	hostsFor(ctx context.Context, ids []string) ([]string, error)
	commit(ctx context.Context, plan *feedPlan, cursor *string) error
	setCursor(ctx context.Context, cursor string) error
	setResync(ctx context.Context, active bool, after, cursor string) error
	heldIDsAfter(ctx context.Context, after string, n int) ([]string, error)
	storeDocs(ctx context.Context, docs map[string]json.RawMessage) error
	resetLists(ctx context.Context, ids []string) error
	audit(ctx context.Context, event string, meta map[string]any)
}

type feedEffects interface {
	alert(ctx context.Context, a feedAlert)
	rescan(ctx context.Context, hostIDs []string)
}

type feedPoller struct {
	api    feedAPI
	store  feedStore
	fx     feedEffects
	now    func() time.Time
	jitter func() time.Duration
	log    *slog.Logger

	rescans map[string]bool
	rejects int
}

func randomJitter() time.Duration {
	return rand.N(feedJitter + time.Second)
}

var sevRank = map[string]int{"unknown": 0, "low": 1, "medium": 2, "high": 3, "critical": 4}

func feedSeverity(raw json.RawMessage) (string, bool) {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return normSeverity(s), true
}

func feedBool(raw json.RawMessage) (bool, bool) {
	var b bool
	if json.Unmarshal(raw, &b) != nil {
		return false, false
	}
	return b, true
}

func feedCount(raw json.RawMessage) (int, bool) {
	var c struct {
		Count *int `json:"count"`
	}
	if json.Unmarshal(raw, &c) != nil || c.Count == nil || *c.Count < 0 {
		return 0, false
	}
	return *c.Count, true
}

func feedSources(raw json.RawMessage) []string {
	var in []string
	_ = json.Unmarshal(raw, &in)
	out := make([]string, 0, min(len(in), feedMaxSources))
	for _, s := range in {
		if len(out) == feedMaxSources {
			break
		}
		if feedSourcePattern.MatchString(s) && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func feedRejected(raw json.RawMessage) (bool, bool) {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return false, false
	}
	return strings.EqualFold(strings.TrimSpace(s), "rejected"), true
}

func docRejected(doc json.RawMessage) bool {
	p := cveParams("", doc)
	return p.Rejected != nil && *p.Rejected
}

func rejectionsIn(changes []feedChange, held map[string]heldCVE) []string {
	var out []string
	for _, c := range changes {
		h, ok := held[c.ID]
		if !ok || h.Rejected || !slices.Contains(c.Kinds, "status") {
			continue
		}
		if rej, ok := feedRejected(c.After["status"]); ok && rej && !slices.Contains(out, c.ID) {
			out = append(out, c.ID)
		}
	}
	return out
}

// Alerts compare against the held value, not "before", so a replayed page never alerts twice.
func planChanges(changes []feedChange, held map[string]heldCVE, skipReject map[string]bool) *feedPlan {
	p := &feedPlan{updates: map[string]heldCVE{}}
	type pending struct {
		reasons []string
		sources []string
		before  heldCVE
		fix     bool
	}
	acc := map[string]*pending{}
	invalidate := map[string]bool{}
	for _, c := range changes {
		orig, ok := held[c.ID]
		if !ok || !cveIDPattern.MatchString(c.ID) {
			continue
		}
		cur, seen := p.updates[c.ID]
		if !seen {
			cur = orig
			p.order = append(p.order, c.ID)
			acc[c.ID] = &pending{before: orig}
		}
		a := acc[c.ID]
		addReason := func(r string) {
			if !slices.Contains(a.reasons, r) {
				a.reasons = append(a.reasons, r)
			}
		}
		for _, kind := range c.Kinds {
			after, has := c.After[kind]
			switch kind {
			case "kev":
				if b, ok := feedBool(after); has && ok {
					if b && !cur.KEV {
						addReason("kev")
					}
					cur.KEV = b
				}
			case "kev_ransomware":
				if b, ok := feedBool(after); has && ok {
					if b && !cur.KEVRansomware {
						addReason("kev_ransomware")
					}
					cur.KEVRansomware = b
				}
			case "exploit_public":
				if b, ok := feedBool(after); has && ok {
					if b && !cur.HasExploit {
						addReason("exploit_public")
					}
					cur.HasExploit = b
				}
			case "exploit_sources":
				if !has {
					break
				}
				base := cur.ExploitSources
				if base == nil {
					base = feedSources(c.Before[kind])
				}
				next := feedSources(after)
				for _, s := range next {
					if !slices.Contains(base, s) && !slices.Contains(a.sources, s) {
						a.sources = append(a.sources, s)
						addReason("exploit_sources")
					}
				}
				cur.ExploitSources = next
			case "severity":
				if s, ok := feedSeverity(after); has && ok {
					if sevRank[s] > sevRank[cur.Severity] && sevRank[s] >= sevRank["high"] {
						addReason("severity")
					}
					cur.Severity = s
				}
			case "cvss_score":
				if !has {
					break
				}
				var f *float64
				if json.Unmarshal(after, &f) != nil {
					break
				}
				if f == nil {
					cur.CVSS = nil
				} else if !math.IsNaN(*f) && !math.IsInf(*f, 0) && *f >= 0 && *f <= 10 {
					v := float32(*f)
					cur.CVSS = &v
				}
			case "status":
				rej, ok := feedRejected(after)
				if !has || !ok || (rej && !cur.Rejected && skipReject[c.ID]) {
					break
				}
				if rej != cur.Rejected {
					invalidate[c.ID] = true
				}
				cur.Rejected = rej
			case "fixed_in", "windows_fixes":
				invalidate[c.ID] = true
				n, ok := feedCount(after)
				if !has || !ok {
					break
				}
				heldCount := cur.FixedIn
				if kind == "windows_fixes" {
					heldCount = cur.WindowsFixes
				}
				base, bok := 0, false
				if heldCount != nil {
					base, bok = *heldCount, true
				} else {
					base, bok = feedCount(c.Before[kind])
				}
				if bok && base == 0 && n > 0 {
					a.fix = true
				}
				if kind == "windows_fixes" {
					cur.WindowsFixes = &n
				} else {
					cur.FixedIn = &n
				}
			default:
				invalidate[c.ID] = true
			}
		}
		p.updates[c.ID] = cur
	}
	for _, id := range p.order {
		cur, a := p.updates[id], acc[id]
		a.reasons = slices.DeleteFunc(a.reasons, func(r string) bool {
			switch r {
			case "kev":
				return !cur.KEV
			case "kev_ransomware":
				return !cur.KEVRansomware
			case "exploit_public":
				return !cur.HasExploit
			case "severity":
				return sevRank[cur.Severity] <= sevRank[a.before.Severity] || sevRank[cur.Severity] < sevRank["high"]
			}
			return false
		})
		p.rescan = append(p.rescan, id)
		p.refresh = append(p.refresh, id)
		if invalidate[id] {
			p.invalidate = append(p.invalidate, id)
		}
		if cur.Rejected {
			if !held[id].Rejected {
				p.reject = append(p.reject, id)
			}
			continue
		}
		if len(a.reasons) > 0 {
			p.alerts = append(p.alerts, feedAlert{Type: eventEscalated, CVE: id, Severity: escalationSeverity(a.reasons, cur), Reasons: a.reasons, Sources: a.sources, Before: a.before, After: cur})
		}
		if a.fix {
			p.alerts = append(p.alerts, feedAlert{Type: eventFixAvailable, CVE: id, Severity: "informational", Reasons: []string{"fix_available"}, Before: a.before, After: cur})
		}
	}
	return p
}

func escalationSeverity(reasons []string, cur heldCVE) string {
	switch {
	case slices.Contains(reasons, "kev"), slices.Contains(reasons, "kev_ransomware"):
		return "critical"
	case slices.Contains(reasons, "exploit_public"), slices.Contains(reasons, "exploit_sources"):
		return "error"
	case cur.Severity == "critical":
		return "error"
	}
	return "warning"
}

func synthChanges(held map[string]heldCVE, docs map[string]json.RawMessage) []feedChange {
	ids := make([]string, 0, len(docs))
	for id := range docs {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var out []feedChange
	for _, id := range ids {
		h, ok := held[id]
		if !ok {
			continue
		}
		n := cveParams(id, docs[id])
		c := feedChange{ID: id, Before: map[string]json.RawMessage{}, After: map[string]json.RawMessage{}}
		set := func(kind string, before, after any) {
			b, _ := json.Marshal(before)
			a, _ := json.Marshal(after)
			c.Kinds = append(c.Kinds, kind)
			c.Before[kind], c.After[kind] = b, a
		}
		if n.Kev != h.KEV {
			set("kev", h.KEV, n.Kev)
		}
		if n.KevRansomware != h.KEVRansomware {
			set("kev_ransomware", h.KEVRansomware, n.KevRansomware)
		}
		if n.HasExploit != h.HasExploit {
			set("exploit_public", h.HasExploit, n.HasExploit)
		}
		if n.Severity != h.Severity {
			set("severity", h.Severity, n.Severity)
		}
		if n.Rejected != nil && *n.Rejected != h.Rejected {
			status := "published"
			if *n.Rejected {
				status = "rejected"
			}
			set("status", "", status)
		}
		if len(c.Kinds) > 0 {
			out = append(out, c)
		}
	}
	return out
}

func sameJSON(a, b json.RawMessage) bool {
	var ca, cb bytes.Buffer
	if json.Compact(&ca, a) != nil || json.Compact(&cb, b) != nil {
		return bytes.Equal(a, b)
	}
	var va, vb any
	if json.Unmarshal(ca.Bytes(), &va) != nil || json.Unmarshal(cb.Bytes(), &vb) != nil {
		return bytes.Equal(ca.Bytes(), cb.Bytes())
	}
	ja, _ := json.Marshal(va)
	jb, _ := json.Marshal(vb)
	return bytes.Equal(ja, jb)
}

func (p *feedPoller) cred(doc string) credential {
	return credential{header: "PMLIC " + doc, licence: true}
}

func (p *feedPoller) poll(ctx context.Context, st feedState, doc string) feedState {
	p.rescans = map[string]bool{}
	p.rejects = 0
	st = p.pollPages(ctx, st, doc)
	if len(p.rescans) > 0 {
		hosts := make([]string, 0, len(p.rescans))
		for h := range p.rescans {
			hosts = append(hosts, h)
		}
		slices.Sort(hosts)
		p.fx.rescan(context.WithoutCancel(ctx), hosts)
	}
	return st
}

func (p *feedPoller) queueRescan(hosts []string) {
	if p.rescans == nil {
		p.rescans = map[string]bool{}
	}
	for _, h := range hosts {
		p.rescans[h] = true
	}
}

func (p *feedPoller) pollPages(ctx context.Context, st feedState, doc string) feedState {
	now := p.now()
	st.LastPolledAt = &now
	cred := p.cred(doc)
	hash := licenceHash(doc)
	if st.ResyncActive {
		if err := p.resync(ctx, cred, &st); err != nil {
			return p.backoff(st, err, now)
		}
	}
	resynced := false
	for range feedMaxPages {
		page, err := p.api.changes(ctx, cred, st.Cursor, feedPageLimit)
		if err != nil {
			var fe *feedError
			if errors.As(err, &fe) && fe.Status == http.StatusGone && !resynced {
				resynced = true
				if fe.Cursor != "" && !validCursor(fe.Cursor) {
					return p.backoff(st, errors.New("cveapi change feed returned a malformed cursor"), now)
				}
				st.ResyncActive, st.ResyncAfter, st.ResyncCursor = true, "", fe.Cursor
				if err := p.store.setResync(ctx, true, "", fe.Cursor); err != nil {
					return p.backoff(st, err, now)
				}
				if err := p.resync(ctx, cred, &st); err != nil {
					return p.backoff(st, err, now)
				}
				if st.Cursor == "" {
					st = p.done(st, now)
					st.NextPollAt = now.Add(feedMinGap)
					return st
				}
				continue
			}
			return p.failed(ctx, st, hash, err, now)
		}
		if !validCursor(page.Cursor) {
			return p.backoff(st, errors.New("cveapi change feed returned a missing or malformed cursor"), now)
		}
		cursor := page.Cursor
		if err := p.apply(ctx, cred, page.Changes, &cursor); err != nil {
			return p.backoff(st, err, now)
		}
		st.Cursor = cursor
		if !page.More {
			return p.done(st, now)
		}
	}
	st = p.done(st, now)
	st.Status = feedStatusMore
	st.NextPollAt = now.Add(feedMinGap)
	return st
}

func (p *feedPoller) done(st feedState, now time.Time) feedState {
	st.Status = feedStatusOK
	st.Failures = 0
	st.LastError = ""
	st.StoppedLicence = ""
	st.LastSuccessAt = &now
	st.NextPollAt = now.Add(feedEvery + p.jitter())
	return st
}

func (p *feedPoller) backoff(st feedState, err error, now time.Time) feedState {
	st.Failures++
	st.Status = feedStatusBackoff
	st.LastError = truncate(err.Error(), 500)
	wait := feedMinGap << min(st.Failures-1, 6)
	st.NextPollAt = now.Add(min(wait, feedMaxBackoff))
	if p.log != nil {
		p.log.Warn("vuln: change feed poll failed", "failures", st.Failures, "error", err)
	}
	return st
}

func (p *feedPoller) failed(ctx context.Context, st feedState, hash string, err error, now time.Time) feedState {
	var fe *feedError
	if !errors.As(err, &fe) {
		return p.backoff(st, err, now)
	}
	switch {
	case fe.Status == http.StatusBadRequest && fe.Code == "invalid_request" && (fe.Field == "cursor" || fe.Field == "limit") && st.Cursor != "":
		if cerr := p.store.setCursor(ctx, ""); cerr != nil {
			return p.backoff(st, cerr, now)
		}
		st.Cursor = ""
		st.Status = feedStatusReset
		st.LastError = truncate(err.Error(), 500)
		st.NextPollAt = now.Add(feedMinGap)
		return st
	case fe.Status == http.StatusForbidden && fe.Code == "live_updates_not_licensed":
		st.Status = feedStatusNotLicensed
		st.StoppedLicence = hash
		st.Failures = 0
		st.LastError = ""
		st.NextPollAt = now.Add(feedLicenceWait)
		return st
	case fe.Status == http.StatusUnauthorized, fe.Status == http.StatusForbidden:
		st.Status = feedStatusLicence
		st.StoppedLicence = hash
		st.LastError = truncate(err.Error(), 500)
		st.NextPollAt = now.Add(feedLicenceWait)
		return st
	case fe.Status == http.StatusGone:
		if cerr := p.store.setCursor(ctx, ""); cerr != nil {
			return p.backoff(st, cerr, now)
		}
		st.Cursor = ""
		return p.backoff(st, err, now)
	case fe.Status == http.StatusNotFound:
		st.Status = feedStatusUnavailable
		st.LastError = truncate(err.Error(), 500)
		st.NextPollAt = now.Add(feedNotFoundWait)
		return st
	case fe.Status == http.StatusTooManyRequests && fe.RetryAfter > 0:
		st.Failures++
		st.Status = feedStatusBackoff
		st.LastError = truncate(err.Error(), 500)
		st.NextPollAt = now.Add(min(max(fe.RetryAfter, feedMinGap), feedMaxBackoff))
		return st
	}
	return p.backoff(st, err, now)
}

func (p *feedPoller) confirmRejections(ctx context.Context, cred credential, ids []string) (map[string]bool, error) {
	skip := map[string]bool{}
	if len(ids) == 0 {
		return skip, nil
	}
	room := max(feedMaxRejects-p.rejects, 0)
	var over []string
	if len(ids) > room {
		over = ids[room:]
		ids = ids[:room]
	}
	for _, id := range over {
		skip[id] = true
	}
	if len(over) > 0 {
		p.store.audit(ctx, auditCVERejectionSkipped, map[string]any{"cves": over, "reason": "over_limit", "limit": feedMaxRejects})
		if p.log != nil {
			p.log.Warn("vuln: change feed rejections over the per-poll limit were not applied", "count", len(over))
		}
	}
	if len(ids) == 0 {
		return skip, nil
	}
	docs, err := p.api.searchIDs(ctx, cred, ids)
	if err != nil {
		return nil, fmt.Errorf("confirm rejections: %w", err)
	}
	var unconfirmed []string
	for _, id := range ids {
		if d, ok := docs[id]; !ok || !docRejected(d) {
			skip[id] = true
			unconfirmed = append(unconfirmed, id)
		}
	}
	if len(unconfirmed) > 0 {
		p.store.audit(ctx, auditCVERejectionSkipped, map[string]any{"cves": unconfirmed, "reason": "not_confirmed"})
	}
	return skip, nil
}

func (p *feedPoller) apply(ctx context.Context, cred credential, changes []feedChange, cursor *string) error {
	ids := make([]string, 0, len(changes))
	for _, c := range changes {
		if cveIDPattern.MatchString(c.ID) {
			ids = append(ids, c.ID)
		}
	}
	ids = uniq(ids)
	if len(ids) == 0 {
		return p.store.setCursor(ctx, *cursor)
	}
	held, err := p.store.held(ctx, ids)
	if err != nil {
		return err
	}
	skip, err := p.confirmRejections(ctx, cred, rejectionsIn(changes, held))
	if err != nil {
		return err
	}
	plan := planChanges(changes, held, skip)
	if len(plan.order) == 0 {
		return p.store.setCursor(ctx, *cursor)
	}
	refresh := slices.DeleteFunc(slices.Clone(plan.refresh), func(id string) bool { return skip[id] })
	return p.commitPlan(ctx, plan, cursor, func() { p.refresh(ctx, cred, refresh) })
}

func (p *feedPoller) commitPlan(ctx context.Context, plan *feedPlan, cursor *string, after func()) error {
	hosts, err := p.store.hostsFor(ctx, plan.rescan)
	if err != nil {
		return err
	}
	if err := p.store.commit(ctx, plan, cursor); err != nil {
		return err
	}
	if len(plan.reject) > 0 {
		p.rejects += len(plan.reject)
		p.store.audit(ctx, auditCVEsRejected, map[string]any{"cves": plan.reject, "source": "change_feed"})
	}
	p.queueRescan(hosts)
	if after != nil {
		after()
	}
	if err := p.raise(ctx, plan.alerts); err != nil && p.log != nil {
		p.log.Warn("vuln: change feed alerts not raised", "error", err)
	}
	return nil
}

func (p *feedPoller) raise(ctx context.Context, alerts []feedAlert) error {
	if len(alerts) == 0 {
		return nil
	}
	ids := make([]string, 0, len(alerts))
	for _, a := range alerts {
		ids = append(ids, a.CVE)
	}
	sample, err := p.store.hostSample(ctx, uniq(ids))
	if err != nil {
		return err
	}
	for _, a := range alerts {
		h := sample[a.CVE]
		if h.Total == 0 {
			continue
		}
		a.Hosts = h
		p.fx.alert(ctx, a)
	}
	return nil
}

func (p *feedPoller) refresh(ctx context.Context, cred credential, ids []string) {
	for start := 0; start < len(ids) && ctx.Err() == nil; start += maxSearchIDs {
		chunk := ids[start:min(start+maxSearchIDs, len(ids))]
		docs, err := p.api.searchIDs(ctx, cred, chunk)
		if err == nil {
			err = p.store.storeDocs(ctx, docs)
		}
		if err != nil {
			if p.log != nil {
				p.log.Warn("vuln: change feed refresh failed", "ids", len(chunk), "error", err)
			}
			return
		}
	}
}

// resync saves its place after every batch, so a context too large for one poll resumes where it stopped.
func (p *feedPoller) resync(ctx context.Context, cred credential, st *feedState) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		ids, err := p.store.heldIDsAfter(ctx, st.ResyncAfter, maxSearchIDs)
		if err != nil {
			return err
		}
		if len(ids) > 0 {
			if err := p.resyncBatch(ctx, cred, ids); err != nil {
				return err
			}
			st.ResyncAfter = ids[len(ids)-1]
			if err := p.store.setResync(ctx, true, st.ResyncAfter, st.ResyncCursor); err != nil {
				return err
			}
		}
		if len(ids) < maxSearchIDs {
			break
		}
	}
	if err := p.store.setCursor(ctx, st.ResyncCursor); err != nil {
		return err
	}
	if err := p.store.setResync(ctx, false, "", ""); err != nil {
		return err
	}
	st.Cursor = st.ResyncCursor
	st.ResyncActive, st.ResyncAfter, st.ResyncCursor = false, "", ""
	return nil
}

func (p *feedPoller) resyncBatch(ctx context.Context, cred credential, ids []string) error {
	held, err := p.store.held(ctx, ids)
	if err != nil {
		return err
	}
	docs, err := p.api.searchIDs(ctx, cred, ids)
	if err != nil {
		return err
	}
	changes := synthChanges(held, docs)
	room := max(feedMaxRejects-p.rejects, 0)
	skip := map[string]bool{}
	var over []string
	for _, id := range rejectionsIn(changes, held) {
		if room > 0 {
			room--
			continue
		}
		skip[id] = true
		over = append(over, id)
	}
	if len(over) > 0 {
		p.store.audit(ctx, auditCVERejectionSkipped, map[string]any{"cves": over, "reason": "over_limit", "limit": feedMaxRejects})
	}
	plan := planChanges(changes, held, skip)
	for _, id := range ids {
		d, ok := docs[id]
		if !ok || sameJSON(held[id].Doc, d) || slices.Contains(plan.invalidate, id) {
			continue
		}
		plan.invalidate = append(plan.invalidate, id)
		if !slices.Contains(plan.rescan, id) {
			plan.rescan = append(plan.rescan, id)
		}
	}
	for id := range skip {
		delete(docs, id)
	}
	refreshed := make([]string, 0, len(docs))
	for id := range docs {
		refreshed = append(refreshed, id)
	}
	slices.Sort(refreshed)
	return p.commitPlan(ctx, plan, nil, func() {
		if err := p.store.resetLists(ctx, refreshed); err != nil && p.log != nil {
			p.log.Warn("vuln: change feed resync could not reset list counts", "error", err)
		}
		if err := p.store.storeDocs(ctx, docs); err != nil && p.log != nil {
			p.log.Warn("vuln: change feed resync could not store refreshed cves", "error", err)
		}
	})
}

func reasonText(a feedAlert) string {
	var parts []string
	for _, r := range a.Reasons {
		switch r {
		case "kev":
			parts = append(parts, "is now in the CISA Known Exploited Vulnerabilities catalogue")
		case "kev_ransomware":
			parts = append(parts, "is now known to be used in ransomware campaigns")
		case "exploit_public":
			parts = append(parts, "now has a public exploit")
		case "exploit_sources":
			parts = append(parts, "has a new exploit source ("+strings.Join(a.Sources, ", ")+")")
		case "severity":
			parts = append(parts, fmt.Sprintf("was raised from %s to %s severity", a.Before.Severity, a.After.Severity))
		case "fix_available":
			parts = append(parts, "now has a fix available")
		}
	}
	return strings.Join(parts, "; ")
}

func alertTitle(a feedAlert) string {
	if a.Type == eventFixAvailable {
		return a.CVE + ": fix now available"
	}
	switch {
	case slices.Contains(a.Reasons, "kev_ransomware"):
		return a.CVE + ": exploited in ransomware"
	case slices.Contains(a.Reasons, "kev"):
		return a.CVE + ": known exploited"
	case slices.Contains(a.Reasons, "exploit_public"), slices.Contains(a.Reasons, "exploit_sources"):
		return a.CVE + ": public exploit"
	}
	return a.CVE + ": severity raised to " + a.After.Severity
}

func alertMessage(a feedAlert) string {
	names := make([]string, 0, len(a.Hosts.Hosts))
	for _, h := range a.Hosts.Hosts {
		names = append(names, h.Name)
	}
	hosts := strings.Join(names, ", ")
	if extra := a.Hosts.Total - len(names); extra > 0 {
		hosts += fmt.Sprintf(" and %d more", extra)
	}
	noun := "hosts"
	if a.Hosts.Total == 1 {
		noun = "host"
	}
	msg := fmt.Sprintf("%s %s. Open on %d %s: %s.", a.CVE, reasonText(a), a.Hosts.Total, noun, hosts)
	if a.Type == eventFixAvailable {
		msg += " The affected hosts are being rescanned."
	}
	return msg
}

func alertMetadata(a feedAlert) map[string]any {
	ids := make([]string, 0, len(a.Hosts.Hosts))
	names := make([]string, 0, len(a.Hosts.Hosts))
	for _, h := range a.Hosts.Hosts {
		ids = append(ids, h.ID)
		names = append(names, h.Name)
	}
	reasons := slices.Clone(a.Reasons)
	slices.Sort(reasons)
	m := map[string]any{
		"cve_id":     a.CVE,
		"reasons":    a.Reasons,
		"severity":   a.After.Severity,
		"kev":        a.After.KEV,
		"ransomware": a.After.KEVRansomware,
		"exploit":    a.After.HasExploit,
		"host_count": a.Hosts.Total,
		"host_ids":   ids,
		"hostnames":  names,
		"dedupe_key": a.CVE + "|" + strings.Join(reasons, ","),
	}
	if len(a.Sources) > 0 {
		m["exploit_sources"] = a.Sources
	}
	if a.Hosts.Total == 1 && len(ids) == 1 {
		m["host_id"] = ids[0]
		m["hostname"] = names[0]
	}
	return m
}
