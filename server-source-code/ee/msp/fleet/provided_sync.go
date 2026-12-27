package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	taskSync = "msp-fleet-sync"

	syncTimeout = 90 * time.Second
	// syncLease keeps a second sync away while one runs, also when a process stops in the middle.
	syncLease   = 2 * time.Minute
	syncEvery   = time.Minute
	syncAtMost  = 10
	familyEvery = time.Hour
	// familyKept is how long the portal answers with the same total.
	familyKept = 10 * time.Minute

	waitRefused  = time.Hour
	waitMismatch = 24 * time.Hour
	waitBug      = 6 * time.Hour
	waitClaims   = time.Hour
	maxSyncPause = 30 * time.Minute

	noticeSwitchedOff     = "switched_off"
	noticeOfflineLicence  = "offline_licence"
	noticeNoMSPLicence    = "no_msp_licence"
	noticeLicenceInactive = "licence_inactive"
	noticeCopySuspected   = "copy_suspected"
	noticeUnreachable     = "unreachable"
	noticeUnknown         = "unknown"
	noticeServerCopied    = "server_copied"

	answerKept = 24 * time.Hour
)

// sendClientName decides whether the portal is told the names of the MSP's clients.
const sendClientName = false

func labelFor(name string) *string {
	if !sendClientName {
		return nil
	}
	return textOrNil(cleanText(name, maxNameRunes))
}

func syncPause(failures int32) time.Duration {
	return min(time.Minute<<min(max(failures-1, 0), 10), maxSyncPause)
}

type syncer struct{ worker }

// ProcessTask implements asynq.Handler.
func (s *syncer) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p sendPayload
	if json.Unmarshal(t.Payload(), &p) != nil {
		return asynq.SkipRetry
	}
	if s.lic == nil || !s.m.available(s.multiContext()) || (s.multiContext() && p.Host == "") {
		return nil
	}
	ctx, d, err := s.open(ctx, p.Host)
	if err != nil {
		return err
	}
	return s.syncLicences(ctx, d, p.Host)
}

func syncDue(ctx context.Context, d *database.DB, now time.Time) (bool, error) {
	return d.Queries.FleetSyncDue(ctx, db.FleetSyncDueParams{Now: pgtime.From(now), TooFar: pgtime.From(now.Add(longestPause)), FamilyTooFar: pgtime.From(now.Add(familyEvery + time.Minute))})
}

func (w *worker) syncLicences(ctx context.Context, d *database.DB, host string) error {
	ctx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	now := w.m.now()
	if due, err := syncDue(ctx, d, now); err != nil || !due {
		return err
	}
	me, err := identify(ctx, w.lic)
	if err != nil {
		return err
	}
	tooFar := pgtime.From(now.Add(longestPause))
	f, err := d.Queries.BeginFleetSync(ctx, db.BeginFleetSyncParams{Until: pgtime.From(now.Add(syncLease)), Now: pgtime.From(now), TooFar: tooFar})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	end := db.EndFleetSyncParams{NotBefore: pgtime.From(now.Add(syncEvery)), Notice: f.Notice, FamilyDueAt: f.FamilyDueAt, AnsweredAt: f.AnsweredAt, AskedAt: f.AskedAt, ClusterID: f.ClusterID, ActivationID: f.ActivationID}
	if me.copied(f) {
		if deref(f.Notice) != noticeServerCopied {
			w.log.Warn("fleet: nothing is sent to the portal, because this database is on another cluster than at the last sync; entering the licence key here accepts it", "host", host)
		}
		end.Notice, end.FamilyDueAt = textOrNil(noticeServerCopied), pgtype.Timestamp{}
		return d.Queries.EndFleetSync(context.WithoutCancel(ctx), end)
	}
	rows, err := d.Queries.ListDueFleetLicences(ctx, db.ListDueFleetLicencesParams{Limit: syncAtMost, AskedSince: pgtime.From(now.Add(-claimAskFresh)), CodeSince: pgtime.From(now.Add(-claimKept)), Now: pgtime.From(now), TooFar: tooFar})
	if err != nil {
		return err
	}
	family := f.PageOpened || over(f.FamilyDueAt, familyEvery+time.Minute, now)
	if family && w.lic.ForHost(ctx, host).Module(Module) != license.ModuleActive {
		family, end.FamilyDueAt = false, pgtime.From(now.Add(familyEvery))
	}
	if family {
		end.AskedAt = pgtime.From(now)
	}
	if len(rows) > 0 || family {
		answer, err := w.askPortal(ctx, rows, family)
		if err == nil {
			err = applyAnswer(ctx, d, rows, answer, now)
			end.Notice, end.AnsweredAt = nil, pgtime.From(now)
			end.ClusterID, end.ActivationID = textOrNil(me.cluster), textOrNil(me.activation)
			if family {
				end.FamilyDueAt = pgtime.From(now.Add(familyEvery))
				if answer.Family == nil {
					end.FamilyDueAt = pgtime.From(now.Add(familyKept))
				}
			}
		} else {
			var wait time.Duration
			end.Notice, wait, end.Failures = judgeSyncError(err, f)
			end.NotBefore = pgtime.From(now.Add(max(wait, syncEvery)))
			w.log.Warn("fleet: licences not synchronised", "host", host, "error", err)
			err = nil
		}
		if err != nil {
			return err
		}
	}
	return d.Queries.EndFleetSync(context.WithoutCancel(ctx), end)
}

func (w *worker) askPortal(ctx context.Context, rows []db.ListDueFleetLicencesRow, family bool) (*syncAnswer, error) {
	in := syncRequest{ProductVersion: ownVersion(), Family: family, Members: make([]any, 0, len(rows))}
	for _, r := range rows {
		l := r.MspFleetLicence
		if l.Want == wantEnd {
			in.Members = append(in.Members, syncEnd{MembershipID: l.MembershipID, Want: wantEnd, EndReason: deref(l.EndReason)})
			continue
		}
		in.Members = append(in.Members, syncLicence{MembershipID: l.MembershipID, Want: wantLicence, InstallID: l.InstallID, SecretHash: l.SecretHash, Label: labelFor(r.ClientName), Claim: r.WantsClaim})
	}
	for again := false; ; again = true {
		var err error
		if in.Proof, err = w.lic.InstallProofFor(ctx, license.ProofForFleet); err != nil {
			return nil, err
		}
		answer, err := w.m.portal.sync(ctx, in)
		if pe, ok := errors.AsType[*portalError](err); ok && pe.status == http.StatusGone && !again {
			continue
		}
		return answer, err
	}
}

// judgeSyncError says what the Fleet page shows, how long to wait, and how many times in a row nobody answered.
func judgeSyncError(err error, before db.MspFleetFamily) (notice *string, wait time.Duration, failures int32) {
	is := func(n string, wait time.Duration) (*string, time.Duration, int32) { return &n, wait, 0 }
	if pe, ok := errors.AsType[*license.ProofError](err); ok {
		switch pe.Code {
		case license.ProofNoLicence, license.ProofOfflineLicence:
			return is(noticeOfflineLicence, waitRefused)
		case "activation_unknown", "activation_unreadable", "licence_inactive":
			return is(noticeLicenceInactive, waitRefused)
		case "validation_failed":
			return is(noticeSwitchedOff, waitBug)
		case "rate_limited":
			return before.Notice, min(max(pe.RetryAfter, defaultRetryAfter), maxRetryAfter), 0
		}
	}
	if pe, ok := errors.AsType[*portalError](err); ok {
		switch {
		case pe.status == http.StatusNotFound, pe.status == http.StatusServiceUnavailable && (pe.code == "fleet_disabled" || pe.code == "link_disabled"):
			return is(noticeSwitchedOff, waitRefused)
		case pe.status == http.StatusTooManyRequests, pe.status == http.StatusServiceUnavailable && pe.code == "temporarily_unavailable":
			return before.Notice, pe.after, 0
		case pe.status == http.StatusForbidden && pe.reason == noticeLicenceInactive:
			return is(noticeLicenceInactive, waitRefused)
		case pe.status == http.StatusForbidden && pe.reason == noticeCopySuspected:
			return is(noticeCopySuspected, waitRefused)
		case pe.status == http.StatusForbidden:
			return is(noticeNoMSPLicence, waitRefused)
		case pe.status == http.StatusBadRequest, pe.status == http.StatusRequestEntityTooLarge, pe.status == http.StatusUnprocessableEntity:
			return is(noticeUnreachable, waitBug)
		}
	}
	n := noticeUnreachable
	return &n, syncPause(before.Failures + 1), before.Failures + 1
}

func applyAnswer(ctx context.Context, d *database.DB, rows []db.ListDueFleetLicencesRow, answer *syncAnswer, asked time.Time) error {
	answers := make(map[string]memberAnswer, len(answer.Members))
	for _, a := range answer.Members {
		if _, twice := answers[a.MembershipID]; !twice {
			answers[a.MembershipID] = a
		}
	}
	return inTx(ctx, d, func(q *db.Queries) error {
		for _, r := range rows {
			// A member that is missing in the answer has no state here, which judgeAnswer takes for a failure.
			a := answers[r.MspFleetLicence.MembershipID]
			l, err := q.LockFleetLicence(ctx, r.MspFleetLicence.MembershipID)
			if err != nil {
				return err
			}
			// The member left while the portal was answering: only the answer to "end" counts now.
			if l.Want != r.MspFleetLicence.Want {
				continue
			}
			p, handled := judgeAnswer(l, a, r.WantsClaim, asked)
			if !handled {
				continue
			}
			if err := q.SaveFleetLicenceAnswer(ctx, p); err != nil {
				return err
			}
			if err := auditAnswer(ctx, q, l, p); err != nil {
				return err
			}
		}
		if answer.Family == nil {
			return nil
		}
		return saveFamily(ctx, q, answer.Family, asked)
	})
}

// judgeAnswer turns the portal's answer for one membership into its next stored state. False means that nothing was decided and the row stays due.
func judgeAnswer(l db.MspFleetLicence, a memberAnswer, claimed bool, asked time.Time) (p db.SaveFleetLicenceAnswerParams, handled bool) {
	at := pgtime.From(asked)
	p = db.SaveFleetLicenceAnswerParams{MembershipID: l.MembershipID, State: a.State, ClaimCode: l.ClaimCode, ClaimReceivedAt: l.ClaimReceivedAt, NoClaimBefore: l.NoClaimBefore, Suspended: l.Suspended, SyncedAt: at}
	why := deref(a.Reason)
	tryAgain := func() {
		p.Failures = l.Failures + 1
		p.NextSyncAt = pgtime.From(asked.Add(syncPause(p.Failures)))
	}
	finish := func(reason string) {
		p.State, p.Reason, p.ClaimCode, p.ClaimReceivedAt = licenceEnded, textOrNil(reason), nil, pgtype.Timestamp{}
	}
	switch {
	case a.State == notHandled:
		return p, false
	case l.Want == wantEnd && a.State == licenceEnded:
		finish(why)
	case l.Want == wantEnd && why == whyMismatch:
		p.State, p.Reason, p.NextSyncAt = l.State, a.Reason, pgtime.From(asked.Add(waitRefused))
	case l.Want == wantEnd:
		p.State, p.Reason = l.State, l.Reason
		tryAgain()
	case why == whyMismatch:
		p.State, p.Reason, p.ClaimCode, p.ClaimReceivedAt, p.NextSyncAt = l.State, a.Reason, nil, pgtype.Timestamp{}, pgtime.From(asked.Add(waitMismatch))
	case a.State == licenceEnded:
		finish(why)
	case a.State == licenceWaiting && why == whyUnavailable:
		p.Reason = l.Reason
		tryAgain()
	case a.State == licenceWaiting:
		p.Reason, p.NextSyncAt, p.ClaimCode, p.ClaimReceivedAt, p.Suspended = a.Reason, pgtime.From(asked.Add(waitRefused)), nil, pgtype.Timestamp{}, false
	case a.State == licenceIssued && why == whyUnavailable:
		tryAgain()
	case a.State == licenceIssued && (why == whyBusy || why == whySuspended):
		p.NoClaimBefore, p.Suspended = pgtime.From(asked.Add(waitClaims)), l.Suspended || why == whySuspended
	case a.State == licenceIssued && a.Claim != nil && validRandomText(a.Claim.Code, secretBytes):
		p.ClaimCode, p.ClaimReceivedAt = &a.Claim.Code, at
	case a.State == licenceIssued && claimed:
		tryAgain()
	case a.State == licenceIssued:
	default:
		p.State, p.Reason = l.State, l.Reason
		tryAgain()
	}
	return p, true
}

func auditAnswer(ctx context.Context, q *db.Queries, l db.MspFleetLicence, p db.SaveFleetLicenceAnswerParams) error {
	if l.State == p.State && (p.State != licenceWaiting || deref(l.Reason) == deref(p.Reason) || deref(p.Reason) == whyMismatch) {
		return nil
	}
	extra := map[string]any{}
	if r := deref(p.Reason); r != "" {
		extra["reason"] = r
	}
	event := ""
	switch p.State {
	case licenceIssued:
		event = auditLicenceIssued
	case licenceWaiting:
		event = auditLicenceWaiting
	case licenceEnded:
		event = auditLicenceEnded
		if l.EndReason != nil {
			extra["reason"] = *l.EndReason
		}
	default:
		return nil
	}
	return auditLicence(ctx, q, event, l, who{}, extra)
}

func saveFamily(ctx context.Context, q *db.Queries, f *familyAnswer, asked time.Time) error {
	if err := q.SaveFleetFamily(ctx, db.SaveFleetFamilyParams{Hosts: &f.Hosts, HomeHosts: &f.HomeHosts, MinHosts: &f.MinHosts, BilledHosts: &f.BilledHosts, Pool: f.Pool, ReadAt: pgtime.From(f.ReadAt)}); err != nil {
		return err
	}
	p := db.SaveFleetFamilyMembersParams{Ids: []string{}, Hosts: []int32{}, ReportedAt: []pgtype.Timestamp{}, Suspended: []bool{}}
	for _, m := range f.Members {
		p.Ids, p.Hosts, p.ReportedAt, p.Suspended = append(p.Ids, m.MembershipID), append(p.Hosts, m.Hosts), append(p.ReportedAt, pgtime.FromPtr(m.LastReportedAt)), append(p.Suspended, m.Suspended)
	}
	if err := q.SaveFleetFamilyMembers(ctx, p); err != nil {
		return err
	}
	// The total can be as old as familyKept, so a licence issued since then is not missed.
	_, err := q.AskAgainForMissingFleetLicences(ctx, db.AskAgainForMissingFleetLicencesParams{Now: pgtime.From(asked), SyncedBefore: pgtime.From(asked.Add(-familyKept - syncLease)), Listed: p.Ids})
	return err
}

// pageOpened asks the portal when somebody opens the Fleet page, also before the first client. The portal gives the same total for familyKept, so it asks no sooner.
func (a *api) pageOpened(ctx context.Context, d *database.DB) {
	if a.d.License.Has(ctx, Module) != license.ModuleActive {
		return
	}
	now := a.m.now()
	if err := d.Queries.OpenFleetPage(ctx, db.OpenFleetPageParams{Old: pgtime.From(now.Add(-familyKept)), Now: pgtime.From(now.Add(time.Minute))}); err != nil {
		a.d.Log.Warn("fleet: the total is not refreshed", "error", err)
	}
	a.syncSoon(ctx)
}

// syncSoon asks for a sync now when one is due; otherwise the next sweep finds it.
func (a *api) syncSoon(ctx context.Context) {
	due, err := syncDue(ctx, a.d.DB.DB(ctx), a.m.now())
	if err == nil && due {
		err = enqueueSync(ctx, a.d.Queue, hostctx.TenantHostKey(ctx))
	}
	if err != nil {
		a.d.Log.Warn("fleet: licences wait for the next sweep", "error", err)
	}
}
