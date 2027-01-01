package vuln

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
)

const limitReset = "2027-02-01T00:00:00Z"

type limitRig struct {
	*scanRig
	pages         http.Handler
	match, search string
	reset         string
	calls         atomic.Int32
	hits          int
	status, times int
	searches      atomic.Int32
	unanswered    string
	gap           []string
}

func newLimitRig(t *testing.T) *limitRig {
	r := &limitRig{scanRig: &scanRig{t: t, d: pgtest.OpenEmpty(t)}, reset: limitReset, status: http.StatusTooManyRequests}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.calls.Add(1)
		code := r.search
		if strings.HasPrefix(req.URL.Path, "/v1/match/") {
			code = r.match
		} else if n := int(r.searches.Add(1)); r.times > 0 && n > r.times {
			code = ""
		}
		if code != "" {
			w.Header().Set("Retry-After", "3600")
			if r.reset != "" {
				w.Header().Set("X-Lookups-Reset", r.reset)
			}
			w.WriteHeader(r.status)
			_, _ = fmt.Fprintf(w, `{"error":%q}`, code)
			return
		}
		var in struct {
			Items []matchItem `json:"items"`
			IDs   []string    `json:"ids"`
		}
		_ = json.NewDecoder(req.Body).Decode(&in)
		results := []any{}
		for _, id := range in.IDs {
			results = append(results, map[string]any{"id": id, "cvss": map[string]any{"score": 7.5, "severity": "high"}})
		}
		for _, it := range in.Items {
			if it.Ref == r.unanswered {
				continue
			}
			list := []any{}
			for n := range r.hits {
				list = append(list, map[string]any{"vuln_id": fmt.Sprintf("CVE-2026-%06d", n), "version_check": "range", "fixed_versions": []string{"2.0"},
					"summary": map[string]any{"cvss": map[string]any{"score": 7.5, "severity": "high"}}})
			}
			results = append(results, map[string]any{"ref": it.Ref, "status": "ok", "vulnerabilities": list, "coverage_gap": r.gap})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	t.Cleanup(srv.Close)
	r.m = &matcher{defaultDB: r.d, api: &cveapiClient{base: srv.URL, apiKey: "k", http: srv.Client()}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	a, mux := &api{d: server.ModuleDeps{DB: r.d}}, chi.NewRouter()
	mux.Get("/summary", a.summary)
	mux.Get("/hosts", a.listHosts)
	mux.Get("/hosts/{hostId}", a.getHost)
	mux.Get("/scans", a.listScans)
	r.pages = mux
	return r
}

func (r *limitRig) scan(host, scan, pkg string, changelog ...string) error {
	r.t.Helper()
	inv := &Inventory{Packages: []Package{{Name: pkg, Version: "1.0", PURL: "pkg:deb/debian/" + pkg + "@1.0"}}}
	if len(changelog) > 0 {
		inv.PendingFixCVEs = []PendingFix{{Package: pkg, CandidateVersion: "3.0", Source: "apt", CVEs: changelog}}
	}
	r.report(host, inv)
	return r.m.ProcessTask(r.t.Context(), r.start(host, scan))
}

func (r *limitRig) get(path string) map[string]any {
	r.t.Helper()
	rec := httptest.NewRecorder()
	r.pages.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	var out map[string]any
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil || strings.Contains(rec.Body.String(), limitMark) {
		r.t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
	}
	return out
}

func (r *limitRig) shows(host string, scanned, notChecked bool, limit any, cves int) {
	r.t.Helper()
	one := r.get("/hosts/" + host)
	rows := r.get("/hosts")["items"].([]any)
	for where, h := range map[string]map[string]any{"host": one["host"].(map[string]any), "list": rows[0].(map[string]any)} {
		if h["scanned"] != scanned || h["not_checked"] != notChecked || fmt.Sprint(h["cve_limit"]) != fmt.Sprint(limit) || h["cves"] != float64(cves) {
			r.t.Errorf("%s: scanned %v, not checked %v, limit %v, %v CVEs", where, h["scanned"], h["not_checked"], h["cve_limit"], h["cves"])
		}
	}
	if n := len(one["vulnerabilities"].([]any)); n != cves {
		r.t.Errorf("%d vulnerabilities, want %d", n, cves)
	}
	sum := r.get("/summary")
	totals := sum["totals"].(map[string]any)
	counted, unknown := 1.0, 0.0
	if !scanned || notChecked {
		counted = 0
	}
	if notChecked {
		unknown = 1
	}
	if totals["hosts_scanned"] != counted || totals["hosts_not_checked"] != unknown || len(sum["severity_by_host"].([]any)) != int(counted) || (sum["cve_limit"] != nil) != notChecked {
		r.t.Errorf("summary: %v, limit %v", totals, sum["cve_limit"])
	}
}

func atLimit(resets any, incomplete bool) map[string]any {
	return map[string]any{"resets_at": resets, "incomplete": incomplete}
}

func TestTheFirstScanAtTheCVELimit(t *testing.T) {
	r := newLimitRig(t)
	r.match = codeLookupsExhausted
	if err := r.scan("h", "s1", "a"); err != nil {
		t.Fatalf("the scan is tried again: %v", err)
	}
	if status, note := r.state("s1"); status != "failed" || note != limitMark+" "+limitReset || r.calls.Load() != 1 {
		t.Errorf("%s, %q, %d calls", status, note, r.calls.Load())
	}
	r.shows("h", false, true, atLimit(limitReset, false), 0)
	last := r.get("/hosts/h")["last_scan"].(map[string]any)
	row := r.get("/scans")["items"].([]any)[0].(map[string]any)
	for where, s := range map[string]map[string]any{"last scan": last, "scans": row} {
		if s["status"] != "failed" || s["error"] != nil || s["reason"] != limitReason || s["resets_at"] != limitReset {
			t.Errorf("%s: %v", where, s)
		}
	}
	r.match = ""
	if err := r.scan("h", "s2", "a"); err != nil {
		t.Fatal(err)
	}
	r.shows("h", true, false, nil, 0)
}

func TestOldResultsStayAtTheCVELimit(t *testing.T) {
	for name, hits := range map[string]int{"with CVEs": 2, "without CVEs": 0} {
		t.Run(name, func(t *testing.T) {
			r := newLimitRig(t)
			r.hits = hits
			if err := r.scan("h", "s1", "a"); err != nil {
				t.Fatal(err)
			}
			r.shows("h", true, false, nil, hits)
			r.match, r.reset = codeLookupsExhausted, ""
			if err := r.scan("h", "s2", "b"); err != nil {
				t.Fatal(err)
			}
			r.shows("h", true, hits == 0, atLimit(nil, false), hits)

			r.match = "invalid_request"
			_ = r.scan("h", "s3", "c")
			r.shows("h", true, hits == 0, atLimit(nil, false), hits)

			r.match = codeLookupsExhausted
			if err := r.scan("h", "s4", "a"); err != nil {
				t.Fatal(err)
			}
			if status, _ := r.state("s4"); status != "completed" {
				t.Errorf("a scan with known answers: %s", status)
			}
			r.shows("h", true, false, nil, hits)
		})
	}
}

func TestARefusedScanThatEndsAfterANewerOneChangesNothing(t *testing.T) {
	r := newLimitRig(t)
	if err := r.scan("h", "s1", "a"); err != nil {
		t.Fatal(err)
	}
	insert := func(id, status string, started, finished int, note *string) {
		r.exec(`INSERT INTO vuln_scans (id, host_id, trigger, status, started_at, finished_at, error)
			VALUES ($1, 'h', 'agent', $2, NOW() + make_interval(secs => $3), NOW() + make_interval(secs => $4), $5)`, id, status, started, finished, note)
	}
	note := limitMark
	insert("old", "failed", -60, 60, &note)
	r.shows("h", true, false, nil, 0)
	insert("new", "failed", 30, 90, &note)
	r.shows("h", true, true, atLimit(nil, false), 0)
}

func TestAScanThatSkipsTheDetailsIsPartial(t *testing.T) {
	r := newLimitRig(t)
	holder, err := r.d.BeginApart(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(t.Context()) }()
	if ok, err := r.d.Queries.WithTx(holder).TryLockVulnEnrich(t.Context()); err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
	if err := r.scan("h", "s1", "a", "CVE-2026-900001"); err != nil {
		t.Fatal(err)
	}
	if status, note := r.state("s1"); status != "partial" || note != detailsNote {
		t.Errorf("%s, %q", status, note)
	}
	r.exec(`INSERT INTO vuln_cves (id, severity, doc, fetched_at) VALUES ('CVE-2026-900001', 'high', '{"x": 1}', NOW())`)
	if err := r.scan("h", "s2", "a", "CVE-2026-900001"); err != nil {
		t.Fatal(err)
	}
	if status, _ := r.state("s2"); status != "completed" {
		t.Errorf("details that another scan loaded: %s", status)
	}
}

func TestOtherRefusalsOfAScanAreTriedAgain(t *testing.T) {
	for _, code := range []string{"rate_limited", "licence_capacity", "too_many_in_flight", "", "not lookups_exhausted"} {
		r := newLimitRig(t)
		r.match = code
		if code == "" {
			r.match = " "
		}
		if err := r.scan("h", "s1", "a"); err == nil {
			t.Errorf("%q: not tried again", code)
		}
		if _, note := r.state("s1"); strings.Contains(note, limitMark) {
			t.Errorf("%q: %s", code, note)
		}
		r.shows("h", false, false, nil, 0)
	}
}

func TestOnlyTheChangelogLookupAtTheCVELimit(t *testing.T) {
	for name, hits := range map[string]int{"with CVEs": 1, "without CVEs": 0} {
		t.Run(name, func(t *testing.T) {
			r := newLimitRig(t)
			r.hits, r.search = hits, codeLookupsExhausted
			begin := time.Now()
			if err := r.scan("h", "s1", "a", "CVE-2026-900001"); err != nil {
				t.Fatal(err)
			}
			if status, note := r.state("s1"); status != "partial" || note != limitMark+" "+limitReset || r.calls.Load() != 2 || time.Since(begin) > 4*time.Second {
				t.Errorf("%s, %q, %d calls in %v", status, note, r.calls.Load(), time.Since(begin))
			}
			r.shows("h", true, hits == 0, atLimit(limitReset, true), hits)
		})
	}
}

func TestAScanWithoutAllCVEDetailsIsPartial(t *testing.T) {
	wait := enrichRetryWait
	enrichRetryWait = 0
	t.Cleanup(func() { enrichRetryWait = wait })
	for name, tc := range map[string]struct {
		code                    string
		status, times, searches int
		want                    string
	}{
		"refused twice":                {"rate_limited", http.StatusTooManyRequests, 0, 2, "partial"},
		"a server error":               {"internal", http.StatusInternalServerError, 0, 1, "partial"},
		"answered at the second try":   {"rate_limited", http.StatusTooManyRequests, 1, 2, "completed"},
		"one refusal and then no more": {"licence_capacity", http.StatusTooManyRequests, 1, 2, "completed"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newLimitRig(t)
			r.hits, r.search, r.status, r.times = 1, tc.code, tc.status, tc.times
			if err := r.scan("h", "s1", "a", "CVE-2026-900001"); err != nil {
				t.Fatal(err)
			}
			note, cves := "", 2
			if tc.want == "partial" {
				note, cves = detailsNote, 1
			}
			if status, got := r.state("s1"); status != tc.want || got != note || int(r.searches.Load()) != tc.searches {
				t.Errorf("%s, %q, %d searches", status, got, r.searches.Load())
			}
			r.shows("h", true, false, nil, cves)
		})
	}
}

func TestLookupsOneByOneReportAFailure(t *testing.T) {
	r := newLimitRig(t)
	r.search, r.status = "internal", http.StatusInternalServerError
	if err := r.m.enrichEach(t.Context(), &fakeCVEStore{}, credential{}, testIDs(2)); err == nil {
		t.Error("no error")
	}
}

func TestLookupsOneByOneStopAtTheCVELimit(t *testing.T) {
	r := newLimitRig(t)
	r.search = codeLookupsExhausted
	begin := time.Now()
	err := r.m.enrichEach(t.Context(), &fakeCVEStore{}, credential{}, testIDs(200))
	if lookupsRefusal(err) == nil || r.calls.Load() > 8 || time.Since(begin) > 4*time.Second {
		t.Errorf("%v after %d calls in %v", err, r.calls.Load(), time.Since(begin))
	}
}

func TestAnErrorKeepsOnlyTheStartOfItsBody(t *testing.T) {
	for body, code := range map[string]string{
		`{"error":"lookups_exhausted"}`:                                      codeLookupsExhausted,
		`{"error":"rate_limited"}`:                                           "rate_limited",
		`{"error":"internal","detail":"` + strings.Repeat("x", 1<<20) + `"}`: "",
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, body)
		}))
		c := &cveapiClient{base: srv.URL, http: srv.Client()}
		_, err := c.match(t.Context(), credential{}, "/v1/match/purl", nil)
		srv.Close()
		var ae *apiError
		if !errors.As(err, &ae) {
			t.Fatal(err)
		}
		if ae.code() != code || (lookupsRefusal(err) != nil) != (code == codeLookupsExhausted) || tryAgainSoon(err) == (code == codeLookupsExhausted) {
			t.Errorf("%.40s: code %q", body, ae.code())
		}
		if len(ae.full) != min(len(body), maxErrorBytes) || cap(ae.full) > 2*maxErrorBytes || len(ae.Body) > 300 {
			t.Errorf("%.40s: keeps %d of %d bytes, message %d", body, len(ae.full), cap(ae.full), len(ae.Body))
		}
	}
}

func TestOnlyOtherRefusalsAreAskedAgainSoon(t *testing.T) {
	refusal := func(status int, body string) error {
		return fmt.Errorf("x: %w", &apiError{Status: status, full: []byte(body)})
	}
	for _, tc := range []struct {
		err  error
		soon bool
	}{
		{refusal(429, `{"error":"lookups_exhausted"}`), false}, {refusal(429, `{"error":"rate_limited"}`), true}, {refusal(429, `{"error":"licence_capacity"}`), true},
		{refusal(429, `{"error":"too_many_in_flight"}`), true}, {refusal(429, `oops`), true}, {refusal(500, `{}`), false}, {errors.New("x"), false},
	} {
		if got := tryAgainSoon(tc.err); got != tc.soon {
			t.Errorf("%v: %v", tc.err, got)
		}
	}
}

func TestReadLimitNote(t *testing.T) {
	text := func(s string) *string { return &s }
	for _, tc := range []struct {
		note           *string
		reached, reset bool
		rest           string
	}{
		{nil, false, false, ""}, {text("boom; x"), false, false, "boom; x"}, {text(limitMark), true, false, ""}, {text(limitMark + " " + limitReset), true, true, ""},
		{text(limitMark + " " + limitReset + "; 3 items; more"), true, true, "3 items; more"},
	} {
		reached, reset, rest := readLimitNote(tc.note)
		if reached != tc.reached || (reset != nil) != tc.reset || (rest == nil) != (tc.rest == "") || (rest != nil && *rest != tc.rest) {
			t.Errorf("%+v: %v %v %v", tc, reached, reset, rest)
		}
	}
	at := func(days int) string { return time.Now().AddDate(0, 0, days).UTC().Format(time.RFC3339) }
	for reset, want := range map[string]string{"soon": limitMark, "": limitMark, at(63): limitMark, at(4000): limitMark, at(61): limitMark + " " + at(61)} {
		if got := limitNote(&apiError{reset: reset}); got != want {
			t.Errorf("%q: %q, want %q", reset, got, want)
		}
	}
}

func TestProgramsWithoutAVersionAreNotLookedUp(t *testing.T) {
	const devel, empty, normal, odd = "pkg:golang/github.com/stripe/stripe-cli@%28devel%29", "pkg:golang/example.com/own", "pkg:golang/example.com/lib@v1.2.0", "pkg:golang/example.com/odd@unknown"
	for name, tc := range map[string]struct {
		purls  []string
		goVer  string
		status string
		total  int
		count  float64
		names  []any
	}{
		"only such programs":    {[]string{devel, empty, normal}, "", "completed", 1, 2, []any{"github.com/stripe/stripe-cli", "example.com/own"}},
		"and a real unanswered": {[]string{devel, normal, odd}, "", "partial", 2, 1, []any{"github.com/stripe/stripe-cli"}},
		"none":                  {[]string{normal}, "", "completed", 1, 0, nil},
		"built from source":     {[]string{"pkg:golang/stdlib@1.26.11", normal, devel}, "go1.26.11", "completed", 2, 3, []any{"/opt/a", "github.com/stripe/stripe-cli", "/opt/b"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newLimitRig(t)
			r.unanswered = odd
			r.report("h", &Inventory{Unmanaged: []Unmanaged{{Path: "/opt/a", Kind: "go", Version: cmp.Or(tc.goVer, "v1.0.0"), PURLs: tc.purls}, {Path: "/opt/b", Kind: "go", Version: cmp.Or(tc.goVer, "v1.0.0"), PURLs: tc.purls}}})
			if err := r.m.ProcessTask(t.Context(), r.start("h", "s1")); err != nil {
				t.Fatal(err)
			}
			status, note := r.state("s1")
			if total := r.count(`SELECT items_total FROM vuln_scans`); status != tc.status || total != tc.total || (tc.status == "partial") != (note == "1 items not answered by the CVE service") {
				t.Errorf("%s, %q, %d items", status, note, total)
			}
			got, _ := r.get("/hosts/h")["no_version"].(map[string]any)
			if tc.count == 0 && got != nil || tc.count > 0 && (got["count"] != tc.count || fmt.Sprint(got["names"]) != fmt.Sprint(tc.names)) {
				t.Errorf("page: %v", got)
			}
		})
	}
}

func TestGoProgramsBuiltFromSourceAreNamedByPath(t *testing.T) {
	stdlib := []string{"pkg:golang/stdlib@1.26.11"}
	many := make([]Unmanaged, shownUnversioned+2)
	for i := range many {
		many[i] = Unmanaged{Path: fmt.Sprintf("/opt/%d", i), Kind: "go", Version: "go1.26.11", PURLs: stdlib}
	}
	if got, _ := unversioned(&Inventory{Unmanaged: many}).(map[string]any); got["count"] != len(many) || len(got["names"].([]string)) != shownUnversioned {
		t.Errorf("many: %v", got)
	}
	for name, tc := range map[string]struct {
		programs []Unmanaged
		want     []string
	}{
		"go":                      {[]Unmanaged{{Path: "/a", Kind: "go", Version: "go1.26.11", PURLs: stdlib}}, []string{"/a"}},
		"experiment toolchain":    {[]Unmanaged{{Path: "/a", Kind: "go", Version: "go1.22.1 X:boringcrypto", PURLs: stdlib}}, []string{"/a"}},
		"development toolchain":   {[]Unmanaged{{Path: "/a", Kind: "go"}}, []string{"/a"}},
		"container":               {[]Unmanaged{{Path: "/a", Kind: "container", Version: "go1.26.11", PURLs: stdlib}}, []string{"/a"}},
		"one path in two":         {[]Unmanaged{{Path: "/a", Kind: "container", Version: "go1.26.11", PURLs: stdlib}, {Path: "/a", Kind: "container", Version: "go1.25.1", PURLs: stdlib}}, []string{"/a"}},
		"real version":            {[]Unmanaged{{Path: "/a", Kind: "go", Version: "v1.2.0", PURLs: stdlib}, {Path: "/b", Kind: "container", Version: "v0.0.0-20260101000000-abcdef123456", PURLs: stdlib}}, nil},
		"not a Go program":        {[]Unmanaged{{Path: "/a", Kind: "elf"}, {Path: "/b", Kind: "container"}}, nil},
		"dependency without one":  {[]Unmanaged{{Path: "/a", Kind: "go", Version: "v1.2.0", PURLs: []string{"pkg:golang/a.b/c@%28devel%29"}}}, []string{"a.b/c"}},
		"container, no toolchain": {[]Unmanaged{{Path: "/a", Kind: "container", PURLs: []string{"pkg:golang/a.b/c@v1.0.0"}}}, []string{"/a"}},
	} {
		got, _ := unversioned(&Inventory{Unmanaged: tc.programs}).(map[string]any)
		if len(tc.want) == 0 && got != nil || len(tc.want) > 0 && (got["count"] != len(tc.want) || fmt.Sprint(got["names"]) != fmt.Sprint(tc.want)) {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestOnlyAnEmptyOrDevelVersionIsUnusable(t *testing.T) {
	for purl, want := range map[string]bool{
		"pkg:golang/a.b/c@%28devel%29": false, "pkg:golang/a.b/c@(devel)": false, "pkg:golang/a.b/c": false, "pkg:golang/a.b/c@": false, "pkg:deb/debian/x@?arch=amd64": false,
		"pkg:golang/a.b/c@v0.0.0-20260101000000-abcdef123456": true, "pkg:golang/a.b/c@unknown": true, "pkg:deb/debian/x@1.0?arch=amd64": true,
	} {
		if got := hasVersion(purl); got != want {
			t.Errorf("%s: %v", purl, got)
		}
	}
}
