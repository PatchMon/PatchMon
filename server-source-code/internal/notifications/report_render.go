package notifications

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/hibiken/asynq"
)

// ReportDefinition is the JSON stored on scheduled_reports.definition.
type ReportDefinition struct {
	Version      int      `json:"version"`
	Sections     []string `json:"sections"`
	HostGroupIDs []string `json:"host_group_ids"`
	// ClientID is the client the report was for when it was saved. The server sets it.
	ClientID string `json:"client_id,omitempty"`
	Limits   struct {
		TopHosts int `json:"top_hosts"`
	} `json:"limits"`
}

const (
	maxReportRows  = 500
	maxReportBytes = 10 << 20
)

type reportRefused string

func (e reportRefused) Error() string { return string(e) }

// Another try would give the same report.
func (reportRefused) Is(target error) bool { return target == asynq.SkipRetry }

// The queue does not try a report again that ended with one of these.
const (
	ErrReportTooLarge        = reportRefused("the report is larger than 10 MB, so it was not sent. Choose fewer sections, fewer rows per section or a smaller host group")
	ErrReportScopeUnreadable = reportRefused("the host groups of the report cannot be read, so it was not sent. Edit the report and save it again")
	ErrReportClientChanged   = reportRefused("the host groups of the report no longer belong to the client it was saved for, so it was not sent. Choose its host groups again, or create a new report")
)

// Refused is an error that ends a report for good. The queue does not try it again.
func Refused(reason string) error { return reportRefused(reason) }

var (
	reportSections = []string{"executive_summary", "compliance_summary", "recent_patch_runs", "hosts_offline", "open_alerts",
		"hosts_by_updates", "top_security_packages"}
	defaultReportSections = reportSections[:3]
)

// CheckReportDefinition says what in a definition a report would not show as asked.
func CheckReportDefinition(defJSON []byte) error {
	var def ReportDefinition
	dec := json.NewDecoder(bytes.NewReader(defJSON))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&def); err != nil {
		var wrong *json.UnmarshalTypeError
		if errors.As(err, &wrong) {
			return fmt.Errorf("definition.%.100s has a value of the wrong type", wrong.Field)
		}
		return fmt.Errorf("definition: %.200s", strings.TrimPrefix(err.Error(), "json: "))
	}
	for i, s := range def.Sections {
		if !slices.Contains(reportSections, s) {
			return fmt.Errorf("definition.sections: %.50q is not a section of a report", s)
		}
		if slices.Contains(def.Sections[:i], s) {
			return fmt.Errorf("definition.sections: %q is listed more than once", s)
		}
	}
	if def.Limits.TopHosts > maxReportRows {
		return fmt.Errorf("definition.limits.top_hosts must be at most %d", maxReportRows)
	}
	return nil
}

// sections is every known section once, in the order listed.
func (d *ReportDefinition) sections() []string {
	var out []string
	for _, s := range d.Sections {
		if slices.Contains(reportSections, s) && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return defaultReportSections
	}
	return out
}

func (d *ReportDefinition) rows() int {
	if d.Limits.TopHosts <= 0 {
		return 20
	}
	return min(d.Limits.TopHosts, maxReportRows)
}

// reportText is a part of a report; all parts share the bytes that are left.
type reportText struct {
	strings.Builder
	left *int
}

func (t *reportText) WriteString(s string) {
	if *t.left -= len(s); *t.left >= 0 {
		t.Builder.WriteString(s)
	}
}

func (t *reportText) Write(b []byte) (int, error) {
	if *t.left -= len(b); *t.left < 0 {
		return 0, ErrReportTooLarge
	}
	return t.Builder.Write(b)
}

// ReportBranding carries server URL and logo paths for email templates.
type ReportBranding struct {
	ServerURL    string // e.g. "https://patchmon.example.com"
	LogoDarkURL  string // full URL to dark logo, empty if unset
	LogoLightURL string // full URL to light logo, empty if unset
}

func resolveHostGroupIDs(ctx context.Context, d *database.DB, groupIDs []string) (map[string]struct{}, error) {
	groupsStore := store.NewHostGroupsStore(d)
	ids := make(map[string]struct{})
	for _, gid := range groupIDs {
		hostIDs, err := groupsStore.GetHostIDs(ctx, gid)
		if err != nil {
			return nil, err
		}
		for _, id := range hostIDs {
			ids[id] = struct{}{}
		}
	}
	return ids, nil
}

// reportScope is the part of a definition that decides whose hosts a report shows.
type reportScope struct {
	HostGroupIDs []string `json:"host_group_ids"`
	ClientID     string   `json:"client_id"`
}

func readReportScope(defJSON []byte) (s reportScope, err error) {
	if len(defJSON) > 0 && json.Unmarshal(defJSON, &s) != nil {
		return reportScope{}, ErrReportScopeUnreadable
	}
	return s, nil
}

func reportClient(ctx context.Context, d *database.DB, groupIDs []string) (string, error) {
	hook := clientscope.Installed()
	if hook == nil || len(groupIDs) == 0 {
		return "", nil
	}
	return hook.ReportClient(ctx, d, groupIDs)
}

// SetReportClient returns defJSON with the client its host groups belong to now, and without one when they are not all of
// one client. A definition that needs no change is returned as it is.
func SetReportClient(ctx context.Context, d *database.DB, defJSON []byte) ([]byte, error) {
	scope, err := readReportScope(defJSON)
	if err != nil {
		return nil, err
	}
	clientID, err := reportClient(ctx, d, scope.HostGroupIDs)
	if err != nil || clientID == scope.ClientID {
		return defJSON, err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(defJSON, &all); err != nil {
		return nil, err
	}
	if delete(all, "client_id"); clientID != "" {
		if all["client_id"], err = json.Marshal(clientID); err != nil {
			return nil, err
		}
	}
	return json.Marshal(all)
}

// ReportHasClient says whether defJSON names the client it was saved for.
func ReportHasClient(defJSON []byte) bool {
	scope, err := readReportScope(defJSON)
	return err == nil && scope.ClientID != ""
}

// ReportLeavesClient says whether saving next over stored would change the client of a report although its host groups are
// the same. That happens when the groups went to another client, and the destinations may still be the old one's. Groups that
// are not in existing do not count.
func ReportLeavesClient(stored, next []byte, existing []string) bool {
	was, err := readReportScope(stored)
	if err != nil || was.ClientID == "" {
		return false
	}
	is, err := readReportScope(next)
	if err != nil || is.ClientID == was.ClientID {
		return false
	}
	set := func(ids []string) []string {
		ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !slices.Contains(existing, id) })
		slices.Sort(ids)
		return slices.Compact(ids)
	}
	return slices.Equal(set(was.HostGroupIDs), set(is.HostGroupIDs))
}

// BuildScheduledReport produces HTML and CSV for a scheduled report.
func BuildScheduledReport(ctx context.Context, d *database.DB, reportName string, defJSON []byte, branding ReportBranding) (subject string, html string, csvOut string, err error) {
	var def ReportDefinition
	if len(defJSON) > 0 {
		_ = json.Unmarshal(defJSON, &def)
	}
	top := def.rows()

	esc := TemplateEscape
	baseURL := strings.TrimRight(branding.ServerURL, "/")

	left := maxReportBytes
	body, csvB := reportText{left: &left}, reportText{left: &left}
	cw := csv.NewWriter(&csvB)
	_ = cw.Write([]string{"section", "metric", "value"})

	complianceStore := store.NewComplianceStore(d)

	scope, err := readReportScope(defJSON)
	if err != nil {
		return "", "", "", err
	}
	def.HostGroupIDs, def.ClientID = scope.HostGroupIDs, scope.ClientID
	// A report for one client reads hosts, packages and patch runs as that client sees them.
	viewCtx, view := ctx, d
	clientID, err := reportClient(ctx, d, def.HostGroupIDs)
	if err != nil {
		return "", "", "", err
	}
	if def.ClientID != "" && def.ClientID != clientID {
		return "", "", "", ErrReportClientChanged
	}
	forClient := clientID != ""
	if forClient {
		scoped, client, done, err := clientscope.Installed().OpenReport(ctx, d, clientID)
		if err != nil {
			return "", "", "", err
		}
		defer done()
		viewCtx, view = scoped, client
	}
	// A client must not be told that there is nothing when the read failed.
	var readErr error
	check := func(err error) {
		if forClient && readErr == nil {
			readErr = err
		}
	}
	patchStore := store.NewPatchRunsStore(view)

	// nil means unscoped; a non-nil empty list (empty or deleted group) must match no hosts.
	var groupHostIDs map[string]struct{}
	var groupHostIDList []string
	if len(def.HostGroupIDs) > 0 {
		resolved, ge := resolveHostGroupIDs(viewCtx, view, def.HostGroupIDs)
		if ge != nil {
			return "", "", "", fmt.Errorf("resolve report host groups: %w", ge)
		}
		groupHostIDs = resolved
		groupHostIDList = make([]string, 0, len(resolved))
		for id := range resolved {
			groupHostIDList = append(groupHostIDList, id)
		}
	}

	for _, sec := range def.sections() {
		switch sec {
		case "executive_summary":
			body.WriteString(sectionHeader("Executive Summary"))
			dash, e := complianceStore.GetDashboard(ctx, groupHostIDList)
			check(e)
			if e == nil {
				body.WriteString(`<table width="100%" cellpadding="0" cellspacing="0" style="margin-bottom:24px;">`)
				body.WriteString(`<tr>`)
				writeKPICard(&body, fmt.Sprintf("%d", dash.Summary.TotalHosts), "Total Hosts", "#2563eb")
				writeKPICard(&body, fmt.Sprintf("%.1f%%", dash.Summary.AverageScore), "Avg Compliance", complianceColor(dash.Summary.AverageScore))
				writeKPICard(&body, fmt.Sprintf("%d", dash.Summary.HostsCritical), "Critical Hosts", criticalColor(dash.Summary.HostsCritical))
				writeKPICard(&body, fmt.Sprintf("%d", dash.Summary.HostsCompliant), "Compliant Hosts", "#16a34a")
				body.WriteString(`</tr></table>`)

				_ = cw.Write([]string{"executive_summary", "total_hosts", fmt.Sprintf("%d", dash.Summary.TotalHosts)})
				_ = cw.Write([]string{"executive_summary", "average_score", fmt.Sprintf("%.1f", dash.Summary.AverageScore)})
			}
			total, byStatus, _, _, e := patchStore.GetDashboard(viewCtx, groupHostIDList)
			check(e)
			if e == nil {
				body.WriteString(`<h3 style="color:#0f172a;font-size:15px;font-weight:600;margin:16px 0 8px;">Patching Overview</h3>`)
				body.WriteString(`<table width="100%" cellpadding="0" cellspacing="0" style="margin-bottom:16px;"><tr>`)
				writeKPICard(&body, fmt.Sprintf("%d", total), "Total Runs", "#6366f1")
				completed := byStatus["completed"]
				failed := byStatus["failed"]
				running := byStatus["running"]
				writeKPICard(&body, fmt.Sprintf("%d", completed), "Completed", "#16a34a")
				writeKPICard(&body, fmt.Sprintf("%d", failed), "Failed", criticalColor(failed))
				writeKPICard(&body, fmt.Sprintf("%d", running), "Running", "#d97706")
				body.WriteString(`</tr></table>`)

				for k, v := range byStatus {
					_ = cw.Write([]string{"patching_status", k, fmt.Sprintf("%d", v)})
				}
			}

		case "compliance_summary":
			body.WriteString(sectionHeader("Compliance Summary"))
			dash, e := complianceStore.GetDashboard(ctx, groupHostIDList)
			check(e)
			if e == nil {
				body.WriteString(`<table width="100%" cellpadding="0" cellspacing="0" style="margin-bottom:16px;"><tr>`)
				writeKPICard(&body, fmt.Sprintf("%d", dash.Summary.TotalPassedRules), "Passed Rules", "#16a34a")
				writeKPICard(&body, fmt.Sprintf("%d", dash.Summary.TotalFailedRules), "Failed Rules", criticalColor(dash.Summary.TotalFailedRules))
				writeKPICard(&body, fmt.Sprintf("%d", dash.Summary.HostsCritical), "Critical Hosts", criticalColor(dash.Summary.HostsCritical))
				writeKPICard(&body, fmt.Sprintf("%d", dash.Summary.Unscanned), "Unscanned", "#94a3b8")
				body.WriteString(`</tr></table>`)

				// Worst hosts table
				if len(dash.WorstHosts) > 0 {
					body.WriteString(`<h3 style="color:#0f172a;font-size:14px;font-weight:600;margin:16px 0 8px;">Lowest Scoring Hosts</h3>`)
					body.WriteString(tableOpen([]string{"Host", "Score", "Profile"}))
					limit := top
					if limit > len(dash.WorstHosts) {
						limit = len(dash.WorstHosts)
					}
					for i, wh := range dash.WorstHosts[:limit] {
						hostName := ""
						if wh.Host != nil {
							if fn, ok := wh.Host["friendly_name"].(string); ok && fn != "" {
								hostName = fn
							} else if hn, ok := wh.Host["hostname"].(string); ok && hn != "" {
								hostName = hn
							}
						}
						score := "N/A"
						if wh.Score != nil {
							score = fmt.Sprintf("%.1f%%", *wh.Score)
						}
						profile := ""
						if wh.Profile != nil {
							if pn, ok := wh.Profile["name"].(string); ok {
								profile = pn
							}
						}
						hostLink := esc(hostName)
						if baseURL != "" && wh.HostID != "" {
							hostLink = fmt.Sprintf(`<a href="%s/hosts/%s" style="color:#2563eb;text-decoration:none;">%s</a>`, esc(baseURL), esc(wh.HostID), esc(hostName))
						}
						body.WriteString(tableRow([]string{hostLink, esc(score), esc(profile)}, i%2 == 1))
					}
					body.WriteString(`</table>`)
				}

				_ = cw.Write([]string{"compliance", "total_failed_rules", fmt.Sprintf("%d", dash.Summary.TotalFailedRules)})
				_ = cw.Write([]string{"compliance", "hosts_critical", fmt.Sprintf("%d", dash.Summary.HostsCritical)})
			}

		case "recent_patch_runs":
			body.WriteString(sectionHeader("Recent Patch Runs"))
			_, _, recent, _, e := patchStore.GetDashboard(viewCtx, groupHostIDList)
			check(e)
			if e == nil && len(recent) > 0 {
				body.WriteString(tableOpen([]string{"Host", "Status", "Type", "Package", "Started", "Completed"}))
				n := 0
				for _, r := range recent {
					if n >= top || left < 0 {
						break
					}
					host := ""
					if r.HostFriendlyName != nil && *r.HostFriendlyName != "" {
						host = *r.HostFriendlyName
					} else if r.HostHostname != nil {
						host = *r.HostHostname
					}
					pkg := ""
					if r.PackageName != nil && *r.PackageName != "" {
						pkg = *r.PackageName
					} else {
						var pkgs []string
						if len(r.PackageNames) > 0 {
							_ = json.Unmarshal(r.PackageNames, &pkgs)
						}
						if len(pkgs) > 0 {
							if len(pkgs) <= 3 {
								pkg = strings.Join(pkgs, ", ")
							} else {
								pkg = fmt.Sprintf("%s +%d more", strings.Join(pkgs[:3], ", "), len(pkgs)-3)
							}
						} else {
							pkg = "all packages"
						}
					}

					started := "-"
					if r.StartedAt.Valid {
						started = r.StartedAt.Time.Format("Jan 2, 15:04 UTC")
					} else if r.CreatedAt.Valid {
						started = r.CreatedAt.Time.Format("Jan 2, 15:04 UTC")
					}
					completed := "-"
					if r.CompletedAt.Valid {
						completed = r.CompletedAt.Time.Format("Jan 2, 15:04 UTC")
					}

					statusBadge := statusBadgeHTML(r.Status)
					hostLink := esc(host)
					if baseURL != "" {
						hostLink = fmt.Sprintf(`<a href="%s/patching/runs/%s" style="color:#2563eb;text-decoration:none;">%s</a>`, esc(baseURL), esc(r.ID), esc(host))
					}
					body.WriteString(tableRow([]string{hostLink, statusBadge, esc(r.PatchType), esc(pkg), esc(started), esc(completed)}, n%2 == 1))
					_ = cw.Write([]string{"recent_patch_run", r.ID, r.Status + "|" + r.PatchType + "|" + host})
					n++
				}
				body.WriteString(`</table>`)
			} else {
				body.WriteString(`<p style="color:#64748b;font-size:14px;">No recent patch runs.</p>`)
			}

		case "hosts_offline":
			body.WriteString(sectionHeader("Host Status"))
			hosts, e := view.Queries.ListHosts(viewCtx, nil)
			check(e)
			if e == nil && groupHostIDs != nil {
				filtered := hosts[:0]
				for _, h := range hosts {
					if _, ok := groupHostIDs[h.ID]; ok {
						filtered = append(filtered, h)
					}
				}
				hosts = filtered
			}
			if e == nil && len(hosts) > 0 {
				body.WriteString(tableOpen([]string{"Host", "Status", "Last Seen"}))
				n := 0
				for _, h := range hosts {
					if n >= top || left < 0 {
						break
					}
					name := h.ApiID
					if h.FriendlyName != "" {
						name = h.FriendlyName
					}
					lu := "Never"
					if h.LastUpdate.Valid {
						lu = h.LastUpdate.Time.Format("Jan 2, 2006 15:04 UTC")
					}
					statusBadge := statusBadgeHTML(h.Status)
					hostLink := esc(name)
					if baseURL != "" {
						hostLink = fmt.Sprintf(`<a href="%s/hosts/%s" style="color:#2563eb;text-decoration:none;">%s</a>`, esc(baseURL), esc(h.ID), esc(name))
					}
					body.WriteString(tableRow([]string{hostLink, statusBadge, esc(lu)}, n%2 == 1))
					_ = cw.Write([]string{"host", h.ID, h.Status + "|" + lu})
					n++
				}
				body.WriteString(`</table>`)
			}

		case "open_alerts":
			body.WriteString(sectionHeader("Open Alerts"))
			alertsStore := store.NewAlertsStore(d)

			filter := store.AlertListParams{ActiveOnly: true, Limit: top, OnlyHosts: forClient}
			if groupHostIDs != nil {
				filter.HostIDs = append([]string{}, groupHostIDList...)
			}
			open, e := alertsStore.CountOpenBySeverity(ctx, filter)
			var alerts []store.AlertWithDetails
			if e == nil {
				alerts, _, e = alertsStore.ListFiltered(ctx, filter)
			}
			check(e)

			if e == nil {
				critical, errorCount, warning, informational := open["critical"], open["error"], open["warning"], open["informational"]
				total := critical + errorCount + warning + informational
				body.WriteString(`<table width="100%" cellpadding="0" cellspacing="0" style="margin-bottom:16px;"><tr>`)
				writeKPICard(&body, fmt.Sprintf("%d", total), "Total Open", "#6366f1")
				writeKPICard(&body, fmt.Sprintf("%d", critical), "Critical", criticalColor(critical))
				writeKPICard(&body, fmt.Sprintf("%d", errorCount), "Error", criticalColor(errorCount))
				writeKPICard(&body, fmt.Sprintf("%d", warning), "Warning", "#d97706")
				body.WriteString(`</tr></table>`)

				_ = cw.Write([]string{"open_alerts", "total", fmt.Sprintf("%d", total)})
				_ = cw.Write([]string{"open_alerts", "critical", fmt.Sprintf("%d", critical)})
				_ = cw.Write([]string{"open_alerts", "error", fmt.Sprintf("%d", errorCount)})
				_ = cw.Write([]string{"open_alerts", "warning", fmt.Sprintf("%d", warning)})
				_ = cw.Write([]string{"open_alerts", "informational", fmt.Sprintf("%d", informational)})
			}

			if e == nil && len(alerts) > 0 {
				body.WriteString(tableOpen([]string{"Severity", "Title", "Created", "Assigned To"}))
				n := 0
				for _, a := range alerts {
					if left < 0 {
						break
					}
					sevBadge := severityBadgeHTML(a.Severity)
					created := a.CreatedAt.Format("Jan 2, 15:04 UTC")
					assigned := "-"
					if a.UsersAssigned != nil && !forClient {
						assigned = esc(a.UsersAssigned.Username)
					}
					titleLink := esc(a.Title)
					if baseURL != "" {
						titleLink = fmt.Sprintf(`<a href="%s/alerts" style="color:#2563eb;text-decoration:none;">%s</a>`, esc(baseURL), esc(a.Title))
					}
					body.WriteString(tableRow([]string{sevBadge, titleLink, esc(created), assigned}, n%2 == 1))
					_ = cw.Write([]string{"open_alert", a.ID, a.Severity + "|" + a.Title})
					n++
				}
				body.WriteString(`</table>`)
			} else if e == nil {
				body.WriteString(`<p style="color:#64748b;font-size:14px;">No open alerts.</p>`)
			}

		case "hosts_by_updates":
			body.WriteString(sectionHeader("Hosts by Outstanding Updates"))
			hostsStore := store.NewHostsStore(view)
			hosts, e := hostsStore.TopByUpdates(viewCtx, groupHostIDList, top)
			check(e)
			if e == nil && len(hosts) > 0 {
				staleCutoff := store.NewHostsStore(d).StaleCutoff(ctx)
				body.WriteString(tableOpen([]string{"Host", "Outstanding Updates", "Security Updates", "Status", "Last Seen"}))
				for n, h := range hosts {
					if left < 0 {
						break
					}
					name := h.FriendlyName
					if name == "" && h.Hostname != nil {
						name = *h.Hostname
					}
					if name == "" {
						name = h.ApiID
					}
					updatesCount, secCount := strconv.Itoa(int(h.UpdatesCount)), strconv.Itoa(int(h.SecurityCount))
					status, lastSeen := h.Status, "-"
					if h.LastUpdate.Valid {
						status = store.EffectiveStatus(h.Status, h.LastUpdate.Time, staleCutoff)
						lastSeen = h.LastUpdate.Time.Format("Jan 2, 15:04 UTC")
					}
					hostLink := esc(name)
					if baseURL != "" {
						hostLink = fmt.Sprintf(`<a href="%s/hosts/%s" style="color:#2563eb;text-decoration:none;">%s</a>`, esc(baseURL), esc(h.ID), esc(name))
					}
					body.WriteString(tableRow([]string{hostLink, esc(updatesCount), esc(secCount), statusBadgeHTML(status), esc(lastSeen)}, n%2 == 1))
					_ = cw.Write([]string{"hosts_by_updates", name, updatesCount + "|" + secCount})
				}
				body.WriteString(`</table>`)
			} else {
				body.WriteString(`<p style="color:#64748b;font-size:14px;">No host data available.</p>`)
			}

		case "top_security_packages":
			body.WriteString(sectionHeader("Top Outdated Security Packages"))
			pkgs, e := store.NewPackagesStore(view).TopSecurity(viewCtx, groupHostIDList, top)
			check(e)
			if e == nil && len(pkgs) > 0 {
				body.WriteString(tableOpen([]string{"Package", "Category", "Affected Hosts", "Latest Version"}))
				for n, p := range pkgs {
					if left < 0 {
						break
					}
					text := func(v *string) string {
						if v == nil || *v == "" {
							return "-"
						}
						return *v
					}
					affected := strconv.Itoa(int(p.AffectedHosts))
					pkgLink := esc(p.Name)
					if baseURL != "" {
						pkgLink = fmt.Sprintf(`<a href="%s/packages/%s" style="color:#2563eb;text-decoration:none;">%s</a>`, esc(baseURL), esc(p.ID), esc(p.Name))
					}
					body.WriteString(tableRow([]string{pkgLink, esc(text(p.Category)), esc(affected), esc(text(p.LatestVersion))}, n%2 == 1))
					_ = cw.Write([]string{"top_security_package", p.Name, affected})
				}
				body.WriteString(`</table>`)
			} else if e == nil {
				body.WriteString(`<p style="color:#64748b;font-size:14px;">No outstanding security packages.</p>`)
			} else {
				body.WriteString(`<p style="color:#64748b;font-size:14px;">No package data available.</p>`)
			}
		}
		if readErr != nil {
			return "", "", "", fmt.Errorf("section %s: %w", sec, readErr)
		}
		if cw.Flush(); left < 0 {
			return "", "", "", ErrReportTooLarge
		}
	}
	if forClient {
		now, err := reportClient(ctx, d, def.HostGroupIDs)
		if err != nil {
			return "", "", "", err
		}
		hosts, err := resolveHostGroupIDs(viewCtx, view, def.HostGroupIDs)
		if err != nil {
			return "", "", "", err
		}
		if now != clientID || !maps.Equal(hosts, groupHostIDs) {
			return "", "", "", errors.New("the hosts of the client changed while the report was built")
		}
	}

	subject = fmt.Sprintf("PatchMon Report: %s", reportName)

	// Wrap body in branded email template shell
	fullHTML := wrapEmailTemplate(reportName, body.String(), branding)
	return subject, fullHTML, csvB.String(), nil
}

// wrapEmailTemplate wraps report body content in a branded HTML email shell.
func wrapEmailTemplate(reportName string, bodyContent string, branding ReportBranding) string {
	esc := TemplateEscape
	baseURL := strings.TrimRight(branding.ServerURL, "/")

	var sb strings.Builder

	sb.WriteString(`<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1.0"></head>`)
	sb.WriteString(`<body style="margin:0;padding:0;background-color:#f1f5f9;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,'Helvetica Neue',Arial,sans-serif;">`)

	// Outer container
	sb.WriteString(`<table width="100%" cellpadding="0" cellspacing="0" style="background-color:#f1f5f9;padding:32px 0;">`)
	sb.WriteString(`<tr><td align="center">`)

	// Inner card
	sb.WriteString(`<table width="640" cellpadding="0" cellspacing="0" style="max-width:640px;width:100%;background-color:#ffffff;border-radius:8px;overflow:hidden;box-shadow:0 1px 3px rgba(0,0,0,0.1);">`)

	// Header — dark background with logo
	sb.WriteString(`<tr><td style="background-color:#0f172a;padding:20px 32px;">`)
	sb.WriteString(`<table width="100%" cellpadding="0" cellspacing="0"><tr>`)

	// Logo
	sb.WriteString(`<td style="vertical-align:middle;">`)
	logoURL := branding.LogoLightURL
	if logoURL == "" && baseURL != "" {
		logoURL = baseURL + "/api/v1/settings/logos/light"
	}
	if logoURL != "" {
		// Use both width and height attributes, and provide alt text fallback
		fmt.Fprintf(&sb, `<img src="%s" alt="PatchMon" width="140" height="32" style="height:32px;width:auto;max-width:180px;display:block;border:0;" />`, esc(logoURL))
	} else {
		sb.WriteString(`<span style="color:#ffffff;font-size:20px;font-weight:700;letter-spacing:-0.3px;">PatchMon</span>`)
	}
	sb.WriteString(`</td>`)

	// Report date
	sb.WriteString(`<td style="text-align:right;vertical-align:middle;">`)
	now := time.Now().UTC()
	fmt.Fprintf(&sb, `<span style="color:#94a3b8;font-size:12px;">%s</span>`, now.Format("January 2, 2006"))
	sb.WriteString(`</td>`)

	sb.WriteString(`</tr></table>`)
	sb.WriteString(`</td></tr>`)

	// Report title bar
	sb.WriteString(`<tr><td style="padding:20px 32px 8px;">`)
	fmt.Fprintf(&sb, `<h1 style="margin:0;color:#0f172a;font-size:20px;font-weight:700;">%s</h1>`, esc(reportName))
	sb.WriteString(`<p style="margin:4px 0 0;color:#64748b;font-size:12px;">Generated `)
	sb.WriteString(now.Format("Mon, Jan 2 2006 at 15:04 UTC"))
	sb.WriteString(`</p>`)
	sb.WriteString(`</td></tr>`)

	// Divider
	sb.WriteString(`<tr><td style="padding:0 32px;"><hr style="border:none;border-top:1px solid #e2e8f0;margin:0;"/></td></tr>`)

	// Body content
	sb.WriteString(`<tr><td style="padding:16px 32px 28px;">`)
	sb.WriteString(bodyContent)
	sb.WriteString(`</td></tr>`)

	// CTA button
	if baseURL != "" {
		sb.WriteString(`<tr><td style="padding:0 32px 28px;text-align:center;">`)
		fmt.Fprintf(&sb, `<a href="%s" style="display:inline-block;background-color:#2563eb;color:#ffffff;padding:10px 28px;border-radius:6px;text-decoration:none;font-weight:600;font-size:13px;">Open PatchMon Dashboard</a>`, esc(baseURL))
		sb.WriteString(`</td></tr>`)
	}

	// Footer
	sb.WriteString(`<tr><td style="background-color:#f8fafc;padding:16px 32px;border-top:1px solid #e2e8f0;">`)
	sb.WriteString(`<table width="100%" cellpadding="0" cellspacing="0"><tr>`)
	sb.WriteString(`<td style="color:#94a3b8;font-size:11px;">Sent by PatchMon</td>`)
	if baseURL != "" {
		sb.WriteString(`<td style="text-align:right;">`)
		fmt.Fprintf(&sb, `<a href="%s/reporting" style="color:#94a3b8;font-size:11px;text-decoration:none;">Manage notifications</a>`, esc(baseURL))
		sb.WriteString(`</td>`)
	}
	sb.WriteString(`</tr></table>`)
	sb.WriteString(`</td></tr>`)

	sb.WriteString(`</table>`)           // inner card
	sb.WriteString(`</td></tr></table>`) // outer container
	sb.WriteString(`</body></html>`)
	return sb.String()
}

// --- HTML helpers ---

func sectionHeader(title string) string {
	return fmt.Sprintf(`<h2 style="color:#0f172a;font-size:16px;font-weight:600;margin:24px 0 12px;padding-bottom:8px;border-bottom:2px solid #e2e8f0;">%s</h2>`, TemplateEscape(title))
}

func writeKPICard(sb *reportText, value, label, color string) {
	_, _ = fmt.Fprintf(sb, `<td width="25%%" style="padding:4px;">
		<table width="100%%" cellpadding="0" cellspacing="0" style="background-color:#f8fafc;border-radius:6px;padding:12px 16px;">
		<tr><td style="font-size:22px;font-weight:700;color:%s;line-height:1.2;">%s</td></tr>
		<tr><td style="font-size:11px;color:#64748b;padding-top:2px;text-transform:uppercase;letter-spacing:0.03em;">%s</td></tr>
		</table></td>`, color, TemplateEscape(value), TemplateEscape(label))
}

func tableOpen(headers []string) string {
	var sb strings.Builder
	sb.WriteString(`<table width="100%" cellpadding="0" cellspacing="0" style="border-collapse:collapse;margin-bottom:16px;">`)
	sb.WriteString(`<tr>`)
	for _, h := range headers {
		fmt.Fprintf(&sb, `<th style="text-align:left;padding:8px 10px;background-color:#f1f5f9;color:#475569;font-size:11px;font-weight:600;text-transform:uppercase;letter-spacing:0.04em;border-bottom:2px solid #e2e8f0;">%s</th>`, TemplateEscape(h))
	}
	sb.WriteString(`</tr>`)
	return sb.String()
}

func tableRow(cells []string, isAlt bool) string {
	bg := "#ffffff"
	if isAlt {
		bg = "#f8fafc"
	}
	var sb strings.Builder
	sb.WriteString(`<tr>`)
	for _, c := range cells {
		fmt.Fprintf(&sb, `<td style="padding:8px 10px;font-size:13px;color:#334155;border-bottom:1px solid #f1f5f9;background-color:%s;">%s</td>`, bg, c)
	}
	sb.WriteString(`</tr>`)
	return sb.String()
}

func statusBadgeHTML(status string) string {
	color := "#64748b"
	bg := "#f1f5f9"
	switch strings.ToLower(status) {
	case "completed", "active", "compliant":
		color = "#16a34a"
		bg = "#f0fdf4"
	case "failed", "critical":
		color = "#dc2626"
		bg = "#fef2f2"
	case "running", "warning":
		color = "#d97706"
		bg = "#fffbeb"
	case "scheduled", "queued", "pending", "pending_validation", "pending_approval":
		color = "#6366f1"
		bg = "#eef2ff"
	case "inactive", "offline":
		color = "#94a3b8"
		bg = "#f1f5f9"
	}
	return fmt.Sprintf(`<span style="display:inline-block;padding:2px 8px;border-radius:4px;font-size:11px;font-weight:600;color:%s;background-color:%s;">%s</span>`,
		color, bg, TemplateEscape(strings.ToUpper(status)))
}

func severityBadgeHTML(severity string) string {
	color := "#64748b"
	bg := "#f1f5f9"
	switch strings.ToLower(severity) {
	case "critical":
		color = "#dc2626"
		bg = "#fef2f2"
	case "error":
		color = "#dc2626"
		bg = "#fef2f2"
	case "warning":
		color = "#d97706"
		bg = "#fffbeb"
	case "informational", "info":
		color = "#2563eb"
		bg = "#eff6ff"
	}
	return fmt.Sprintf(`<span style="display:inline-block;padding:2px 8px;border-radius:4px;font-size:11px;font-weight:600;color:%s;background-color:%s;">%s</span>`,
		color, bg, TemplateEscape(strings.ToUpper(severity)))
}

func complianceColor(score float64) string {
	if score >= 80 {
		return "#16a34a"
	}
	if score >= 50 {
		return "#d97706"
	}
	return "#dc2626"
}

func criticalColor(count int) string {
	if count == 0 {
		return "#16a34a"
	}
	return "#dc2626"
}
