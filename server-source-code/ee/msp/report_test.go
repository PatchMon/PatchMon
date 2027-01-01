package msp_test

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
)

var everySection = []string{"executive_summary", "compliance_summary", "recent_patch_runs", "hosts_offline", "open_alerts", "hosts_by_updates", "top_security_packages"}

func (r *rig) seedReportRows(staffID string, owners ...*owner) {
	now := time.Now().UTC()
	for _, o := range owners {
		profile := "profile-" + o.mark
		r.insert("compliance_profiles", map[string]any{"id": profile, "name": o.mark + "-profile", "type": "openscap", "updated_at": now})
		for _, h := range o.hosts {
			r.insert("compliance_scans", map[string]any{"id": "scan-" + h, "host_id": h, "profile_id": profile, "started_at": now, "completed_at": now, "status": "completed", "total_rules": 10, "passed": 5, "failed": 5, "score": 50.0, "updated_at": now})
			r.insert("alerts", map[string]any{"id": "alert-" + h, "type": "host_down", "severity": "critical", "title": o.mark + " down", "message": "", "metadata": `{"host_id":"` + h + `"}`, "assigned_to_user_id": staffID, "updated_at": now})
		}
	}
}

func (r *rig) report(sections []string, groups ...string) (html string, rows map[string][][]string, err error) {
	r.t.Helper()
	def := fmt.Sprintf(`{"sections":["%s"],"host_group_ids":["%s"],"limits":{"top_hosts":100}}`, strings.Join(sections, `","`), strings.Join(groups, `","`))
	if len(groups) == 0 {
		def = strings.Replace(def, `[""]`, `[]`, 1)
	}
	_, html, out, err := notifications.BuildScheduledReport(r.t.Context(), r.d, "Report", []byte(def), notifications.ReportBranding{})
	if err != nil {
		return "", nil, err
	}
	lines, err := csv.NewReader(strings.NewReader(out)).ReadAll()
	if err != nil {
		r.t.Fatal(err)
	}
	rows = map[string][][]string{}
	for _, l := range lines[1:] {
		rows[l[0]] = append(rows[l[0]], l[1:])
	}
	return html + out, rows, nil
}

func TestAReportOnOneClientsGroupsShowsWhatThatClientSees(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	w, shared, unmapped := seedAll(r)
	r.seedReportRows(w.staffID, r.alpha, r.beta, shared, unmapped)
	r.exec(`UPDATE host_packages SET needs_update = true, is_security_update = true WHERE package_id = $1`, w.common)

	for name, groups := range map[string][]string{"its group": {r.alpha.groupID}, "its group and a deleted one": {r.alpha.groupID, "gone"}} {
		for _, section := range everySection {
			body, _, err := r.report([]string{section}, groups...)
			if err != nil {
				t.Fatal(name, section, err)
			}
			if found := leaks(body, []string{"betamark", "sharedmark", "unmappedmark", staff, private}); found != "" {
				t.Errorf("%s, %s: %s", name, section, found)
			}
			if section != "executive_summary" && !strings.Contains(body, r.alpha.mark) {
				t.Errorf("%s, %s: nothing of the client itself", name, section)
			}
		}
	}

	_, rows, err := r.report(everySection, r.alpha.groupID)
	if err != nil {
		t.Fatal(err)
	}
	page := func(path string) string {
		rec := r.do(r.alpha.token, http.MethodGet, "/api/v1/"+path, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	hosts, runs, packages := page("dashboard/hosts?limit=50"), page("patching/dashboard"), page("packages?limit=100")
	var ids []string
	for _, h := range rows["host"] {
		ids = append(ids, h[0])
		if !strings.Contains(hosts, h[0]) {
			t.Errorf("host %s is in the report and not on the client's page", h[0])
		}
	}
	want := slices.Clone(r.alpha.hosts)
	slices.Sort(ids)
	slices.Sort(want)
	if !slices.Equal(ids, want) || len(rows["hosts_by_updates"]) != len(want) || len(rows["open_alert"]) != len(want) {
		t.Errorf("hosts %v, want %v; by updates %v; alerts %v", ids, want, rows["hosts_by_updates"], rows["open_alert"])
	}
	if len(rows["recent_patch_run"]) == 0 || len(rows["top_security_package"]) != 2 {
		t.Errorf("runs %v, packages %v", rows["recent_patch_run"], rows["top_security_package"])
	}
	for _, run := range rows["recent_patch_run"] {
		if !strings.Contains(runs, run[0]) {
			t.Errorf("run %s is in the report and not on the client's page", run[0])
		}
	}
	for _, p := range rows["top_security_package"] {
		if !strings.Contains(packages, `"`+p[0]+`"`) {
			t.Errorf("package %s is in the report and not on the client's page", p[0])
		}
	}
	if html, _, _ := r.report([]string{"top_security_packages"}, r.alpha.groupID); !strings.Contains(html, "2-alphamark") {
		t.Error("the version does not come from the client's own hosts")
	}
	if q := r.queryErrors(); len(q) > 0 {
		t.Errorf("queries failed on the client's connection: %v", q)
	}
}

func TestReportsThatAreNotForOneClientStayAsTheyWere(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	w, shared, unmapped := seedAll(r)
	r.seedReportRows(w.staffID, r.alpha, r.beta, shared, unmapped)
	marks := []string{"alphamark", "betamark", "sharedmark", "unmappedmark"}
	for name, c := range map[string]struct{ groups, want []string }{
		"every host":               {nil, marks},
		"groups of two clients":    {[]string{r.alpha.groupID, r.beta.groupID}, marks[:3]},
		"a client's and a staff's": {[]string{r.alpha.groupID, unmapped.groupID}, []string{"alphamark", "sharedmark", "unmappedmark"}},
		"a staff group":            {[]string{unmapped.groupID}, marks[3:]},
		"a deleted group":          {[]string{"gone"}, nil},
	} {
		clientscope.Install(r.hook)
		html, rows, err := r.report(everySection, c.groups...)
		if err != nil {
			t.Fatal(name, err)
		}
		if len(rows["host"]) != len(rows["hosts_by_updates"]) {
			t.Errorf("%s: %v and %v", name, rows["host"], rows["hosts_by_updates"])
		}
		for _, m := range marks {
			if strings.Contains(html, m+" down") != slices.Contains(c.want, m) {
				t.Errorf("%s: %s is %v", name, m, !slices.Contains(c.want, m))
			}
		}
		clientscope.Install(nil)
		without, _, err := r.report(everySection, c.groups...)
		// The patching counts come from a map, so their rows have no order.
		if err != nil || sortedLines(html) != sortedLines(without) {
			t.Errorf("%s: another report than without clients (%v)", name, err)
		}
	}
	clientscope.Install(r.hook)
}

func sortedLines(s string) string {
	l := strings.Split(s, "\n")
	slices.Sort(l)
	return strings.Join(l, "\n")
}

func TestAClientsReportIsNotBuiltWithoutItsView(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	r.exec(`GRANT SELECT ON hosts TO ` + msp.ClientDBRole())
	html, _, err := r.report(everySection, r.alpha.groupID)
	if err == nil || html != "" || !strings.Contains(err.Error(), "may see cannot be read") {
		t.Errorf("%q %v", html, err)
	}
	if _, _, err := r.report(everySection); err != nil {
		t.Errorf("a report that is not for a client: %v", err)
	}
}

func TestAReportFollowsAHostThatMovesToAnotherClient(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	w, _, _ := seedAll(r)
	before, _, err := r.report([]string{"hosts_offline"}, r.beta.groupID)
	if err != nil || strings.Contains(before, r.alpha.mark) {
		t.Fatal(err, "the host is there before the move")
	}
	r.exec(`DELETE FROM host_group_memberships WHERE host_id = $1`, r.alpha.hosts[0])
	w.join(r, r.alpha.hosts[0], r.beta.groupID)
	_, rows, err := r.report([]string{"hosts_offline"}, r.alpha.groupID)
	if err != nil || len(rows["host"]) != 1 {
		t.Errorf("the old client: %v %v", rows["host"], err)
	}
	after, _, err := r.report([]string{"hosts_offline"}, r.beta.groupID)
	if err != nil || !strings.Contains(after, r.alpha.hosts[0]) {
		t.Errorf("the new client does not have the host: %v", err)
	}
}
