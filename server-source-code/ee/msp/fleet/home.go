package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	codeLife       = 7 * 24 * time.Hour
	selfCodeLife   = 24 * time.Hour
	joinRepeatFor  = 10 * time.Minute
	rememberIDs    = 12
	notAnsweringIn = 3 * reportEvery

	reasonLeft     = "left"
	reasonNotOurs  = "not_ours"
	reasonRemoved  = "removed"
	reasonReplaced = "replaced"
)

var errRefused = errors.New("fleet: refused")

func inTx(ctx context.Context, d *database.DB, fn func(q *db.Queries) error) error {
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(d.Queries.WithTx(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// inEndingTx is inTx for work that can end memberships: what endMember collects is announced once the commit has succeeded.
func inEndingTx(ctx context.Context, d *database.DB, fn func(q *db.Queries, ended *[]db.MspFleetMember) error) error {
	var ended []db.MspFleetMember
	if err := inTx(ctx, d, func(q *db.Queries) error { return fn(q, &ended) }); err != nil {
		return err
	}
	for _, m := range ended {
		runEnded(ctx, m)
	}
	return nil
}

func refuseMissing(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errRefused
	}
	return err
}

func uniqueViolation(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	return ok && pgErr.Code == "23505"
}

func findCode(ctx context.Context, q *db.Queries, secret string) (db.MspFleetCode, error) {
	if !validRandomText(secret, secretBytes) {
		return db.MspFleetCode{}, errRefused
	}
	hash := hashCode(secret)
	c, err := q.FindFleetCode(ctx, hash)
	if err != nil {
		return db.MspFleetCode{}, refuseMissing(err)
	}
	if !sameHash(c.SecretHash, hash) {
		return db.MspFleetCode{}, errRefused
	}
	return c, nil
}

func codeOpen(c db.MspFleetCode, now time.Time) bool {
	return !c.UsedAt.Valid && !c.CancelledAt.Valid && now.Before(c.ExpiresAt.Time)
}

func mayLookUp(ctx context.Context, d *database.DB, c db.MspFleetCode, req lookupRequest, now time.Time) error {
	if codeOpen(c, now) {
		return nil
	}
	if !c.UsedAt.Valid || !validHash(req.TokenHash) {
		return errRefused
	}
	m, err := d.Queries.GetFleetMemberByCode(ctx, c.ID)
	if err != nil {
		return refuseMissing(err)
	}
	if !repeatsJoin(c, m, req.TokenHash, now) {
		return errRefused
	}
	return nil
}

func repeatsJoin(c db.MspFleetCode, m db.MspFleetMember, tokenHash string, now time.Time) bool {
	return sameHash(m.TokenHash, tokenHash) && !m.EndedAt.Valid && now.Sub(c.UsedAt.Time) <= joinRepeatFor
}

func labelsJSON(s summary) []byte {
	if len(s.Labels) == 0 {
		return nil
	}
	b, _ := json.Marshal(s.Labels)
	return b
}

func acceptJoin(ctx context.Context, d *database.DB, found db.MspFleetCode, req joinRequest, ownInstallID string, w who, now time.Time) (member db.MspFleetMember, confirmed bool, err error) {
	if req.InstallID == ownInstallID {
		return member, false, errRefused
	}
	err = inEndingTx(ctx, d, func(q *db.Queries, ended *[]db.MspFleetMember) error {
		client, err := q.LockFleetClient(ctx, found.ClientID)
		if err != nil {
			return refuseMissing(err)
		}
		code, err := q.LockFleetCode(ctx, found.ID)
		if err != nil {
			return refuseMissing(err)
		}
		if code.UsedAt.Valid {
			m, err := q.GetFleetMemberByCode(ctx, code.ID)
			if err != nil {
				return refuseMissing(err)
			}
			if m.InstallID != req.InstallID || !repeatsJoin(code, m, req.TokenHash, now) {
				return errRefused
			}
			member = m
			return nil
		}
		if !codeOpen(code, now) {
			return errRefused
		}
		switch old, err := q.LockCurrentFleetMember(ctx, client.ID); {
		case err == nil:
			if err := endMember(ctx, q, ended, client, old, reasonReplaced, w, now); err != nil {
				return err
			}
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		if n, err := q.UseFleetCode(ctx, db.UseFleetCodeParams{ID: code.ID, UsedAt: pgtime.From(now)}); err != nil {
			return err
		} else if n != 1 {
			return errRefused
		}
		p := db.InsertFleetMemberParams{
			ID: uuid.NewString(), ClientID: client.ID, CodeID: code.ID, TokenHash: req.TokenHash, InstallID: req.InstallID, JoinedAt: pgtime.From(now), LastIp: w.ip,
			ProductVersion: req.Summary.Version, LicenceState: knownOr(req.Summary.Licence.State, licenceStates), LicenceOwner: knownOr(req.Summary.Licence.Owner, licenceOwners),
			HostsTotal: req.Summary.Hosts.Total, HostsActive30d: req.Summary.Hosts.Active30d, HostsOutdated: req.Summary.Hosts.Outdated, HostsSecurity: req.Summary.Hosts.Security,
			SecurityUpdates: req.Summary.SecurityUpdates, Labels: labelsJSON(req.Summary),
		}
		if code.ConfirmsItself {
			p.Address, p.ConfirmedAt, p.ConfirmedByCode, confirmed = req.Address, pgtime.From(now), true, true
		} else {
			p.NewAddress = req.Address
		}
		member, err = q.InsertFleetMember(ctx, p)
		if uniqueViolation(err) {
			return errRefused
		}
		if err != nil {
			return err
		}
		meta := memberMeta(client, member.ID)
		meta["install_id"], meta["confirmed_by_code"] = member.InstallID, code.ConfirmsItself
		return audit(ctx, q, auditMemberJoined, w, true, meta)
	})
	if err != nil {
		return db.MspFleetMember{}, false, err
	}
	return member, confirmed, nil
}

func endMember(ctx context.Context, q *db.Queries, ended *[]db.MspFleetMember, client db.MspFleetClient, m db.MspFleetMember, reason string, w who, now time.Time) error {
	m.EndedAt, m.EndedReason = pgtime.From(now), &reason
	if err := q.EndFleetMember(ctx, db.EndFleetMemberParams{ID: m.ID, EndedAt: m.EndedAt, EndedReason: m.EndedReason}); err != nil {
		return err
	}
	*ended = append(*ended, m)
	meta := memberMeta(client, m.ID)
	meta["reason"] = reason
	return audit(ctx, q, auditMemberEnded, w, true, meta)
}

type numberVerdict int

const (
	numberNew numberVerdict = iota
	numberRepeat
	numberClash
)

// judgeNumber tells a network retry from a second server using the same token: a retry keeps its random ID, a copy makes its own.
func judgeNumber(m db.MspFleetMember, number int64, id string) numberVerdict {
	switch {
	case slices.Contains(m.ReportIds, id):
		return numberRepeat
	case m.Renumber || number > m.ReportNumber:
		return numberNew
	}
	return numberClash
}

func findMember(ctx context.Context, q *db.Queries, token string) (string, error) {
	if !validRandomText(token, secretBytes) {
		return "", errRefused
	}
	id, err := q.FindFleetMemberByToken(ctx, hashToken(token))
	return id, refuseMissing(err)
}

func lockMember(ctx context.Context, q *db.Queries, token string) (db.MspFleetMember, error) {
	if !validRandomText(token, secretBytes) {
		return db.MspFleetMember{}, errRefused
	}
	hash := hashToken(token)
	m, err := q.LockFleetMemberByToken(ctx, hash)
	if err != nil {
		return m, refuseMissing(err)
	}
	if !sameHash(m.TokenHash, hash) {
		return m, errRefused
	}
	return m, nil
}

func addressToConfirm(m db.MspFleetMember, reported *string) *string {
	if m.ConfirmedAt.Valid && (reported == nil || (m.Address != nil && *m.Address == *reported)) {
		return nil
	}
	return reported
}

type reportOutcome int

const (
	reportNew reportOutcome = iota
	reportRepeated
	reportRemoved
)

// intervalFor is how often the home asks this member to report.
func intervalFor(db.MspFleetMember) time.Duration { return reportEvery }

func acceptReport(ctx context.Context, d *database.DB, token string, req reportRequest, w who, now time.Time) (m db.MspFleetMember, outcome reportOutcome, err error) {
	clash := false
	err = inTx(ctx, d, func(q *db.Queries) error {
		m, err = lockMember(ctx, q, token)
		if err != nil {
			return err
		}
		if m.EndedAt.Valid {
			outcome = reportRemoved
			return nil
		}
		verdict := judgeNumber(m, req.Number, req.ID)
		if verdict == numberRepeat {
			outcome = reportRepeated
			return nil
		}
		if m.PausedAt.Valid {
			return errRefused
		}
		if verdict == numberClash {
			clash = true
			if err := q.PauseFleetMember(ctx, db.PauseFleetMemberParams{ID: m.ID, PausedAt: pgtime.From(now), PausedIp: &w.ip}); err != nil {
				return err
			}
			return audit(ctx, q, auditMemberPaused, w, true, map[string]any{"membership_id": m.ID, "client_id": m.ClientID, "expected_above": m.ReportNumber, "number": req.Number})
		}
		ids := append(slices.Clone(m.ReportIds), req.ID)
		if len(ids) > rememberIDs {
			ids = ids[len(ids)-rememberIDs:]
		}
		return q.SaveFleetReport(ctx, db.SaveFleetReportParams{
			ID: m.ID, ReportNumber: req.Number, ReportIds: ids, NewAddress: addressToConfirm(m, req.Address), LastReportAt: pgtime.From(now), LastIp: w.ip,
			ProductVersion: req.Summary.Version, LicenceState: knownOr(req.Summary.Licence.State, licenceStates), LicenceOwner: knownOr(req.Summary.Licence.Owner, licenceOwners),
			HostsTotal: req.Summary.Hosts.Total, HostsActive30d: req.Summary.Hosts.Active30d, HostsOutdated: req.Summary.Hosts.Outdated, HostsSecurity: req.Summary.Hosts.Security,
			SecurityUpdates: req.Summary.SecurityUpdates, Labels: labelsJSON(req.Summary),
		})
	})
	if err == nil && clash {
		err = errRefused
	}
	return m, outcome, err
}

func acceptLeave(ctx context.Context, d *database.DB, token string, w who, now time.Time) error {
	return inEndingTx(ctx, d, func(q *db.Queries, ended *[]db.MspFleetMember) error {
		m, err := lockMember(ctx, q, token)
		if err != nil || m.EndedAt.Valid {
			return err
		}
		return endMember(ctx, q, ended, db.MspFleetClient{ID: m.ClientID}, m, reasonLeft, w, now)
	})
}
