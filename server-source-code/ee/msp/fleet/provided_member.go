package fleet

import (
	"context"
	"errors"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// What a member says about its last try to install a licence.
const (
	tryClaimRefused = "claim_refused"
	tryUnreachable  = "licence_service_unreachable"
	tryUpgrade      = "upgrade_required"
	tryOffline      = "online_disabled"
	tryClock        = "clock_wrong"

	refusalsShown = 3
	releaseNow    = 15 * time.Second
	busyTries     = 3
	busyPause     = 2 * time.Second

	// movedAfter is how long a home has to accept reports from another cluster until this server counts as moved. A gap longer than movedPause is not counted.
	movedAfter = 24 * time.Hour
	movedPause = 3 * maxReportEvery
)

func licenceOf(v license.Verified) licenceInfo {
	owner := ownerOwn
	switch {
	case v.Payload == nil:
		owner = ownerNone
	case v.Provided():
		owner = ownerProvided
	}
	return licenceInfo{State: string(v.State), Owner: owner}
}

// wantLicence makes the secret that a claim for this membership needs. It never leaves this server, except to the licence service.
func (m *member) wantLicence(ctx context.Context, q *db.Queries, row db.MspFleetHome, now time.Time) error {
	secret, hash := license.NewClaimSecret()
	sealed, err := m.seal(row.HomeHost, secret)
	if err != nil {
		return err
	}
	return q.InsertFleetLicenceRequest(ctx, db.InsertFleetLicenceRequestParams{HomeID: row.ID, SecretEnc: &sealed, SecretHash: hash, CreatedAt: pgtime.From(now)})
}

// askForLicence returns the request that goes into every report while this server wants a licence, and the licence it was judged on.
// An error must stop the report: without the request the home would end the licence for good.
func (m *member) askForLicence(ctx context.Context, row db.MspFleetHome) (*licenceInfo, *licenceRequest, error) {
	r, err := m.d.Queries.GetFleetLicenceRequest(ctx, row.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	verdict, v, err := m.lic.JudgeProvided(ctx, deref(r.LicenceID))
	if err != nil {
		return nil, nil, err
	}
	held := licenceOf(v)
	if verdict != license.ProvidedAsk {
		return &held, nil, nil
	}
	ask := &licenceRequest{SecretHash: r.SecretHash, LastError: r.LastError, Claim: over(r.NextTryAt, longestPause, m.now())}
	if !m.lic.OnlineAvailable() {
		offline := tryOffline
		ask.Claim, ask.LastError = false, &offline
	}
	return &held, ask, nil
}

// installLicence redeems a claim code at the licence service. The code is not kept: after a failure the next report asks for another one.
func (m *member) installLicence(ctx context.Context, row db.MspFleetHome, code string) error {
	r, err := m.d.Queries.GetFleetLicenceRequest(ctx, row.ID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && r.SecretEnc == nil) {
		return nil
	}
	if err != nil {
		return err
	}
	secret, ok := m.open(row.HomeHost, *r.SecretEnc)
	if !ok {
		m.log.Error("fleet: the stored licence secret cannot be read; leave the fleet and join again", "home", row.HomeHost)
		return m.noteTry(ctx, r, tryClaimRefused, refusalsShown, waitClaims)
	}
	claim := license.ProvidedClaim{Code: code, Secret: secret, InstalledID: deref(r.LicenceID), JoinedOn: deref(row.ClusterID),
		Active: func(ctx context.Context) (bool, error) {
			cur, err := m.d.Queries.GetFleetLicenceRequest(ctx, row.ID)
			return cur.SecretEnc != nil, err
		},
		Installing: func(ctx context.Context, in license.ProvidedInstall) (bool, error) {
			n, err := m.d.Queries.NoteFleetLicenceInstall(ctx, db.NoteFleetLicenceInstallParams{HomeID: row.ID, LicenceID: &in.LicenceID, ActivationID: &in.ActivationID})
			return n == 1, err
		}}
	for try := 1; ; try++ {
		_, err = m.lic.RedeemProvidedClaim(ctx, claim)
		if flowCode(err) != "provision_in_progress" || try == busyTries {
			break
		}
		waitUntil(ctx, time.Now().Add(busyPause))
	}
	if err == nil {
		return m.noteTry(ctx, r, "", 0, 0)
	}
	m.log.Warn("fleet: the provided licence was not installed", "home", row.HomeHost, "error", err)
	why, refusals, wait := judgeTry(err, r.Refusals)
	return m.noteTry(ctx, r, why, refusals, wait)
}

func flowCode(err error) string {
	if fe, ok := errors.AsType[*license.FlowError](err); ok {
		return fe.Code
	}
	return ""
}

// judgeTry says what to tell the home, how many codes were refused in a row, and how long to wait. No wait means that the next report asks for a code.
func judgeTry(err error, refusals int32) (why string, refused int32, wait time.Duration) {
	fe, ok := errors.AsType[*license.FlowError](err)
	if !ok {
		return "", refusals, 0
	}
	switch fe.Code {
	case "claim_invalid", "claim_expired", "claim_used":
		if refusals+1 < refusalsShown {
			return tryClaimRefused, refusals + 1, 0
		}
		return tryClaimRefused, refusals + 1, min(waitClaims<<min(refusals+1-refusalsShown, 10), maxRetryAfter)
	case "licence_inactive", "licence_bound_elsewhere", "activation_document_rejected":
		return tryClaimRefused, refusals, waitClaims
	case "no_acceptable_key":
		return tryUpgrade, refusals, waitBug
	case string(license.ProvidedClock):
		return tryClock, refusals, 3 * time.Hour
	case "rate_limited":
		secs, _ := fe.Extra["retry_after"].(int)
		return tryUnreachable, refusals, min(max(time.Duration(secs)*time.Second, time.Minute), maxRetryAfter)
	case "license_server_unreachable", "license_service_unavailable", "license_server_error":
		return tryUnreachable, refusals, 15 * time.Minute
	}
	return "", refusals, 0
}

func (m *member) noteTry(ctx context.Context, r db.MspFleetLicenceRequest, why string, refusals int32, wait time.Duration) error {
	next := pgtype.Timestamp{}
	if wait > 0 {
		next = pgtime.From(m.now().Add(wait))
	}
	return m.d.Queries.NoteFleetLicenceTry(context.WithoutCancel(ctx), db.NoteFleetLicenceTryParams{HomeID: r.HomeID, LastError: textOrNil(why), Refusals: refusals, NextTryAt: next})
}

func joinedOn(ctx context.Context, d *database.DB, activationID string) (cluster string, err error) {
	cluster, err = d.Queries.GetFleetClusterOfActivation(ctx, &activationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return cluster, err
}

func homeNow(ctx context.Context, d *database.DB) (*license.FleetHome, error) {
	row, err := d.Queries.GetCurrentFleetHome(ctx)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && row.State != stateJoined) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &license.FleetHome{Host: row.HomeHost, Name: row.HomeName}, nil
}

// copied counts a cluster that cannot be read any more as another one.
func copied(row db.MspFleetHome, cluster string) bool {
	return row.ClusterID != nil && *row.ClusterID != cluster
}

// settleCluster says which cluster counts for row after the home has accepted a report from cluster at now. A copy cannot stay accepted for movedAfter
// beside the original: both use the same report numbers, so the home pauses them.
func settleCluster(row db.MspFleetHome, cluster string, now time.Time) (own, next *string, since pgtype.Timestamp) {
	if !copied(row, cluster) {
		return row.ClusterID, nil, pgtype.Timestamp{}
	}
	pause := now.Sub(row.LastOkAt.Time)
	if !row.NewClusterSince.Valid || deref(row.NewClusterID) != cluster || pause < 0 {
		return row.ClusterID, &cluster, pgtime.From(now)
	}
	since = row.NewClusterSince
	if pause > movedPause {
		since = pgtime.From(since.Time.Add(pause))
	}
	if now.Sub(since.Time) < movedAfter {
		return row.ClusterID, &cluster, since
	}
	return textOrNil(cluster), nil, pgtype.Timestamp{}
}

// finishReleases gives back what this server installed for a membership it has left. A mark stays until it is done, also over a restart.
func (m *member) finishReleases(ctx context.Context) error {
	due, err := m.d.Queries.ListFleetReleases(ctx)
	errs := []error{err}
	for _, r := range due {
		err := m.lic.ReleaseProvided(ctx, license.ProvidedInstall{LicenceID: deref(r.LicenceID), ActivationID: deref(r.ActivationID)})
		if err == nil {
			err = m.d.Queries.FleetReleaseDone(ctx, r.HomeID)
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// memberLicenceView never says why a licence is late or paused: that is between the MSP and PatchMon.
type memberLicenceView struct {
	State     string  `json:"state"`
	LastError *string `json:"last_error"`
}

func viewMemberLicence(ctx context.Context, d *database.DB, lic *license.Service, homeID string) (*memberLicenceView, error) {
	r, err := d.Queries.GetFleetLicenceRequest(ctx, homeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	verdict, _, err := lic.JudgeProvided(ctx, deref(r.LicenceID))
	if err != nil {
		return nil, err
	}
	v := &memberLicenceView{}
	switch verdict {
	case license.ProvidedAsk:
		v.State = "on_its_way"
		if v.LastError = r.LastError; deref(r.LastError) == tryClaimRefused && r.Refusals < refusalsShown {
			v.LastError = nil
		}
		if !lic.OnlineAvailable() {
			v.LastError = textOrNil(tryOffline)
		}
	case license.ProvidedInstalled:
		v.State = "installed"
	case license.ProvidedOwnSuspended:
		v.State = "own_suspended"
	case license.ProvidedEnvFile:
		v.State = "own_file"
	case license.ProvidedClock:
		v.State = tryClock
	case license.ProvidedInvalid:
		v.State = tryUpgrade
	default:
		v.State = ownerOwn
	}
	return v, nil
}
