package policysched

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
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

	RingHostPending   = "pending"
	RingHostRunning   = "running"
	RingHostSucceeded = "succeeded"
	RingHostFailed    = "failed"
	RingHostSkipped   = "skipped"
)

// PackageSet holds the versions ring 1 installed, by platform (package manager, OS and OS version)
// then package name.
type PackageSet map[string]map[string]string

// Platform is the key a host's verified versions are kept under.
func Platform(packageManager *string, osType, osVersion string) string {
	pm := ""
	if packageManager != nil {
		pm = *packageManager
	}
	return pm + "|" + osType + "|" + osVersion
}

func (s *sweep) event(ctx context.Context, rolloutID, event string, hostID *string, detail map[string]any) {
	var raw []byte
	if detail != nil {
		raw, _ = json.Marshal(detail)
	}
	if err := s.q.InsertRolloutEvent(context.WithoutCancel(ctx), db.InsertRolloutEventParams{ID: uuid.NewString(), RolloutID: rolloutID, Event: event, HostID: hostID, Detail: raw}); err != nil {
		s.log.Warn("policy scheduler: could not record a rollout event", "rollout_id", rolloutID, "event", event, "error", err)
	}
}

// startRollout starts a rollout when the policy's trigger fires and no rollout of it is active.
func (s *sweep) startRollout(ctx context.Context, rp *ringPolicy, updates map[string]db.ListHostUpdateFingerprintsRow) error {
	trigger, ref := "", ""
	var fireAt *time.Time
	var due []target
	switch {
	case rp.fireAt != nil:
		n, err := s.q.InsertPolicyFire(ctx, db.InsertPolicyFireParams{PolicyID: rp.id, FireAt: pgtime.From(*rp.fireAt)})
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		s.res.Fired++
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
	active, err := s.q.GetActiveRolloutForPolicy(ctx, &rp.id)
	switch {
	case err == nil:
		if trigger == "recurring" {
			s.event(ctx, active.ID, "trigger_skipped", nil, map[string]any{"trigger": trigger, "fire_at": ref})
			s.audit(ctx, map[string]any{"policy_id": rp.id, "trigger": trigger, "rollout_skipped": active.ID, "fire_at": ref})
		} else if seen, _ := s.q.HasRolloutEvent(ctx, db.HasRolloutEventParams{RolloutID: active.ID, Event: "trigger_skipped"}); !seen {
			s.event(ctx, active.ID, "trigger_skipped", nil, map[string]any{"trigger": trigger})
		}
		return nil
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	id := uuid.NewString()
	tx, err := s.d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := s.q.WithTx(tx)
	n, err := q.StartRollout(ctx, db.StartRolloutParams{ID: id, PolicyID: &rp.id, PolicyName: rp.name, Trigger: &trigger, FireAt: pgtime.FromPtr(fireAt),
		TriggerRef: &ref, Now: pgtime.From(s.now)})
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
			s.log.Warn("policy scheduler: could not record a rollout trigger", "host_id", t.row.HostID, "error", err)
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
		if t.row.HostStatus == "pending" {
			d := "the host has never reported, so it cannot be patched"
			status, detail = RingHostSkipped, &d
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
	counts := map[string]int{}
	for r, c := range perRing {
		counts[fmt.Sprint(r)] = c
	}
	s.event(ctx, id, "started", nil, map[string]any{"trigger": trigger, "trigger_ref": ref, "hosts_per_ring": counts, "hosts_not_in_a_ring": len(rp.hosts) - len(placed)})
	s.audit(ctx, map[string]any{"policy_id": rp.id, "trigger": trigger, "rollout_id": id, "host_count": len(placed), "fire_at": ref})
	return nil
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
func (s *sweep) advanceRollouts(ctx context.Context, ringed map[string]*ringPolicy) error {
	rollouts, err := s.q.ListProgressingRollouts(ctx)
	if err != nil {
		return err
	}
	for _, r := range rollouts {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var hosts map[string]target
		if r.PolicyID != nil && ringed[*r.PolicyID] != nil {
			hosts = ringed[*r.PolicyID].hosts
		}
		if err := s.advance(ctx, r, hosts); err != nil {
			s.log.Warn("policy scheduler: could not advance a rollout", "rollout_id", r.ID, "error", err)
			s.res.Failures++
		}
	}
	return nil
}

func (s *sweep) advance(ctx context.Context, r db.Rollout, hosts map[string]target) error {
	if r.Status == RolloutSoaking {
		if r.SoakUntil.Valid && s.now.Before(r.SoakUntil.Time) {
			return nil
		}
		return s.nextRing(ctx, r, RolloutSoaking, nil)
	}
	ring := r.CurrentRing
	rows, err := s.q.ListRolloutRingHosts(ctx, db.ListRolloutRingHostsParams{RolloutID: r.ID, RingOrdinal: &ring})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return s.nextRing(ctx, r, RolloutRunning, nil)
	}
	wait := s.ringWait(ctx, r, ring)
	deadline := s.now.Add(wait)
	if r.RingStartedAt.Valid {
		deadline = r.RingStartedAt.Time.Add(wait)
	}
	var set PackageSet
	if ring > 1 && len(r.PackageSet) > 0 {
		_ = json.Unmarshal(r.PackageSet, &set)
	}
	batch := batchID("rollout", r.ID+"|"+fmt.Sprint(ring), time.Time{})
	room := -1
	made := 0
	var failed []string
	var waiting []string
	done := 0
	for _, h := range rows {
		hostID := h.HostID
		switch h.Status {
		case RingHostSkipped:
			done++
			continue
		case RingHostFailed:
			failed = append(failed, fmt.Sprintf("%s: %s", hostID, deref(h.Detail)))
			continue
		case RingHostSucceeded:
			if why := s.gate(h); why != "" {
				waiting = append(waiting, hostID+": "+why)
				continue
			}
			done++
			continue
		}
		if h.Status == RingHostRunning && h.RunStatus != "" {
			switch h.RunStatus {
			case "completed":
				if _, err := s.q.SetRolloutHostStatus(ctx, db.SetRolloutHostStatusParams{ID: h.ID, Status: RingHostSucceeded, FromStatus: RingHostRunning}); err != nil {
					return err
				}
				if why := s.gate(h); why != "" {
					waiting = append(waiting, hostID+": "+why)
				} else {
					done++
				}
			case "failed", "timed_out", "cancelled", "skipped":
				d := "patch run " + h.RunStatus
				if _, err := s.q.SetRolloutHostStatus(ctx, db.SetRolloutHostStatusParams{ID: h.ID, Status: RingHostFailed, FromStatus: RingHostRunning, Detail: &d}); err != nil {
					return err
				}
				failed = append(failed, hostID+": "+d)
			default:
				waiting = append(waiting, hostID+": patch run "+h.RunStatus)
			}
			continue
		}
		t, ok := hosts[hostID]
		if !ok {
			d := "the host is no longer under this policy"
			if _, err := s.q.SetRolloutHostStatus(ctx, db.SetRolloutHostStatusParams{ID: h.ID, Status: RingHostSkipped, FromStatus: h.Status, Detail: &d}); err != nil {
				return err
			}
			s.event(ctx, r.ID, "host_skipped", &hostID, map[string]any{"reason": d})
			done++
			continue
		}
		if room < 0 {
			if room, err = s.budget(ctx, batch, t.eff.Schedule); err != nil {
				return err
			}
		}
		if made >= room {
			waiting = append(waiting, hostID+": waiting for a slot in the ring's batch")
			continue
		}
		outcome, err := s.ringRun(ctx, r, h, t, set, batch, made, deadline)
		if err != nil {
			return err
		}
		switch outcome {
		case ringRunCreated:
			made++
			waiting = append(waiting, hostID+": patch run queued")
		case ringRunDone:
			done++
		case ringRunFailed:
			failed = append(failed, hostID+": refused")
		default:
			waiting = append(waiting, hostID+": waiting to start")
		}
	}
	switch {
	case len(failed) > 0:
		return s.halt(ctx, r, "a host in ring "+fmt.Sprint(ring)+" failed: "+strings.Join(failed, "; "))
	case done == len(rows):
		return s.ringPassed(ctx, r)
	case !s.now.Before(deadline):
		sort.Strings(waiting)
		return s.halt(ctx, r, fmt.Sprintf("ring %d did not pass within %s: %s", ring, wait, strings.Join(waiting, "; ")))
	}
	return nil
}

func (s *sweep) ringWait(ctx context.Context, r db.Rollout, ring int32) time.Duration {
	if r.PolicyID == nil {
		return DefaultRingWait
	}
	rings, err := s.q.ListPolicyRings(ctx, *r.PolicyID)
	if err != nil {
		return DefaultRingWait
	}
	for _, rg := range rings {
		if rg.Ordinal == ring && rg.WaitMinutes != nil && *rg.WaitMinutes > 0 {
			return time.Duration(*rg.WaitMinutes) * time.Minute
		}
	}
	return DefaultRingWait
}

func (s *sweep) ringSoak(ctx context.Context, r db.Rollout, ring int32) time.Duration {
	if r.PolicyID == nil {
		return 0
	}
	rings, err := s.q.ListPolicyRings(ctx, *r.PolicyID)
	if err != nil {
		return 0
	}
	for _, rg := range rings {
		if rg.Ordinal == ring {
			return time.Duration(rg.SoakMinutes) * time.Minute
		}
	}
	return 0
}

// gate returns why a host that finished its run does not yet let the next ring start, or empty.
func (s *sweep) gate(h db.ListRolloutRingHostsRow) string {
	if h.PatchRunID == nil {
		return ""
	}
	switch {
	case !s.online(h.ApiID):
		return "offline"
	case h.AwaitingReport:
		return "no inventory report since its patch run"
	case h.RebootFailed:
		return "a reboot failed"
	case h.NeedsReboot || h.RebootPending || h.RebootActive:
		return "a reboot is pending"
	}
	return ""
}

func (s *sweep) online(apiID string) bool {
	if s.deps.HostOnline != nil {
		return s.deps.HostOnline(apiID)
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

// ringRun claims a ring host and creates its run. Ring 1 patches as the policy says; later rings install
// only the versions ring 1 installed on the same platform, and only where the host is offered exactly that version.
func (s *sweep) ringRun(ctx context.Context, r db.Rollout, h db.ListRolloutRingHostsRow, t target, set PackageSet, batch string, offset int, deadline time.Time) (ringRunOutcome, error) {
	hostID := h.HostID
	pending, err := s.q.ListHostPendingPackages(ctx, hostID)
	if err != nil {
		return ringRunWaiting, err
	}
	run := t.run
	run.RunID, run.RolloutID, run.Ring, run.RolloutHostID, run.BatchID = uuid.NewString(), r.ID, int(r.CurrentRing), h.ID, batch
	run.Stagger = time.Duration(offset) * time.Duration(t.eff.Schedule.StaggerSeconds) * time.Second
	run.Deadline, run.DispatchWait, run.Delay = &deadline, 0, 0
	planned := map[string]string{}
	if r.CurrentRing == 1 {
		for _, p := range pending {
			if !run.Security || p.IsSecurityUpdate {
				planned[p.Name] = p.AvailableVersion
			}
		}
	} else {
		verified, ok := set[Platform(h.PackageManager, h.OsType, h.OsVersion)]
		if !ok {
			return s.finishWithout(ctx, r, h, RingHostSkipped, "no host on this platform was patched in ring 1, so it has no verified versions")
		}
		var held []string
		for _, p := range pending {
			v, ok := verified[p.Name]
			switch {
			case !ok:
			case p.AvailableVersion == v:
				planned[p.Name] = v
			default:
				held = append(held, fmt.Sprintf("%s %s (verified %s)", p.Name, p.AvailableVersion, v))
			}
		}
		if len(held) > 0 {
			s.event(ctx, r.ID, "versions_held", &hostID, map[string]any{"held": held})
		}
		run.Security = false
		for name := range planned {
			run.Packages = append(run.Packages, name)
		}
		sort.Strings(run.Packages)
		run.PackageVersions = planned
	}
	if len(planned) == 0 {
		return s.finishWithout(ctx, r, h, RingHostSucceeded, "nothing to install")
	}
	plannedJSON, _ := json.Marshal(planned)
	claimed, err := s.q.ClaimRolloutHost(ctx, db.ClaimRolloutHostParams{ID: h.ID, PatchRunID: &run.RunID, Planned: plannedJSON, StaleSeconds: ClaimStale.Seconds()})
	if err != nil || claimed == 0 {
		return ringRunWaiting, err
	}
	switch s.create(ctx, run, func(c context.Context) {
		if err := s.q.ReleaseRolloutHost(c, db.ReleaseRolloutHostParams{ID: h.ID, PatchRunID: &run.RunID}); err != nil {
			s.log.Warn("policy scheduler: could not release a ring host claim", "host_id", hostID, "error", err)
		}
	}, func(c context.Context, reason string) {
		d := "refused: " + reason
		if _, err := s.q.SetRolloutHostStatus(c, db.SetRolloutHostStatusParams{ID: h.ID, Status: RingHostFailed, FromStatus: RingHostRunning, Detail: &d}); err != nil {
			s.log.Warn("policy scheduler: could not record a ring host refusal", "host_id", hostID, "error", err)
		}
	}) {
	case created:
		return ringRunCreated, nil
	case refused:
		return ringRunFailed, nil
	}
	return ringRunWaiting, nil
}

func (s *sweep) finishWithout(ctx context.Context, r db.Rollout, h db.ListRolloutRingHostsRow, status, detail string) (ringRunOutcome, error) {
	if _, err := s.q.SetRolloutHostStatus(ctx, db.SetRolloutHostStatusParams{ID: h.ID, Status: status, FromStatus: h.Status, Detail: &detail}); err != nil {
		return ringRunWaiting, err
	}
	hostID := h.HostID
	s.event(ctx, r.ID, "host_"+status, &hostID, map[string]any{"reason": detail})
	return ringRunDone, nil
}

// ringPassed soaks before the next ring, or completes the rollout after the last one. Ring 1 also
// records the versions its hosts installed.
func (s *sweep) ringPassed(ctx context.Context, r db.Rollout) error {
	var setJSON []byte
	if r.CurrentRing == 1 {
		ring := r.CurrentRing
		rows, err := s.q.ListRolloutRingHosts(ctx, db.ListRolloutRingHostsParams{RolloutID: r.ID, RingOrdinal: &ring})
		if err != nil {
			return err
		}
		set, err := s.packageSet(ctx, r, rows)
		if err != nil {
			return err
		}
		setJSON, _ = json.Marshal(set)
	}
	last, err := s.q.MaxRolloutRing(ctx, r.ID)
	if err != nil {
		return err
	}
	s.event(ctx, r.ID, "ring_passed", nil, map[string]any{"ring": r.CurrentRing})
	if r.CurrentRing >= last {
		n, err := s.q.CompleteRollout(ctx, db.CompleteRolloutParams{ID: r.ID, Ring: r.CurrentRing, Now: pgtime.From(s.now), FromStatuses: []string{RolloutRunning}})
		if err == nil && n > 0 {
			s.event(ctx, r.ID, "completed", nil, nil)
		}
		return err
	}
	soak := s.ringSoak(ctx, r, r.CurrentRing)
	if soak <= 0 {
		return s.nextRing(ctx, r, RolloutRunning, setJSON)
	}
	n, err := s.q.SoakRollout(ctx, db.SoakRolloutParams{ID: r.ID, Ring: r.CurrentRing, SoakUntil: pgtime.From(s.now.Add(soak)), PackageSet: setJSON})
	if err == nil && n > 0 {
		s.event(ctx, r.ID, "soaking", nil, map[string]any{"ring": r.CurrentRing, "until": s.now.Add(soak).UTC().Format(time.RFC3339)})
	}
	return err
}

func (s *sweep) nextRing(ctx context.Context, r db.Rollout, from string, setJSON []byte) error {
	last, err := s.q.MaxRolloutRing(ctx, r.ID)
	if err != nil {
		return err
	}
	if r.CurrentRing >= last {
		n, err := s.q.CompleteRollout(ctx, db.CompleteRolloutParams{ID: r.ID, Ring: r.CurrentRing, Now: pgtime.From(s.now), FromStatuses: []string{from}})
		if err == nil && n > 0 {
			s.event(ctx, r.ID, "completed", nil, nil)
		}
		return err
	}
	n, err := s.q.AdvanceRollout(ctx, db.AdvanceRolloutParams{ID: r.ID, Ring: r.CurrentRing, Now: pgtime.From(s.now), FromStatuses: []string{from}, PackageSet: setJSON})
	if err == nil && n > 0 {
		s.event(ctx, r.ID, "ring_started", nil, map[string]any{"ring": r.CurrentRing + 1})
	}
	return err
}

func (s *sweep) halt(ctx context.Context, r db.Rollout, reason string) error {
	if len(reason) > 2000 {
		reason = reason[:2000]
	}
	n, err := s.q.HaltRollout(ctx, db.HaltRolloutParams{ID: r.ID, Ring: r.CurrentRing, Reason: &reason})
	if err != nil || n == 0 {
		return err
	}
	s.event(ctx, r.ID, "halted", nil, map[string]any{"ring": r.CurrentRing, "reason": reason})
	s.audit(ctx, map[string]any{"rollout_id": r.ID, "policy_id": deref(r.PolicyID), "halted": reason})
	if s.deps.RolloutHalted != nil {
		s.deps.RolloutHalted(context.WithoutCancel(ctx), r.ID, r.PolicyName, reason)
	}
	return nil
}

// packageSet collects, per platform, the versions ring 1's hosts now have installed of the updates
// they were offered. A version two hosts of one platform disagree on is left out.
func (s *sweep) packageSet(ctx context.Context, r db.Rollout, rows []db.ListRolloutRingHostsRow) (PackageSet, error) {
	return BuildPackageSet(ctx, s.q, rows, func(rolloutID, name string, versions []string) {
		s.event(ctx, rolloutID, "package_set_conflict", nil, map[string]any{"package": name, "versions": versions})
	}, r.ID)
}

// BuildPackageSet is packageSet for callers outside a sweep, such as an override.
func BuildPackageSet(ctx context.Context, q *db.Queries, rows []db.ListRolloutRingHostsRow, conflict func(rolloutID, name string, versions []string), rolloutID string) (PackageSet, error) {
	set := PackageSet{}
	dropped := map[string]map[string]bool{}
	for _, h := range rows {
		if h.Status != RingHostSucceeded || h.PatchRunID == nil || len(h.Planned) == 0 {
			continue
		}
		planned := map[string]string{}
		if err := json.Unmarshal(h.Planned, &planned); err != nil {
			continue
		}
		names := make([]string, 0, len(planned))
		for n := range planned {
			names = append(names, n)
		}
		now, err := q.ListHostPackageVersions(ctx, db.ListHostPackageVersionsParams{HostID: h.HostID, Names: names})
		if err != nil {
			return nil, err
		}
		key := Platform(h.PackageManager, h.OsType, h.OsVersion)
		if set[key] == nil {
			set[key], dropped[key] = map[string]string{}, map[string]bool{}
		}
		for _, p := range now {
			if planned[p.Name] == "" || p.CurrentVersion != planned[p.Name] || dropped[key][p.Name] {
				continue
			}
			if v, ok := set[key][p.Name]; ok && v != p.CurrentVersion {
				delete(set[key], p.Name)
				dropped[key][p.Name] = true
				if conflict != nil {
					conflict(rolloutID, p.Name, []string{v, p.CurrentVersion})
				}
				continue
			}
			set[key][p.Name] = p.CurrentVersion
		}
	}
	return set, nil
}
