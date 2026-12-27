package fleet

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

const joinsAtOnce = 2

func (a *api) memberRoutes(r chi.Router) {
	r.Route("/fleet-membership", func(r chi.Router) {
		r.Use(middleware.RequirePermission("can_manage_license", a.d.Permissions))
		r.Get("/", a.membership)
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireSameOrigin, a.requireServed)
			r.With(middleware.RateLimitPerContext(a.d.Redis, "fleet-lookup", 30, time.Hour)).Post("/lookup", a.lookup)
			r.With(middleware.RateLimitPerContext(a.d.Redis, "fleet-join", 20, time.Hour)).Post("/join", a.join)
			r.Post("/leave", a.leave)
			r.Put("/client-totals", a.setClientTotals)
		})
	})
}

type homeView struct {
	Host         string  `json:"host"`
	Name         *string `json:"name"`
	NameVerified bool    `json:"name_verified"`
}

type reportsView struct {
	LastOkAt  *time.Time `json:"last_ok_at"`
	NextAt    *time.Time `json:"next_at"`
	Failures  int32      `json:"failures"`
	LastError *string    `json:"last_error"`
}

type joinErrorView struct {
	Code     string     `json:"code"`
	HomeHost *string    `json:"home_host"`
	At       *time.Time `json:"at"`
}

type lastView struct {
	Home    homeView   `json:"home"`
	EndedAt *time.Time `json:"ended_at"`
	Reason  string     `json:"reason"`
	// HomeTold is false when this server left as a copy of another one. It does not say that the home could be reached.
	HomeTold bool `json:"home_told"`
}

type membershipView struct {
	Available  bool           `json:"available"`
	State      string         `json:"state"`
	Home       *homeView      `json:"home"`
	JoinedAt   *time.Time     `json:"joined_at"`
	JoinedWith *string        `json:"joined_with"`
	Reports    *reportsView   `json:"reports"`
	Shares     []string       `json:"shares"`
	JoinError  *joinErrorView `json:"join_error"`
	Last       *lastView      `json:"last"`

	Licence *memberLicenceView `json:"licence"`

	ClientTotals *clientTotalsView `json:"client_totals"`
	// LeavesOnlyHere is true while this server counts as a copy: leaving tells nobody and keeps the licence.
	LeavesOnlyHere bool `json:"leaves_only_here"`
}

func viewHome(row db.MspFleetHome) homeView {
	return homeView{Host: row.HomeHost, Name: row.HomeName}
}

func loadMembership(ctx context.Context, d *database.DB, lic *license.Service, envCode string) (membershipView, error) {
	v := membershipView{Available: true, State: stateNone, Shares: shared}
	cur, err := d.Queries.GetCurrentFleetHome(ctx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return v, err
	}
	if err == nil {
		home := viewHome(cur)
		v.State, v.Home, v.JoinedWith = cur.State, &home, &cur.JoinedWith
		if cur.State == stateJoined {
			v.JoinedAt = timeOrNil(cur.JoinedAt)
			v.Reports = &reportsView{LastOkAt: timeOrNil(cur.LastOkAt), NextAt: timeOrNil(cur.NextAt), Failures: cur.Failures, LastError: cur.LastError}
			if v.ClientTotals, err = viewClientTotals(ctx, d, cur.ShareClients); err != nil {
				return v, err
			}
			if cur.ShareClients {
				v.Shares = append(slices.Clone(shared), sharedClients)
			}
			v.LeavesOnlyHere = copied(cur, lic.ClusterIdentifier(ctx))
			v.Licence, err = viewMemberLicence(ctx, d, lic, cur.ID)
			return v, err
		}
	}
	join, err := d.Queries.GetLastFleetJoin(ctx)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if _, ok := parseJoinCode(envCode); envCode != "" && !ok {
			v.JoinError = &joinErrorView{Code: failCodeInvalid}
		}
	case err != nil:
		return v, err
	case !join.JoinedAt.Valid && join.LastError != nil && deref(join.EndedReason) != reasonCancelled:
		v.JoinError = &joinErrorView{Code: *join.LastError, HomeHost: &join.HomeHost, At: timeOrNil(join.LastErrorAt)}
	}
	last, err := d.Queries.GetLastFleetHome(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	v.Last = &lastView{Home: viewHome(last), EndedAt: timeOrNil(last.EndedAt), Reason: deref(last.EndedReason), HomeTold: last.HomeTold}
	return v, nil
}

func (a *api) membership(w http.ResponseWriter, r *http.Request) {
	if !a.serves(r.Context()) {
		a.answer(w, r, http.StatusOK, membershipView{State: stateNone}, nil)
		return
	}
	v, err := loadMembership(r.Context(), a.db(r), a.d.License, envJoinCode())
	a.answer(w, r, http.StatusOK, v, err)
}

var errBusy = &apiError{status: http.StatusTooManyRequests, code: "rate_limited", text: "Too many requests. Try again later."}

func (a *api) oneOfFew(ctx context.Context) (release func(), ok bool) {
	v, _ := a.m.busy.LoadOrStore(hostctx.TenantHostKey(ctx), make(chan struct{}, joinsAtOnce))
	slots := v.(chan struct{})
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, true
	default:
		return nil, false
	}
}

type codeRequest struct {
	Code string `json:"code"`
}

func (c *codeRequest) text() string { return c.Code }

// joinCodeRequest says with LicenceIncluded what the person who joins was shown.
type joinCodeRequest struct {
	codeRequest
	LicenceIncluded bool `json:"licence_included"`
}

func (a *api) withCode(w http.ResponseWriter, r *http.Request, req interface{ text() string }, fn func(ctx context.Context, m *member, code joinCode) (any, error)) {
	if err := readBody(w, r, req); err != nil {
		a.answer(w, r, 0, nil, err)
		return
	}
	code, ok := parseJoinCode(req.text())
	if !ok {
		a.answer(w, r, 0, nil, &apiError{status: http.StatusBadRequest, code: failCodeInvalid, text: "This is not a valid join code"})
		return
	}
	release, ok := a.oneOfFew(r.Context())
	if !ok {
		w.Header().Set("Retry-After", "10")
		a.answer(w, r, 0, nil, naming(errBusy, code.host))
		return
	}
	defer release()
	m, err := a.member(r)
	if err != nil {
		a.answer(w, r, 0, nil, err)
		return
	}
	out, err := fn(r.Context(), m, code)
	a.answer(w, r, http.StatusOK, out, naming(memberError(err, code.host), code.host))
}

func (a *api) member(r *http.Request) (*member, error) {
	return a.m.member(r.Context(), a.db(r), a.d.License, a.enc, a.d.Log)
}

func naming(err error, home string) error {
	if e, ok := errors.AsType[*apiError](err); ok {
		named := *e
		named.home = home
		return &named
	}
	return err
}

func memberError(err error, host string) error {
	_, busy := errors.AsType[*homeBusyError](err)
	switch {
	case errors.Is(err, errAlreadyJoined):
		return &apiError{status: http.StatusConflict, code: "already_joined", text: "Leave the current fleet first"}
	case errors.Is(err, errCodeTried):
		return &apiError{status: http.StatusConflict, code: "code_used", text: "This code was already used on this server"}
	case errors.Is(err, errNotJoined):
		return &apiError{status: http.StatusConflict, code: "not_joined", text: "This server is not in a fleet"}
	case errors.Is(err, errNoEncryption):
		return &apiError{status: http.StatusServiceUnavailable, code: "encryption_unavailable", text: "This server cannot store the fleet token safely"}
	case errors.Is(err, errHomeRefused):
		return &apiError{status: http.StatusUnprocessableEntity, code: failCodeRefused, text: "The other PatchMon did not accept this code"}
	case errors.Is(err, errHomeUnreachable):
		return &apiError{status: http.StatusBadGateway, code: failUnreachable, text: "Could not reach " + host}
	case busy:
		return errBusy
	}
	return err
}

func (a *api) lookup(w http.ResponseWriter, r *http.Request) {
	a.withCode(w, r, &codeRequest{}, func(ctx context.Context, m *member, code joinCode) (any, error) {
		cur, err := m.d.Queries.GetCurrentFleetHome(ctx)
		if err == nil && cur.State == stateJoined {
			return nil, errAlreadyJoined
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if row, err := m.d.Queries.GetFleetHomeByCode(ctx, code.hash()); err == nil && row.ID != cur.ID {
			return nil, errCodeTried
		} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		req := lookupRequest{Secret: code.secret}
		if cur.ID != "" && sameHash(cur.CodeHash, code.hash()) {
			if token, ok := m.unseal(cur.HomeHost, deref(cur.TokenEnc)); ok {
				req.TokenHash = hashToken(token)
			}
		}
		var answer lookupAnswer
		if err := m.client.post(ctx, code.host, lookupPath, "", req, &answer); err != nil {
			if errors.Is(err, errHomeUnreachable) {
				m.log.Warn("fleet: looking up a join code failed", "home", code.host, "error", err)
			}
			return nil, err
		}
		expires := answer.ExpiresAt.UTC()
		if y := expires.Year(); y < 2000 || y > 9999 {
			return nil, unreachable("answer has no usable expiry")
		}
		return map[string]any{
			"home":            homeView{Host: code.host, Name: textOrNil(cleanText(answer.Name, maxNameRunes))},
			"confirms_itself": answer.ConfirmsItself, "licence_included": answer.LicenceIncluded, "code_expires_at": expires, "shares": shared,
		}, nil
	})
}

func (a *api) join(w http.ResponseWriter, r *http.Request) {
	var req joinCodeRequest
	a.withCode(w, r, &req, func(ctx context.Context, m *member, code joinCode) (any, error) {
		// A closed browser must not cut a join in half after the home has accepted it.
		jctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 28*time.Second)
		defer cancel()
		if err := m.join(jctx, code, withPage, req.LicenceIncluded, whoIs(r)); err != nil {
			return nil, err
		}
		return loadMembership(jctx, m.d, m.lic, "")
	})
}

func (a *api) leave(w http.ResponseWriter, r *http.Request) {
	m, err := a.member(r)
	if err == nil {
		err = m.leave(r.Context(), whoIs(r))
	}
	if err != nil {
		a.answer(w, r, 0, nil, memberError(err, ""))
		return
	}
	if err := enqueueSend(r.Context(), a.d.Queue, hostctx.TenantHostKey(r.Context()), 0); err != nil {
		a.d.Log.Warn("fleet: telling the home about leaving waits for the next sweep", "error", err)
	}
	v, err := loadMembership(r.Context(), m.d, m.lic, "")
	a.answer(w, r, http.StatusOK, v, err)
}
