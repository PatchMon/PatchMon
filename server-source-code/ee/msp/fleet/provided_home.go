package fleet

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	wantLicence = "licence"
	wantEnd     = "end"

	licenceQueued  = "queued"
	licenceWaiting = "waiting"
	licenceIssued  = "issued"
	licenceEnded   = "ended"

	endOwnLicence = "own_licence"

	whyMismatch  = "mismatch"
	whySuspended = "suspended"

	// claimKept is shorter than the ten minutes a code lasts, and counted on this server's own clock.
	claimKept     = 8 * time.Minute
	claimAskFresh = 2 * time.Minute
)

// licenceRequest is in every report of a member that wants a licence. Claim is false while the member is not ready to install one.
type licenceRequest struct {
	SecretHash string  `json:"secret_hash"`
	Claim      bool    `json:"claim"`
	LastError  *string `json:"last_error"`
}

func (l *licenceRequest) valid() bool { return l == nil || validHash(l.SecretHash) }

// installError is why the member could not install its licence, in a word this home knows, or nil.
func (l *licenceRequest) installError() *string {
	if l == nil || !slices.Contains(installErrors, deref(l.LastError)) {
		return nil
	}
	return l.LastError
}

var installErrors = []string{tryClaimRefused, tryUnreachable, tryUpgrade, tryOffline, tryClock}

func codeUsable(l db.MspFleetLicence, now time.Time) bool {
	return l.ClaimCode != nil && now.Sub(l.ClaimReceivedAt.Time) < claimKept
}

// closed reports whether nothing a member says can change this row any more.
func closed(l db.MspFleetLicence) bool {
	return l.Want == wantEnd || l.State == licenceEnded || deref(l.Reason) == whyMismatch
}

func claimAllowed(l db.MspFleetLicence, now time.Time) bool {
	return !l.NoClaimBefore.Valid || !l.NoClaimBefore.Time.After(now)
}

// reportLicence takes the licence part of a new report of m, in the transaction that stores the report. It returns a claim code at most once.
func reportLicence(ctx context.Context, q *db.Queries, m db.MspFleetMember, req reportRequest, w who, now time.Time) (claim string, err error) {
	ask := req.LicenceRequest
	if !m.ConfirmedAt.Valid {
		var hash *string
		if ask != nil {
			hash = &ask.SecretHash
		}
		if deref(hash) == deref(m.LicenceSecretHash) {
			return "", nil
		}
		return "", q.SetFleetMemberLicenceHash(ctx, db.SetFleetMemberLicenceHashParams{ID: m.ID, LicenceSecretHash: hash})
	}
	l, err := q.LockFleetLicence(ctx, m.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		if ask == nil {
			return "", nil
		}
		client, err := q.GetFleetClient(ctx, m.ClientID)
		if err != nil {
			return "", err
		}
		return "", requestLicence(ctx, q, client, m, ask, w, now)
	}
	if err != nil || closed(l) {
		return "", err
	}
	own := req.Summary.Licence
	if ask == nil && own.Owner == ownerOwn && (own.State == string(license.StateActive) || own.State == string(license.StateGrace)) {
		return "", endLicence(ctx, q, m.ID, endOwnLicence, now)
	}
	p := db.SetFleetLicenceClaimParams{MembershipID: m.ID, ClaimCode: l.ClaimCode, ClaimReceivedAt: l.ClaimReceivedAt, NextSyncAt: l.NextSyncAt, Reason: l.Reason, InstallError: ask.installError()}
	switch {
	case ask == nil:
		p.ClaimCode, p.ClaimReceivedAt = nil, pgtype.Timestamp{}
	case !sameHash(l.SecretHash, ask.SecretHash):
		why := whyMismatch
		p.ClaimCode, p.ClaimReceivedAt, p.NextSyncAt, p.Reason, p.InstallError = nil, pgtype.Timestamp{}, pgtype.Timestamp{}, &why, nil
	case !ask.Claim:
	case codeUsable(l, now):
		claim, p.ClaimCode, p.ClaimReceivedAt = *l.ClaimCode, nil, pgtype.Timestamp{}
	default:
		p.ClaimWantedAt = pgtime.From(now)
		if l.State != licenceWaiting && !l.NextSyncAt.Valid && claimAllowed(l, now) {
			p.NextSyncAt = p.ClaimWantedAt
		}
	}
	if err := q.SetFleetLicenceClaim(ctx, p); err != nil {
		return "", err
	}
	if claim == "" {
		return "", nil
	}
	return claim, auditLicence(ctx, q, auditLicenceHandedOver, l, w, nil)
}

// requestLicence queues a licence for a confirmed member, when its client entry provides one.
func requestLicence(ctx context.Context, q *db.Queries, client db.MspFleetClient, m db.MspFleetMember, ask *licenceRequest, w who, now time.Time) error {
	if !client.ProvideLicence {
		return nil
	}
	p := db.InsertFleetLicenceParams{MembershipID: m.ID, ClientID: client.ID, InstallID: m.InstallID, SecretHash: ask.SecretHash, InstallError: ask.installError(), NextSyncAt: pgtime.From(now)}
	if ask.Claim {
		p.ClaimWantedAt = pgtime.From(now)
	}
	if n, err := q.InsertFleetLicence(ctx, p); err != nil || n == 0 {
		return err
	}
	return audit(ctx, q, auditLicenceRequested, w, true, memberMeta(client, m.ID))
}

func endLicence(ctx context.Context, q *db.Queries, membershipID, reason string, now time.Time) error {
	switch reason {
	case reasonLeft, reasonReplaced, endOwnLicence:
	default:
		reason = reasonRemoved
	}
	_, err := q.EndFleetLicence(ctx, db.EndFleetLicenceParams{MembershipID: membershipID, EndReason: &reason, NextSyncAt: pgtime.From(now)})
	return err
}

func auditLicence(ctx context.Context, q *db.Queries, event string, l db.MspFleetLicence, w who, extra map[string]any) error {
	client, err := q.GetFleetClient(ctx, l.ClientID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	client.ID = l.ClientID
	meta := memberMeta(client, l.MembershipID)
	for k, v := range extra {
		meta[k] = v
	}
	return audit(ctx, q, event, w, true, meta)
}

// intervalFor is how often the home asks a member to report: every minute while a code for it is on its way, so that the code is still good.
func intervalFor(ctx context.Context, q *db.Queries, membershipID string, ask *licenceRequest, now time.Time) (time.Duration, error) {
	if ask == nil || !ask.Claim {
		return reportEvery, nil
	}
	l, err := q.GetFleetLicence(ctx, membershipID)
	if errors.Is(err, pgx.ErrNoRows) {
		return reportEvery, nil
	}
	if err != nil {
		return 0, err
	}
	soon := now.Add(claimAskFresh)
	if closed(l) || l.State == licenceWaiting || !claimAllowed(l, now) || (l.NextSyncAt.Valid && l.NextSyncAt.Time.After(soon)) {
		return reportEvery, nil
	}
	if f, err := q.GetFleetFamily(ctx); err == nil && f.NotBefore.Time.After(soon) {
		return reportEvery, nil
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	return minReportEvery, nil
}

// reference names a membership to the MSP and to PatchMon without the client's name.
func reference(membershipID string) string {
	return strings.ToUpper(membershipID[:min(8, len(membershipID))])
}

type licenceView struct {
	State          string     `json:"state"`
	Reason         *string    `json:"reason"`
	InstallError   *string    `json:"install_error"`
	Hosts          *int32     `json:"hosts"`
	LastReportedAt *time.Time `json:"last_reported_at"`
}

// shownReasons are the reasons the Fleet page has a text for.
var shownReasons = []string{"overdue", "review", whyMismatch, "cloud"}

func viewLicence(l db.MspFleetLicence) *licenceView {
	v := &licenceView{State: l.State, InstallError: l.InstallError, Hosts: l.Hosts, LastReportedAt: timeOrNil(l.HostsReportedAt)}
	switch {
	case l.State == licenceIssued && l.Suspended:
		v.Reason = textOrNil(whySuspended)
	case slices.Contains(shownReasons, deref(l.Reason)):
		v.Reason = l.Reason
	}
	return v
}

// needsHelp reports whether somebody has to do something before the licence can be installed.
func (v *licenceView) needsHelp() bool {
	return v.InstallError != nil && *v.InstallError != tryUnreachable
}

type familyView struct {
	ReadAt      *time.Time `json:"read_at"`
	Hosts       *int32     `json:"hosts"`
	HomeHosts   *int32     `json:"home_hosts"`
	MinHosts    *int32     `json:"min_hosts"`
	BilledHosts *int32     `json:"billed_hosts"`
	Pool        *int32     `json:"pool"`
	Notice      *string    `json:"notice"`
}

// currentNotice is why licences cannot be provided at the moment, or nil. Without a good answer in the last day nobody knows whether they can.
func currentNotice(f db.MspFleetFamily, now time.Time) *string {
	stale := !f.AnsweredAt.Valid || now.Sub(f.AnsweredAt.Time) > answerKept
	if stale && (f.Notice == nil || *f.Notice == noticeUnreachable) {
		return textOrNil(noticeUnknown)
	}
	return f.Notice
}

var (
	errLicencesUnknown = &apiError{status: http.StatusConflict, code: "licences_unknown", text: "PatchMon has not confirmed yet that licences can be provided"}
	errLicencesOff     = &apiError{status: http.StatusConflict, code: "licences_switched_off", text: "Licences for clients are switched off at the moment"}
	errLicencesBlocked = &apiError{status: http.StatusConflict, code: "licences_unavailable", text: "This server cannot provide licences at the moment"}
)

// refusePromise stops a code that offers a licence while it is not known that one can come.
func refusePromise(ctx context.Context, q *db.Queries, now time.Time) error {
	f, err := q.GetFleetFamily(ctx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	switch deref(currentNotice(f, now)) {
	case noticeUnknown:
		return errLicencesUnknown
	case noticeSwitchedOff:
		return errLicencesOff
	case "", noticeUnreachable:
		return nil
	}
	return errLicencesBlocked
}

func loadFamily(ctx context.Context, d *database.DB, now time.Time) (familyView, error) {
	f, err := d.Queries.GetFleetFamily(ctx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return familyView{}, err
	}
	return familyView{ReadAt: timeOrNil(f.ReadAt), Hosts: f.Hosts, HomeHosts: f.HomeHosts, MinHosts: f.MinHosts, BilledHosts: f.BilledHosts, Pool: f.Pool, Notice: currentNotice(f, now)}, nil
}
