package vuln

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

type feedReply struct {
	page *feedPage
	err  error
}

type fakeFeedAPI struct {
	replies   []feedReply
	cursors   []string
	searches  [][]string
	docs      map[string]json.RawMessage
	searchErr error
}

func (f *fakeFeedAPI) changes(_ context.Context, _ credential, cursor string, _ int) (*feedPage, error) {
	f.cursors = append(f.cursors, cursor)
	if len(f.replies) == 0 {
		return &feedPage{Cursor: cursor}, nil
	}
	r := f.replies[0]
	if len(f.replies) > 1 {
		f.replies = f.replies[1:]
	}
	return r.page, r.err
}

func (f *fakeFeedAPI) searchIDs(_ context.Context, _ credential, ids []string) (map[string]json.RawMessage, error) {
	f.searches = append(f.searches, slices.Clone(ids))
	if f.searchErr != nil {
		return nil, f.searchErr
	}
	out := map[string]json.RawMessage{}
	for _, id := range ids {
		if d, ok := f.docs[id]; ok {
			out[id] = d
		}
	}
	return out, nil
}

type fakeFeedStore struct {
	heldCVEs  map[string]heldCVE
	hosts     map[string][]feedHost
	cursor    string
	commits   int
	commitErr error
	stored    map[string]json.RawMessage
	rejected  []string
	invalid   []string
}

func (s *fakeFeedStore) held(_ context.Context, ids []string) (map[string]heldCVE, error) {
	out := map[string]heldCVE{}
	for _, id := range ids {
		if h, ok := s.heldCVEs[id]; ok {
			out[id] = h
		}
	}
	return out, nil
}

func (s *fakeFeedStore) hostSample(_ context.Context, ids []string) (map[string]cveHosts, error) {
	out := map[string]cveHosts{}
	for _, id := range ids {
		if hs := s.hosts[id]; len(hs) > 0 {
			out[id] = cveHosts{Total: len(hs), Hosts: hs[:min(len(hs), feedHostSample)]}
		}
	}
	return out, nil
}

func (s *fakeFeedStore) hostsFor(_ context.Context, ids []string) ([]string, error) {
	var out []string
	for _, id := range ids {
		for _, h := range s.hosts[id] {
			out = append(out, h.ID)
		}
	}
	return out, nil
}

func (s *fakeFeedStore) commit(_ context.Context, plan *feedPlan, cursor *string) error {
	if s.commitErr != nil {
		return s.commitErr
	}
	s.commits++
	for id, u := range plan.updates {
		s.heldCVEs[id] = u
	}
	s.rejected = append(s.rejected, plan.reject...)
	s.invalid = append(s.invalid, plan.invalidate...)
	for _, id := range plan.reject {
		delete(s.hosts, id)
	}
	if cursor != nil {
		s.cursor = *cursor
	}
	return nil
}

func (s *fakeFeedStore) setCursor(_ context.Context, c string) error {
	s.cursor = c
	return nil
}

func (s *fakeFeedStore) heldIDsAfter(_ context.Context, after string, n int) ([]string, error) {
	var ids []string
	for id := range s.heldCVEs {
		if id > after {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids[:min(n, len(ids))], nil
}

func (s *fakeFeedStore) storeDocs(_ context.Context, docs map[string]json.RawMessage) error {
	if s.stored == nil {
		s.stored = map[string]json.RawMessage{}
	}
	for id, d := range docs {
		s.stored[id] = d
		p := cveParams(id, d)
		h := s.heldCVEs[id]
		h.Severity, h.KEV, h.KEVRansomware, h.HasExploit = p.Severity, p.Kev, p.KevRansomware, p.HasExploit
		s.heldCVEs[id] = h
	}
	return nil
}

type fakeFX struct {
	alerts  []feedAlert
	rescans [][]string
}

func (f *fakeFX) alert(_ context.Context, a feedAlert) { f.alerts = append(f.alerts, a) }
func (f *fakeFX) rescan(_ context.Context, hosts []string) {
	f.rescans = append(f.rescans, slices.Clone(hosts))
}

var feedNow = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

func newTestPoller(api *fakeFeedAPI, st *fakeFeedStore) (*feedPoller, *fakeFX) {
	if st.heldCVEs == nil {
		st.heldCVEs = map[string]heldCVE{}
	}
	fx := &fakeFX{}
	return &feedPoller{
		api: api, store: st, fx: fx,
		now:    func() time.Time { return feedNow },
		jitter: func() time.Duration { return 0 },
		log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, fx
}

func raw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func change(id string, kinds map[string][2]any) feedChange {
	c := feedChange{ID: id, Before: map[string]json.RawMessage{}, After: map[string]json.RawMessage{}}
	for k, v := range kinds {
		c.Kinds = append(c.Kinds, k)
		c.Before[k], c.After[k] = raw(v[0]), raw(v[1])
	}
	slices.Sort(c.Kinds)
	return c
}

func TestFeedFirstCallStoresTheCursorAndSchedulesFifteenMinutes(t *testing.T) {
	api := &fakeFeedAPI{replies: []feedReply{{page: &feedPage{Cursor: "e.10"}}}}
	st := &fakeFeedStore{}
	p, _ := newTestPoller(api, st)
	got := p.poll(context.Background(), feedState{}, "doc")
	if !slices.Equal(api.cursors, []string{""}) {
		t.Fatalf("cursors sent %q", api.cursors)
	}
	if st.cursor != "e.10" || got.Cursor != "e.10" || got.Status != feedStatusOK {
		t.Fatalf("stored %q, state %+v", st.cursor, got)
	}
	if !got.NextPollAt.Equal(feedNow.Add(feedEvery)) || got.LastSuccessAt == nil {
		t.Fatalf("next poll %v", got.NextPollAt)
	}
}

func TestFeedJitterStaysWithinFiveMinutes(t *testing.T) {
	for range 200 {
		if j := randomJitter(); j < 0 || j > feedJitter+time.Second {
			t.Fatalf("jitter %v", j)
		}
	}
}

func TestFeedPagesWhileMoreAndStopsAtThePageCap(t *testing.T) {
	api := &fakeFeedAPI{replies: []feedReply{
		{page: &feedPage{Cursor: "e.1", More: true}},
		{page: &feedPage{Cursor: "e.2"}},
	}}
	st := &fakeFeedStore{}
	p, _ := newTestPoller(api, st)
	got := p.poll(context.Background(), feedState{Cursor: "e.0"}, "doc")
	if !slices.Equal(api.cursors, []string{"e.0", "e.1"}) || st.cursor != "e.2" || got.Status != feedStatusOK {
		t.Fatalf("cursors %q stored %q state %+v", api.cursors, st.cursor, got)
	}

	endless := &fakeFeedAPI{replies: []feedReply{{page: &feedPage{Cursor: "e.9", More: true}}}}
	p, _ = newTestPoller(endless, &fakeFeedStore{})
	got = p.poll(context.Background(), feedState{}, "doc")
	if len(endless.cursors) != feedMaxPages || got.Status != feedStatusMore || !got.NextPollAt.Equal(feedNow.Add(feedMinGap)) {
		t.Fatalf("%d calls, state %+v", len(endless.cursors), got)
	}
}

func TestFeedErrorRows(t *testing.T) {
	hash := licenceHash("doc")
	cases := []struct {
		name       string
		err        error
		wantStatus string
		wantNext   time.Duration
		wantCursor string
		stopped    bool
	}{
		{"400 drops the cursor", &feedError{Status: 400, Code: "invalid_request", Field: "cursor"}, feedStatusReset, feedMinGap, "", false},
		{"401 waits for a new licence", &feedError{Status: 401, Code: "licence_expired"}, feedStatusLicence, feedLicenceWait, "e.5", true},
		{"403 not licensed stops", &feedError{Status: 403, Code: "live_updates_not_licensed"}, feedStatusNotLicensed, feedLicenceWait, "e.5", true},
		{"403 revoked waits for a new licence", &feedError{Status: 403, Code: "licence_revoked"}, feedStatusLicence, feedLicenceWait, "e.5", true},
		{"404 backs off a day", &feedError{Status: 404, Code: "not_found"}, feedStatusUnavailable, feedNotFoundWait, "e.5", false},
		{"410 without a cursor starts again", &feedError{Status: 410, Code: "cursor_expired"}, feedStatusBackoff, feedMinGap, "", false},
		{"429 honours Retry-After", &feedError{Status: 429, Code: "rate_limited", RetryAfter: 2 * time.Minute}, feedStatusBackoff, 2 * time.Minute, "e.5", false},
		{"429 never under a minute", &feedError{Status: 429, Code: "rate_limited", RetryAfter: 5 * time.Second}, feedStatusBackoff, feedMinGap, "e.5", false},
		{"429 capped at an hour", &feedError{Status: 429, Code: "rate_limited", RetryAfter: 5 * time.Hour}, feedStatusBackoff, feedMaxBackoff, "e.5", false},
		{"429 in flight backs off", &feedError{Status: 429, Code: "too_many_in_flight"}, feedStatusBackoff, feedMinGap, "e.5", false},
		{"503 backs off", &feedError{Status: 503, Code: "unavailable"}, feedStatusBackoff, feedMinGap, "e.5", false},
		{"network error backs off", errors.New("dial tcp: refused"), feedStatusBackoff, feedMinGap, "e.5", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api := &fakeFeedAPI{replies: []feedReply{{err: c.err}}}
			st := &fakeFeedStore{cursor: "e.5"}
			p, _ := newTestPoller(api, st)
			got := p.poll(context.Background(), feedState{Cursor: "e.5"}, "doc")
			if got.Status != c.wantStatus || !got.NextPollAt.Equal(feedNow.Add(c.wantNext)) {
				t.Fatalf("state %+v, want %s in %v", got, c.wantStatus, c.wantNext)
			}
			if st.cursor != c.wantCursor || got.Cursor != c.wantCursor {
				t.Fatalf("cursor stored %q state %q, want %q", st.cursor, got.Cursor, c.wantCursor)
			}
			if (got.StoppedLicence == hash) != c.stopped {
				t.Fatalf("stopped licence %q", got.StoppedLicence)
			}
		})
	}
}

func TestFeedBackoffGrowsAndCaps(t *testing.T) {
	p, _ := newTestPoller(&fakeFeedAPI{}, &fakeFeedStore{})
	st := feedState{}
	var waits []time.Duration
	for range 9 {
		st = p.backoff(st, errors.New("x"), feedNow)
		waits = append(waits, st.NextPollAt.Sub(feedNow))
	}
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 32 * time.Minute, time.Hour, time.Hour, time.Hour}
	if !slices.Equal(waits, want) {
		t.Fatalf("waits %v", waits)
	}
	st = p.done(st, feedNow)
	if st.Failures != 0 || st.LastError != "" {
		t.Fatalf("success did not reset: %+v", st)
	}
}

func TestFeedDue(t *testing.T) {
	h := licenceHash("doc")
	other := licenceHash("new doc")
	later := feedNow.Add(time.Hour)
	cases := []struct {
		name string
		st   *feedState
		hash string
		want bool
	}{
		{"never polled", nil, h, true},
		{"not yet", &feedState{NextPollAt: later}, h, false},
		{"due", &feedState{NextPollAt: feedNow}, h, true},
		{"not licensed, same licence", &feedState{Status: feedStatusNotLicensed, StoppedLicence: h, NextPollAt: feedNow.Add(-48 * time.Hour)}, h, false},
		{"not licensed, licence changed", &feedState{Status: feedStatusNotLicensed, StoppedLicence: h, NextPollAt: later}, other, true},
		{"licence error, waiting", &feedState{Status: feedStatusLicence, StoppedLicence: h, NextPollAt: later}, h, false},
		{"licence error, wait over", &feedState{Status: feedStatusLicence, StoppedLicence: h, NextPollAt: feedNow}, h, true},
		{"licence error, licence changed", &feedState{Status: feedStatusLicence, StoppedLicence: h, NextPollAt: later}, other, true},
	}
	for _, c := range cases {
		if got := feedDue(c.st, c.hash, feedNow); got != c.want {
			t.Errorf("%s: due = %v", c.name, got)
		}
	}
}

func TestFeedCursorIsNotStoredWhenTheApplyFails(t *testing.T) {
	api := &fakeFeedAPI{replies: []feedReply{{page: &feedPage{Cursor: "e.7", Changes: []feedChange{change("CVE-2024-0001", map[string][2]any{"kev": {false, true}})}}}}}
	st := &fakeFeedStore{cursor: "e.6", heldCVEs: map[string]heldCVE{"CVE-2024-0001": {Severity: "high"}}, commitErr: errors.New("db down")}
	p, _ := newTestPoller(api, st)
	got := p.poll(context.Background(), feedState{Cursor: "e.6"}, "doc")
	if st.cursor != "e.6" || got.Cursor != "e.6" || got.Status != feedStatusBackoff {
		t.Fatalf("cursor %q state %+v", st.cursor, got)
	}
}

func TestFeedGoneRefreshesHeldCVEsThenContinues(t *testing.T) {
	held := map[string]heldCVE{}
	docs := map[string]json.RawMessage{}
	for i := range 1200 {
		id := fmt.Sprintf("CVE-2024-%05d", i)
		held[id] = heldCVE{Severity: "medium"}
		docs[id] = raw(map[string]any{"id": id, "cvss": map[string]any{"score": 5.0, "severity": "MEDIUM"}})
	}
	docs["CVE-2024-00007"] = raw(map[string]any{"id": "CVE-2024-00007", "cvss": map[string]any{"score": 9.8, "severity": "CRITICAL"}, "enrichment": map[string]any{"kev": map[string]any{"listed": true}}})
	api := &fakeFeedAPI{docs: docs, replies: []feedReply{
		{err: &feedError{Status: 410, Code: "cursor_expired", Cursor: "e2.100"}},
		{page: &feedPage{Cursor: "e2.101"}},
	}}
	st := &fakeFeedStore{cursor: "e1.5", heldCVEs: held, hosts: map[string][]feedHost{"CVE-2024-00007": {{ID: "h1", Name: "web-1"}}}}
	p, fx := newTestPoller(api, st)
	got := p.poll(context.Background(), feedState{Cursor: "e1.5"}, "doc")
	if len(api.searches) != 3 || len(api.searches[0]) != maxSearchIDs || len(api.searches[2]) != 200 {
		t.Fatalf("searches %d", len(api.searches))
	}
	if !slices.Equal(api.cursors, []string{"e1.5", "e2.100"}) || st.cursor != "e2.101" || got.Status != feedStatusOK {
		t.Fatalf("cursors %q stored %q state %+v", api.cursors, st.cursor, got)
	}
	if len(fx.alerts) != 1 || fx.alerts[0].CVE != "CVE-2024-00007" || fx.alerts[0].Severity != "critical" {
		t.Fatalf("alerts %+v", fx.alerts)
	}
	if len(fx.rescans) != 1 || !slices.Equal(fx.rescans[0], []string{"h1"}) {
		t.Fatalf("rescans %v", fx.rescans)
	}
	if !st.heldCVEs["CVE-2024-00007"].KEV {
		t.Fatal("refreshed CVE not stored")
	}
}

func TestFeedGoneTwiceInOnePollBacksOff(t *testing.T) {
	api := &fakeFeedAPI{replies: []feedReply{{err: &feedError{Status: 410, Code: "cursor_expired", Cursor: "e2.1"}}}}
	st := &fakeFeedStore{cursor: "e1.1"}
	p, _ := newTestPoller(api, st)
	got := p.poll(context.Background(), feedState{Cursor: "e1.1"}, "doc")
	if len(api.cursors) != 2 || got.Status != feedStatusBackoff || st.cursor != "" {
		t.Fatalf("calls %d state %+v cursor %q", len(api.cursors), got, st.cursor)
	}
}

func TestPlanChangesAlertSelection(t *testing.T) {
	const id = "CVE-2024-3094"
	cases := []struct {
		name    string
		held    heldCVE
		changes []feedChange
		alerts  []string
		sev     string
	}{
		{"kev listed", heldCVE{Severity: "high"}, []feedChange{change(id, map[string][2]any{"kev": {false, true}})}, []string{eventEscalated + ":kev"}, "critical"},
		{"kev already held", heldCVE{Severity: "high", KEV: true}, []feedChange{change(id, map[string][2]any{"kev": {false, true}})}, nil, ""},
		{"ransomware", heldCVE{Severity: "high", KEV: true}, []feedChange{change(id, map[string][2]any{"kev_ransomware": {false, true}})}, []string{eventEscalated + ":kev_ransomware"}, "critical"},
		{"public exploit", heldCVE{Severity: "medium"}, []feedChange{change(id, map[string][2]any{"exploit_public": {false, true}})}, []string{eventEscalated + ":exploit_public"}, "error"},
		{"new exploit source", heldCVE{Severity: "medium", HasExploit: true}, []feedChange{change(id, map[string][2]any{"exploit_sources": {[]string{"exploitdb"}, []string{"exploitdb", "metasploit"}}})}, []string{eventEscalated + ":exploit_sources"}, "error"},
		{"same exploit sources", heldCVE{Severity: "medium", HasExploit: true}, []feedChange{change(id, map[string][2]any{"exploit_sources": {[]string{"a", "b"}, []string{"b"}}})}, nil, ""},
		{"medium to high", heldCVE{Severity: "medium"}, []feedChange{change(id, map[string][2]any{"severity": {"medium", "high"}})}, []string{eventEscalated + ":severity"}, "warning"},
		{"unscored to critical", heldCVE{Severity: "unknown"}, []feedChange{change(id, map[string][2]any{"severity": {"", "critical"}})}, []string{eventEscalated + ":severity"}, "error"},
		{"low to medium", heldCVE{Severity: "low"}, []feedChange{change(id, map[string][2]any{"severity": {"low", "medium"}})}, nil, ""},
		{"high to medium", heldCVE{Severity: "high"}, []feedChange{change(id, map[string][2]any{"severity": {"high", "medium"}})}, nil, ""},
		{"held already critical", heldCVE{Severity: "critical"}, []feedChange{change(id, map[string][2]any{"severity": {"high", "critical"}})}, nil, ""},
		{"cvss inside a bucket", heldCVE{Severity: "high"}, []feedChange{change(id, map[string][2]any{"cvss_score": {7.1, 7.5}})}, nil, ""},
		{"fix available", heldCVE{Severity: "high"}, []feedChange{change(id, map[string][2]any{"fixed_in": {map[string]int{"count": 0}, map[string]int{"count": 2}}})}, []string{eventFixAvailable + ":fix_available"}, "informational"},
		{"windows fix available", heldCVE{Severity: "high"}, []feedChange{change(id, map[string][2]any{"windows_fixes": {map[string]int{"count": 0}, map[string]int{"count": 1}}})}, []string{eventFixAvailable + ":fix_available"}, "informational"},
		{"another fix", heldCVE{Severity: "high"}, []feedChange{change(id, map[string][2]any{"fixed_in": {map[string]int{"count": 1}, map[string]int{"count": 2}}})}, nil, ""},
		{"rejected never alerts", heldCVE{Severity: "high"}, []feedChange{change(id, map[string][2]any{"kev": {false, true}, "status": {"published", "rejected"}})}, nil, ""},
		{"two events cancel out", heldCVE{Severity: "high"}, []feedChange{change(id, map[string][2]any{"kev": {false, true}}), change(id, map[string][2]any{"kev": {true, false}})}, nil, ""},
		{"not held", heldCVE{}, []feedChange{change("CVE-2024-9999", map[string][2]any{"kev": {false, true}})}, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			plan := planChanges(c.changes, map[string]heldCVE{id: c.held})
			var got []string
			for _, a := range plan.alerts {
				got = append(got, a.Type+":"+strings.Join(a.Reasons, ","))
				if a.Severity != c.sev {
					t.Errorf("severity %s, want %s", a.Severity, c.sev)
				}
			}
			if !slices.Equal(got, c.alerts) {
				t.Fatalf("alerts %v, want %v", got, c.alerts)
			}
		})
	}
}

func TestPlanChangesUpdatesRejectsAndInvalidates(t *testing.T) {
	held := map[string]heldCVE{
		"CVE-2024-0001": {Severity: "medium"},
		"CVE-2024-0002": {Severity: "high"},
		"CVE-2024-0003": {Severity: "high", Rejected: true},
		"CVE-2024-0004": {Severity: "low"},
	}
	plan := planChanges([]feedChange{
		change("CVE-2024-0001", map[string][2]any{"severity": {"medium", "critical"}, "cvss_score": {5.0, 9.8}, "kev": {false, true}}),
		change("CVE-2024-0002", map[string][2]any{"status": {"published", "rejected"}}),
		change("CVE-2024-0003", map[string][2]any{"status": {"rejected", "published"}}),
		change("CVE-2024-0004", map[string][2]any{"epss_spike": {0.1, 0.9}}),
		change("CVE-2024-0004", map[string][2]any{"advisories": {map[string]int{"count": 1}, map[string]int{"count": 2}}}),
		{ID: "not-a-cve", Kinds: []string{"kev"}, After: map[string]json.RawMessage{"kev": raw(true)}},
	}, held)
	u := plan.updates["CVE-2024-0001"]
	if u.Severity != "critical" || u.CVSS == nil || *u.CVSS != float32(9.8) || !u.KEV {
		t.Fatalf("update %+v", u)
	}
	if !slices.Equal(plan.reject, []string{"CVE-2024-0002"}) {
		t.Fatalf("reject %v", plan.reject)
	}
	if plan.updates["CVE-2024-0003"].Rejected {
		t.Fatal("un-rejected CVE still rejected")
	}
	if !slices.Equal(plan.invalidate, []string{"CVE-2024-0002", "CVE-2024-0003", "CVE-2024-0004"}) {
		t.Fatalf("invalidate %v", plan.invalidate)
	}
	if !slices.Equal(plan.rescan, []string{"CVE-2024-0001", "CVE-2024-0002", "CVE-2024-0003", "CVE-2024-0004"}) || !slices.Equal(plan.refresh, plan.rescan) {
		t.Fatalf("rescan %v refresh %v", plan.rescan, plan.refresh)
	}
	if len(plan.alerts) != 1 || plan.alerts[0].CVE != "CVE-2024-0001" || !slices.Equal(plan.alerts[0].Reasons, []string{"kev", "severity"}) {
		t.Fatalf("alerts %+v", plan.alerts)
	}
}

func TestFeedApplyAlertsOnlyHostsWithTheCVEOpenAndRescansOnce(t *testing.T) {
	var many []feedHost
	for i := range 25 {
		many = append(many, feedHost{ID: fmt.Sprintf("h%02d", i), Name: fmt.Sprintf("web-%02d", i)})
	}
	st := &fakeFeedStore{
		heldCVEs: map[string]heldCVE{"CVE-2024-0001": {Severity: "high"}, "CVE-2024-0002": {Severity: "high"}, "CVE-2024-0003": {Severity: "medium"}},
		hosts:    map[string][]feedHost{"CVE-2024-0001": many, "CVE-2024-0003": many[:1]},
	}
	api := &fakeFeedAPI{replies: []feedReply{
		{page: &feedPage{Cursor: "e.1", More: true, Changes: []feedChange{
			change("CVE-2024-0001", map[string][2]any{"kev": {false, true}}),
			change("CVE-2024-0002", map[string][2]any{"kev": {false, true}}),
		}}},
		{page: &feedPage{Cursor: "e.2", Changes: []feedChange{
			change("CVE-2024-0003", map[string][2]any{"fixed_in": {map[string]int{"count": 0}, map[string]int{"count": 1}}}),
		}}},
	}}
	p, fx := newTestPoller(api, st)
	p.poll(context.Background(), feedState{Cursor: "e.0"}, "doc")
	if len(fx.alerts) != 2 {
		t.Fatalf("alerts %+v", fx.alerts)
	}
	kev, fix := fx.alerts[0], fx.alerts[1]
	if kev.CVE != "CVE-2024-0001" || kev.Hosts.Total != 25 || len(kev.Hosts.Hosts) != feedHostSample {
		t.Fatalf("kev alert %+v", kev)
	}
	msg := alertMessage(kev)
	if !strings.Contains(msg, "Open on 25 hosts") || !strings.Contains(msg, "and 5 more") || strings.Contains(msg, "—") {
		t.Fatalf("message %q", msg)
	}
	meta := alertMetadata(kev)
	if meta["cve_id"] != "CVE-2024-0001" || meta["host_id"] != nil || meta["dedupe_key"] != "CVE-2024-0001|kev" {
		t.Fatalf("metadata %+v", meta)
	}
	if fix.Type != eventFixAvailable || alertMetadata(fix)["host_id"] != "h00" || alertTitle(fix) != "CVE-2024-0003: fix now available" {
		t.Fatalf("fix alert %+v", fix)
	}
	if len(fx.rescans) != 1 || len(fx.rescans[0]) != 25 {
		t.Fatalf("rescans %v", fx.rescans)
	}
	if len(api.searches) != 2 {
		t.Fatalf("refresh searches %d", len(api.searches))
	}

	replay := &fakeFeedAPI{replies: []feedReply{{page: &feedPage{Cursor: "e.1", Changes: []feedChange{change("CVE-2024-0001", map[string][2]any{"kev": {false, true}})}}}}}
	p, fx = newTestPoller(replay, st)
	p.poll(context.Background(), feedState{Cursor: "e.0"}, "doc")
	if len(fx.alerts) != 0 {
		t.Fatalf("a replayed page alerted again: %+v", fx.alerts)
	}
}

func TestFeedRejectedClosesFindingsWithoutAlerting(t *testing.T) {
	st := &fakeFeedStore{
		heldCVEs: map[string]heldCVE{"CVE-2024-0001": {Severity: "critical"}},
		hosts:    map[string][]feedHost{"CVE-2024-0001": {{ID: "h1", Name: "db"}}},
	}
	api := &fakeFeedAPI{replies: []feedReply{{page: &feedPage{Cursor: "e.1", Changes: []feedChange{change("CVE-2024-0001", map[string][2]any{"status": {"published", "rejected"}})}}}}}
	p, fx := newTestPoller(api, st)
	p.poll(context.Background(), feedState{}, "doc")
	if len(fx.alerts) != 0 || !slices.Equal(st.rejected, []string{"CVE-2024-0001"}) {
		t.Fatalf("alerts %+v rejected %v", fx.alerts, st.rejected)
	}
	if len(fx.rescans) != 1 || !slices.Equal(fx.rescans[0], []string{"h1"}) {
		t.Fatalf("rescans %v", fx.rescans)
	}
}

func TestChangesClientSendsCursorAndParsesErrors(t *testing.T) {
	var gotQuery, gotAuth string
	status, body, retry := 200, `{"changes":[{"id":"CVE-2024-3094","changed_at":"2026-12-17T03:10:11Z","kinds":["kev"],"before":{"kev":false},"after":{"kev":true}}],"cursor":"5f.2","more":true}`, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/changes" || r.Method != http.MethodGet {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		gotQuery, gotAuth = r.URL.RawQuery, r.Header.Get("Authorization")
		if retry != "" {
			w.Header().Set("Retry-After", retry)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c := &cveapiClient{base: srv.URL, http: srv.Client()}
	cred := credential{header: "PMLIC abc", licence: true}
	page, err := c.changes(context.Background(), cred, "5f.1", feedPageLimit)
	if err != nil {
		t.Fatal(err)
	}
	if gotQuery != "cursor=5f.1&limit=500" || gotAuth != "PMLIC abc" {
		t.Fatalf("query %q auth %q", gotQuery, gotAuth)
	}
	if page.Cursor != "5f.2" || !page.More || len(page.Changes) != 1 || page.Changes[0].ID != "CVE-2024-3094" {
		t.Fatalf("page %+v", page)
	}
	if _, err := c.changes(context.Background(), cred, "", 10); err != nil || gotQuery != "limit=10" {
		t.Fatalf("first call query %q err %v", gotQuery, err)
	}

	status, body = 410, `{"error":"cursor_expired","cursor":"60.9"}`
	_, err = c.changes(context.Background(), cred, "5f.1", 10)
	var fe *feedError
	if !errors.As(err, &fe) || fe.Status != 410 || fe.Code != "cursor_expired" || fe.Cursor != "60.9" {
		t.Fatalf("410 err %v", err)
	}
	status, body, retry = 429, `{"error":"rate_limited"}`, "30"
	_, err = c.changes(context.Background(), cred, "5f.1", 10)
	if !errors.As(err, &fe) || fe.Status != 429 || fe.RetryAfter != 30*time.Second {
		t.Fatalf("429 err %+v", fe)
	}
	status, body, retry = 403, `{"error":"live_updates_not_licensed"}`, ""
	_, err = c.changes(context.Background(), cred, "", 10)
	if !errors.As(err, &fe) || fe.Code != "live_updates_not_licensed" {
		t.Fatalf("403 err %v", err)
	}
}

func TestSynthChangesFromARefresh(t *testing.T) {
	held := map[string]heldCVE{"CVE-2024-0001": {Severity: "high"}, "CVE-2024-0002": {Severity: "high", KEV: true}}
	docs := map[string]json.RawMessage{
		"CVE-2024-0001": raw(map[string]any{"cvss": map[string]any{"score": 7.5, "severity": "HIGH"}, "flags": map[string]any{"has_exploit": true}}),
		"CVE-2024-0002": raw(map[string]any{"cvss": map[string]any{"score": 7.5, "severity": "HIGH"}, "enrichment": map[string]any{"kev": map[string]any{"listed": true}}}),
	}
	got := synthChanges(held, docs)
	if len(got) != 1 || got[0].ID != "CVE-2024-0001" || !slices.Equal(got[0].Kinds, []string{"exploit_public"}) {
		t.Fatalf("synth %+v", got)
	}
}
