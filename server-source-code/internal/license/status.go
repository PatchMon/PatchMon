package license

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// StatusLicence is the decoded, verified document shown on the Licence page.
type StatusLicence struct {
	LicenceID   string    `json:"licence_id"`
	Customer    string    `json:"customer"`
	Plan        string    `json:"plan"`
	Label       string    `json:"label,omitempty"`
	LabelColour string    `json:"label_colour,omitempty"`
	Mode        string    `json:"mode"`
	Issued      time.Time `json:"issued"`
	NotBefore   time.Time `json:"not_before"`
	Expires     time.Time `json:"expires"`
	GraceEnds   time.Time `json:"grace_ends"`
	TermEnd     time.Time `json:"term_end"`
	Kid         string    `json:"kid"`
	KeyHint     string    `json:"key_hint,omitempty"`
	OverLimit   string    `json:"over_limit"`
}

func statusLicence(v Verified, keyHint string) *StatusLicence {
	p := v.Payload
	out := &StatusLicence{
		LicenceID: p.LicenceID, Customer: p.Customer, Plan: p.Plan, Label: p.Label, Mode: p.Mode,
		Issued: p.Issued, NotBefore: p.NotBefore, Expires: p.Expires, GraceEnds: v.GraceEnds, TermEnd: p.TermEnd,
		Kid: v.Kid, KeyHint: keyHint, OverLimit: v.OverLimitMode(),
	}
	if p.Mode == licfmt.ModeOffline {
		out.KeyHint = ""
	}
	if slices.Contains(licfmt.LabelColours(), p.LabelColour) {
		out.LabelColour = p.LabelColour
	}
	return out
}

// StatusLimit is one licence limit with its usage.
type StatusLimit struct {
	Key        string      `json:"key"`
	Label      string      `json:"label"`
	Module     string      `json:"module"`
	Limit      *int        `json:"limit"`
	Used       *int        `json:"used"`
	Over       bool        `json:"over"`
	Enforced   bool        `json:"enforced"`
	Flag       bool        `json:"flag"`
	External   bool        `json:"external"`
	ComingSoon bool        `json:"coming_soon,omitempty"`
	Parts      []LimitPart `json:"parts,omitempty"`
}

type LimitPart struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Used  int    `json:"used"`
}

// StatusPool is a pooled allowance that another service enforces; PatchMon only shows it.
type StatusPool struct {
	Key        string     `json:"key"`
	Label      string     `json:"label"`
	Module     string     `json:"module"`
	Included   *int       `json:"included"`
	Used       *int       `json:"used"`
	ResetAt    *time.Time `json:"reset_at"`
	ReportedAt *time.Time `json:"reported_at"`
	OverBy     int        `json:"over_by"`
	Unlimited  bool       `json:"unlimited"`
}

// StatusModule is one module row.
type StatusModule struct {
	Key   string      `json:"key"`
	Label string      `json:"label"`
	EE    bool        `json:"ee"`
	State ModuleState `json:"state"`
	From  []string    `json:"from"`
}

// Status is the GET /license/status body.
type Status struct {
	State        State           `json:"state"`
	Reason       *string         `json:"reason"`
	Trial        bool            `json:"trial"`
	Source       string          `json:"source"`
	Managed      bool            `json:"managed"`
	Flags        []string        `json:"flags"`
	Licence      *StatusLicence  `json:"licence"`
	DaysLeft     map[string]any  `json:"days_left"`
	Install      map[string]any  `json:"install"`
	Seats        map[string]any  `json:"seats"`
	Limits       []StatusLimit   `json:"limits"`
	Pools        []StatusPool    `json:"pools"`
	Modules      []StatusModule  `json:"modules"`
	Online       map[string]any  `json:"online"`
	PendingTrial map[string]any  `json:"pending_trial"`
	EnvFilePath  *string         `json:"env_file_path"`
	SupportTier  *string         `json:"support_tier"`
	Refused      *RefusedRenewal `json:"refused_renewal"`
	ProvidedBy   *string         `json:"provided_by"`
	Actions      map[string]any  `json:"actions"`
	// OfflineFiles is whether this build can verify offline licence files. It stays false where the platform runs the licence.
	OfflineFiles bool            `json:"offline_files"`
	Services     *StatusServices `json:"services"`

	CVEAPIKeySet bool `json:"cveapi_key_set"`
	CVEAPIURLSet bool `json:"cveapi_url_set"`
}

func daysUntil(t, now time.Time) *int {
	if t.IsZero() {
		return nil
	}
	d := int(math.Ceil(t.Sub(now).Hours() / 24))
	if d < 0 {
		d = 0
	}
	return &d
}

const macOSLimitKey = "macos"

type usageView struct {
	seats  int
	macs   int
	limits map[string]int
	alone  map[string]int
	soon   map[string]bool
}

func (s *Service) usageView(ctx context.Context) (usageView, error) {
	out := usageView{limits: map[string]int{}, alone: map[string]int{}, soon: map[string]bool{}}
	err := s.store.Read(ctx, func(tx store.SeatTx) error {
		n, err := tx.Seats(ctx)
		if err != nil {
			return err
		}
		out.seats = n
		for _, l := range registeredLimits() {
			if l.Running != nil {
				running, err := l.Running(ctx, tx)
				if err != nil {
					return err
				}
				out.soon[l.Key] = !running
			}
			if l.Usage == nil {
				continue
			}
			u, err := l.Usage(ctx, tx)
			if err != nil {
				return err
			}
			out.limits[l.Key] = u
			if l.Alone == nil {
				continue
			}
			if out.alone[l.Key], err = l.Alone.Usage(ctx, tx); err != nil {
				return err
			}
		}
		if u, ok := out.limits[macOSLimitKey]; ok {
			out.macs = u
			return nil
		}
		by, err := tx.PlatformCounts(ctx)
		if err != nil {
			return err
		}
		out.macs = by["darwin"]
		return nil
	})
	if err != nil {
		return out, err
	}
	elsewhere, err := s.KnownElsewhere(ctx)
	if err != nil {
		return out, err
	}
	out.seats += elsewhere.ActiveHosts30d
	out.macs += elsewhere.Limits[macOSLimitKey]
	for key := range out.limits {
		out.limits[key] += elsewhere.Limits[key]
	}
	for key := range out.alone {
		out.alone[key] += elsewhere.Alone[key]
	}
	return out, nil
}

// Status builds the Licence page status for the request's context.
func (s *Service) Status(ctx context.Context) (*Status, error) {
	if inWorkspace(ctx) {
		return nil, managedElsewhere()
	}
	now := s.now().UTC()
	st, err := s.store.State(ctx)
	if err != nil {
		return nil, err
	}
	id, err := s.installIdentity(ctx)
	if err != nil {
		return nil, err
	}
	e := s.Entitlements(ctx)
	v := e.Licence
	u, err := s.usageView(ctx)
	if err != nil {
		return nil, err
	}
	out := &Status{
		State:    v.State,
		Trial:    v.Trial(),
		Source:   st.Source,
		Managed:  s.cfg.AdminMode || st.Source == SourceProvisioned,
		Flags:    []string{},
		DaysLeft: map[string]any{"term": nil, "document": nil, "grace": nil},
		Install:  map[string]any{"install_id": id.InstallID},
		Limits:   []StatusLimit{},
		Modules:  []StatusModule{},
	}
	if hostctx.EntryFromContext(ctx) == nil {
		out.CVEAPIKeySet, out.CVEAPIURLSet = s.cfg.CVEAPIKeySet, s.cfg.CVEAPIURLSet
	}
	if v.Reason != "" {
		r := v.Reason
		out.Reason = &r
	}
	if v.Reason == ReasonClockRollback {
		out.Flags = append(out.Flags, "clock_rollback")
	}
	if v.Reason == "unknown_kid" {
		out.Flags = append(out.Flags, "upgrade_required")
	}
	if p := v.Payload; p != nil {
		out.Licence = statusLicence(v, st.LicenceKeyHint)
		out.DaysLeft["term"] = daysUntil(p.TermEnd, now)
		out.DaysLeft["document"] = daysUntil(p.Expires, now)
		if v.State == StateGrace {
			out.DaysLeft["grace"] = daysUntil(v.GraceEnds, now)
		}
	}
	over := e.MaxHosts != nil && u.seats > *e.MaxHosts
	out.Seats = map[string]any{
		"active_hosts_30d":   u.seats,
		"macos_agents":       u.macs,
		"max_hosts":          e.MaxHosts,
		"licence_max_hosts":  e.LicenceMaxHosts,
		"registry_max_hosts": e.RegistryMaxHosts,
		"over":               over,
	}
	rows, limitsOver := limitRows(e, u)
	out.Limits = rows
	over = over || limitsOver
	pools, err := s.store.PoolUsage(ctx)
	if err != nil {
		return nil, err
	}
	out.Pools = poolRows(e, pools)
	if over {
		out.Flags = append(out.Flags, "over_limit")
	}
	for _, m := range Catalogue() {
		from := e.From[m.Key]
		if from == nil {
			from = []string{}
		}
		out.Modules = append(out.Modules, StatusModule{Key: m.Key, Label: m.Label, EE: m.EE, State: e.Module(m.Key), From: from})
	}
	online := map[string]any{"enabled": s.cfg.OnlineAvailable(), "last_ok": st.LastRefreshOkAt, "next": st.NextRefreshAt, "last_error": nil, "notices": []Notice{}}
	_, lastError := splitRefreshError(st.LastRefreshError)
	if lastError != "" {
		online["last_error"] = lastError
		if st.LastRefreshOkAt == nil || now.Sub(*st.LastRefreshOkAt) > 7*24*time.Hour {
			out.Flags = append(out.Flags, "refresh_failing")
		}
	}
	if st.RefreshBlockedReason == blockedElsewhere {
		out.Flags = append(out.Flags, "bound_elsewhere")
	}
	if lastError == renewalUpgradeRequired {
		out.Flags = append(out.Flags, "upgrade_required")
	}
	var notices []Notice
	if len(st.ServerNotices) > 0 && json.Unmarshal(st.ServerNotices, &notices) == nil {
		online["notices"] = notices
	}
	if !s.platformRuns() {
		out.Services = s.cfg.services()
		out.OfflineFiles = offlineFiles(s.keyring)
	}
	out.Online = online
	pending := trialPending(st, now)
	if pending {
		out.PendingTrial = map[string]any{"email": st.TrialEmail, "expires_at": st.TrialRequestExpiresAt, "code_length": 6}
	}
	if s.cfg.File != "" {
		p := s.cfg.File
		out.EnvFilePath = &p
	}
	out.SupportTier = visibleSupportTier(st, v)
	out.Refused = refusedRenewal(st, v)
	out.ProvidedBy = providedBy(v)
	mutable := s.guardMutation(ctx) == nil && st.Source != SourceProvisioned
	onlineOK := mutable && s.cfg.OnlineAvailable()
	isOnline := st.Source == SourceOnline || st.Source == SourceProvisioned
	inFleet, err := s.heldByFleet(ctx, v)
	if err != nil {
		return out, err
	}
	out.Actions = map[string]any{
		"activate":     onlineOK,
		"trial":        onlineOK && v.State == StateUnlicensed && !pending,
		"upload":       mutable && !s.severalContexts(),
		"refresh":      onlineOK && isOnline,
		"release":      mutable && st.Source != SourceNone && !inFleet,
		"request_file": !s.severalContexts(),
	}
	return out, nil
}

func visibleSupportTier(st *store.LicenseState, v Verified) *string {
	t := supportTier(st.SupportTier)
	if t == "" || !v.Usable() {
		return nil
	}
	return &t
}

func (s *Service) SupportTier(ctx context.Context) (*string, error) {
	if inWorkspace(ctx) {
		return nil, nil
	}
	st, err := s.store.State(ctx)
	if err != nil {
		return nil, err
	}
	e, err := s.entitlementsStrict(ctx)
	if err != nil {
		return nil, err
	}
	return visibleSupportTier(st, e.Licence), nil
}

func trialPending(st *store.LicenseState, now time.Time) bool {
	return st.TrialRequestID != "" && st.TrialRequestExpiresAt != nil && st.TrialRequestExpiresAt.After(now)
}

// EntitlementsView is the GET /license/entitlements body.
type EntitlementsView struct {
	State     State                  `json:"state"`
	Trial     bool                   `json:"trial"`
	Modules   map[string]ModuleState `json:"modules"`
	Catalogue []ModuleInfo           `json:"catalogue"`
	Banner    map[string]string      `json:"banner"`
	Edition   string                 `json:"edition"`
	UI        map[string]string      `json:"ui"`
	Label     string                 `json:"label,omitempty"`
	Plan      string                 `json:"plan,omitempty"`
	Mode      string                 `json:"mode,omitempty"`
	LicenceID string                 `json:"licence_id,omitempty"`
	Cloud     bool                   `json:"cloud"`
	Provided  bool                   `json:"provided,omitempty"`
	// ManagedBy is set while an MSP looks after this server, whether or not it provides a licence. Such a server is offered nothing.
	ManagedBy *FleetHome `json:"managed_by,omitempty"`
	// HadClients is for staff who may see users. The way out of client logins stays on their pages without the module.
	HadClients bool `json:"had_clients,omitempty"`
	// OwnWorkspaces is for the same staff, on a server that can have workspaces.
	OwnWorkspaces bool `json:"own_workspaces,omitempty"`
	// OwnWorkspacesNeed is why a server with MSP Mode has no own workspaces: one of the Needs values.
	OwnWorkspacesNeed string `json:"own_workspaces_need,omitempty"`
	// HasWorkspaces is for the same staff, once this server has or had a workspace.
	HasWorkspaces bool `json:"has_workspaces,omitempty"`
}

// Values of EntitlementsView.OwnWorkspacesNeed.
const (
	NeedsRestart = "restart"
	NeedsOrigins = "cors_origin"
	NeedsLicence = "licence_ended"
	NeedsClock   = "clock"
)

// View builds the entitlements body; the banner is only computed for licence managers.
func (s *Service) View(ctx context.Context, withBanner bool) EntitlementsView {
	e := s.Entitlements(ctx)
	if inWorkspace(ctx) {
		return EntitlementsView{Modules: e.Modules, Catalogue: Catalogue(), Edition: edition(e), UI: uiFlags(e)}
	}
	out := EntitlementsView{State: e.Licence.State, Trial: e.Licence.Trial(), Modules: e.Modules, Catalogue: Catalogue(), Edition: edition(e), UI: uiFlags(e),
		Cloud: hostctx.EntryFromContext(ctx) != nil, Provided: e.Licence.Provided(), ManagedBy: s.managedBy(ctx, e.Licence)}
	if e.Licence.Usable() && e.Licence.Payload != nil {
		out.Label = e.Licence.Payload.Label
		out.Plan = e.Licence.Payload.Plan
		out.Mode = e.Licence.Payload.Mode
	}
	if withBanner {
		out.Banner = s.banner(ctx, e)
		if e.Licence.Payload != nil {
			out.LicenceID = e.Licence.Payload.LicenceID
		}
	}
	return out
}

func (s *Service) banner(ctx context.Context, e Entitlements) map[string]string {
	v := e.Licence
	if v.Reason != ReasonClockRollback {
		if b := s.providedRefusalBanner(ctx, v); b != nil {
			return b
		}
	}
	switch {
	case v.Reason == ReasonClockRollback:
		return map[string]string{"level": "danger", "message": "The server clock is behind the last licence check. If the clock is wrong, correct it. If it is right, a new licence fixes this. Nothing has been deleted."}
	case v.State == StateReadOnly:
		return map[string]string{"level": "danger", "message": "Your licence has ended. Licensed modules are read-only; nothing has been deleted and core features are unaffected."}
	case v.State == StateGrace:
		return map[string]string{"level": "warning", "message": fmt.Sprintf("Your licence expired on %s. Licensed modules keep working until %s.", v.Payload.Expires.Format("2 Jan 2006"), v.GraceEnds.Format("2 Jan 2006"))}
	case v.State == StateInvalid:
		return map[string]string{"level": "danger", "message": "The stored licence is not valid on this server. Open Settings, Licence."}
	}
	if e.MaxHosts == nil && len(e.Limits) == 0 {
		return nil
	}
	u, err := s.usageView(ctx)
	if err != nil {
		return nil
	}
	if e.MaxHosts != nil && u.seats > *e.MaxHosts {
		msg := fmt.Sprintf("%d hosts active in the last 30 days, licence allows %d.", u.seats, *e.MaxHosts)
		if e.OverLimit == "block" {
			msg += " New hosts cannot be added. Remove unused hosts or contact us to raise the limit."
		}
		return map[string]string{"level": "warning", "message": msg}
	}
	for _, l := range registeredLimits() {
		lim, ok := e.Limits[l.Key]
		used, uok := u.limits[l.Key]
		if ok && uok && used > lim && e.Module(l.Module) != ModuleAbsent {
			return map[string]string{"level": "warning", "message": fmt.Sprintf("%s: %d in use, licence allows %d.", l.Label, used, lim)}
		}
	}
	return nil
}

func limitParts(e Entitlements, u usageView, shared LimitInfo) []LimitPart {
	alone, ok := u.alone[shared.Key]
	if !ok {
		return nil
	}
	parts := []LimitPart{{Key: shared.Key, Label: shared.Alone.Label, Used: alone}}
	for _, l := range registeredLimits() {
		if l.Combined == nil || l.Combined.Key != shared.Key || e.Module(l.Module) == ModuleAbsent {
			continue
		}
		if n, ok := u.limits[l.Key]; ok {
			parts = append(parts, LimitPart{Key: l.Key, Label: l.Label, Used: n})
		}
	}
	if len(parts) == 1 {
		return nil
	}
	return parts
}

func onlineLicence(e Entitlements) bool {
	p := e.Licence.Payload
	return p != nil && p.Mode == licfmt.ModeOnline
}

func limitRows(e Entitlements, use usageView) ([]StatusLimit, bool) {
	rows := []StatusLimit{}
	over := false
	for _, l := range registeredLimits() {
		if l.Pooled || e.Module(l.Module) == ModuleAbsent {
			continue
		}
		if c := l.Combined; c != nil {
			if _, shared := e.Limits[c.Key]; shared {
				continue
			}
		}
		sl := StatusLimit{Key: l.Key, Label: l.Label, Module: l.Module, Enforced: l.External || (l.Usage != nil && l.Consumes != nil), Flag: l.Flag, External: l.External}
		if lim, ok := e.Limits[l.Key]; ok {
			sl.Limit = &lim
			sl.Parts = limitParts(e, use, l)
		}
		if l.Flag {
			sl.ComingSoon = l.Running != nil && sl.Limit != nil && *sl.Limit > 0 && (use.soon[l.Key] || !onlineLicence(e))
			rows = append(rows, sl)
			continue
		}
		if u, ok := use.limits[l.Key]; ok {
			sl.Used = &u
		}
		if u, ok := use.alone[l.Key]; ok && sl.Limit == nil {
			sl.Label, sl.Used = l.Alone.Label, &u
		}
		sl.Over = sl.Limit != nil && sl.Used != nil && *sl.Used > *sl.Limit
		over = over || sl.Over
		rows = append(rows, sl)
	}
	return rows, over
}

func poolRows(e Entitlements, reported map[string]store.PoolUsage) []StatusPool {
	rows := []StatusPool{}
	for _, l := range registeredLimits() {
		if !l.Pooled || e.Module(l.Module) == ModuleAbsent {
			continue
		}
		p := StatusPool{Key: l.Key, Label: l.Label, Module: l.Module}
		if lim, ok := e.Limits[l.Key]; ok {
			p.Included = &lim
		}
		if r, ok := reported[l.Key]; ok {
			used, at := r.Used, r.ReportedAt
			p.Used, p.ResetAt, p.ReportedAt = &used, r.ResetAt, &at
			if p.Included == nil {
				p.Included = r.Included
				p.Unlimited = r.Included == nil
			}
			if p.Included != nil && used > *p.Included {
				p.OverBy = used - *p.Included
			}
		}
		rows = append(rows, p)
	}
	return rows
}

func edition(e Entitlements) string {
	switch e.Licence.State {
	case StateActive, StateGrace, StateReadOnly:
	default:
		return "ce"
	}
	for _, m := range Catalogue() {
		if m.EE && e.Module(m.Key) != ModuleAbsent {
			return "pro"
		}
	}
	return "ce"
}
