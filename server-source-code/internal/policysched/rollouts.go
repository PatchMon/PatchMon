package policysched

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// DefaultRingWait is how long a ring may take to pass its gate when the ring sets no wait_minutes.
const DefaultRingWait = 2 * time.Hour

// Rollout and ring host statuses.
const (
	RolloutRunning   = "running"
	RolloutSoaking   = "soaking"
	RolloutHalted    = "halted"
	RolloutCompleted = "completed"
	RolloutCancelled = "cancelled"

	RingHostPending   = "pending"
	RingHostRunning   = "running"
	RingHostSucceeded = "succeeded"
	RingHostFailed    = "failed"
	RingHostSkipped   = "skipped"
)

const auditEventRolloutAdvanced = "rollout_advanced"

const maxEventItems = 200

// PackageSet holds the versions ring 1's hosts have installed, by platform (package manager, OS and
// major release) then package name.
type PackageSet map[string]map[string]string

// RingSnapshot is a ring's soak and wait as they were when the rollout started.
type RingSnapshot struct {
	Ordinal     int32  `json:"ordinal"`
	SoakMinutes int32  `json:"soak_minutes"`
	WaitMinutes *int32 `json:"wait_minutes"`
}

// Platform is the key a host's verified versions are kept under. A Proxmox host shares its Debian
// release's key, so it still follows a ring 1 made of Debian hosts.
func Platform(packageManager *string, osType, osVersion string) string {
	pm := ""
	if packageManager != nil {
		pm = *packageManager
	}
	if release, ok := store.ProxmoxDebianRelease(osType, osVersion); ok {
		return fmt.Sprintf("%s|debian gnu/linux|%d", pm, release)
	}
	return pm + "|" + strings.ToLower(strings.TrimSpace(osType)) + "|" + MajorRelease(osType, osVersion)
}

var (
	slesServicePack = regexp.MustCompile(`(?i)^(\d+)[- ]?SP(\d+)`)
	versionNumbers  = regexp.MustCompile(`(\d+)(?:\.(\d+))?(?:\.(\d+))?`)
	rollingDate     = regexp.MustCompile(`^\d{8}$`)
)

// MajorRelease is the part of an OS version that patching does not change, such as 9 for Rocky 9.3,
// 24.04 for Ubuntu 24.04.1, 3.20 for Alpine 3.20.3 and 15-sp5 for SLES 15-SP5.
func MajorRelease(osType, osVersion string) string {
	t := strings.ToLower(osType)
	v := strings.TrimSpace(osVersion)
	lv := strings.ToLower(v)
	switch {
	case lv == "" || lv == "unknown":
		return ""
	case lv == "rolling" || rollingDate.MatchString(lv) || strings.Contains(t, "tumbleweed") || strings.Contains(t, "slowroll") ||
		strings.Contains(t, "arch") || strings.Contains(t, "manjaro") || strings.Contains(t, "gentoo"):
		return "rolling"
	}
	if m := slesServicePack.FindStringSubmatch(v); m != nil {
		return m[1] + "-sp" + m[2]
	}
	m := versionNumbers.FindStringSubmatch(v)
	if m == nil {
		return lv
	}
	switch {
	case strings.Contains(t, "windows"):
		if strings.HasPrefix(lv, "server ") {
			return m[1]
		}
		if m[3] != "" {
			return m[1] + "." + m[2] + "." + m[3]
		}
	case m[2] != "" && (ubuntuLike(t) || strings.Contains(t, "alpine") || strings.Contains(t, "leap")):
		return m[1] + "." + m[2]
	}
	return m[1]
}

func ubuntuLike(osType string) bool {
	for _, n := range []string{"ubuntu", "pop!_os", "mint", "elementary", "zorin", "neon"} {
		if strings.Contains(osType, n) {
			return true
		}
	}
	return false
}

func (s *sweep) event(ctx context.Context, rolloutID, event string, hostID *string, detail map[string]any) {
	if err := insertEvent(context.WithoutCancel(ctx), s.q, rolloutID, event, hostID, detail); err != nil {
		s.log.Warn("policy scheduler: could not record a rollout event", "rollout_id", rolloutID, "event", event, "error", err)
	}
}

func insertEvent(ctx context.Context, q *db.Queries, rolloutID, event string, hostID *string, detail map[string]any) error {
	var raw []byte
	if detail != nil {
		raw, _ = json.Marshal(detail)
	}
	return q.InsertRolloutEvent(ctx, db.InsertRolloutEventParams{ID: uuid.NewString(), RolloutID: rolloutID, Event: event, HostID: hostID, Detail: raw})
}

// hostEvent records event for a host at most once per ring of the rollout.
func (s *sweep) hostEvent(ctx context.Context, r db.Rollout, hostID, event string, detail map[string]any) {
	seen, err := s.q.HasRolloutHostEvent(ctx, db.HasRolloutHostEventParams{RolloutID: r.ID, Event: event, HostID: &hostID, Ring: fmt.Sprint(r.CurrentRing)})
	if err != nil || seen {
		return
	}
	detail["ring"] = r.CurrentRing
	s.event(ctx, r.ID, event, &hostID, detail)
}

// startRollout starts a rollout when the policy's trigger fires and no rollout of it is active. The fire,
// the rollout and its hosts are written together, so a start that fails is tried again by the next sweep.
func (s *sweep) startRollout(ctx context.Context, rp *ringPolicy, updates map[string]db.ListHostUpdateFingerprintsRow) error {
	trigger, ref := "", ""
	var fireAt *time.Time
	var due []target
	switch {
	case rp.fireAt != nil:
		trigger, ref, fireAt = "recurring", rp.fireAt.UTC().Format(time.RFC3339), rp.fireAt
	case len(rp.available) > 0:
		for _, t := range rp.available {
			if fp := ringFingerprint(t, updates[t.row.HostID]); fp != "" && s.due(t.row, rp.id, fp) {
				due = append(due, t)
			}
		}
		if len(due) == 0 {
			return nil
		}
		trigger, ref = "on_available", due[0].row.HostID
	default:
		return nil
	}
	tx, err := s.d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := s.q.WithTx(tx)
	if fireAt != nil {
		n, err := q.InsertPolicyFire(ctx, db.InsertPolicyFireParams{PolicyID: rp.id, FireAt: pgtime.From(*fireAt)})
		if err != nil || n == 0 {
			return err
		}
	}
	active, err := q.GetActiveRolloutForPolicy(ctx, &rp.id)
	switch {
	case err == nil:
		reminder, err := s.haltReminder(ctx, q, active, fireAt != nil)
		if err != nil {
			return err
		}
		recorded := false
		if fireAt == nil {
			if recorded, err = q.HasRolloutEvent(ctx, db.HasRolloutEventParams{RolloutID: active.ID, Event: "trigger_skipped"}); err != nil {
				return err
			}
		}
		if !recorded {
			detail := map[string]any{"trigger": trigger}
			if fireAt != nil {
				detail["fire_at"] = ref
			}
			if err := insertEvent(ctx, q, active.ID, "trigger_skipped", nil, detail); err != nil {
				return err
			}
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		if reminder != "" && s.deps.RolloutHalted != nil {
			s.deps.RolloutHalted(context.WithoutCancel(ctx), active.ID, active.PolicyName, reminder)
		}
		if fireAt != nil {
			s.res.Fired++
			s.audit(ctx, map[string]any{"policy_id": rp.id, "trigger": trigger, "rollout_skipped": active.ID, "fire_at": ref})
		}
		return nil
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	rings, err := q.ListPolicyRings(ctx, rp.id)
	if err != nil {
		return err
	}
	snap := make([]RingSnapshot, 0, len(rings))
	for _, rg := range rings {
		snap = append(snap, RingSnapshot{Ordinal: rg.Ordinal, SoakMinutes: rg.SoakMinutes, WaitMinutes: rg.WaitMinutes})
	}
	snapJSON, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	id := uuid.NewString()
	n, err := q.StartRollout(ctx, db.StartRolloutParams{ID: id, PolicyID: &rp.id, PolicyName: rp.name, Trigger: &trigger, FireAt: pgtime.FromPtr(fireAt),
		TriggerRef: &ref, Now: pgtime.From(s.now), Rings: snapJSON})
	if err != nil || n == 0 {
		return err
	}
	if fireAt != nil {
		if err := q.SetPolicyFireRollout(ctx, db.SetPolicyFireRolloutParams{RolloutID: &id, PolicyID: rp.id, FireAt: pgtime.From(*fireAt)}); err != nil {
			return err
		}
	}
	for _, t := range due {
		fp := ringFingerprint(t, updates[t.row.HostID])
		if _, err := q.ClaimPolicyHostTrigger(ctx, db.ClaimPolicyHostTriggerParams{HostID: t.row.HostID, PolicyID: rp.id, Fingerprint: fp, Now: pgtime.From(s.now),
			SeenFingerprint: t.row.TriggerFingerprint, SeenAttemptedAt: t.row.TriggerAttemptedAt}); err != nil {
			return err
		}
	}
	members, err := q.ListRingTargetHosts(ctx, []string{rp.id})
	if err != nil {
		return err
	}
	placed := map[string]bool{}
	perRing := map[int32]int{}
	for _, m := range members {
		t, ok := rp.hosts[m.HostID]
		if !ok || placed[m.HostID] {
			continue
		}
		placed[m.HostID] = true
		status, detail := RingHostPending, (*string)(nil)
		if why := leftOut(t); why != "" {
			status, detail = RingHostSkipped, &why
		}
		ringID := m.RingID
		if err := q.InsertRolloutHost(ctx, db.InsertRolloutHostParams{ID: uuid.NewString(), RolloutID: id, RingOrdinal: m.Ordinal, RingID: &ringID,
			HostID: m.HostID, Status: status, Platform: nil, Detail: detail}); err != nil {
			return err
		}
		perRing[m.Ordinal]++
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if fireAt != nil {
		s.res.Fired++
	}
	counts := map[string]int{}
	for r, c := range perRing {
		counts[fmt.Sprint(r)] = c
	}
	s.event(ctx, id, "started", nil, map[string]any{"trigger": trigger, "trigger_ref": ref, "hosts_per_ring": counts, "hosts_not_in_a_ring": len(rp.hosts) - len(placed)})
	auditTrigger := trigger
	if trigger == "on_available" && rp.sched.Trigger != "" {
		auditTrigger = rp.sched.Trigger
	}
	s.audit(ctx, map[string]any{"policy_id": rp.id, "trigger": auditTrigger, "rollout_id": id, "host_count": len(placed), "fire_at": ref})
	return nil
}

// haltReminder is what to tell people again when a halted rollout keeps its policy from starting a new one,
// or empty when they were told within the last day. A daily window can open a few hours short of a day after
// the halt.
func (s *sweep) haltReminder(ctx context.Context, q *db.Queries, active db.Rollout, window bool) (string, error) {
	if active.Status != RolloutHalted {
		return "", nil
	}
	every := 24 * time.Hour
	if window {
		every = 20 * time.Hour
	}
	told, err := q.RolloutHaltToldSince(ctx, db.RolloutHaltToldSinceParams{RolloutID: active.ID, Since: s.now.Add(-every).Format(time.RFC3339)})
	if err != nil || told {
		return "", err
	}
	if err := insertEvent(ctx, q, active.ID, "halt_reminded", nil, map[string]any{"ring": active.CurrentRing, "at": s.now.Format(time.RFC3339)}); err != nil {
		return "", err
	}
	return strings.TrimSuffix(deref(active.HaltedReason), ".") + ". The rollout is still halted, so the policy did not start a new one. Resume or cancel the rollout.", nil
}

// leftOut is why a rollout does not patch the host, or empty.
func leftOut(t target) string {
	switch {
	case t.eff.Schedule.Trigger == "manual":
		return store.RolloutSkippedManual
	case t.row.HostStatus == "pending":
		return store.RolloutSkippedNeverReported
	}
	return ""
}

func ringFingerprint(t target, u db.ListHostUpdateFingerprintsRow) string {
	switch {
	case u.Updates == 0:
		return ""
	case !t.run.Security:
		return u.Fingerprint
	case u.SecurityUpdates > 0:
		return "security:" + u.SecurityFingerprint
	}
	return ""
}

// advanceRollouts moves every running or soaking rollout of this context one step.
func (s *sweep) advanceRollouts(ctx context.Context, ringed map[string]*ringPolicy, def *policy.Settings) error {
	if err := s.endRollouts(ctx, ringed, def); err != nil {
		s.log.Warn("policy scheduler: could not end the rollouts of a policy that no longer patches", "error", err)
		s.res.Failures++
	}
	if err := s.healDisconnected(ctx); err != nil {
		s.log.Warn("policy scheduler: could not recheck ring hosts whose agent disconnected", "error", err)
		s.res.Failures++
	}
	rollouts, err := s.q.ListProgressingRollouts(ctx)
	if err != nil {
		return err
	}
	for _, row := range rollouts {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r := store.RolloutWithoutSet(db.ListRolloutsForPolicyRow(row))
		var rp *ringPolicy
		if r.PolicyID != nil {
			rp = ringed[*r.PolicyID]
		}
		if err := s.advance(ctx, r, rp); err != nil {
			s.log.Warn("policy scheduler: could not advance a rollout", "rollout_id", r.ID, "error", err)
			s.res.Failures++
		}
	}
	return nil
}

// endRollouts cancels every rollout, halted ones too, whose policy was deleted, has the Manual trigger, or has
// no rings or no hosts any more.
func (s *sweep) endRollouts(ctx context.Context, ringed map[string]*ringPolicy, def *policy.Settings) error {
	active, err := s.q.ListActiveRollouts(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range active {
		why, err := s.policyStopped(ctx, r.PolicyID, ringed, def)
		if err == nil && why != "" {
			err = s.cancelRollout(ctx, r, why)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("rollout %s: %w", r.ID, err))
		}
	}
	return errors.Join(errs...)
}

// policyStopped is why a policy's rollouts end, or empty.
func (s *sweep) policyStopped(ctx context.Context, policyID *string, ringed map[string]*ringPolicy, def *policy.Settings) (string, error) {
	const deleted = "the policy was deleted"
	if policyID == nil {
		return deleted, nil
	}
	row, err := s.q.GetPolicySettings(ctx, *policyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return deleted, nil
	}
	if err != nil {
		return "", err
	}
	own, err := policy.Parse(row.Settings)
	if err != nil {
		return "", err
	}
	if policy.Combine(policy.HostLayers{Assigned: &own, Default: def}).Schedule.Trigger == "manual" {
		return "the policy's trigger was set to Manual", nil
	}
	if ringed[*policyID] != nil {
		return "", nil
	}
	rings, err := s.q.ListPolicyRings(ctx, *policyID)
	if err != nil {
		return "", err
	}
	if len(rings) == 0 {
		return "the policy has no rings any more", nil
	}
	return "no host follows the policy any more", nil
}

func (s *sweep) cancelRollout(ctx context.Context, r db.ListActiveRolloutsRow, why string) error {
	tx, err := s.d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := s.q.WithTx(tx)
	n, err := q.CancelRollout(ctx, db.CancelRolloutParams{ID: r.ID, Now: pgtime.From(s.now)})
	if err != nil || n == 0 {
		return err
	}
	detail := "the rollout ended: " + why
	skipped, err := q.SkipPendingRolloutHosts(ctx, db.SkipPendingRolloutHostsParams{RolloutID: r.ID, Detail: &detail})
	if err != nil {
		return err
	}
	if err := insertEvent(ctx, q, r.ID, "cancelled", nil, map[string]any{"ring": r.CurrentRing, "reason": why, "hosts_skipped": skipped}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.auditEvent(ctx, auditEventRolloutAdvanced, map[string]any{"rollout_id": r.ID, "policy_id": deref(r.PolicyID), "cancelled": why})
	return nil
}

// ringTiming is when the current ring may dispatch runs and when it halts for not passing its gate.
type ringTiming struct {
	// reached is set once the ring's turn has come, dispatch while the policy's schedule lets it create runs.
	reached     bool
	dispatch    bool
	runDeadline *time.Time
	halts       bool
	haltAt      time.Time
	wait        time.Duration
}

// timing: a recurring ring dispatches only in a window of its policy, a later ring in one that opened
// after the ring became current; its wait counts from that window. Other triggers dispatch at once.
func (s *sweep) timing(ctx context.Context, r db.Rollout, rp *ringPolicy) (ringTiming, error) {
	tm := ringTiming{wait: ringWait(r, s.liveRings(ctx, r))}
	started := s.now
	if r.RingStartedAt.Valid {
		started = r.RingStartedAt.Time
	}
	if rp == nil || rp.sched.Trigger != "recurring" {
		tm.reached, tm.dispatch, tm.halts, tm.haltAt = true, true, true, started.Add(tm.wait)
		return tm, nil
	}
	window := r.RingWindowAt
	at, open := policyWindow(rp, s.now)
	eligible := open && ((window.Valid && !at.Before(window.Time)) || (!window.Valid && !at.Before(started)))
	if eligible && (!window.Valid || at.After(window.Time)) {
		n, err := s.q.SetRolloutRingWindow(ctx, db.SetRolloutRingWindowParams{WindowAt: pgtime.From(at), ID: r.ID, Ring: r.CurrentRing})
		if err != nil {
			return tm, err
		}
		if n > 0 {
			window = pgtime.From(at)
		}
	}
	if eligible {
		end := at.Add(policy.WindowLength(rp.sched))
		tm.dispatch, tm.runDeadline = true, &end
	}
	if window.Valid {
		tm.reached, tm.halts, tm.haltAt = true, true, window.Time.Add(tm.wait)
		if started.After(window.Time) {
			tm.haltAt = started.Add(tm.wait)
		}
	}
	return tm, nil
}

// forHost is when a run for t may start: in the host's own window when it has one, else as the ring does.
func (tm ringTiming) forHost(t target, now time.Time) (bool, *time.Time) {
	if t.ownWindow == nil {
		return tm.dispatch, tm.runDeadline
	}
	at, open := policy.OpenWindow(t.eff.Schedule, now, t.ownWindow)
	end := at.Add(policy.WindowLength(t.eff.Schedule))
	return open && tm.reached, &end
}

// ownWindowOpenedSince reports whether t has a window of its own that opened after since.
func ownWindowOpenedSince(t target, since, now time.Time) bool {
	opened := false
	if t.ownWindow != nil {
		policy.EachWindowOccurrence(t.eff.Schedule, since, now.Add(time.Nanosecond), t.ownWindow, func(at time.Time) bool {
			opened = at.After(since)
			return !opened
		})
	}
	return opened
}

func (s *sweep) advance(ctx context.Context, r db.Rollout, rp *ringPolicy) error {
	if r.Status == RolloutSoaking {
		if r.SoakUntil.Valid && s.now.Before(r.SoakUntil.Time) {
			return nil
		}
		return s.nextRing(ctx, r, RolloutSoaking, nil, false)
	}
	if !r.RingStartedAt.Valid {
		if _, err := s.q.SetRolloutRingStarted(ctx, db.SetRolloutRingStartedParams{Now: pgtime.From(s.now), ID: r.ID, Ring: r.CurrentRing}); err != nil {
			return err
		}
		r.RingStartedAt = pgtime.From(s.now)
	}
	ring := r.CurrentRing
	rows, err := s.q.ListRolloutRingHosts(ctx, db.ListRolloutRingHostsParams{RolloutID: r.ID, RingOrdinal: &ring})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		last, err := s.q.MaxRolloutRing(ctx, r.ID)
		if err != nil {
			return err
		}
		if ring == 1 && last > ring {
			return s.halt(ctx, r, withoutSuccess(nil))
		}
		return s.nextRing(ctx, r, RolloutRunning, nil, false)
	}
	tm, err := s.timing(ctx, r, rp)
	if err != nil {
		return err
	}
	var hosts map[string]target
	if rp != nil {
		hosts = rp.hosts
	}
	var set PackageSet
	if ring > 1 {
		raw, err := s.q.GetRolloutPackageSet(ctx, r.ID)
		if err != nil {
			return err
		}
		_ = json.Unmarshal(raw, &set)
	}
	batch := batchID("rollout", r.ID+"|"+fmt.Sprint(ring), time.Time{})
	room := -1
	made := 0
	var failed, waiting []string
	done, forWindow, overdue := 0, 0, 0
	reasons := make(map[string]string, len(rows))
	for _, h := range rows {
		hostID := h.HostID
		t, inPolicy := hosts[hostID]
		wait := func(text string) {
			waiting = append(waiting, h.HostName+": "+text)
			reasons[h.ID] = text
			if text != waitingOwnWindow && !ownWindowOpenedSince(t, s.now.Add(-tm.wait), s.now) {
				overdue++
			}
		}
		if h.RunID != "" && h.PatchRunID != nil && h.RunID != *h.PatchRunID {
			if _, err := s.q.SetRolloutHostRun(ctx, db.SetRolloutHostRunParams{RunID: &h.RunID, ID: h.ID, FromRunID: h.PatchRunID}); err != nil {
				return err
			}
		}
		rebootPolicy := ""
		if inPolicy {
			rebootPolicy = t.run.RebootPolicy
		}
		switch h.Status {
		case RingHostSkipped:
			done++
			continue
		case RingHostFailed:
			failed = append(failed, fmt.Sprintf("%s: %s", h.HostName, deref(h.Detail)))
			continue
		case RingHostSucceeded:
			// recordWaiting leaves no reason on a host that has passed the gate; it does not have to pass again.
			if h.WaitingReason == nil {
				done++
				continue
			}
			ok, why, err := s.settled(ctx, r, h, rebootPolicy)
			if err != nil {
				return err
			}
			switch {
			case ok:
				done++
			case why.failed:
				failed = append(failed, h.HostName+": "+why.text)
			default:
				wait(why.text)
			}
			continue
		}
		if h.Status == RingHostRunning && h.RunStatus != "" {
			switch h.RunStatus {
			case "completed":
				if _, err := s.q.SetRolloutHostStatus(ctx, db.SetRolloutHostStatusParams{ID: h.ID, Status: RingHostSucceeded, FromStatus: RingHostRunning}); err != nil {
					return err
				}
				ok, why, err := s.settled(ctx, r, h, rebootPolicy)
				if err != nil {
					return err
				}
				switch {
				case ok:
					done++
				case why.failed:
					failed = append(failed, h.HostName+": "+why.text)
				default:
					wait(why.text)
				}
			case "timed_out":
				if h.RunError != store.WindowClosedMessage || rp == nil || (rp.sched.Trigger != "recurring" && t.ownWindow == nil) {
					d := "patch run timed_out"
					if _, err := s.q.SetRolloutHostStatus(ctx, db.SetRolloutHostStatusParams{ID: h.ID, Status: RingHostFailed, FromStatus: RingHostRunning, Detail: &d}); err != nil {
						return err
					}
					failed = append(failed, h.HostName+": "+d)
					break
				}
				if _, err := s.q.RequeueRolloutHost(ctx, db.RequeueRolloutHostParams{ID: h.ID, PatchRunID: h.PatchRunID}); err != nil {
					return err
				}
				if t.ownWindow != nil {
					wait(waitingOwnWindow)
					break
				}
				forWindow++
				wait("the window closed before its run started; waiting for the next window")
			case "agent_disconnected":
				if !s.online(h.ApiID) || !h.ReportedSince || !s.reportedSinceConnect(h) {
					wait("the agent disconnected during the run; waiting for it to reconnect and report")
					break
				}
				d := agentDisconnectedDetail
				if _, err := s.q.SetRolloutHostStatus(ctx, db.SetRolloutHostStatusParams{ID: h.ID, Status: RingHostFailed, FromStatus: RingHostRunning, Detail: &d}); err != nil {
					return err
				}
				failed = append(failed, h.HostName+": "+d)
			case "failed", "cancelled", "skipped", "declined":
				if h.RunError == store.ManualTriggerMessage {
					if err := s.skip(ctx, r, h, store.RolloutSkippedManual); err != nil {
						return err
					}
					done++
					break
				}
				d := "patch run " + h.RunStatus
				if _, err := s.q.SetRolloutHostStatus(ctx, db.SetRolloutHostStatusParams{ID: h.ID, Status: RingHostFailed, FromStatus: RingHostRunning, Detail: &d}); err != nil {
					return err
				}
				failed = append(failed, h.HostName+": "+d)
			default:
				wait("patch run " + h.RunStatus)
			}
			continue
		}
		why := store.RolloutSkippedOtherPolicy
		if inPolicy {
			why = leftOut(t)
		}
		if why != "" {
			if err := s.skip(ctx, r, h, why); err != nil {
				return err
			}
			done++
			continue
		}
		dispatch, deadline := tm.forHost(t, s.now)
		if !dispatch && t.ownWindow != nil && tm.reached {
			wait(waitingOwnWindow)
			continue
		}
		if !dispatch {
			forWindow++
			wait("waiting for the policy's next window")
			continue
		}
		if room < 0 {
			if room, err = s.budget(ctx, batch, rp.sched); err != nil {
				return err
			}
		}
		if made >= room {
			wait("waiting for a slot in the ring's batch")
			continue
		}
		outcome, err := s.ringRun(ctx, r, h, t, set, batch, made, deadline)
		if err != nil {
			return err
		}
		switch outcome {
		case ringRunCreated:
			made++
			wait("patch run queued")
		case ringRunDone:
			done++
		case ringRunFailed:
			failed = append(failed, h.HostName+": refused")
		default:
			if why := s.notReady[hostID]; why != nil {
				wait(why.Reason)
				break
			}
			wait("waiting to start")
		}
	}
	s.recordWaiting(ctx, r.ID, rows, reasons)
	switch {
	case len(failed) > 0:
		return s.halt(ctx, r, "a host in ring "+fmt.Sprint(ring)+" failed: "+strings.Join(failed, "; "))
	case done == len(rows):
		return s.ringPassed(ctx, r)
	case tm.halts && !s.now.Before(tm.haltAt) && forWindow == 0 && overdue > 0:
		sort.Strings(waiting)
		return s.halt(ctx, r, store.RingTimeoutHaltReason(ring, tm.wait.String(), restartSummary(waiting)+strings.Join(waiting, "; ")))
	}
	return nil
}

const waitingOwnWindow = "waiting for the host's own window"

func (s *sweep) skip(ctx context.Context, r db.Rollout, h db.ListRolloutRingHostsRow, why string) error {
	if _, err := s.q.SetRolloutHostStatus(ctx, db.SetRolloutHostStatusParams{ID: h.ID, Status: RingHostSkipped, FromStatus: h.Status, Detail: &why}); err != nil {
		return err
	}
	s.event(ctx, r.ID, "host_skipped", &h.HostID, map[string]any{"reason": why, "ring": r.CurrentRing})
	return nil
}

func (s *sweep) recordWaiting(ctx context.Context, rolloutID string, rows []db.ListRolloutRingHostsRow, reasons map[string]string) {
	ids := make([]string, 0, len(rows))
	texts := make([]string, 0, len(rows))
	for _, h := range rows {
		ids = append(ids, h.ID)
		texts = append(texts, reasons[h.ID])
	}
	if err := s.q.SetRolloutHostWaitingReasons(ctx, db.SetRolloutHostWaitingReasonsParams{Ids: ids, Reasons: texts}); err != nil {
		s.log.Warn("policy scheduler: could not record why ring hosts are waiting", "rollout_id", rolloutID, "error", err)
	}
}

func policyWindow(rp *ringPolicy, now time.Time) (time.Time, bool) {
	return policy.OpenWindow(rp.sched, now, rp.loc)
}

func (s *sweep) liveRings(ctx context.Context, r db.Rollout) []RingSnapshot {
	var snap []RingSnapshot
	if len(r.Rings) > 0 && json.Unmarshal(r.Rings, &snap) == nil {
		return snap
	}
	if r.PolicyID == nil {
		return nil
	}
	rings, err := s.q.ListPolicyRings(ctx, *r.PolicyID)
	if err != nil {
		return nil
	}
	for _, rg := range rings {
		snap = append(snap, RingSnapshot{Ordinal: rg.Ordinal, SoakMinutes: rg.SoakMinutes, WaitMinutes: rg.WaitMinutes})
	}
	return snap
}

func ringWait(r db.Rollout, rings []RingSnapshot) time.Duration {
	for _, rg := range rings {
		if rg.Ordinal == r.CurrentRing && rg.WaitMinutes != nil && *rg.WaitMinutes > 0 {
			return time.Duration(*rg.WaitMinutes) * time.Minute
		}
	}
	return DefaultRingWait
}

func ringSoak(r db.Rollout, rings []RingSnapshot) time.Duration {
	for _, rg := range rings {
		if rg.Ordinal == r.CurrentRing {
			return time.Duration(rg.SoakMinutes) * time.Minute
		}
	}
	return 0
}

type unsettled struct {
	text   string
	failed bool
}

// settled reports whether a host that finished its run lets the next ring start; a later ring's host
// whose reported versions differ from the planned ones fails.
func (s *sweep) settled(ctx context.Context, r db.Rollout, h db.ListRolloutRingHostsRow, rebootPolicy string) (bool, unsettled, error) {
	if why := s.gate(h, rebootPolicy); why != "" {
		return false, unsettled{text: why}, nil
	}
	bad, err := s.verifyInstalled(ctx, r, h)
	if err != nil || bad == "" {
		return err == nil, unsettled{}, err
	}
	if _, err := s.q.SetRolloutHostStatus(ctx, db.SetRolloutHostStatusParams{ID: h.ID, Status: RingHostFailed, FromStatus: RingHostSucceeded, Detail: &bad}); err != nil {
		return false, unsettled{}, err
	}
	return false, unsettled{text: bad, failed: true}, nil
}

// gate returns why a host that finished its run does not yet let the next ring start, or empty.
func (s *sweep) gate(h db.ListRolloutRingHostsRow, rebootPolicy string) string {
	if h.RunID == "" {
		return ""
	}
	switch {
	case !s.online(h.ApiID):
		return "offline"
	case h.AwaitingReport || !h.ReportedSince:
		return "no inventory report since its patch run"
	case h.LastRebootStatus == "failed" || h.LastRebootStatus == "timed_out":
		return "a reboot failed"
	case h.RebootActive:
		return "a reboot is pending"
	case h.RebootPending:
		return restartPendingText
	case h.NeedsReboot && rebootPolicy != "" && rebootPolicy != store.RebootPolicyNever:
		return "a reboot is pending"
	}
	return ""
}

// verifyInstalled compares a later ring's reported versions with the ones its run was to install, and
// returns what differs, or empty.
func (s *sweep) verifyInstalled(ctx context.Context, r db.Rollout, h db.ListRolloutRingHostsRow) (string, error) {
	if r.CurrentRing < 2 || h.RunID == "" || len(h.Planned) == 0 {
		return "", nil
	}
	planned := map[string]string{}
	if err := json.Unmarshal(h.Planned, &planned); err != nil || len(planned) == 0 {
		return "", nil
	}
	bad, err := verifyRunUpdates(ctx, s.q, h.RunID, planned)
	if err != nil {
		return "", err
	}
	var sent []string
	if len(h.RunPackageNames) == 0 || json.Unmarshal(h.RunPackageNames, &sent) != nil {
		for n := range planned {
			sent = append(sent, n)
		}
	}
	var names, winget []string
	for _, n := range sent {
		if planned[n] != "" && !strings.HasPrefix(n, wuaKeyPrefix) && !strings.HasPrefix(n, softwareUpdateKeyPrefix) && !strings.HasPrefix(n, wingetKeyPrefix) {
			names = append(names, n)
		}
	}
	for k := range planned {
		if strings.HasPrefix(k, wingetKeyPrefix) {
			winget = append(winget, strings.TrimPrefix(k, wingetKeyPrefix))
		}
	}
	if len(names) == 0 && len(winget) == 0 {
		if len(bad) == 0 {
			return "", nil
		}
		return "the reported versions differ from the verified ones: " + strings.Join(bad, "; "), nil
	}
	have := map[string][]string{}
	if len(names) > 0 {
		rows, err := s.q.ListHostPackageVersions(ctx, db.ListHostPackageVersionsParams{HostID: h.HostID, Names: names})
		if err != nil {
			return "", err
		}
		for _, p := range rows {
			have[p.Name] = append(have[p.Name], p.CurrentVersion)
		}
	}
	if len(winget) > 0 {
		rows, err := s.q.ListHostWingetVersions(ctx, db.ListHostWingetVersionsParams{HostID: h.HostID, WingetIds: winget})
		if err != nil {
			return "", err
		}
		for _, p := range rows {
			k := wingetKeyPrefix + p.WingetID
			have[k] = append(have[k], p.CurrentVersion)
		}
		for _, id := range winget {
			names = append(names, wingetKeyPrefix+id)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		switch got := have[n]; {
		case len(got) == 0:
			bad = append(bad, fmt.Sprintf("%s is not installed (verified %s)", n, planned[n]))
		case !contains(got, planned[n]):
			bad = append(bad, fmt.Sprintf("%s %s installed instead of the verified %s", n, strings.Join(got, ", "), planned[n]))
		}
	}
	if len(bad) == 0 {
		return "", nil
	}
	return "the reported versions differ from the verified ones: " + strings.Join(bad, "; "), nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (s *sweep) hasCapability(apiID, capability string) bool {
	if s.deps.HostCapability != nil {
		return s.deps.HostCapability(apiID, s.contextHost, capability)
	}
	return true
}

func (s *sweep) online(apiID string) bool {
	if s.deps.HostOnline != nil {
		return s.deps.HostOnline(apiID, s.contextHost)
	}
	return true
}

type ringRunOutcome int

const (
	ringRunWaiting ringRunOutcome = iota
	ringRunCreated
	ringRunDone
	ringRunFailed
)

// structuralRefusal is why a host can never take a later ring's selected-package run, or empty.
func structuralRefusal(h db.ListRolloutRingHostsRow) string {
	switch {
	case store.RefusesSelectedPatch(h.PackageManager, "patch_package"):
		return store.PacmanSelectedPatchUnsupported
	case store.ZypperRolling(h.PackageManager, h.OsType):
		return "Rolling openSUSE releases are only updated with zypper dist-upgrade, so a later ring cannot install selected versions on this host."
	case store.ZypperTransactional(h.PackageManager, h.OsType):
		return "This host is updated with transactional-update, which PatchMon does not run yet."
	}
	return ""
}

// ringRun claims a ring host and creates its run. Ring 1 patches as the policy says; later rings install
// only the versions ring 1's hosts on the same platform have installed, and only where the host is offered
// exactly that version.
func (s *sweep) ringRun(ctx context.Context, r db.Rollout, h db.ListRolloutRingHostsRow, t target, set PackageSet, batch string, offset int, deadline *time.Time) (ringRunOutcome, error) {
	hostID := h.HostID
	platform := Platform(h.PackageManager, h.OsType, h.OsVersion)
	run := t.run
	run.RunID, run.RolloutID, run.Ring, run.RolloutHostID, run.BatchID = uuid.NewString(), r.ID, int(r.CurrentRing), h.ID, batch
	run.RequestedBy = r.RingRequestedBy
	run.Stagger = time.Duration(offset) * time.Duration(t.eff.Schedule.StaggerSeconds) * time.Second
	if deadline != nil {
		if !s.now.Add(run.Stagger).Before(*deadline) {
			return ringRunWaiting, nil
		}
		run.Deadline, run.DispatchWait, run.Delay = deadline, 0, 0
	}
	if r.CurrentRing > 1 {
		if why := structuralRefusal(h); why != "" {
			return s.finishWithout(ctx, r, h, RingHostSkipped, "host_skipped", why, platform)
		}
	}
	pending, err := s.q.ListHostPendingPackages(ctx, hostID)
	if err != nil {
		return ringRunWaiting, err
	}
	allowMajor := t.eff.Schedule.AllowMajorOSUpgrade
	var plan *ringPlan
	unverified := 0
	if r.CurrentRing == 1 {
		plan = planFirstRing(pending, run.Security, allowMajor, h.OsVersion)
		if len(plan.majorHeld) > 0 {
			s.hostEvent(ctx, r, hostID, "major_upgrade_excluded", map[string]any{"packages": plan.majorHeld[:min(len(plan.majorHeld), maxEventItems)], "count": len(plan.majorHeld)})
		}
		if plan.firstRingFiltered {
			names := make(map[string]string, len(plan.names))
			for _, n := range plan.names {
				names[n] = n
			}
			if dropped := plan.capNames(names); dropped > 0 {
				s.hostEvent(ctx, r, hostID, "packages_capped", map[string]any{"remaining": dropped})
			}
			run.Packages = plan.names
		}
	} else {
		verified, ok := set[platform]
		if !ok {
			return s.finishWithout(ctx, r, h, RingHostSkipped, "host_skipped", "no host on this platform passed ring 1, so it has no verified versions", platform)
		}
		if hasMacOSUpdates(pending) && !s.online(h.ApiID) {
			return ringRunWaiting, nil
		}
		plan = planLaterRing(pending, verified, run.Security, allowMajor, s.hasCapability(h.ApiID, CapabilityMacOSConfirmedUpdates), h.PackageManager, h.OsVersion)
		held := plan.held
		if len(held) > 0 {
			s.hostEvent(ctx, r, hostID, "versions_held", map[string]any{"held": held[:min(len(held), maxEventItems)], "count": len(held)})
		}
		if len(plan.majorHeld) > 0 {
			s.hostEvent(ctx, r, hostID, "major_upgrade_excluded", map[string]any{"packages": plan.majorHeld[:min(len(plan.majorHeld), maxEventItems)], "count": len(plan.majorHeld)})
		}
		if len(plan.notVerified) > 0 {
			s.hostEvent(ctx, r, hostID, "not_verified", map[string]any{"packages": plan.notVerified[:min(len(plan.notVerified), maxEventItems)], "count": len(plan.notVerified)})
		}
		if len(plan.names) == 0 && len(held)+len(plan.majorHeld)+len(plan.notVerified) == 0 && len(plan.unverifiable) > 0 {
			return s.finishWithout(ctx, r, h, RingHostSkipped, "host_unverifiable", unverifiableReason(len(plan.unverifiable)), platform)
		}
		if len(plan.unverifiable) > 0 {
			s.hostEvent(ctx, r, hostID, "unverifiable", map[string]any{"packages": plan.unverifiable[:min(len(plan.unverifiable), maxEventItems)], "count": len(plan.unverifiable)})
		}
		unverified = len(held) + len(plan.majorHeld) + len(plan.notVerified) + len(plan.unverifiable)
		if dropped := plan.capNames(planKeys(pending)); dropped > 0 {
			s.hostEvent(ctx, r, hostID, "packages_capped", map[string]any{"remaining": dropped})
		}
		run.Packages = plan.names
		run.PackageVersions = plan.versions
	}
	planned := plan.planned
	if len(planned) == 0 {
		if unverified > 0 {
			return s.finishWithout(ctx, r, h, RingHostSucceeded, "host_nothing_verified",
				fmt.Sprintf("succeeded, nothing verified: none of the %d offered updates has a version ring 1 verified", unverified), platform)
		}
		return s.finishWithout(ctx, r, h, RingHostSucceeded, "host_succeeded", "nothing to install", platform)
	}
	plannedJSON, _ := json.Marshal(planned)
	claimed, err := s.q.ClaimRolloutHost(ctx, db.ClaimRolloutHostParams{ID: h.ID, PatchRunID: &run.RunID, Planned: plannedJSON, Platform: &platform, StaleSeconds: ClaimStale.Seconds()})
	if err != nil || claimed == 0 {
		return ringRunWaiting, err
	}
	skippedStructurally := false
	switch s.create(ctx, run, func(c context.Context) {
		if err := s.q.ReleaseRolloutHost(c, db.ReleaseRolloutHostParams{ID: h.ID, PatchRunID: &run.RunID}); err != nil {
			s.log.Warn("policy scheduler: could not release a ring host claim", "host_id", hostID, "error", err)
		}
	}, func(c context.Context, re *RefusedError) {
		status, d := RingHostFailed, "refused: "+re.Reason
		if re.Structural && r.CurrentRing > 1 {
			status, d, skippedStructurally = RingHostSkipped, re.Reason, true
		}
		if _, err := s.q.SetRolloutHostStatus(c, db.SetRolloutHostStatusParams{ID: h.ID, Status: status, FromStatus: RingHostRunning, Detail: &d}); err != nil {
			s.log.Warn("policy scheduler: could not record a ring host refusal", "host_id", hostID, "error", err)
		}
		if skippedStructurally {
			s.event(c, r.ID, "host_skipped", &hostID, map[string]any{"reason": d, "ring": r.CurrentRing})
		}
	}) {
	case created:
		return ringRunCreated, nil
	case refused:
		if skippedStructurally {
			return ringRunDone, nil
		}
		return ringRunFailed, nil
	}
	if why := s.notReady[hostID]; why != nil && !why.Waits {
		return s.finishWithout(ctx, r, h, RingHostSkipped, "host_skipped", why.Reason, platform)
	}
	return ringRunWaiting, nil
}

func unverifiableReason(n int) string {
	return fmt.Sprintf("cannot be verified across rings: its %d pending updates have no update identity or are browse-only", n)
}

func (s *sweep) finishWithout(ctx context.Context, r db.Rollout, h db.ListRolloutRingHostsRow, status, event, detail, platform string) (ringRunOutcome, error) {
	n, err := s.q.SetRolloutHostStatus(ctx, db.SetRolloutHostStatusParams{ID: h.ID, Status: status, FromStatus: h.Status, Detail: &detail, Platform: &platform})
	if err != nil || n == 0 {
		return ringRunWaiting, err
	}
	hostID := h.HostID
	s.event(ctx, r.ID, event, &hostID, map[string]any{"reason": detail, "ring": r.CurrentRing})
	return ringRunDone, nil
}

// ringPassed soaks before the next ring, or completes the rollout after the last one. Ring 1 records the
// versions its hosts have installed, and halts when none succeeded and later rings need them.
func (s *sweep) ringPassed(ctx context.Context, r db.Rollout) error {
	ring := r.CurrentRing
	last, err := s.q.MaxRolloutRing(ctx, r.ID)
	if err != nil {
		return err
	}
	var setJSON []byte
	if ring == 1 {
		rows, err := s.q.ListRolloutRingHosts(ctx, db.ListRolloutRingHostsParams{RolloutID: r.ID, RingOrdinal: &ring})
		if err != nil {
			return err
		}
		if why := withoutSuccess(rows); why != "" && ring < last {
			return s.halt(ctx, r, why)
		}
		set, err := s.packageSet(ctx, r, rows)
		if err != nil {
			return err
		}
		setJSON, _ = json.Marshal(set)
	}
	soak := ringSoak(r, s.liveRings(ctx, r))
	if r.CurrentRing >= last || soak <= 0 {
		return s.nextRing(ctx, r, RolloutRunning, setJSON, true)
	}
	until := s.now.Add(soak)
	n, err := s.q.SoakRollout(ctx, db.SoakRolloutParams{ID: r.ID, Ring: r.CurrentRing, SoakUntil: pgtime.From(until), PackageSet: setJSON})
	if err != nil || n == 0 {
		return err
	}
	s.event(ctx, r.ID, "ring_passed", nil, map[string]any{"ring": r.CurrentRing})
	s.event(ctx, r.ID, "soaking", nil, map[string]any{"ring": r.CurrentRing, "until": until.UTC().Format(time.RFC3339)})
	return nil
}

const (
	noVerifiedVersions = ", so the later rings have no verified versions to install. This policy patches nothing until you act. "
	maxNamedHosts      = 5
)

// withoutSuccess says why a finished ring 1 has no host that succeeded and what to do, or is empty when one did.
func withoutSuccess(rows []db.ListRolloutRingHostsRow) string {
	if len(rows) == 0 {
		return "ring 1 has no hosts" + noVerifiedVersions + "Add a host of this policy to ring 1 and choose Resume, or cancel the rollout."
	}
	names, whys := make([]string, 0, len(rows)), make([]string, 0, len(rows))
	manual := true
	for _, h := range rows {
		if h.Status == RingHostSucceeded {
			return ""
		}
		manual = manual && deref(h.Detail) == store.RolloutSkippedManual
		names = append(names, h.HostName)
		whys = append(whys, h.HostName+": "+deref(h.Detail))
	}
	if manual {
		return "every host in ring 1 is set to Manual" + noVerifiedVersions + "Set the trigger of " + firstFew(names, ", ") +
			" back and choose Resume, or cancel the rollout and change ring 1."
	}
	return "no host in ring 1 succeeded (" + firstFew(whys, "; ") + ")" + noVerifiedVersions +
		"Put a host that can be patched into ring 1 and choose Resume, or cancel the rollout."
}

func firstFew(list []string, sep string) string {
	if more := len(list) - maxNamedHosts; more > 0 {
		return strings.Join(list[:maxNamedHosts], sep) + " and " + fmt.Sprint(more) + " more"
	}
	return strings.Join(list, sep)
}

// nextRing starts the next ring, or completes the rollout after the last one; passed records that the
// current ring passed its gate.
func (s *sweep) nextRing(ctx context.Context, r db.Rollout, from string, setJSON []byte, passed bool) error {
	last, err := s.q.MaxRolloutRing(ctx, r.ID)
	if err != nil {
		return err
	}
	var n int64
	if r.CurrentRing >= last {
		n, err = s.q.CompleteRollout(ctx, db.CompleteRolloutParams{ID: r.ID, Ring: r.CurrentRing, Now: pgtime.From(s.now), FromStatuses: []string{from}})
	} else {
		n, err = s.q.AdvanceRollout(ctx, db.AdvanceRolloutParams{ID: r.ID, Ring: r.CurrentRing, Now: pgtime.From(s.now), FromStatuses: []string{from}, PackageSet: setJSON})
	}
	if err != nil || n == 0 {
		return err
	}
	if passed {
		s.event(ctx, r.ID, "ring_passed", nil, map[string]any{"ring": r.CurrentRing})
	}
	meta := map[string]any{"rollout_id": r.ID, "policy_id": deref(r.PolicyID), "from_ring": r.CurrentRing}
	if r.CurrentRing >= last {
		s.event(ctx, r.ID, "completed", nil, nil)
		meta["completed"] = true
	} else {
		s.event(ctx, r.ID, "ring_started", nil, map[string]any{"ring": r.CurrentRing + 1})
		meta["ring_started"] = r.CurrentRing + 1
	}
	s.auditEvent(ctx, auditEventRolloutAdvanced, meta)
	return nil
}

func (s *sweep) halt(ctx context.Context, r db.Rollout, reason string) error {
	if len(reason) > 2000 {
		reason = strings.ToValidUTF8(reason[:2000], "")
	}
	n, err := s.q.HaltRollout(ctx, db.HaltRolloutParams{ID: r.ID, Ring: r.CurrentRing, Reason: &reason})
	if err != nil || n == 0 {
		return err
	}
	s.event(ctx, r.ID, "halted", nil, map[string]any{"ring": r.CurrentRing, "reason": reason, "at": s.now.Format(time.RFC3339)})
	s.audit(ctx, map[string]any{"rollout_id": r.ID, "policy_id": deref(r.PolicyID), "halted": reason})
	if s.deps.RolloutHalted != nil {
		s.deps.RolloutHalted(context.WithoutCancel(ctx), r.ID, r.PolicyName, reason)
	}
	return nil
}

func (s *sweep) packageSet(ctx context.Context, r db.Rollout, rows []db.ListRolloutRingHostsRow) (PackageSet, error) {
	set, conflicts, err := BuildPackageSet(ctx, s.q, rows)
	if err == nil && len(conflicts) > 0 {
		s.event(ctx, r.ID, "package_set_conflict", nil, map[string]any{"packages": conflicts[:min(len(conflicts), maxEventItems)], "count": len(conflicts)})
	}
	return set, err
}

// BuildPackageSet collects, per platform recorded before each run, the versions ring 1's succeeded hosts
// have installed. A version two hosts of one platform disagree on is left out and returned as a conflict.
func BuildPackageSet(ctx context.Context, q *db.Queries, rows []db.ListRolloutRingHostsRow) (PackageSet, []string, error) {
	set := PackageSet{}
	var conflicts []string
	dropped := map[string]map[string]bool{}
	for _, h := range rows {
		if h.Status != RingHostSucceeded {
			continue
		}
		key := deref(h.Platform)
		if key == "" {
			key = Platform(h.PackageManager, h.OsType, h.OsVersion)
		}
		installed, err := q.ListHostInstalledVersions(ctx, h.HostID)
		if err != nil {
			return nil, nil, err
		}
		if set[key] == nil {
			set[key], dropped[key] = map[string]string{}, map[string]bool{}
		}
		put := func(name, version string) {
			if dropped[key][name] {
				return
			}
			if v, ok := set[key][name]; ok && v != version {
				delete(set[key], name)
				dropped[key][name] = true
				conflicts = append(conflicts, fmt.Sprintf("%s %s: %s or %s", key, name, v, version))
				return
			}
			set[key][name] = version
		}
		for _, p := range installed {
			put(p.Name, p.CurrentVersion)
			if p.WingetID != "" {
				put(packageKey(p.Name, p.WingetID), p.CurrentVersion)
			}
		}
		if h.RunID != "" {
			planned := map[string]string{}
			_ = json.Unmarshal(h.Planned, &planned)
			updates, err := verifiedRunUpdates(ctx, q, h.RunID, planned)
			if err != nil {
				return nil, nil, err
			}
			for k, v := range updates {
				put(k, v)
			}
		}
	}
	sort.Strings(conflicts)
	return set, conflicts, nil
}

// restartPendingText is why a host whose patch run needs a restart holds its ring, whatever the reboot policy.
const restartPendingText = "waiting for a reboot to finish installing its updates"

// restartSummary leads a timeout halt with how many hosts only need a restart, and what to do about it.
func restartSummary(waiting []string) string {
	n := 0
	for _, w := range waiting {
		if strings.HasSuffix(w, restartPendingText) {
			n++
		}
	}
	switch n {
	case 0:
		return ""
	case 1:
		return "1 host is waiting for a reboot (reboot it, or skip it or override the ring); "
	}
	return fmt.Sprintf("%d hosts are waiting for a reboot (reboot them, or skip them or override the ring); ", n)
}

// agentDisconnectedDetail fails a ring host whose agent came back and reported without its run's result.
const agentDisconnectedDetail = "the agent disconnected during the run and its result never arrived (check the host, then resume or skip it)"

// reportedSinceConnect is false when the host's report came before its agent's latest connection.
func (s *sweep) reportedSinceConnect(h db.ListRolloutRingHostsRow) bool {
	if s.deps.HostConnectedAt == nil || !h.LastFullReportAt.Valid {
		return true
	}
	at, ok := s.deps.HostConnectedAt(h.ApiID, s.contextHost)
	return !ok || h.LastFullReportAt.Time.After(at)
}

// healDisconnected revisits ring hosts failed because their agent's result was lost, once their run has ended.
// A failed host halts its rollout at once, so a halted rollout with such a host and no other failed one resumes.
func (s *sweep) healDisconnected(ctx context.Context) error {
	detail := agentDisconnectedDetail
	rows, err := s.q.ListRecoveredDisconnectedRingHosts(ctx, &detail)
	if err != nil {
		return err
	}
	halted := map[string]db.ListRecoveredDisconnectedRingHostsRow{}
	for _, row := range rows {
		status, why := RingHostRunning, (*string)(nil)
		if row.RunStatus != "completed" {
			d := "patch run " + row.RunStatus
			status, why = RingHostFailed, &d
		}
		n, err := s.q.SetRolloutHostStatus(ctx, db.SetRolloutHostStatusParams{ID: row.ID, Status: status, FromStatus: RingHostFailed, Detail: why})
		if err != nil {
			return err
		}
		if n > 0 && status == RingHostRunning && row.RolloutStatus == RolloutHalted {
			halted[row.RolloutID] = row
		}
	}
	for id, row := range halted {
		left, err := s.q.CountFailedRolloutRingHosts(ctx, db.CountFailedRolloutRingHostsParams{RolloutID: id, RingOrdinal: row.RingOrdinal})
		if err != nil {
			return err
		}
		if left > 0 {
			continue
		}
		if n, err := s.q.ResumeRollout(ctx, db.ResumeRolloutParams{ID: id}); err != nil {
			return err
		} else if n > 0 {
			s.event(ctx, id, "resumed", nil, map[string]any{"ring": row.RingOrdinal, "by": "late_result"})
		}
	}
	return nil
}
