package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/safeconv"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	stateNone    = "none"
	stateJoining = "joining"
	stateJoined  = "joined"

	withPage = "page"
	withEnv  = "env"

	reasonRefused     = "refused"
	reasonUnreachable = "unreachable"
	reasonCancelled   = "cancelled"

	failUnreachable = "home_unreachable"
	failRefused     = "refused"
	failBusy        = "rate_limited"
	failToken       = "token_unreadable"
	failCodeRefused = "code_refused"
	failCodeInvalid = "code_invalid"

	joinTries     = 2
	envJoinRetry  = time.Minute
	envJoinFor    = 7 * 24 * time.Hour
	leaveNoticeIn = 30 * 24 * time.Hour
	maxBackoff    = 15 * time.Minute
)

var (
	errAlreadyJoined = errors.New("fleet: already joined")
	errCodeTried     = errors.New("fleet: this server has already tried this code")
	errNotJoined     = errors.New("fleet: not joined")
	errNoEncryption  = errors.New("fleet: no encryption key")
)

type member struct {
	d       *database.DB
	lic     *license.Service
	ent     func(ctx context.Context) license.Entitlements
	enc     *util.Encryption
	client  homeClient
	now     func() time.Time
	log     *slog.Logger
	install string
}

type sealedToken struct {
	Version int    `json:"v"`
	Install string `json:"install"`
	Home    string `json:"home"`
	Token   string `json:"token"`
}

const sealVersion = 1

// seal ties the token to this context and this home, because one process key serves every context.
func (m *member) seal(home, token string) (string, error) {
	if m.enc == nil {
		return "", errNoEncryption
	}
	b, err := json.Marshal(sealedToken{Version: sealVersion, Install: m.install, Home: home, Token: token})
	if err != nil {
		return "", err
	}
	return m.enc.Encrypt(string(b))
}

func (m *member) unseal(home, stored string) (string, bool) {
	token, ok := m.open(home, stored)
	return token, ok && validRandomText(token, secretBytes)
}

func (m *member) open(home, stored string) (string, bool) {
	var s sealedToken
	if json.Unmarshal([]byte(util.DecryptStored(m.enc, stored)), &s) != nil || s.Version != sealVersion || s.Install != m.install || s.Home != home {
		return "", false
	}
	return s.Token, true
}

func spread(d time.Duration) time.Duration {
	tenth := int64(d) / 10
	return d + time.Duration(rand.Int64N(2*tenth+1)-tenth)
}

func backoff(every time.Duration, failures int32) time.Duration {
	d := every << min(max(failures-1, 0), 10)
	return spread(min(d, maxBackoff))
}

func clampInterval(seconds int) time.Duration {
	return min(max(time.Duration(min(max(seconds, 0), 86400))*time.Second, minReportEvery), maxReportEvery)
}

func reportWait(seconds int) time.Duration {
	return min(max(spread(clampInterval(seconds)), minReportEvery), maxReportEvery)
}

func ownVersion() string {
	if v := strings.TrimPrefix(config.DefaultVersion, "v"); reVersion.MatchString(v) {
		return v
	}
	return "unknown"
}

func (m *member) summary(ctx context.Context, shareClients bool) (summary, error) {
	out := summary{V: summaryVersion, Version: ownVersion(), Licence: licenceOf(m.ent(ctx).Licence)}
	elsewhere, err := m.lic.Elsewhere(ctx)
	if err != nil {
		return summary{}, err
	}
	if shareClients {
		c, err := countOwn(ctx, m.d, maxLabels)
		if err != nil {
			return summary{}, err
		}
		out.Hosts, out.SecurityUpdates = c.hosts, c.securityUpdates
		if rows, ok := c.rowsToSend(); ok {
			out.Labels = rows
		}
	} else {
		usage, err := store.NewLicenseStore(m.d).Usage(ctx)
		if err != nil {
			return summary{}, err
		}
		hosts, err := m.d.Queries.CountFleetHosts(ctx)
		if err != nil {
			return summary{}, err
		}
		out.Hosts = hostCounts{Total: safeconv.ClampToInt32(usage.TotalHosts), Active30d: safeconv.ClampToInt32(usage.ActiveHosts30d), Outdated: hosts.Outdated, Security: hosts.Security}
		out.SecurityUpdates = hosts.SecurityUpdates
	}
	plus := func(n *int32, more int) { *n = safeconv.ClampToInt32(int(*n) + more) }
	plus(&out.Hosts.Total, elsewhere.TotalHosts)
	plus(&out.Hosts.Active30d, elsewhere.ActiveHosts30d)
	plus(&out.Hosts.Outdated, elsewhere.Outdated)
	plus(&out.Hosts.Security, elsewhere.Security)
	plus(&out.SecurityUpdates, elsewhere.SecurityUpdates)
	return out, nil
}

func (m *member) reported(ctx context.Context, shareClients bool) (*string, summary, error) {
	address, err := ownAddress(ctx, m.d)
	if err != nil {
		return nil, summary{}, err
	}
	s, err := m.summary(ctx, shareClients)
	return textOrNil(address), s, err
}

// begin saves the token before anything is sent, so a lost answer can be repeated with the same one.
func (m *member) begin(ctx context.Context, code joinCode, with string, w who) (row db.MspFleetHome, token string, err error) {
	token = randomText(secretBytes)
	sealed, err := m.seal(code.host, token)
	if err != nil {
		return row, "", err
	}
	hash := code.hash()
	err = inTx(ctx, m.d, func(q *db.Queries) error {
		now := m.now()
		cur, err := q.LockCurrentFleetHome(ctx)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return err
		case cur.State == stateJoined:
			return errAlreadyJoined
		case sameHash(cur.CodeHash, hash):
			kept, ok := m.unseal(cur.HomeHost, deref(cur.TokenEnc))
			if !ok {
				return errCodeTried
			}
			row, token = cur, kept
			return nil
		}
		if _, err := q.GetFleetHomeByCode(ctx, hash); err == nil {
			return errCodeTried
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if cur.ID != "" {
			if err := endHome(ctx, q, cur, reasonCancelled, now); err != nil {
				return err
			}
		}
		row, err = q.InsertFleetHome(ctx, db.InsertFleetHomeParams{ID: uuid.NewString(), CodeHash: hash, HomeHost: code.host, TokenEnc: &sealed, JoinedWith: with,
			StartedByUserID: textOrNil(w.userID), StartedAt: pgtime.From(now), NextAt: pgtime.From(now)})
		return err
	})
	if uniqueViolation(err) {
		err = errAlreadyJoined
	}
	return row, token, err
}

func endHome(ctx context.Context, q *db.Queries, row db.MspFleetHome, reason string, now time.Time) error {
	return endHomeOn(ctx, q, row, reason, false, now)
}

// endHomeOn ends row. On a copied database nothing leaves this server, because the membership and the licence are those of the original.
func endHomeOn(ctx context.Context, q *db.Queries, row db.MspFleetHome, reason string, copied bool, now time.Time) error {
	p := db.EndFleetHomeParams{ID: row.ID, FromState: row.State, EndedAt: pgtime.From(now), EndedReason: &reason, HomeTold: !copied}
	switch {
	case copied:
	case reason == reasonLeft || reason == reasonRefused:
		// A refused repeat can follow a join the home did accept, so the home is told then too.
		p.TellHomeAt = p.EndedAt
	case reason == reasonCancelled || reason == reasonUnreachable:
		// A join may still be on its way: told too early, the home would accept it afterwards and keep a member that never reports.
		p.TellHomeAt = pgtime.From(now.Add(sendTimeout))
	}
	n, err := q.EndFleetHome(ctx, p)
	if err == nil && n == 0 {
		return errNotJoined
	}
	if err != nil {
		return err
	}
	return q.DropFleetLicenceRequest(ctx, db.DropFleetLicenceRequestParams{HomeID: row.ID, Release: reason == reasonLeft && !copied})
}

// join joins the home that code names. With licence false the person was not told of a licence, so none is asked for, whatever the home answers.
func (m *member) join(ctx context.Context, code joinCode, with string, licence bool, w who) error {
	row, token, err := m.begin(ctx, code, with, w)
	if err != nil {
		return err
	}
	address, sum, err := m.reported(ctx, row.ShareClients)
	if err != nil {
		return err
	}
	req := joinRequest{Secret: code.secret, TokenHash: hashToken(token), InstallID: m.install, Address: address, Summary: sum}
	var answer joinAnswer
	for try := 0; ; try++ {
		answer = joinAnswer{}
		err = m.client.post(ctx, row.HomeHost, joinPath, "", req, &answer)
		if err == nil && uuid.Validate(answer.MembershipID) != nil {
			err = unreachable("answer has no membership ID")
		}
		if !errors.Is(err, errHomeUnreachable) || try+1 >= joinTries || ctx.Err() != nil {
			break
		}
	}
	meta := map[string]any{"home": row.HomeHost, "with": with}
	busy, isBusy := errors.AsType[*homeBusyError](err)
	switch {
	case isBusy:
		return errors.Join(err, m.noteFailure(ctx, row, failBusy, spread(busy.after)))
	case errors.Is(err, errHomeRefused):
		meta["reason"] = failCodeRefused
		ending := inTx(ctx, m.d, func(q *db.Queries) error {
			failed := failCodeRefused
			if err := q.NoteFleetHomeFailure(ctx, db.NoteFleetHomeFailureParams{ID: row.ID, LastError: &failed, LastErrorAt: pgtime.From(m.now()), State: row.State}); err != nil {
				return err
			}
			if err := endHome(ctx, q, row, reasonRefused, m.now()); err != nil {
				return err
			}
			return audit(ctx, q, auditFleetJoinFailed, w, false, meta)
		})
		if errors.Is(ending, errNotJoined) {
			ending = nil
		}
		return errors.Join(err, ending)
	case err != nil:
		m.log.Warn("fleet: joining failed", "home", row.HomeHost, "error", err)
		return errors.Join(err, m.noteFailure(ctx, row, failUnreachable, backoff(envJoinRetry, row.Failures+1)))
	}
	licence = licence && answer.LicenceIncluded
	cluster := m.lic.ClusterIdentifier(ctx)
	return inTx(ctx, m.d, func(q *db.Queries) error {
		now := m.now()
		n, err := q.MarkFleetHomeJoined(ctx, db.MarkFleetHomeJoinedParams{ID: row.ID, MembershipID: &answer.MembershipID, HomeName: textOrNil(cleanText(answer.Name, maxNameRunes)),
			JoinedAt: pgtime.From(now), NextAt: pgtime.From(now.Add(reportWait(answer.ReportInterval))), ClusterID: textOrNil(cluster)})
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		if licence {
			if err := m.wantLicence(ctx, q, row, now); err != nil {
				return err
			}
		}
		meta["membership_id"], meta["licence_included"] = answer.MembershipID, licence
		return audit(ctx, q, auditFleetJoined, w, true, meta)
	})
}

func (m *member) noteFailure(ctx context.Context, row db.MspFleetHome, code string, wait time.Duration) error {
	now := m.now()
	return m.d.Queries.NoteFleetHomeFailure(ctx, db.NoteFleetHomeFailureParams{ID: row.ID, LastError: &code, LastErrorAt: pgtime.From(now), NextAt: pgtime.From(now.Add(wait)), State: row.State})
}

// leave ends the membership first, so that no licence can be stored for it any more, and then gives the provided licence back.
func (m *member) leave(ctx context.Context, w who) error {
	cluster := m.lic.ClusterIdentifier(ctx)
	err := inTx(ctx, m.d, func(q *db.Queries) error {
		row, err := q.LockCurrentFleetHome(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotJoined
		}
		if err != nil {
			return err
		}
		reason := reasonLeft
		if row.State == stateJoining {
			reason = reasonCancelled
		}
		here := copied(row, cluster)
		if err := endHomeOn(ctx, q, row, reason, here, m.now()); err != nil {
			return err
		}
		return audit(ctx, q, auditFleetLeft, w, true, map[string]any{"home": row.HomeHost, "membership_id": deref(row.MembershipID), "reason": reason, "home_told": !here})
	})
	if err != nil {
		return err
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseNow)
	defer cancel()
	if err := m.finishReleases(rctx); err != nil {
		m.log.Warn("fleet: the provided licence is given back by the next sweep", "error", err)
	}
	return nil
}

func (m *member) report(ctx context.Context, row db.MspFleetHome) error {
	token, ok := m.unseal(row.HomeHost, deref(row.TokenEnc))
	if !ok {
		m.log.Error("fleet: the stored token cannot be read; leave the fleet and join again", "home", row.HomeHost)
		return m.noteFailure(ctx, row, failToken, maxBackoff)
	}
	address, sum, err := m.reported(ctx, row.ShareClients)
	if err != nil {
		return err
	}
	held, ask, err := m.askForLicence(ctx, row)
	if err != nil {
		return err
	}
	if held != nil {
		sum.Licence = *held
	}
	// The home ends a provided licence for good when a member says that it has its own. A copy must not say that for the original.
	cluster := m.lic.ClusterIdentifier(ctx)
	if sum.Licence.Owner == ownerOwn && copied(row, cluster) {
		sum.Licence.Owner = unknown
	}
	open, err := m.d.Queries.OpenFleetReport(ctx, db.OpenFleetReportParams{ID: row.ID, NewID: randomText(reportIDBytes)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var answer reportAnswer
	err = m.client.post(ctx, row.HomeHost, reportPath, token, reportRequest{Number: int64(open.Number), ID: open.ReportID, Address: address, Summary: sum, LicenceRequest: ask}, &answer)
	if err == nil && !answer.Removed && answer.ReportInterval <= 0 {
		err = unreachable("answer has no report interval")
	}
	busy, isBusy := errors.AsType[*homeBusyError](err)
	switch {
	case isBusy:
		return m.noteFailure(ctx, row, failBusy, spread(busy.after))
	case errors.Is(err, errHomeRefused):
		return errors.Join(m.noteFailure(ctx, row, failRefused, backoff(reportEvery, row.Failures+1)), m.d.Queries.ForgetFleetClusterMove(ctx, row.ID))
	case err != nil:
		m.log.Warn("fleet: report not delivered", "home", row.HomeHost, "error", err)
		return m.noteFailure(ctx, row, failUnreachable, backoff(reportEvery, row.Failures+1))
	case answer.Removed:
		return m.removedByHome(ctx, row)
	}
	now := m.now()
	own, next, since := settleCluster(row, cluster, now)
	if copied(row, deref(own)) {
		m.log.Info("fleet: the home has accepted this server on its new database cluster", "home", row.HomeHost)
	}
	n, err := m.d.Queries.AnswerFleetReport(ctx, db.AnswerFleetReportParams{ID: row.ID, ReportID: &open.ReportID, LastOkAt: pgtime.From(now),
		NextAt: pgtime.From(now.Add(reportWait(answer.ReportInterval))), ClusterID: own, NewClusterID: next, NewClusterSince: since})
	if err == nil && n == 1 && ask != nil && ask.Claim && validRandomText(answer.Claim, secretBytes) {
		return m.installLicence(ctx, row, answer.Claim)
	}
	return err
}

func (m *member) removedByHome(ctx context.Context, row db.MspFleetHome) error {
	err := inTx(ctx, m.d, func(q *db.Queries) error {
		if err := endHome(ctx, q, row, reasonRemoved, m.now()); err != nil {
			return err
		}
		return audit(ctx, q, auditFleetRemoved, who{}, true, map[string]any{"home": row.HomeHost, "membership_id": deref(row.MembershipID)})
	})
	if errors.Is(err, errNotJoined) {
		return nil
	}
	return err
}

func (m *member) tellHome(ctx context.Context, row db.MspFleetHome) error {
	token, ok := m.unseal(row.HomeHost, deref(row.TokenEnc))
	if ok && m.now().Sub(row.EndedAt.Time) < leaveNoticeIn {
		err := m.client.post(ctx, row.HomeHost, leavePath, token, struct{}{}, &struct{}{})
		if busy, isBusy := errors.AsType[*homeBusyError](err); isBusy {
			return m.noteFailure(ctx, row, failBusy, spread(busy.after))
		}
		if errors.Is(err, errHomeUnreachable) {
			return m.noteFailure(ctx, row, failUnreachable, backoff(reportEvery, row.Failures+1))
		}
	}
	return m.d.Queries.ForgetFleetHomeToken(ctx, row.ID)
}

func (m *member) work(ctx context.Context, envCode string) error {
	rows, err := m.d.Queries.ListDueFleetHomes(ctx, pgtime.From(m.now()))
	if err != nil {
		return err
	}
	errs := []error{m.finishReleases(ctx)}
	for _, row := range rows {
		if ctx.Err() != nil {
			break
		}
		switch row.State {
		case stateJoined:
			errs = append(errs, m.report(ctx, row))
		case stateJoining:
			errs = append(errs, m.repeatEnvJoin(ctx, row, envCode))
		default:
			errs = append(errs, m.tellHome(ctx, row))
		}
	}
	return errors.Join(errs...)
}

func (m *member) repeatEnvJoin(ctx context.Context, row db.MspFleetHome, envCode string) error {
	code, ok := parseJoinCode(envCode)
	if !ok || !sameHash(code.hash(), row.CodeHash) || m.now().Sub(row.StartedAt.Time) > envJoinFor {
		return inTx(ctx, m.d, func(q *db.Queries) error { return endHome(ctx, q, row, reasonUnreachable, m.now()) })
	}
	return ignoreHomeAnswer(m.join(ctx, code, withEnv, true, who{}))
}

func ignoreHomeAnswer(err error) error {
	if errors.Is(err, errHomeRefused) || errors.Is(err, errHomeUnreachable) || errors.Is(err, errAlreadyJoined) || errors.Is(err, errCodeTried) {
		return nil
	}
	if _, busy := errors.AsType[*homeBusyError](err); busy {
		return nil
	}
	return err
}

func codeUntried(ctx context.Context, d *database.DB, code joinCode) (bool, error) {
	if _, err := d.Queries.GetCurrentFleetHome(ctx); err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	if _, err := d.Queries.GetFleetHomeByCode(ctx, code.hash()); err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	return true, nil
}

func (m *member) joinFromEnv(ctx context.Context, envCode string) error {
	code, ok := parseJoinCode(envCode)
	if !ok {
		return nil
	}
	if untried, err := codeUntried(ctx, m.d, code); err != nil || !untried {
		return err
	}
	return ignoreHomeAnswer(m.join(ctx, code, withEnv, true, who{}))
}
