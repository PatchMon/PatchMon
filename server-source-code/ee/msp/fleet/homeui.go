package fleet

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	statusConfirm        = "confirm"
	statusAddressChanged = "address_changed"
	statusPaused         = "paused"
	statusNotAnswering   = "not_answering"
	statusOK             = "ok"
	statusWaiting        = "waiting"
	statusCodeExpired    = "code_expired"
	statusNoCode         = "no_code"
)

var (
	errClientNotFound   = &apiError{status: http.StatusNotFound, code: "client_not_found", text: "Client not found"}
	errNameInvalid      = &apiError{status: http.StatusBadRequest, code: "name_invalid", text: "Enter a name of 1 to 100 characters"}
	errNameTaken        = &apiError{status: http.StatusConflict, code: "name_taken", text: "Another client has this name"}
	errAddressUnusable  = &apiError{status: http.StatusConflict, code: "home_address_unusable", text: "Set this server's HTTPS address in Settings and list it in CORS_ORIGIN first"}
	errNoOpenCode       = &apiError{status: http.StatusConflict, code: "no_open_code", text: "There is no open code to cancel"}
	errMemberChanged    = &apiError{status: http.StatusConflict, code: "member_changed", text: "This client has changed. Reload and check it again"}
	errNothingToConfirm = &apiError{status: http.StatusConflict, code: "nothing_to_confirm", text: "There is nothing to confirm"}
	errNotPaused        = &apiError{status: http.StatusConflict, code: "not_paused", text: "This client is not paused"}
)

func (a *api) homeRoutes(r chi.Router) {
	active, readable := a.d.License.RequireActive(Module), a.d.License.RequireReadable(Module)
	view := middleware.RequireAnyPermission(a.d.Permissions, "can_view_fleet", "can_manage_fleet")
	manage := middleware.RequirePermission("can_manage_fleet", a.d.Permissions)
	r.With(a.requireServed, view, readable).Get("/fleet/clients.csv", a.clientsCSV)
	r.With(a.requireServed, view, readable).Get("/fleet/client-totals", a.clientTotals)
	r.Route("/fleet/clients", func(r chi.Router) {
		r.Use(a.requireServed)
		r.With(view, readable).Get("/", a.listClients)
		r.With(view, readable).Get("/{id}", a.getClient)
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireSameOrigin, manage)
			r.With(active).Post("/", a.createClient)
			r.With(active).Put("/{id}", a.renameClient)
			r.With(active).Post("/{id}/code", a.newCode)
			r.With(readable).Delete("/{id}/code", a.cancelCode)
			r.With(active).Post("/{id}/confirm", a.confirm)
			r.With(active).Post("/{id}/resume", a.resume)
			r.With(readable).Post("/{id}/not-ours", a.notOurs)
			r.With(readable).Delete("/{id}", a.removeClient)
		})
	})
}

type codeView struct {
	ExpiresAt      time.Time `json:"expires_at"`
	ConfirmsItself bool      `json:"confirms_itself"`
	CreatedAt      time.Time `json:"created_at"`
}

type pausedView struct {
	At time.Time `json:"at"`
	IP string    `json:"ip"`
	// IPs holds the address of the last accepted and of the clashing report, sorted: which of them is the copy is not known.
	IPs []string `json:"ips"`
}

type endedView struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
}

type summaryView struct {
	Version         string      `json:"version"`
	Licence         licenceInfo `json:"licence"`
	Hosts           hostCounts  `json:"hosts"`
	SecurityUpdates int32       `json:"security_updates"`
}

type memberView struct {
	MembershipID    string      `json:"membership_id"`
	JoinedAt        time.Time   `json:"joined_at"`
	ConfirmedAt     *time.Time  `json:"confirmed_at"`
	ConfirmedByCode bool        `json:"confirmed_by_code"`
	Address         *string     `json:"address"`
	NewAddress      *string     `json:"new_address"`
	IP              string      `json:"ip"`
	Answering       bool        `json:"answering"`
	LastReportAt    time.Time   `json:"last_report_at"`
	Paused          *pausedView `json:"paused"`
	SameServer      bool        `json:"same_server"`
	Summary         summaryView `json:"summary"`
	// ClientCount is nil when the member does not share the totals of its clients.
	ClientCount *int32          `json:"client_count"`
	Clients     []clientRowView `json:"clients,omitzero"`
}

type clientView struct {
	ID             string       `json:"id"`
	Name           string       `json:"name"`
	CreatedAt      time.Time    `json:"created_at"`
	Status         string       `json:"status"`
	NeedsAttention bool         `json:"needs_attention"`
	Code           *codeView    `json:"code"`
	Member         *memberView  `json:"member"`
	Ended          *endedView   `json:"ended"`
	ProvideLicence bool         `json:"provide_licence"`
	Reference      *string      `json:"reference"`
	Licence        *licenceView `json:"licence"`
}

type totalsView struct {
	Clients        int   `json:"clients"`
	Members        int   `json:"members"`
	NotAnswering   int   `json:"not_answering"`
	NeedsAttention int   `json:"needs_attention"`
	Hosts          int64 `json:"hosts"`
	HostsActive30d int64 `json:"hosts_active_30d"`
	Outdated       int64 `json:"outdated"`
	Security       int64 `json:"security"`
}

func timeOrNil(t pgtype.Timestamp) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func viewMember(m db.ListLatestFleetMembersRow, now time.Time) *memberView {
	v := &memberView{
		MembershipID: m.ID, JoinedAt: m.JoinedAt.Time.UTC(), ConfirmedAt: timeOrNil(m.ConfirmedAt), ConfirmedByCode: m.ConfirmedByCode,
		Address: m.Address, NewAddress: m.NewAddress, IP: m.LastIp, Answering: now.Sub(m.LastReportAt.Time) < notAnsweringIn, LastReportAt: m.LastReportAt.Time.UTC(), SameServer: m.SameServer,
		Summary: summaryView{
			Version: m.ProductVersion, Licence: licenceInfo{State: m.LicenceState, Owner: m.LicenceOwner},
			Hosts:           hostCounts{Total: m.HostsTotal, Active30d: m.HostsActive30d, Outdated: m.HostsOutdated, Security: m.HostsSecurity},
			SecurityUpdates: m.SecurityUpdates,
		},
	}
	if m.ClientCount >= 0 {
		v.ClientCount = &m.ClientCount
	}
	if m.PausedAt.Valid {
		ips := []string{m.LastIp, deref(m.PausedIp)}
		slices.Sort(ips)
		v.Paused = &pausedView{At: m.PausedAt.Time.UTC(), IP: deref(m.PausedIp), IPs: slices.Compact(ips)}
	}
	return v
}

func memberStatus(m *memberView) string {
	switch {
	case m.Paused != nil:
		return statusPaused
	case m.ConfirmedAt == nil:
		return statusConfirm
	case m.NewAddress != nil:
		return statusAddressChanged
	case !m.Answering:
		return statusNotAnswering
	}
	return statusOK
}

func viewClient(c db.MspFleetClient, code *db.MspFleetCode, last *db.ListLatestFleetMembersRow, licences map[string]db.MspFleetLicence, now time.Time) clientView {
	v := clientView{ID: c.ID, Name: c.Name, CreatedAt: c.CreatedAt.Time.UTC(), ProvideLicence: c.ProvideLicence}
	if last != nil {
		v.Reference = textOrNil(reference(last.ID))
	}
	if code != nil && codeOpen(*code, now) {
		v.Code = &codeView{ExpiresAt: code.ExpiresAt.Time.UTC(), ConfirmsItself: code.ConfirmsItself, CreatedAt: code.CreatedAt.Time.UTC()}
	}
	if last != nil && !last.EndedAt.Valid {
		v.Member = viewMember(*last, now)
		v.Status = memberStatus(v.Member)
		v.NeedsAttention = v.Status != statusOK
		if l, ok := licences[last.ID]; ok {
			v.Licence = viewLicence(l)
			v.NeedsAttention = v.NeedsAttention || v.Licence.needsHelp()
		}
		return v
	}
	if last != nil {
		v.Ended = &endedView{At: last.EndedAt.Time.UTC(), Reason: deref(last.EndedReason)}
	}
	switch {
	case v.Code != nil:
		v.Status = statusWaiting
	case code != nil && !code.UsedAt.Valid && !code.CancelledAt.Valid:
		v.Status = statusCodeExpired
	case v.Ended != nil && (code == nil || code.UsedAt.Valid):
		v.Status = v.Ended.Reason
	default:
		v.Status = statusNoCode
	}
	return v
}

func loadClients(ctx context.Context, d *database.DB, id *string, now time.Time) ([]clientView, error) {
	clients, err := d.Queries.ListFleetClients(ctx, id)
	if err != nil {
		return nil, err
	}
	codes, err := d.Queries.ListLatestFleetCodes(ctx, id)
	if err != nil {
		return nil, err
	}
	members, err := d.Queries.ListLatestFleetMembers(ctx, id)
	if err != nil {
		return nil, err
	}
	rows, err := d.Queries.ListFleetLicences(ctx, id)
	if err != nil {
		return nil, err
	}
	licences := make(map[string]db.MspFleetLicence, len(rows))
	for _, l := range rows {
		licences[l.MembershipID] = l
	}
	codeOf, memberOf := make(map[string]*db.MspFleetCode, len(codes)), make(map[string]*db.ListLatestFleetMembersRow, len(members))
	for i := range codes {
		codeOf[codes[i].ClientID] = &codes[i]
	}
	for i := range members {
		memberOf[members[i].ClientID] = &members[i]
	}
	out := make([]clientView, 0, len(clients))
	for _, c := range clients {
		out = append(out, viewClient(c, codeOf[c.ID], memberOf[c.ID], licences, now))
	}
	slices.SortStableFunc(out, func(a, b clientView) int {
		switch {
		case a.NeedsAttention == b.NeedsAttention:
			return 0
		case a.NeedsAttention:
			return -1
		}
		return 1
	})
	return out, nil
}

func totals(clients []clientView) totalsView {
	t := totalsView{Clients: len(clients)}
	for _, c := range clients {
		if c.NeedsAttention {
			t.NeedsAttention++
		}
		if c.Member == nil || c.Member.ConfirmedAt == nil {
			continue
		}
		t.Members++
		if !c.Member.Answering {
			t.NotAnswering++
		}
		h := c.Member.Summary.Hosts
		t.Hosts += int64(h.Total)
		t.HostsActive30d += int64(h.Active30d)
		t.Outdated += int64(h.Outdated)
		t.Security += int64(h.Security)
	}
	return t
}

// ownAddress is this server's address in the stored settings, never the one a request came in on, so that it stays the same between reports.
func ownAddress(ctx context.Context, d *database.DB) (string, error) {
	s, err := store.NewSettingsStore(d).GetFirst(ctx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if err == nil {
		if a := cleanAddress(s.ServerURL); a != "" {
			return a, nil
		}
	}
	if e := hostctx.EntryFromContext(ctx); e != nil {
		return cleanAddress("https://" + e.Host), nil
	}
	return "", nil
}

func reachableHost(r *http.Request, address string) string {
	host, https := strings.CutPrefix(address, "https://")
	if !https || !middleware.CORSAllowsHost(r, host) {
		return ""
	}
	return host
}

func (a *api) homeName(ctx context.Context) string {
	if p := a.d.License.Entitlements(ctx).Licence.Payload; p != nil {
		return cleanText(p.Customer, maxNameRunes)
	}
	return ""
}

func (a *api) listClients(w http.ResponseWriter, r *http.Request) {
	d := a.db(r)
	clients, err := loadClients(r.Context(), d, nil, a.m.now())
	if err != nil {
		a.answer(w, r, 0, nil, err)
		return
	}
	address, err := ownAddress(r.Context(), d)
	if err != nil {
		a.answer(w, r, 0, nil, err)
		return
	}
	if err := a.hideBilling(r.Context(), clients); err != nil {
		a.answer(w, r, 0, nil, err)
		return
	}
	me, err := identify(r.Context(), a.d.License)
	if err != nil {
		a.answer(w, r, 0, nil, err)
		return
	}
	own, err := a.own(r.Context(), d)
	if err != nil {
		a.answer(w, r, 0, nil, err)
		return
	}
	a.pageOpened(r.Context(), d)
	family, err := loadFamily(r.Context(), d, me, a.m.now())
	a.answer(w, r, http.StatusOK, map[string]any{"clients": clients, "totals": totals(clients), "family": family, "own": own.view(),
		"home": map[string]any{"address": textOrNil(address), "usable": reachableHost(r, address) != ""}}, err)
}

// hideBilling takes out that the MSP has an unpaid invoice, unless the person may manage the fleet.
func (a *api) hideBilling(ctx context.Context, clients []clientView) error {
	role, _ := ctx.Value(middleware.UserRoleKey).(string)
	p, err := a.d.Permissions.GetByRole(ctx, role)
	if err != nil || (p != nil && middleware.HasPermission(p, "can_manage_fleet")) {
		return err
	}
	for _, c := range clients {
		if c.Licence != nil && deref(c.Licence.Reason) == whyOverdue {
			c.Licence.Reason = nil
		}
	}
	return nil
}

func (a *api) client(ctx context.Context, d *database.DB, id string) (clientView, error) {
	if uuid.Validate(id) != nil {
		return clientView{}, errClientNotFound
	}
	clients, err := loadClients(ctx, d, &id, a.m.now())
	if err != nil {
		return clientView{}, err
	}
	if len(clients) == 0 {
		return clientView{}, errClientNotFound
	}
	if m := clients[0].Member; m != nil && m.ClientCount != nil {
		if m.Clients, err = memberRows(ctx, d, m.MembershipID); err != nil {
			return clientView{}, err
		}
	}
	return clients[0], a.hideBilling(ctx, clients)
}

func (a *api) answerClient(w http.ResponseWriter, r *http.Request, id string, err error) {
	var c clientView
	if err == nil {
		c, err = a.client(r.Context(), a.db(r), id)
	}
	a.answer(w, r, http.StatusOK, map[string]any{"client": c}, err)
}

func (a *api) getClient(w http.ResponseWriter, r *http.Request) {
	a.answerClient(w, r, chi.URLParam(r, "id"), nil)
}

type newCodeRequest struct {
	Name           string `json:"name"`
	ConfirmsItself bool   `json:"confirms_itself"`
	ProvideLicence bool   `json:"provide_licence"`
}

func (a *api) createClient(w http.ResponseWriter, r *http.Request) {
	var req newCodeRequest
	err := readBody(w, r, &req)
	name, valid := clientName(req.Name)
	if err == nil && !valid {
		err = errNameInvalid
	}
	a.issueCode(w, r, err, req.ConfirmsItself, &req.ProvideLicence, func(ctx context.Context, q *db.Queries, by who, now time.Time) (db.MspFleetClient, error) {
		c := db.MspFleetClient{ID: uuid.NewString(), Name: name}
		if err := q.InsertFleetClient(ctx, db.InsertFleetClientParams{ID: c.ID, Name: name, CreatedByUserID: textOrNil(by.userID), CreatedAt: pgtime.From(now)}); uniqueViolation(err) {
			return c, errNameTaken
		} else if err != nil {
			return c, err
		}
		return c, audit(ctx, q, auditClientCreated, by, true, map[string]any{"client_id": c.ID, "client": name})
	})
}

func clientName(raw string) (string, bool) {
	name := strings.TrimSpace(raw)
	return name, name != "" && cleanText(name, maxNameRunes) == name
}

func (a *api) renameClient(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	err := readBody(w, r, &req)
	name, valid := clientName(req.Name)
	if err == nil && !valid {
		err = errNameInvalid
	}
	if err != nil {
		a.answer(w, r, 0, nil, err)
		return
	}
	a.change(w, r, func(ctx context.Context, q *db.Queries, c db.MspFleetClient, by who, _ time.Time) error {
		if err := q.RenameFleetClient(ctx, db.RenameFleetClientParams{ID: c.ID, Name: name}); uniqueViolation(err) {
			return errNameTaken
		} else if err != nil {
			return err
		}
		return audit(ctx, q, auditClientRenamed, by, true, map[string]any{"client_id": c.ID, "client": name, "was": c.Name})
	})
}

func (a *api) newCode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ConfirmsItself bool  `json:"confirms_itself"`
		ProvideLicence *bool `json:"provide_licence"`
	}
	err := readBody(w, r, &req)
	id := chi.URLParam(r, "id")
	a.issueCode(w, r, err, req.ConfirmsItself, req.ProvideLicence, func(ctx context.Context, q *db.Queries, by who, now time.Time) (db.MspFleetClient, error) {
		c, err := lockClient(ctx, q, id)
		if err != nil {
			return c, err
		}
		n, err := q.CancelFleetCode(ctx, db.CancelFleetCodeParams{ClientID: id, CancelledAt: pgtime.From(now)})
		if err != nil || n == 0 {
			return c, err
		}
		return c, audit(ctx, q, auditCodeCancelled, by, true, map[string]any{"client_id": c.ID, "client": c.Name, "reason": reasonReplaced})
	})
}

func lockClient(ctx context.Context, q *db.Queries, id string) (db.MspFleetClient, error) {
	if uuid.Validate(id) != nil {
		return db.MspFleetClient{}, errClientNotFound
	}
	c, err := q.LockFleetClient(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, errClientNotFound
	}
	return c, err
}

func (a *api) issueCode(w http.ResponseWriter, r *http.Request, err error, confirmsItself bool, provideLicence *bool, client func(ctx context.Context, q *db.Queries, by who, now time.Time) (db.MspFleetClient, error)) {
	ctx, d, by, now := r.Context(), a.db(r), whoIs(r), a.m.now()
	var host string
	if err == nil {
		var address string
		if address, err = ownAddress(ctx, d); err == nil {
			if host = reachableHost(r, address); host == "" {
				err = errAddressUnusable
			}
		}
	}
	var me serverID
	if err == nil {
		me, err = identify(ctx, a.d.License)
	}
	if err != nil {
		a.answer(w, r, 0, nil, err)
		return
	}
	text, code := newJoinCode(host)
	life := codeLife
	if confirmsItself {
		life = selfCodeLife
	}
	expires := now.Add(life)
	var c db.MspFleetClient
	err = inTx(ctx, d, func(q *db.Queries) error {
		var err error
		if c, err = client(ctx, q, by, now); err != nil {
			return err
		}
		if provideLicence != nil && *provideLicence != c.ProvideLicence {
			if err := q.SetFleetClientProvidesLicence(ctx, db.SetFleetClientProvidesLicenceParams{ID: c.ID, ProvideLicence: *provideLicence}); err != nil {
				return err
			}
			c.ProvideLicence = *provideLicence
		}
		if c.ProvideLicence {
			if err := refusePromise(ctx, q, me, now); err != nil {
				return err
			}
		}
		id := uuid.NewString()
		if err := q.InsertFleetCode(ctx, db.InsertFleetCodeParams{ID: id, ClientID: c.ID, SecretHash: code.hash(), ConfirmsItself: confirmsItself,
			CreatedByUserID: textOrNil(by.userID), CreatedAt: pgtime.From(now), ExpiresAt: pgtime.From(expires), LicenceIncluded: c.ProvideLicence}); err != nil {
			return err
		}
		return audit(ctx, q, auditCodeCreated, by, true, map[string]any{"client_id": c.ID, "client": c.Name, "code_id": id, "confirms_itself": confirmsItself, "provide_licence": c.ProvideLicence, "expires_at": expires})
	})
	var view clientView
	if err == nil {
		view, err = a.client(ctx, d, c.ID)
	}
	a.answer(w, r, http.StatusCreated, map[string]any{"client": view, "code": text, "expires_at": expires}, err)
}

func (a *api) change(w http.ResponseWriter, r *http.Request, fn func(ctx context.Context, q *db.Queries, c db.MspFleetClient, by who, now time.Time) error) {
	id := chi.URLParam(r, "id")
	err := inTx(r.Context(), a.db(r), func(q *db.Queries) error {
		c, err := lockClient(r.Context(), q, id)
		if err != nil {
			return err
		}
		return fn(r.Context(), q, c, whoIs(r), a.m.now())
	})
	a.answerClient(w, r, id, err)
}

func (a *api) cancelCode(w http.ResponseWriter, r *http.Request) {
	a.change(w, r, func(ctx context.Context, q *db.Queries, c db.MspFleetClient, by who, now time.Time) error {
		n, err := q.CancelFleetCode(ctx, db.CancelFleetCodeParams{ClientID: c.ID, CancelledAt: pgtime.From(now)})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNoOpenCode
		}
		return audit(ctx, q, auditCodeCancelled, by, true, map[string]any{"client_id": c.ID, "client": c.Name})
	})
}

func lockShownMember(ctx context.Context, q *db.Queries, clientID, membershipID string) (db.MspFleetMember, error) {
	m, err := q.LockCurrentFleetMember(ctx, clientID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && m.ID != membershipID) {
		return m, errMemberChanged
	}
	return m, err
}

type memberRequest struct {
	MembershipID string `json:"membership_id"`
}

func (a *api) confirm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MembershipID string  `json:"membership_id"`
		Address      *string `json:"address"`
	}
	if err := readBody(w, r, &req); err != nil {
		a.answer(w, r, 0, nil, err)
		return
	}
	id := chi.URLParam(r, "id")
	err := inTx(r.Context(), a.db(r), func(q *db.Queries) error {
		ctx, by, now := r.Context(), whoIs(r), a.m.now()
		c, err := lockClient(ctx, q, id)
		if err != nil {
			return err
		}
		m, err := lockShownMember(ctx, q, c.ID, req.MembershipID)
		if err != nil {
			return err
		}
		if m.ConfirmedAt.Valid && m.NewAddress == nil {
			return errNothingToConfirm
		}
		if deref(m.NewAddress) != deref(req.Address) {
			return errMemberChanged
		}
		stored, err := q.ConfirmFleetMember(ctx, db.ConfirmFleetMemberParams{ID: m.ID, UserID: textOrNil(by.userID), ConfirmedAt: pgtime.From(now)})
		if err != nil {
			return err
		}
		if !m.ConfirmedAt.Valid && stored.LicenceSecretHash != nil {
			if err := requestLicence(ctx, q, c, stored, &licenceRequest{SecretHash: *stored.LicenceSecretHash}, by, now); err != nil {
				return err
			}
		}
		meta := memberMeta(c, m.ID)
		meta["address"], meta["install_id"], meta["address_only"] = deref(req.Address), m.InstallID, m.ConfirmedAt.Valid
		return audit(ctx, q, auditMemberConfirmed, by, true, meta)
	})
	a.syncSoon(r.Context())
	a.answerClient(w, r, id, err)
}

func (a *api) resume(w http.ResponseWriter, r *http.Request) {
	var req memberRequest
	if err := readBody(w, r, &req); err != nil {
		a.answer(w, r, 0, nil, err)
		return
	}
	a.change(w, r, func(ctx context.Context, q *db.Queries, c db.MspFleetClient, by who, _ time.Time) error {
		m, err := lockShownMember(ctx, q, c.ID, req.MembershipID)
		if err != nil {
			return err
		}
		if !m.PausedAt.Valid {
			return errNotPaused
		}
		if err := q.ResumeFleetMember(ctx, m.ID); err != nil {
			return err
		}
		return audit(ctx, q, auditMemberResumed, by, true, memberMeta(c, m.ID))
	})
}

func (a *api) notOurs(w http.ResponseWriter, r *http.Request) {
	var req memberRequest
	if err := readBody(w, r, &req); err != nil {
		a.answer(w, r, 0, nil, err)
		return
	}
	id := chi.URLParam(r, "id")
	err := inTx(r.Context(), a.db(r), func(q *db.Queries) error {
		c, err := lockClient(r.Context(), q, id)
		if err != nil {
			return err
		}
		m, err := lockShownMember(r.Context(), q, c.ID, req.MembershipID)
		if err != nil {
			return err
		}
		return endMember(r.Context(), q, c, m, reasonNotOurs, whoIs(r), a.m.now())
	})
	a.syncSoon(r.Context())
	a.answerClient(w, r, id, err)
}

func (a *api) removeClient(w http.ResponseWriter, r *http.Request) {
	ctx, by, now := r.Context(), whoIs(r), a.m.now()
	err := inTx(ctx, a.db(r), func(q *db.Queries) error {
		c, err := lockClient(ctx, q, chi.URLParam(r, "id"))
		if err != nil {
			return err
		}
		switch m, err := q.LockCurrentFleetMember(ctx, c.ID); {
		case err == nil:
			if err := endMember(ctx, q, c, m, reasonRemoved, by, now); err != nil {
				return err
			}
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		if _, err := q.CancelFleetCode(ctx, db.CancelFleetCodeParams{ClientID: c.ID, CancelledAt: pgtime.From(now)}); err != nil {
			return err
		}
		if err := q.RemoveFleetClient(ctx, db.RemoveFleetClientParams{ID: c.ID, RemovedAt: pgtime.From(now)}); err != nil {
			return err
		}
		return audit(ctx, q, auditClientRemoved, by, true, map[string]any{"client_id": c.ID, "client": c.Name})
	})
	a.syncSoon(ctx)
	a.answer(w, r, http.StatusOK, map[string]any{"removed": true}, err)
}
