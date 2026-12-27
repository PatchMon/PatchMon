package hypervisor

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Reason codes shared with the server.
const (
	CodeIdentityChanged    = "identity_changed"
	CodeGuestGone          = "guest_gone"
	CodeGuestNotHere       = "guest_not_here"
	CodeGuestLocked        = "guest_locked"
	CodeGuestPaused        = "guest_paused"
	CodeGuestFrozen        = "guest_frozen"
	CodeTaskHanging        = "task_hanging"
	CodeGuestProtected     = "guest_protected"
	CodeNotSupported       = "snapshots_not_supported"
	CodeHypervisorTooOld   = "hypervisor_too_old"
	CodeStorageUnsupported = "storage_unsupported"
	CodeStorageTooFull     = "storage_too_full"
	CodeProofFailed        = "proof_failed"
	CodeProviderBusy       = "provider_busy"
	CodeSnapshotExists     = "snapshot_exists"
	CodeSnapshotFailed     = "snapshot_failed"
	CodeSnapshotTimeout    = "snapshot_timeout"
	CodeNotOurSnapshot     = "not_our_snapshot"
	CodeRefusedByPolicy    = "refused_by_policy"
)

// Snapshot states.
const (
	SnapshotAbsent   = "absent"
	SnapshotCreating = "creating"
	SnapshotReady    = "ready"
	SnapshotDeleting = "deleting"
	SnapshotFailed   = "failed"
)

// Error is a refusal or failure with a reason code.
type Error struct {
	Code string
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

// ReasonCode returns the code sent to the server.
func (e *Error) ReasonCode() string { return e.Code }

// Errorf returns an Error with a formatted message.
func Errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// CodeOf returns err's reason code, or fallback when it has none.
func CodeOf(err error, fallback string) string {
	var coded interface{ ReasonCode() string }
	if errors.As(err, &coded) && coded.ReasonCode() != "" {
		return coded.ReasonCode()
	}
	return fallback
}

// Identity is what a request says about the guest it means. Drivers compare it with the live guest.
type Identity struct {
	ExternalID   string   `json:"external_id"`
	Kind         string   `json:"kind"`
	HardwareUUID string   `json:"hardware_uuid"`
	PlatformUID  string   `json:"platform_uid"`
	MACs         []string `json:"macs"`
}

// Snapshot names one PatchMon snapshot.
type Snapshot struct {
	Name        string `json:"name"`
	Ref         string `json:"ref"`
	RunID       string `json:"run_id"`
	TakenAt     string `json:"taken_at"`
	DeleteAfter string `json:"delete_after"`
}

// Readiness is the live answer to "can this guest be snapshotted now".
type Readiness struct {
	Ready           bool      `json:"ready"`
	Code            *string   `json:"code"`
	Locked          bool      `json:"locked"`
	Storage         []Storage `json:"storage"`
	UncoveredMounts int       `json:"uncovered_mounts"`
	// CanFreeze is false only when the hypervisor certainly does not freeze the guest for a snapshot.
	CanFreeze bool `json:"can_freeze"`
}

// Ref is a snapshot that was taken and confirmed.
type Ref struct {
	Ref             string `json:"ref"`
	TakenAt         string `json:"taken_at"`
	Frozen          bool   `json:"frozen"`
	UncoveredMounts int    `json:"uncovered_mounts"`
}

// State is where a snapshot is in its life.
type State struct {
	State   string  `json:"state"`
	TakenAt *string `json:"taken_at"`
	// Problem is what a snapshot task did to the guest that a person has to look at: CodeTaskHanging,
	// CodeGuestPaused, CodeGuestFrozen or CodeGuestLocked.
	Problem *string `json:"problem"`
	// Since is when a hanging task was started.
	Since *string `json:"since"`
	// Thawed is nil when it is not known whether the guest's file systems are frozen.
	Thawed *bool `json:"thawed"`
	// CanFreeze is as in Readiness, and missing while a task of ours runs and when the guest is not the expected one.
	CanFreeze *bool `json:"can_freeze,omitempty"`
}

var (
	// SnapshotNamePattern is the only form of name PatchMon creates or deletes.
	SnapshotNamePattern = regexp.MustCompile(`^patchmon-[0-9]{8}T[0-9]{4}-[0-9a-f]{8}$`)
	// ProofPattern is the form of a proof.
	ProofPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

	identifierPattern = regexp.MustCompile(`^[A-Za-z0-9:._{}-]{1,128}$`)
	uuidPattern       = regexp.MustCompile(`^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	macPattern        = regexp.MustCompile(`^(?:[0-9a-f]{2}:){5}[0-9a-f]{2}$`)
)

const maxMACs = 32

// Validate checks the form of every field; it says nothing about the live guest.
func (g *Identity) Validate() error {
	switch {
	case !identifierPattern.MatchString(g.ExternalID):
		return errors.New("invalid external_id")
	case g.Kind != KindVM && g.Kind != KindContainer:
		return errors.New("invalid kind")
	case g.HardwareUUID != "" && !uuidPattern.MatchString(g.HardwareUUID):
		return errors.New("invalid hardware_uuid")
	case g.PlatformUID != "" && !identifierPattern.MatchString(g.PlatformUID):
		return errors.New("invalid platform_uid")
	case len(g.MACs) > maxMACs:
		return errors.New("too many macs")
	}
	for _, m := range g.MACs {
		if !macPattern.MatchString(m) {
			return errors.New("invalid mac")
		}
	}
	return nil
}

// Validate checks the form of every field. A snapshot to be created has no ref and no time yet.
func (s *Snapshot) Validate(create, remove bool) error {
	switch {
	case !SnapshotNamePattern.MatchString(s.Name):
		return errors.New("invalid snapshot name")
	case !uuidPattern.MatchString(s.RunID):
		return errors.New("invalid run_id")
	case s.Ref != "" && !identifierPattern.MatchString(s.Ref):
		return errors.New("invalid ref")
	case create && (s.Ref != "" || s.TakenAt != "" || s.DeleteAfter == ""):
		return errors.New("a new snapshot takes delete_after, and no ref or taken_at")
	case remove && (s.Ref == "" || s.TakenAt == ""):
		return errors.New("ref and taken_at are required")
	}
	for _, v := range []string{s.TakenAt, s.DeleteAfter} {
		if v == "" {
			continue
		}
		if _, err := time.Parse(time.RFC3339, v); err != nil || strings.ContainsAny(v, "\r\n") {
			return errors.New("invalid time")
		}
	}
	return nil
}
