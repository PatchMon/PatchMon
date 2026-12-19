package vuln

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	liveLimit        = "pmvas_live"
	feedEvery        = 15 * time.Minute
	feedJitter       = 5 * time.Minute
	feedMinGap       = time.Minute
	feedPageLimit    = 500
	feedMaxPages     = 20
	feedNotFoundWait = 24 * time.Hour
	feedLicenceWait  = 6 * time.Hour
	feedMaxBackoff   = time.Hour
	feedHostSample   = 20

	feedStatusOK          = "ok"
	feedStatusMore        = "paging"
	feedStatusNotLicensed = "not_licensed"
	feedStatusLicence     = "licence_error"
	feedStatusUnavailable = "unavailable"
	feedStatusBackoff     = "backoff"
	feedStatusReset       = "reset"

	eventEscalated    = "vuln_cve_escalated"
	eventFixAvailable = "vuln_fix_available"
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
	if json.Unmarshal([]byte(ae.Body), &body) == nil {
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
	Severity      string
	CVSS          *float32
	KEV           bool
	KEVRansomware bool
	HasExploit    bool
	Rejected      bool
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
	heldIDsAfter(ctx context.Context, after string, n int) ([]string, error)
	storeDocs(ctx context.Context, docs map[string]json.RawMessage) error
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
	if json.Unmarshal(raw, &c) != nil || c.Count == nil {
		return 0, false
	}
	return *c.Count, true
}

func feedStrings(raw json.RawMessage) []string {
	var s []string
	_ = json.Unmarshal(raw, &s)
	return s
}

// Alerts compare against the held value, not "before", so a replayed page never alerts twice.
func planChanges(changes []feedChange, held map[string]heldCVE) *feedPlan {
	p := &feedPlan{updates: map[string]heldCVE{}}
	type pending struct {
		reasons []string
		sources []string
		before  heldCVE
		fix     bool
	}
	acc := map[string]*pending{}
	invalidate, rescan, refresh, rejected := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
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
				before := feedStrings(c.Before[kind])
				for _, s := range feedStrings(after) {
					if !slices.Contains(before, s) && !slices.Contains(a.sources, s) {
						a.sources = append(a.sources, s)
						addReason("exploit_sources")
					}
				}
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
				if json.Unmarshal(after, &f) == nil {
					if f == nil {
						cur.CVSS = nil
					} else {
						v := float32(*f)
						cur.CVSS = &v
					}
				}
			case "status":
				var s string
				if has && json.Unmarshal(after, &s) == nil {
					rej := strings.EqualFold(strings.TrimSpace(s), "rejected")
					if rej != cur.Rejected {
						invalidate[c.ID] = true
					}
					cur.Rejected = rej
				}
			case "fixed_in", "windows_fixes":
				b, bok := feedCount(c.Before[kind])
				n, nok := feedCount(after)
				if bok && nok && b == 0 && n > 0 {
					a.fix = true
				}
				invalidate[c.ID] = true
			case "advisories", "affected_products":
				invalidate[c.ID] = true
			default:
				invalidate[c.ID] = true
			}
		}
		p.updates[c.ID] = cur
		rescan[c.ID] = true
		refresh[c.ID] = true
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
		if cur.Rejected {
			if !held[id].Rejected {
				rejected[id] = true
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
	for _, id := range p.order {
		if rejected[id] {
			p.reject = append(p.reject, id)
		}
		if invalidate[id] {
			p.invalidate = append(p.invalidate, id)
		}
		if rescan[id] {
			p.rescan = append(p.rescan, id)
		}
		if refresh[id] {
			p.refresh = append(p.refresh, id)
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
		if len(c.Kinds) > 0 {
			out = append(out, c)
		}
	}
	return out
}

func (p *feedPoller) cred(doc string) credential {
	return credential{header: "PMLIC " + doc, licence: true}
}

func (p *feedPoller) poll(ctx context.Context, st feedState, doc string) feedState {
	p.rescans = map[string]bool{}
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
	resynced := false
	for range feedMaxPages {
		page, err := p.api.changes(ctx, cred, st.Cursor, feedPageLimit)
		if err != nil {
			var fe *feedError
			if errors.As(err, &fe) && fe.Status == http.StatusGone && fe.Cursor != "" && !resynced {
				resynced = true
				if err := p.resync(ctx, cred); err != nil {
					return p.backoff(st, err, now)
				}
				if err := p.store.setCursor(ctx, fe.Cursor); err != nil {
					return p.backoff(st, err, now)
				}
				st.Cursor = fe.Cursor
				continue
			}
			return p.failed(ctx, st, hash, err, now)
		}
		if page.Cursor == "" {
			return p.backoff(st, errors.New("cveapi change feed returned no cursor"), now)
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
	case fe.Status == http.StatusBadRequest:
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
	case fe.Status == http.StatusNotFound:
		st.Status = feedStatusUnavailable
		st.LastError = truncate(err.Error(), 500)
		st.NextPollAt = now.Add(feedNotFoundWait)
		return st
	case fe.Status == http.StatusGone:
		if cerr := p.store.setCursor(ctx, ""); cerr != nil {
			return p.backoff(st, cerr, now)
		}
		st.Cursor = ""
		return p.backoff(st, err, now)
	case fe.Status == http.StatusTooManyRequests && fe.RetryAfter > 0:
		st.Failures++
		st.Status = feedStatusBackoff
		st.LastError = truncate(err.Error(), 500)
		st.NextPollAt = now.Add(min(max(fe.RetryAfter, feedMinGap), feedMaxBackoff))
		return st
	}
	return p.backoff(st, err, now)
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
		if cursor == nil {
			return nil
		}
		return p.store.setCursor(ctx, *cursor)
	}
	held, err := p.store.held(ctx, ids)
	if err != nil {
		return err
	}
	plan := planChanges(changes, held)
	if len(plan.order) == 0 {
		if cursor == nil {
			return nil
		}
		return p.store.setCursor(ctx, *cursor)
	}
	if err := p.raise(ctx, plan.alerts); err != nil {
		return err
	}
	hosts, err := p.store.hostsFor(ctx, plan.rescan)
	if err != nil {
		return err
	}
	if err := p.store.commit(ctx, plan, cursor); err != nil {
		return err
	}
	p.queueRescan(hosts)
	p.refresh(ctx, cred, plan.refresh)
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

func (p *feedPoller) resync(ctx context.Context, cred credential) error {
	after := ""
	for {
		ids, err := p.store.heldIDsAfter(ctx, after, maxSearchIDs)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		after = ids[len(ids)-1]
		held, err := p.store.held(ctx, ids)
		if err != nil {
			return err
		}
		docs, err := p.api.searchIDs(ctx, cred, ids)
		if err != nil {
			return err
		}
		plan := planChanges(synthChanges(held, docs), held)
		if err := p.raise(ctx, plan.alerts); err != nil {
			return err
		}
		hosts, err := p.store.hostsFor(ctx, plan.rescan)
		if err != nil {
			return err
		}
		if err := p.store.storeDocs(ctx, docs); err != nil {
			return err
		}
		p.queueRescan(hosts)
		if len(ids) < maxSearchIDs {
			return nil
		}
	}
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
