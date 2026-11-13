package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func (f *postPatchFixture) securityHost(osType, osVersion, pm, agentVersion string) string {
	f.t.Helper()
	id := uuid.NewString()
	if _, err := f.d.Exec(f.ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, package_manager, agent_version, created_at, updated_at)
		VALUES ($1, $1, $2, $3, 'active', $1, $1, $4, $5, NOW(), NOW())`, id, osType, osVersion, pm, agentVersion); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *postPatchFixture) pending(hostID, name string, security bool, wuaGUID string) {
	f.t.Helper()
	if _, err := f.d.Exec(f.ctx, `INSERT INTO packages (id, name, updated_at) VALUES ($1, $1, NOW()) ON CONFLICT (name) DO NOTHING`, name); err != nil {
		f.t.Fatal(err)
	}
	var guid any
	if wuaGUID != "" {
		guid = wuaGUID
	}
	if _, err := f.d.Exec(f.ctx, `INSERT INTO host_packages (id, host_id, package_id, current_version, available_version, needs_update, is_security_update, wua_guid)
		SELECT $1 || '/' || $2, $1, p.id, '1', '2', true, $3, $4 FROM packages p WHERE p.name = $2`, hostID, name, security, guid); err != nil {
		f.t.Fatal(err)
	}
}

func (f *postPatchFixture) securityRun(hostID string) (string, error) {
	return f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: hostID, PolicyID: "p1", PolicyName: "Security", Trigger: "on_available",
		RebootPolicy: "never", Security: true, DispatchWait: 2 * time.Hour})
}

func (f *postPatchFixture) runRow(id string) (string, []string, map[string]any, *time.Time) {
	f.t.Helper()
	var patchType string
	var names, snap []byte
	var deadline *time.Time
	if err := f.d.RawQueryRow(f.ctx, `SELECT patch_type, package_names, policy_snapshot, dispatch_deadline FROM patch_runs WHERE id = $1`, id).
		Scan(&patchType, &names, &snap, &deadline); err != nil {
		f.t.Fatal(err)
	}
	var list []string
	_ = json.Unmarshal(names, &list)
	m := map[string]any{}
	_ = json.Unmarshal(snap, &m)
	return patchType, list, m, deadline
}

func TestSecurityScopePerPlatform(t *testing.T) {
	f := newPostPatchFixture(t)
	supported := []struct{ os, version, pm string }{
		{"Ubuntu", "24.04", "apt"}, {"Rocky Linux", "9.4", "dnf"}, {"CentOS Linux", "7", "yum"}, {"Alpine Linux", "3.20.1", "apk"},
		{"openSUSE Leap", "15.6", "zypper"}, {"FreeBSD", "14.1-RELEASE", "pkg"},
	}
	for _, c := range supported {
		host := f.securityHost(c.os, c.version, c.pm, "2.1.55")
		f.pending(host, "zlib", true, "")
		f.pending(host, "openssl", true, "")
		f.pending(host, "vim", false, "")
		id, err := f.securityRun(host)
		if err != nil {
			t.Errorf("%s: %v", c.pm, err)
			continue
		}
		pt, names, snap, _ := f.runRow(id)
		if pt != "patch_package" || strings.Join(names, ",") != "openssl,zlib" || snap["scope"] != "security" {
			t.Errorf("%s: %s %v %v", c.pm, pt, names, snap)
		}
	}

	refused := map[string]string{}
	arch := f.securityHost("Arch Linux", "rolling", "pacman", "2.1.55")
	f.pending(arch, "openssl", true, "")
	refused["pacman"] = arch
	tw := f.securityHost("openSUSE Tumbleweed", "20261101", "zypper", "2.1.55")
	f.pending(tw, "openssl", true, "")
	refused["zypper rolling"] = tw
	micro := f.securityHost("openSUSE Leap Micro", "6.1", "zypper", "2.1.55")
	f.pending(micro, "openssl", true, "")
	refused["Leap Micro"] = micro
	mac := f.securityHost("macOS", "15.1", "macos", "2.1.55")
	f.pending(mac, "git", false, "")
	refused["macOS with nothing flagged"] = mac
	for name, host := range refused {
		var r *policysched.RefusedError
		if _, err := f.securityRun(host); !errors.As(err, &r) {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}

	flagged := f.securityHost("macOS", "15.1", "macos", "2.1.55")
	f.pending(flagged, "macOS Sequoia 15.1.1-24B91", true, "")
	f.pending(flagged, "git", false, "")
	if names, _, err := f.h.securityTargets(f.ctx, mustHost(t, f.d, flagged)); err != nil || strings.Join(names, ",") != "macOS Sequoia 15.1.1-24B91" {
		t.Errorf("macOS with a flagged update: %v %v", names, err)
	}

	win := f.securityHost("Windows", "Server 2022 (21H2)", "", "2.1.55")
	f.pending(win, "2026-11 Cumulative Update", true, "6f8c1a8e-3b8b-4a6f-9d36-6a6f2f5d1c11")
	f.pending(win, "Unpatchable", true, "")
	f.pending(win, "Feature Pack", false, "0a0b0c0d-0000-4000-8000-000000000001")
	if id, err := f.securityRun(win); err != nil {
		t.Errorf("windows: %v", err)
	} else if pt, names, _, _ := f.runRow(id); pt != "patch_package" || strings.Join(names, ",") != "2026-11 Cumulative Update" {
		t.Errorf("windows: %s %v", pt, names)
	}

	none := f.securityHost("Ubuntu", "24.04", "apt", "2.1.55")
	f.pending(none, "vim", false, "")
	if _, err := f.securityRun(none); !errors.Is(err, policysched.ErrNothingToPatch) {
		t.Errorf("no security updates: %v, want not due", err)
	}
}

func TestSecurityScopeTakesTheFirstHundred(t *testing.T) {
	f := newPostPatchFixture(t)
	host := f.securityHost("Ubuntu", "24.04", "apt", "2.1.55")
	for i := range 150 {
		f.pending(host, fmt.Sprintf("lib%03d", i), true, "")
	}
	id, err := f.securityRun(host)
	if err != nil {
		t.Fatal(err)
	}
	_, names, snap, _ := f.runRow(id)
	if len(names) != 100 || names[0] != "lib000" || names[99] != "lib099" || snap["security_updates_capped"] != true || snap["security_updates_remaining"] != float64(50) {
		t.Errorf("names %d %v..%v snapshot %v", len(names), names[0], names[len(names)-1], snap)
	}
	if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET status = 'completed' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.Exec(f.ctx, `UPDATE host_packages hp SET needs_update = false FROM packages p
	    WHERE p.id = hp.package_id AND hp.host_id = $1 AND p.name < 'lib100'`, host); err != nil {
		t.Fatal(err)
	}
	id, err = f.securityRun(host)
	if err != nil {
		t.Fatal(err)
	}
	_, names, snap, _ = f.runRow(id)
	if len(names) != 50 || names[0] != "lib100" || snap["security_updates_capped"] != nil {
		t.Errorf("the next run takes the rest: %d %v %v", len(names), names[:1], snap)
	}
}

func TestPolicyRunsGetADispatchDeadline(t *testing.T) {
	f := newPostPatchFixture(t)
	end := time.Now().Add(40 * time.Minute).UTC().Truncate(time.Millisecond)
	fire := end.Add(-time.Hour)
	recurring := insertBulkTestHost(t, f.d, "apt")
	id, err := f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: recurring, PolicyID: "p1", PolicyName: "N", Trigger: "recurring", FireAt: &fire, Deadline: &end, RebootPolicy: "never"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, dl := f.runRow(id); dl == nil || !dl.Equal(end) {
		t.Errorf("recurring deadline %v, want %v", dl, end)
	}
	avail := insertBulkTestHost(t, f.d, "apt")
	id, err = f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: avail, PolicyID: "p1", PolicyName: "N", Trigger: "on_available_delay", Delay: 30 * time.Minute, DispatchWait: 2 * time.Hour, RebootPolicy: "never"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, snap, dl := f.runRow(id); dl == nil || time.Until(*dl) < 149*time.Minute || time.Until(*dl) > 151*time.Minute || snap["dispatch_wait_minutes"] != float64(120) {
		t.Errorf("on-available deadline %v snapshot %v, want due plus two hours", dl, snap)
	}
	approval := insertBulkTestHost(t, f.d, "apt")
	id, err = f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: approval, PolicyID: "p1", PolicyName: "N", Trigger: "on_available", DispatchWait: 2 * time.Hour, PendingApproval: true, RebootPolicy: "never"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, dl := f.runRow(id); dl != nil {
		t.Errorf("an on-available run awaiting approval gets its deadline at approval, got %v", dl)
	}
	approve := func(runID string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/patching/runs/"+runID+"/approve", nil)
		rc := chi.NewRouteContext()
		rc.URLParams.Add("id", runID)
		rec := httptest.NewRecorder()
		f.h.ApproveRun(rec, r.WithContext(context.WithValue(context.WithValue(f.ctx, chi.RouteCtxKey, rc), middleware.UserRoleKey, "superadmin")))
		return rec
	}
	rec := approve(id)
	var resp struct {
		PatchRunID string `json:"patch_run_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if _, _, _, dl := f.runRow(resp.PatchRunID); rec.Code != http.StatusOK || dl == nil || time.Until(*dl) < 119*time.Minute {
		t.Errorf("approved on-available run: %d %s deadline %v", rec.Code, rec.Body.String(), dl)
	}

	late := insertBulkTestHost(t, f.d, "apt")
	past := time.Now().Add(-time.Minute)
	id, err = f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: late, PolicyID: "p1", PolicyName: "N", Trigger: "recurring", FireAt: &fire, Deadline: &past, PendingApproval: true, RebootPolicy: "never"})
	if err != nil {
		t.Fatal(err)
	}
	if rec := approve(id); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "window_closed") {
		t.Errorf("approval after the window closed: %d %s", rec.Code, rec.Body.String())
	}
	var status string
	if err := f.d.RawQueryRow(f.ctx, `SELECT status FROM patch_runs WHERE id = $1`, id).Scan(&status); err != nil || status != "timed_out" {
		t.Errorf("the refused run must be timed out so the host is free for the next window: %s %v", status, err)
	}

	manual := insertBulkTestHost(t, f.d, "apt")
	body := strings.NewReader(`{"host_id":"` + manual + `","patch_type":"patch_all"}`)
	trec := httptest.NewRecorder()
	f.h.Trigger(trec, httptest.NewRequest(http.MethodPost, "/patching/trigger", body).WithContext(f.ctx))
	var deadline *time.Time
	if err := f.d.RawQueryRow(f.ctx, `SELECT dispatch_deadline FROM patch_runs WHERE host_id = $1`, manual).Scan(&deadline); err != nil || deadline != nil {
		t.Errorf("manual run: %d %s deadline %v %v", trec.Code, trec.Body.String(), deadline, err)
	}
}

func TestTransactionalSUSEIsRefusedForEveryScope(t *testing.T) {
	f := newPostPatchFixture(t)
	host := f.securityHost("openSUSE MicroOS", "20261101", "zypper", "2.1.55")
	var r *policysched.RefusedError
	if _, err := f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: host, PolicyID: "p1", PolicyName: "All", Trigger: "on_available", RebootPolicy: "never"}); !errors.As(err, &r) {
		t.Errorf("MicroOS patch_all: %v, want a refusal", err)
	}
}

func TestPolicyRunsCarryTheirRunOptions(t *testing.T) {
	f := newPostPatchFixture(t)
	opts := []byte(`{"autoremove":true,"purge":true,"clean_cache":false,"apt_lock_wait_seconds":null}`)
	options := func(id string) (string, map[string]any) {
		var raw, snap []byte
		if err := f.d.RawQueryRow(f.ctx, `SELECT run_options, policy_snapshot FROM patch_runs WHERE id = $1`, id).Scan(&raw, &snap); err != nil {
			t.Fatal(err)
		}
		m := map[string]any{}
		_ = json.Unmarshal(snap, &m)
		return strings.ReplaceAll(string(raw), " ", ""), m
	}
	linux := insertBulkTestHost(t, f.d, "apt")
	id, err := f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: linux, PolicyID: "p1", PolicyName: "N", Trigger: "on_available", RebootPolicy: "never",
		PendingApproval: true, RunOptions: opts})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := options(id); !strings.Contains(got, `"autoremove":true`) || !strings.Contains(got, `"purge":true`) {
		t.Errorf("run_options %s", got)
	}
	r := httptest.NewRequest(http.MethodPost, "/patching/runs/"+id+"/approve", nil)
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", id)
	rec := httptest.NewRecorder()
	f.h.ApproveRun(rec, r.WithContext(context.WithValue(context.WithValue(f.ctx, chi.RouteCtxKey, rc), middleware.UserRoleKey, "superadmin")))
	var resp struct {
		PatchRunID string `json:"patch_run_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if got, _ := options(resp.PatchRunID); rec.Code != http.StatusOK || !strings.Contains(got, `"autoremove":true`) {
		t.Errorf("approved run: %d run_options %s", rec.Code, got)
	}

	win := f.securityHost("Windows", "Server 2022", "", "2.1.55")
	id, err = f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: win, PolicyID: "p1", PolicyName: "N", Trigger: "on_available", RebootPolicy: "never", RunOptions: opts})
	if err != nil {
		t.Fatal(err)
	}
	if got, snap := options(id); got != "" || snap["run_options_ignored"] != "not_supported_on_platform" {
		t.Errorf("Windows run: run_options %q snapshot %v", got, snap)
	}

	manual := insertBulkTestHost(t, f.d, "apt")
	trec := httptest.NewRecorder()
	f.h.Trigger(trec, httptest.NewRequest(http.MethodPost, "/patching/trigger", strings.NewReader(`{"host_id":"`+manual+`","patch_type":"patch_all"}`)).WithContext(f.ctx))
	var raw []byte
	if err := f.d.RawQueryRow(f.ctx, `SELECT run_options FROM patch_runs WHERE host_id = $1`, manual).Scan(&raw); err != nil || raw != nil {
		t.Errorf("manual run_options %s %v", raw, err)
	}
}

func TestRingRunsPinVersionsWhereTheManagerCan(t *testing.T) {
	f := newPostPatchFixture(t)
	for pm, wantPinned := range map[string]bool{"apt": true, "dnf": true, "yum": true, "zypper": false, "apk": false} {
		host := f.securityHost("Linux", "1", pm, "2.1.55")
		id, err := f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: host, PolicyID: "p1", PolicyName: "Rings", Trigger: "recurring", RebootPolicy: "never",
			Packages: []string{"openssl"}, PackageVersions: map[string]string{"openssl": "3.0.13-1", "unrelated": "1"}, RolloutID: "ro", Ring: 2})
		if err != nil {
			t.Fatalf("%s: %v", pm, err)
		}
		var raw []byte
		if err := f.d.RawQueryRow(f.ctx, `SELECT package_versions FROM patch_runs WHERE id = $1`, id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		pt, names, snap, _ := f.runRow(id)
		if pt != "patch_package" || strings.Join(names, ",") != "openssl" || snap["rollout_id"] != "ro" {
			t.Errorf("%s: %s %v %v", pm, pt, names, snap)
		}
		got := strings.ReplaceAll(string(raw), " ", "")
		want := `{"openssl":"3.0.13-1"}`
		if pm == "dnf" || pm == "yum" {
			want = `{"openssl":"0:3.0.13-1"}`
		}
		if wantPinned && got != want || !wantPinned && raw != nil {
			t.Errorf("%s: package_versions %s", pm, raw)
		}
	}
}

func TestRingRunsRefuseWhatTheyCannotPinOrSelect(t *testing.T) {
	f := newPostPatchFixture(t)
	ring := func(host string, versions map[string]string, names ...string) (string, error) {
		return f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: host, PolicyID: "p1", PolicyName: "Rings", Trigger: "recurring", RebootPolicy: "never",
			Packages: names, PackageVersions: versions, RolloutID: "ro", Ring: 2})
	}
	for _, c := range []struct {
		osType, pm string
		structural bool
	}{{"Arch Linux", "pacman", true}, {"openSUSE Tumbleweed", "zypper", true}, {"openSUSE Leap Micro", "zypper", true}} {
		_, err := ring(f.securityHost(c.osType, "1", c.pm, "2.1.55"), map[string]string{"openssl": "3.0.13-1"}, "openssl")
		var re *policysched.RefusedError
		if !errors.As(err, &re) || re.Structural != c.structural {
			t.Errorf("%s: %v", c.osType, err)
		}
	}
	for v, ok := range map[string]bool{"3.0.13-1.el9": true, "1:3.0.13-1.el9": true, "3.0.13": false, "3.0-13-1": false, "-1": false, "a1-2": false, "1:a-2": false} {
		_, err := ring(f.securityHost("Rocky Linux", "9.4", "dnf", "2.1.55"), map[string]string{"openssl": v}, "openssl")
		var re *policysched.RefusedError
		if refused := errors.As(err, &re); refused == ok || (refused && re.Structural) {
			t.Errorf("dnf version %q: %v", v, err)
		}
	}
	if _, err := ring(f.securityHost("Ubuntu", "24.04", "apt", "2.1.55"), map[string]string{"openssl": "3.0.13-1"}, "openssl", "curl"); err == nil {
		t.Error("a ring run with a package that has no version to pin must be refused")
	}
	names := make([]string, 0, maxPatchTargets+7)
	versions := map[string]string{}
	for i := range maxPatchTargets + 7 {
		n := fmt.Sprintf("pkg%03d", i)
		names = append(names, n)
		versions[n] = "1.0-1"
	}
	id, err := ring(f.securityHost("Ubuntu", "24.04", "apt", "2.1.55"), versions, names...)
	if err != nil {
		t.Fatal(err)
	}
	_, got, snap, _ := f.runRow(id)
	if len(got) != maxPatchTargets || snap["packages_capped"] != true || snap["packages_remaining"] != float64(7) {
		t.Errorf("capped run: %d packages, %v", len(got), snap)
	}
}

func TestEveryApprovalIsAudited(t *testing.T) {
	f := newPostPatchFixture(t)
	f.h.WithAudit(store.NewAuditLogsStore(f.d))
	host := insertBulkTestHost(t, f.d, "apt")
	id, err := f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: host, PolicyID: "p1", PolicyName: "Nightly", Trigger: "on_available", RebootPolicy: "never", PendingApproval: true})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/patching/runs/"+id+"/approve", nil)
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", id)
	rec := httptest.NewRecorder()
	f.h.ApproveRun(rec, r.WithContext(context.WithValue(context.WithValue(f.ctx, chi.RouteCtxKey, rc), middleware.UserRoleKey, "superadmin")))
	if rec.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body.String())
	}
	var details string
	if err := f.d.RawQueryRow(f.ctx, `SELECT details FROM audit_logs WHERE event = 'patch_run_approved'`).Scan(&details); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{id, host, "Nightly"} {
		if !strings.Contains(details, want) {
			t.Errorf("audit details %s lack %s", details, want)
		}
	}
}
