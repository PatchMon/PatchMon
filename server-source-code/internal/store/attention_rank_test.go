package store

import (
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
)

func TestRankAttentionOrdersFoldsAndAbsorbs(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	f := attentionFacts{
		offline: []db.ListAttentionOfflineHostsRow{
			{ID: "h-down", FriendlyName: "db-02", LastUpdate: pgtime.From(now.Add(-4 * time.Hour)), DownAlert: true},
			{ID: "h-quiet", FriendlyName: "", Hostname: strp("quiet.example"), LastUpdate: pgtime.From(now.Add(-3 * time.Hour))},
		},
		failed: []db.ListAttentionFailedRunsRow{
			{ID: "r-fail", HostID: "h-web", FriendlyName: "web-01", Status: "failed", FinishedAt: pgtime.From(now.Add(-time.Hour))},
		},
		pending: []attentionApproval{
			{row: db.ListAttentionPendingApprovalRunsRow{ID: "r-mine", HostID: "h-app", FriendlyName: "app-01", CreatedAt: pgtime.From(now)}, yours: true},
			{row: db.ListAttentionPendingApprovalRunsRow{ID: "r-other", HostID: "h-other", FriendlyName: "other-01", CreatedAt: pgtime.From(now)}},
		},
		security: []db.ListAttentionSecurityHostsRow{
			{ID: "h-web", FriendlyName: "web-01", SecurityCount: 12},
			{ID: "h-sec", FriendlyName: "sec-01", SecurityCount: 3},
		},
		reboot: []db.ListAttentionRebootHostsRow{{ID: "h-sec", FriendlyName: "sec-01"}, {ID: "h-boot", FriendlyName: "boot-01"}},
		alerts: []db.ListAttentionUnacknowledgedAlertsRow{
			{ID: "a-down", Type: "host_down", Severity: "critical", Title: "Host down", HostID: "h-down", CreatedAt: pgtime.From(now)},
			{ID: "a-fail", Type: "patch_run_failed", Severity: "error", Title: "Patch failed", HostID: "h-web", CreatedAt: pgtime.From(now)},
			{ID: "a-crit", Type: "server_update", Severity: "critical", Title: "Critical thing", CreatedAt: pgtime.From(now)},
			{ID: "a-err", Type: "other", Severity: "error", Title: "Error thing", CreatedAt: pgtime.From(now)},
		},
	}

	got := rankAttention(f)
	want := []string{"host-h-down", "alert-a-crit", "host-h-quiet", "run-r-mine", "alert-a-err", "run-r-fail", "host-h-sec", "host-h-boot", "run-r-other"}
	if len(got) != len(want) {
		ids := make([]string, len(got))
		for i, it := range got {
			ids[i] = it.ID
		}
		t.Fatalf("got %v, want %v", ids, want)
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Fatalf("position %d: got %s, want %s", i, got[i].ID, id)
		}
	}
	if got[0].Rank != 100 || !hasReason(got[0].Reasons, ReasonHostDownAlert) {
		t.Fatalf("offline host with host_down alert: %+v", got[0])
	}
	if got[2].Title != "quiet.example" {
		t.Fatalf("hostname fallback: %q", got[2].Title)
	}
	web := got[5]
	if !hasReason(web.Reasons, ReasonFailedRun) || !hasReason(web.Reasons, ReasonSecurityUpdates) || web.Link != "/patching/runs/r-fail" {
		t.Fatalf("web-01 should fold its security updates into the failed run row: %+v", web)
	}
	sec := got[6]
	if len(sec.Reasons) != 2 || !hasReason(sec.Reasons, ReasonRebootNeeded) {
		t.Fatalf("sec-01 should carry security and restart reasons: %+v", sec)
	}
	for _, it := range got {
		if it.AlertID == "a-down" || it.AlertID == "a-fail" {
			t.Fatalf("alert %s is explained by a host or run row and must not repeat", it.AlertID)
		}
	}
	if got[3].Reasons[0].Code != ReasonApprovalYours || got[8].Reasons[0].Code != ReasonApprovalWaiting {
		t.Fatalf("approval wording: %+v / %+v", got[3].Reasons, got[8].Reasons)
	}
}

func TestRankAttentionEmpty(t *testing.T) {
	if got := rankAttention(attentionFacts{}); len(got) != 0 {
		t.Fatalf("got %d items", len(got))
	}
}
