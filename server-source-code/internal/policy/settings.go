package policy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// SettingsVersion is the settings document version this server writes.
const SettingsVersion = 1

// Limits enforced by Validate.
const (
	MaxDelayMinutes        = 525600
	MaxWindowMinutes       = 1440
	MaxRebootWaitMinutes   = 1440
	MaxAptLockWaitSeconds  = 3600
	DefaultMaxConcurrent   = 5
	MaxMaxConcurrent       = 50
	MaxStaggerSeconds      = 3600
	MaxOffsetDays          = 27
	MinScanIntervalMinutes = 60
	MaxScanIntervalMinutes = 10080
	// DefaultScanIntervalMinutes is what an agent uses until it is told otherwise.
	DefaultScanIntervalMinutes = 1440
	// MaxHostDownThresholdSeconds is one day.
	MaxHostDownThresholdSeconds = 86400

	maxTimeOfDay = len("HH:MM:SS")
	maxTimezone  = 64
)

// Settings is the JSON document stored in policies.settings and host_policy_overrides.settings.
// A nil field means the key is absent, which inherits the next layer's value.
// Every write stores the output of ParseForWrite then Marshal, never the client's raw bytes.
// A later version may add fields but never changes the type of an existing one.
type Settings struct {
	Version      int              `json:"version"`
	Schedule     *ScheduleDoc     `json:"schedule,omitempty"`
	Reboot       *RebootDoc       `json:"reboot,omitempty"`
	RunOptions   *RunOptionsDoc   `json:"run_options,omitempty"`
	Integrations *IntegrationsDoc `json:"integrations,omitempty"`
	Approval     *ApprovalDoc     `json:"approval,omitempty"`
	Reporting    *ReportingDoc    `json:"reporting,omitempty"`
	// Actions run around a patch run. In a host override an empty list means none and a missing key inherits.
	Actions *[]ActionDoc `json:"actions,omitempty"`
}

// ActionDoc is one entry of the actions section of a settings document.
type ActionDoc = hypervisor.Action

// ApprovalDoc is the approval section of a settings document.
type ApprovalDoc struct {
	// ApproverMustDiffer refuses an approval by the user who requested the run.
	ApproverMustDiffer *bool `json:"approver_must_differ,omitempty"`
}

// ReportingDoc is the reporting section of a settings document. An unset field follows the global alert settings.
type ReportingDoc struct {
	HostDownAlerts           *bool  `json:"host_down_alerts,omitempty"`
	HostDownThresholdSeconds *int32 `json:"host_down_threshold_seconds,omitempty"`
}

// NthLast is the Nth value for the last occurrence of a weekday in its month.
const NthLast Nth = -1

// Nth is which occurrence of a weekday in its month a monthly_nth_weekday schedule runs on: 1 to 5, or
// NthLast, written as "last".
type Nth int32

// MarshalJSON writes NthLast as "last" and other values as numbers.
func (n Nth) MarshalJSON() ([]byte, error) {
	if n == NthLast {
		return []byte(`"last"`), nil
	}
	return json.Marshal(int32(n))
}

// nthNumericMinusOne keeps a numeric -1, which is not "last", invalid for Validate.
const nthNumericMinusOne Nth = math.MinInt32

// UnmarshalJSON reads "last" or a number; Validate refuses a number outside 1 to 5.
func (n *Nth) UnmarshalJSON(b []byte) error {
	if string(bytes.TrimSpace(b)) == `"last"` {
		*n = NthLast
		return nil
	}
	var v int32
	if err := json.Unmarshal(b, &v); err != nil {
		return fmt.Errorf(`nth must be 1 to 5 or "last", not %s`, bytes.TrimSpace(b))
	}
	*n = Nth(v)
	if v == -1 {
		*n = nthNumericMinusOne
	}
	return nil
}

func (n Nth) raw() string {
	if n == nthNumericMinusOne {
		return "-1"
	}
	return fmt.Sprint(int32(n))
}

// CheckSchedule checks the schedule fields that depend on each other, as the layers combine: the first layer
// that sets a field wins, as in the resolver. layers[0] is the document being written; a field it sets that
// the combined recurrence does not use is refused, while one it inherits is ignored.
func CheckSchedule(layers ...*Settings) []FieldError {
	var rec *string
	var nth *Nth
	var weekday *int32
	for _, l := range layers {
		if l == nil || l.Schedule == nil {
			continue
		}
		sc := l.Schedule
		if rec == nil {
			rec = sc.Recurrence
		}
		if nth == nil {
			nth = sc.Nth
		}
		if weekday == nil {
			weekday = sc.Weekday
		}
	}
	var errs []FieldError
	bad := func(field, msg string) { errs = append(errs, FieldError{Field: field, Message: msg}) }
	own := func(set func(*ScheduleDoc) bool) bool {
		return len(layers) > 0 && layers[0] != nil && layers[0].Schedule != nil && set(layers[0].Schedule)
	}
	r := ""
	if rec != nil {
		r = *rec
	}
	if r == "monthly_nth_weekday" {
		if nth == nil {
			bad("schedule.nth", "is required with recurrence monthly_nth_weekday")
		}
		if weekday == nil {
			bad("schedule.weekday", "is required with recurrence monthly_nth_weekday")
		}
	} else {
		if own(func(sc *ScheduleDoc) bool { return sc.Nth != nil }) {
			bad("schedule.nth", "is only used with recurrence monthly_nth_weekday")
		}
		if own(func(sc *ScheduleDoc) bool { return sc.Weekday != nil }) {
			msg := "is only used with recurrence monthly_nth_weekday"
			if r == "weekly" {
				msg += "; a weekly schedule lists its days in weekdays"
			}
			bad("schedule.weekday", msg)
		}
	}
	if r != "patch_tuesday" && own(func(sc *ScheduleDoc) bool { return sc.OffsetDays != nil }) {
		bad("schedule.offset_days", "is only used with recurrence patch_tuesday")
	}
	return errs
}

// CheckWindow refuses a recurring trigger, as the layers combine, whose window can never open: no
// recurrence, a weekly one with no days, a monthly one with no day, or no start time.
func CheckWindow(layers ...*Settings) []FieldError {
	var trigger, rec, start *string
	var weekdays *[]int32
	var monthday *int32
	for _, l := range layers {
		if l == nil || l.Schedule == nil {
			continue
		}
		sc := l.Schedule
		if trigger == nil {
			trigger = sc.Trigger
		}
		if rec == nil {
			rec = sc.Recurrence
		}
		if start == nil {
			start = sc.WindowStart
		}
		if weekdays == nil {
			weekdays = sc.Weekdays
		}
		if monthday == nil {
			monthday = sc.Monthday
		}
	}
	if trigger == nil || *trigger != "recurring" {
		return nil
	}
	var errs []FieldError
	bad := func(field, msg string) { errs = append(errs, FieldError{Field: field, Message: msg}) }
	switch {
	case rec == nil:
		bad("schedule.recurrence", "is required for a recurring window: choose how often it repeats")
	case *rec == "weekly" && (weekdays == nil || len(*weekdays) == 0):
		bad("schedule.weekdays", "needs at least one day for a weekly window")
	case *rec == "monthly" && monthday == nil:
		bad("schedule.monthday", "is required for a monthly window: choose the day of the month")
	}
	if start == nil {
		bad("schedule.window_start", "is required for a recurring window: choose the time it opens")
	}
	return errs
}

// ScheduleDoc is the schedule section of a settings document.
type ScheduleDoc struct {
	Trigger        *string  `json:"trigger,omitempty"`
	DelayMinutes   *int32   `json:"delay_minutes,omitempty"`
	Recurrence     *string  `json:"recurrence,omitempty"`
	Weekdays       *[]int32 `json:"weekdays,omitempty"`
	Monthday       *int32   `json:"monthday,omitempty"`
	WindowStart    *string  `json:"window_start,omitempty"`
	WindowMinutes  *int32   `json:"window_minutes,omitempty"`
	Timezone       *string  `json:"timezone,omitempty"`
	Scope          *string  `json:"scope,omitempty"`
	Approval       *string  `json:"approval,omitempty"`
	PatchDelayType *string  `json:"patch_delay_type,omitempty"`
	FixedTimeUTC   *string  `json:"fixed_time_utc,omitempty"`
	MaxConcurrent  *int32   `json:"max_concurrent,omitempty"`
	StaggerSeconds *int32   `json:"stagger_seconds,omitempty"`
	// AllowMajorOSUpgrade lets rollout rings install macOS major upgrades.
	AllowMajorOSUpgrade *bool `json:"allow_major_os_upgrade,omitempty"`
	// Nth and Weekday pick the day of a monthly_nth_weekday schedule; OffsetDays moves a patch_tuesday one.
	Nth        *Nth   `json:"nth,omitempty"`
	Weekday    *int32 `json:"weekday,omitempty"`
	OffsetDays *int32 `json:"offset_days,omitempty"`
}

// RebootDoc is the reboot section of a settings document.
type RebootDoc struct {
	RebootPolicy *string `json:"reboot_policy,omitempty"`
	WaitMinutes  *int32  `json:"wait_minutes,omitempty"`
}

// RunOptionsDoc is the run options section of a settings document.
type RunOptionsDoc struct {
	Autoremove         *bool  `json:"autoremove,omitempty"`
	Purge              *bool  `json:"purge,omitempty"`
	CleanCache         *bool  `json:"clean_cache,omitempty"`
	AptLockWaitSeconds *int32 `json:"apt_lock_wait_seconds,omitempty"`
}

// IntegrationsDoc is the integrations section of a settings document.
type IntegrationsDoc struct {
	DockerEnabled  *bool   `json:"docker_enabled,omitempty"`
	ComplianceMode *string `json:"compliance_mode,omitempty"`
	// ComplianceScanIntervalMinutes is how often a host in scheduled mode scans.
	ComplianceScanIntervalMinutes *int32 `json:"compliance_scan_interval_minutes,omitempty"`
	OpenSCAPEnabled               *bool  `json:"openscap_enabled,omitempty"`
	DockerBenchEnabled            *bool  `json:"docker_bench_enabled,omitempty"`
	VulnScanningEnabled           *bool  `json:"vuln_scanning_enabled,omitempty"`
}

// FieldError is one invalid field, keyed by its path in the document (e.g. "schedule.trigger").
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// ValidationError lists every invalid field of a settings document.
type ValidationError struct {
	Fields []FieldError
}

func (e *ValidationError) Error() string {
	if len(e.Fields) == 0 {
		return "invalid policy settings"
	}
	return fmt.Sprintf("invalid policy settings: %s: %s", e.Fields[0].Field, e.Fields[0].Message)
}

// Parse reads a stored document. Unknown keys and newer versions are tolerated so an older
// server can still read what a newer one wrote; an empty document is an empty version 1.
func Parse(raw []byte) (Settings, error) {
	var s Settings
	if len(bytes.TrimSpace(raw)) == 0 {
		s.Version = SettingsVersion
		return s, nil
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return Settings{}, fmt.Errorf("policy settings: %w", err)
	}
	s.upgrade()
	return s, nil
}

// ParseForWrite decodes a document from a client: unknown keys and other versions are refused,
// then Validate runs. Every write of a settings document goes through it.
func ParseForWrite(raw []byte) (Settings, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return Settings{}, &ValidationError{Fields: []FieldError{{Field: "", Message: "settings must be a JSON object"}}}
	}
	var s Settings
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return Settings{}, &ValidationError{Fields: []FieldError{{Field: "", Message: err.Error()}}}
	}
	if dec.More() {
		return Settings{}, &ValidationError{Fields: []FieldError{{Field: "", Message: "trailing data after the settings object"}}}
	}
	if s.Version == 0 {
		s.Version = SettingsVersion
	}
	if s.Version != SettingsVersion {
		return Settings{}, &ValidationError{Fields: []FieldError{{Field: "version", Message: fmt.Sprintf("must be %d", SettingsVersion)}}}
	}
	s.fillActions()
	s.trimTimes()
	if errs := s.Validate(); len(errs) > 0 {
		return Settings{}, &ValidationError{Fields: errs}
	}
	return s, nil
}

// fillActions writes the defaults into the document, so what is stored says what happens.
func (s *Settings) fillActions() {
	if s.Actions == nil {
		return
	}
	for i := range *s.Actions {
		a := &(*s.Actions)[i]
		if a.OnFailure == "" {
			a.OnFailure = hypervisor.OnFailureBlock
		}
		if a.KeepDays == 0 {
			a.KeepDays = hypervisor.DefaultKeepDays
		}
	}
}

// trimTimes drops the spaces that ParseHHMM ignores, so they are not stored.
func (s *Settings) trimTimes() {
	if s.Schedule == nil {
		return
	}
	for _, v := range []*string{s.Schedule.WindowStart, s.Schedule.FixedTimeUTC} {
		if v != nil {
			*v = strings.Clone(strings.TrimSpace(*v))
		}
	}
}

// Marshal encodes the document at the current version.
func (s Settings) Marshal() ([]byte, error) {
	s.Version = SettingsVersion
	return json.Marshal(s)
}

// Empty reports whether the document sets nothing.
func (s Settings) Empty() bool {
	s.Version = 0
	return s == Settings{}
}

func (s *Settings) upgrade() {
	if s.Version == 0 {
		s.Version = 1
	}
}

// Validate returns every field that is out of range or not one of its allowed values.
func (s Settings) Validate() []FieldError {
	var errs []FieldError
	bad := func(field, msg string) { errs = append(errs, FieldError{Field: field, Message: msg}) }
	oneOf := func(field string, v *string, allowed ...string) {
		if v != nil && !slices.Contains(allowed, *v) {
			bad(field, fmt.Sprintf("must be one of %v", allowed))
		}
	}
	between := func(field string, v *int32, lo, hi int32) {
		if v != nil && (*v < lo || *v > hi) {
			bad(field, fmt.Sprintf("must be between %d and %d", lo, hi))
		}
	}
	hhmm := func(field string, v *string) {
		if v == nil {
			return
		}
		if _, _, _, err := store.ParseHHMM(*v); err != nil || len(*v) > maxTimeOfDay {
			bad(field, "must be a time of day as HH:MM")
		}
	}

	if sc := s.Schedule; sc != nil {
		oneOf("schedule.trigger", sc.Trigger, "manual", "on_available", "on_available_delay", "recurring")
		between("schedule.delay_minutes", sc.DelayMinutes, 0, MaxDelayMinutes)
		oneOf("schedule.recurrence", sc.Recurrence, "daily", "weekly", "monthly", "monthly_nth_weekday", "patch_tuesday")
		if sc.Nth != nil && *sc.Nth != NthLast && (*sc.Nth < 1 || *sc.Nth > 5) {
			bad("schedule.nth", fmt.Sprintf(`must be 1 to 5 or "last", not %s`, sc.Nth.raw()))
		}
		between("schedule.weekday", sc.Weekday, 0, 6)
		between("schedule.offset_days", sc.OffsetDays, 0, MaxOffsetDays)
		if sc.Weekdays != nil {
			seen := map[int32]bool{}
			for _, d := range *sc.Weekdays {
				if d < 0 || d > 6 || seen[d] {
					bad("schedule.weekdays", "must be distinct days from 0 (Sunday) to 6 (Saturday)")
					break
				}
				seen[d] = true
			}
		}
		between("schedule.monthday", sc.Monthday, 1, 31)
		hhmm("schedule.window_start", sc.WindowStart)
		between("schedule.window_minutes", sc.WindowMinutes, 1, MaxWindowMinutes)
		if sc.Timezone != nil {
			if _, err := time.LoadLocation(*sc.Timezone); err != nil || *sc.Timezone == "" || *sc.Timezone == "Local" || len(*sc.Timezone) > maxTimezone {
				bad("schedule.timezone", "must be an IANA time zone name")
			}
		}
		oneOf("schedule.scope", sc.Scope, "security", "all")
		oneOf("schedule.approval", sc.Approval, "auto", "approve_first")
		oneOf("schedule.patch_delay_type", sc.PatchDelayType, "immediate", "delayed", "fixed_time")
		hhmm("schedule.fixed_time_utc", sc.FixedTimeUTC)
		between("schedule.max_concurrent", sc.MaxConcurrent, 1, MaxMaxConcurrent)
		between("schedule.stagger_seconds", sc.StaggerSeconds, 0, MaxStaggerSeconds)
	}
	if r := s.Reboot; r != nil {
		oneOf("reboot.reboot_policy", r.RebootPolicy, "never", "if_required", "always")
		between("reboot.wait_minutes", r.WaitMinutes, 0, MaxRebootWaitMinutes)
	}
	if o := s.RunOptions; o != nil {
		between("run_options.apt_lock_wait_seconds", o.AptLockWaitSeconds, 0, MaxAptLockWaitSeconds)
	}
	if s.Actions != nil {
		if len(*s.Actions) > 1 {
			bad("actions", "must have at most one entry")
		}
		for i, a := range *s.Actions {
			at := fmt.Sprintf("actions.%d.", i)
			oneOf(at+"phase", &a.Phase, hypervisor.ActionPhasePre)
			oneOf(at+"kind", &a.Kind, hypervisor.ActionGuestSnapshot)
			oneOf(at+"on_failure", &a.OnFailure, hypervisor.OnFailureBlock, hypervisor.OnFailureContinue)
			between(at+"keep_days", &a.KeepDays, 1, hypervisor.MaxKeepDays)
		}
	}
	if i := s.Integrations; i != nil {
		oneOf("integrations.compliance_mode", i.ComplianceMode, "off", "on_demand", "scheduled")
		between("integrations.compliance_scan_interval_minutes", i.ComplianceScanIntervalMinutes, MinScanIntervalMinutes, MaxScanIntervalMinutes)
	}
	if r := s.Reporting; r != nil {
		between("reporting.host_down_threshold_seconds", r.HostDownThresholdSeconds, 1, MaxHostDownThresholdSeconds)
	}
	return errs
}

// ValidateOverride returns the fields a host override may not set: the batch settings belong to the
// policy, because every host a policy patches shares one batch.
func (s Settings) ValidateOverride() []FieldError {
	var errs []FieldError
	if sc := s.Schedule; sc != nil {
		if sc.MaxConcurrent != nil {
			errs = append(errs, FieldError{Field: "schedule.max_concurrent", Message: "is set on the policy, not per host"})
		}
		if sc.StaggerSeconds != nil {
			errs = append(errs, FieldError{Field: "schedule.stagger_seconds", Message: "is set on the policy, not per host"})
		}
	}
	return errs
}

// IsValidationError reports whether err came from ParseForWrite rejecting the document.
func IsValidationError(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}

func (s *Settings) schedule() *ScheduleDoc {
	if s == nil || s.Schedule == nil {
		return &ScheduleDoc{}
	}
	return s.Schedule
}

func (s *Settings) reboot() *RebootDoc {
	if s == nil || s.Reboot == nil {
		return &RebootDoc{}
	}
	return s.Reboot
}

func (s *Settings) runOptions() *RunOptionsDoc {
	if s == nil || s.RunOptions == nil {
		return &RunOptionsDoc{}
	}
	return s.RunOptions
}

func (s *Settings) approval() *ApprovalDoc {
	if s == nil || s.Approval == nil {
		return &ApprovalDoc{}
	}
	return s.Approval
}

func (s *Settings) reporting() *ReportingDoc {
	if s == nil || s.Reporting == nil {
		return &ReportingDoc{}
	}
	return s.Reporting
}

func (s *Settings) integrations() *IntegrationsDoc {
	if s == nil || s.Integrations == nil {
		return &IntegrationsDoc{}
	}
	return s.Integrations
}
