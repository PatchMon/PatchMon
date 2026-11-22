package calendar

import (
	"slices"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

type Kind string

const (
	KindPolicyWindow     Kind = "policy_window"
	KindPatchRun         Kind = "patch_run"
	KindApprovalDeadline Kind = "approval_deadline"
	KindReboot           Kind = "reboot"
	KindRolloutRing      Kind = "rollout_ring"
	KindScheduledReport  Kind = "scheduled_report"
	KindServerJob        Kind = "server_job"
	KindAlert            Kind = "alert"
)

var AllKinds = []Kind{KindPolicyWindow, KindPatchRun, KindApprovalDeadline, KindReboot, KindRolloutRing, KindScheduledReport, KindServerJob, KindAlert}

func ValidKind(k Kind) bool {
	return slices.Contains(AllKinds, k)
}

type Status string

const (
	StatusScheduled       Status = "scheduled"
	StatusPendingApproval Status = "pending_approval"
	StatusRunning         Status = "running"
	StatusDone            Status = "done"
	StatusFailed          Status = "failed"
	StatusCancelled       Status = "cancelled"
	StatusHeld            Status = "held"
)

func ValidStatus(s Status) bool {
	switch s {
	case StatusScheduled, StatusPendingApproval, StatusRunning, StatusDone, StatusFailed, StatusCancelled, StatusHeld:
		return true
	}
	return false
}

type Refs struct {
	PolicyID     string   `json:"policy_id,omitempty"`
	PolicyName   string   `json:"policy_name,omitempty"`
	HostGroupIDs []string `json:"host_group_ids,omitempty"`
	HostCount    int      `json:"host_count,omitempty"`
	HostIDs      []string `json:"host_ids,omitempty"`
	HostNames    []string `json:"host_names,omitempty"`
	RunID        string   `json:"run_id,omitempty"`
	RolloutID    string   `json:"rollout_id,omitempty"`
}

type Event struct {
	UID     string    `json:"uid"`
	Kind    Kind      `json:"kind"`
	Title   string    `json:"title"`
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	AllDay  bool      `json:"all_day"`
	Status  Status    `json:"status"`
	Link    string    `json:"link"`
	Refs    Refs      `json:"refs"`
	Minimal string    `json:"-"`
	Detail  string    `json:"-"`
	Notes   string    `json:"-"`
	Updated time.Time `json:"-"`
}

type Hidden struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

const (
	HideByPolicy = "policy"
	HideByKind   = "kind"
	HideByUID    = "uid"
)

type Viewer struct {
	UserID string
	Perms  *models.RolePermission
}

type Env struct {
	AlertsEnabled bool
	AdminMode     bool
	OrgTimezone   string
	ContextHost   string
}

func Permitted(v Viewer, env Env) []Kind {
	if v.Perms == nil {
		return nil
	}
	out := make([]Kind, 0, len(AllKinds))
	for _, k := range AllKinds {
		if kindAllowed(k, v.Perms, env) {
			out = append(out, k)
		}
	}
	return out
}

func kindAllowed(k Kind, p *models.RolePermission, env Env) bool {
	switch k {
	case KindPolicyWindow, KindPatchRun, KindApprovalDeadline, KindReboot, KindRolloutRing:
		return p.CanViewHosts
	case KindScheduledReport:
		return p.CanManageNotifications
	case KindAlert:
		return p.CanViewReports && env.AlertsEnabled
	case KindServerJob:
		return p.CanViewDashboard && !env.AdminMode
	}
	return false
}

func CanSeeCalendar(p *models.RolePermission) bool {
	return p != nil && p.CanViewCalendar
}

func CanSubscribe(p *models.RolePermission) bool {
	return CanSeeCalendar(p) && p.CanSubscribeCalendar
}
