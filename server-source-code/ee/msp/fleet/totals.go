package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/safeconv"
	"github.com/jackc/pgx/v5"
)

const (
	countTimeout  = 30 * time.Second
	maxSearch     = 100
	rowsPerPage   = 100
	mostRowsAPage = 500
	// reportRest is kept free in a report for everything but the rows.
	reportRest = 4 << 10
)

// clientRow is the totals of one client of a server. A row without a label is "Not assigned to a client".
type clientRow struct {
	Label     string `json:"label,omitempty"`
	Hosts     int32  `json:"hosts"`
	Active30d int32  `json:"active_30d"`
	Outdated  int32  `json:"outdated"`
	Security  int32  `json:"security"`
}

type clientRowView struct {
	Name      *string `json:"name"`
	Hosts     int32   `json:"hosts"`
	Active30d int32   `json:"active_30d"`
	Outdated  int32   `json:"outdated"`
	Security  int32   `json:"security"`
}

func (r clientRow) view() clientRowView {
	return clientRowView{Name: textOrNil(r.Label), Hosts: r.Hosts, Active30d: r.Active30d, Outdated: r.Outdated, Security: r.Security}
}

func viewRows(rows []clientRow) []clientRowView {
	out := make([]clientRowView, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.view())
	}
	return out
}

// withRest adds the hosts that belong to no single client, so that the rows add up to the server's total. It reports false when they already add up to more.
func withRest(total hostCounts, rows []clientRow) ([]clientRow, bool) {
	rest := [4]int64{int64(total.Total), int64(total.Active30d), int64(total.Outdated), int64(total.Security)}
	for _, r := range rows {
		for i, n := range [4]int32{r.Hosts, r.Active30d, r.Outdated, r.Security} {
			rest[i] -= int64(n)
		}
	}
	if min(rest[0], rest[1], rest[2], rest[3]) < 0 {
		return nil, false
	}
	if rest == [4]int64{} {
		return rows, true
	}
	last := clientRow{Hosts: int32(rest[0]), Active30d: int32(rest[1]), Outdated: int32(rest[2]), Security: int32(rest[3])}
	return append(rows[:len(rows):len(rows)], last), true
}

func storedRows(raw []byte) ([]clientRow, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var rows []clientRow
	return rows, json.Unmarshal(raw, &rows)
}

type ownCounts struct {
	hosts           hostCounts
	securityUpdates int32
	rows            []clientRow
	tooMany         bool
}

// countOwn counts this server's hosts, in all and per client, in one snapshot: counted apart, a host moved in between could make the clients add up to more than the server.
func countOwn(ctx context.Context, d *database.DB, most int32) (ownCounts, error) {
	tx, err := d.BeginRepeatableRead(ctx, countTimeout)
	if err != nil {
		return ownCounts{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	seats, err := q.CountLicenseSeats(ctx)
	if err != nil {
		return ownCounts{}, err
	}
	total, err := q.CountAllHosts(ctx)
	if err != nil {
		return ownCounts{}, err
	}
	updates, err := q.CountFleetHosts(ctx)
	if err != nil {
		return ownCounts{}, err
	}
	clients, err := q.CountFleetHostsPerClient(ctx, int64(most)+1)
	if err != nil {
		return ownCounts{}, err
	}
	out := ownCounts{
		hosts:           hostCounts{Total: safeconv.ClampToInt32(int(total)), Active30d: safeconv.ClampToInt32(int(seats)), Outdated: updates.Outdated, Security: updates.Security},
		securityUpdates: updates.SecurityUpdates,
	}
	if len(clients) > int(most) {
		out.tooMany = true
		return out, nil
	}
	out.rows = make([]clientRow, 0, len(clients))
	for _, c := range clients {
		out.rows = append(out.rows, clientRow{Label: rowLabel(c), Hosts: c.Hosts, Active30d: c.Active30d, Outdated: c.Outdated, Security: c.Security})
	}
	return out, nil
}

// rowsToSend is what a member reports, or false when it has too many clients for one report.
func (c ownCounts) rowsToSend() ([]clientRow, bool) {
	if c.tooMany {
		return nil, false
	}
	raw, err := json.Marshal(c.rows)
	return c.rows, err == nil && len(raw) <= reportBodyLimit-reportRest
}

func rowLabel(c db.CountFleetHostsPerClientRow) string {
	if name := cleanText(c.Name, maxNameRunes); name != "" {
		return name
	}
	return "Client " + c.ID
}

// tableRow has no numbers for an own workspace that was never counted.
type tableRow struct {
	ServerID  *string `json:"server_id"`
	Workspace bool    `json:"workspace,omitempty"`
	Server    string  `json:"server"`
	Licence   string  `json:"licence"`
	Name      *string `json:"name"`
	Hosts     *int32  `json:"hosts"`
	Active30d *int32  `json:"active_30d"`
	Outdated  *int32  `json:"outdated"`
	Security  *int32  `json:"security"`
}

// workspaceRow is an own workspace on this server, with its last counts or none.
type workspaceRow struct {
	Address   string `json:"address"`
	Label     string `json:"label"`
	Hosts     *int32 `json:"hosts"`
	Active30d *int32 `json:"active_30d"`
	Outdated  *int32 `json:"outdated"`
	Security  *int32 `json:"security"`
	at        time.Time
}

func workspaceRows(ctx context.Context, d *database.DB) ([]workspaceRow, error) {
	counted, err := workspace.LastCounts(ctx, d)
	if err != nil {
		return nil, err
	}
	out := make([]workspaceRow, 0, len(counted))
	for _, c := range counted {
		r := workspaceRow{Address: c.Address, Label: cleanText(c.Name, maxNameRunes), at: c.At}
		if r.Label == "" {
			r.Label = c.Address
		}
		if c.Known {
			number := func(n int) *int32 { v := safeconv.ClampToInt32(n); return &v }
			r.Hosts, r.Active30d, r.Outdated, r.Security = number(c.Usage.TotalHosts), number(c.Usage.ActiveHosts30d), number(c.Usage.Outdated), number(c.Usage.Security)
		}
		out = append(out, r)
	}
	return out, nil
}

type tablePage struct {
	Rows  []tableRow `json:"rows"`
	Total int32      `json:"total"`
}

type ownServer struct {
	name    string
	summary summary
	rows    []clientRow
	// workspaces are not in summary: each has a database of its own.
	workspaces []workspaceRow
}

type ownView struct {
	Summary summaryView     `json:"summary"`
	Clients []clientRowView `json:"clients"`
}

func (s ownServer) view() ownView {
	return ownView{Clients: viewRows(s.rows), Summary: summaryView{Version: s.summary.Version, Licence: s.summary.Licence, Hosts: s.summary.Hosts, SecurityUpdates: s.summary.SecurityUpdates}}
}

func loadTable(ctx context.Context, d *database.DB, own ownServer, search string, start, size int32) (tablePage, error) {
	ownRows := own.rows
	if ownRows == nil {
		ownRows = []clientRow{}
	}
	raw, err := json.Marshal(ownRows)
	if err != nil {
		return tablePage{}, err
	}
	workspaces, err := json.Marshal(append([]workspaceRow{}, own.workspaces...))
	if err != nil {
		return tablePage{}, err
	}
	p := db.ListFleetClientRowsParams{Workspaces: workspaces, Search: search, PageStart: start, PageSize: size, OwnName: own.name, OwnLicence: own.summary.Licence.Owner, OwnRows: raw}
	found, err := d.Queries.ListFleetClientRows(ctx, p)
	if err != nil {
		return tablePage{}, err
	}
	out := tablePage{Rows: make([]tableRow, 0, len(found))}
	for _, r := range found {
		out.Total = r.Total
		number := func(n int32) *int32 {
			if n < 0 {
				return nil
			}
			return &n
		}
		out.Rows = append(out.Rows, tableRow{ServerID: textOrNil(r.ServerID), Workspace: r.Workspace, Server: r.Server, Licence: r.Licence, Name: textOrNil(r.Name),
			Hosts: number(r.Hosts), Active30d: number(r.Active30d), Outdated: number(r.Outdated), Security: number(r.Security)})
	}
	if len(found) == 0 && start > 0 {
		p.PageStart, p.PageSize = 0, 1
		first, err := d.Queries.ListFleetClientRows(ctx, p)
		if err != nil {
			return tablePage{}, err
		}
		if len(first) == 1 {
			out.Total = first[0].Total
		}
	}
	return out, nil
}

func pageOf(r *http.Request) (search string, start, size int32, ok bool) {
	q := r.URL.Query()
	number := func(name string, missing, low, high int) (int32, bool) {
		if !q.Has(name) {
			return int32(missing), true
		}
		n, err := strconv.Atoi(q.Get(name))
		return safeconv.ClampToInt32(n), err == nil && n >= low && n <= high
	}
	start, startOK := number("offset", 0, 0, math.MaxInt32)
	size, sizeOK := number("limit", rowsPerPage, 1, mostRowsAPage)
	return cleanText(q.Get("search"), maxSearch), start, size, startOK && sizeOK
}

func (a *api) own(ctx context.Context, d *database.DB) (ownServer, error) {
	c, err := countOwn(ctx, d, math.MaxInt32)
	if err != nil {
		return ownServer{}, err
	}
	address, err := ownAddress(ctx, d)
	if err != nil {
		return ownServer{}, err
	}
	s := ownServer{name: "This server", summary: summary{Version: ownVersion(), Licence: licenceOf(a.d.License.Entitlements(ctx).Licence), Hosts: c.hosts, SecurityUpdates: c.securityUpdates}}
	if host, ok := strings.CutPrefix(address, "https://"); ok {
		s.name = host
	}
	s.rows, _ = withRest(c.hosts, c.rows)
	s.workspaces, err = workspaceRows(ctx, d)
	return s, err
}

func memberRows(ctx context.Context, d *database.DB, membershipID string) ([]clientRowView, error) {
	raw, err := d.Queries.GetFleetMemberRows(ctx, membershipID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && raw == nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := storedRows(raw)
	return viewRows(rows), err
}

func (a *api) clientTotals(w http.ResponseWriter, r *http.Request) {
	search, start, size, ok := pageOf(r)
	if !ok {
		a.answer(w, r, 0, nil, errInvalidRequest)
		return
	}
	d := a.db(r)
	own, err := a.own(r.Context(), d)
	var page tablePage
	if err == nil {
		page, err = loadTable(r.Context(), d, own, search, start, size)
	}
	a.answer(w, r, http.StatusOK, page, err)
}

type clientTotalsView struct {
	Enabled bool    `json:"enabled"`
	Clients int32   `json:"clients"`
	Problem *string `json:"problem"`
}

const problemTooMany = "too_many_clients"

func viewClientTotals(ctx context.Context, d *database.DB, enabled bool) (*clientTotalsView, error) {
	n, err := d.Queries.CountFleetClients(ctx)
	if err != nil {
		return nil, err
	}
	v := &clientTotalsView{Enabled: enabled, Clients: n}
	if !enabled {
		return v, nil
	}
	c, err := countOwn(ctx, d, maxLabels)
	if err != nil {
		return nil, err
	}
	if _, ok := c.rowsToSend(); !ok {
		v.Problem = textOrNil(problemTooMany)
	}
	return v, nil
}

// shareClients turns the totals per client on or off. The next report goes out at once, so that the home deletes them soon after they are turned off.
func (m *member) shareClients(ctx context.Context, on bool, w who) error {
	return inTx(ctx, m.d, func(q *db.Queries) error {
		row, err := q.LockCurrentFleetHome(ctx)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && row.State != stateJoined) {
			return errNotJoined
		}
		if err != nil || row.ShareClients == on {
			return err
		}
		if err := q.ShareFleetClients(ctx, db.ShareFleetClientsParams{ID: row.ID, ShareClients: on, NextAt: pgtime.From(m.now())}); err != nil {
			return err
		}
		return audit(ctx, q, auditFleetShares, w, true, map[string]any{"home": row.HomeHost, "membership_id": deref(row.MembershipID), "enabled": on})
	})
}

func (a *api) setClientTotals(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	err := readBody(w, r, &req)
	if err == nil && req.Enabled == nil {
		err = errInvalidRequest
	}
	if err != nil {
		a.answer(w, r, 0, nil, err)
		return
	}
	m, err := a.member(r)
	if err == nil {
		err = m.shareClients(r.Context(), *req.Enabled, whoIs(r))
	}
	if err != nil {
		a.answer(w, r, 0, nil, memberError(err, ""))
		return
	}
	if err := enqueueSend(r.Context(), a.d.Queue, hostctx.TenantHostKey(r.Context()), 0); err != nil {
		a.d.Log.Warn("fleet: the change waits for the next sweep", "error", err)
	}
	v, err := loadMembership(r.Context(), m.d, m.lic, "")
	a.answer(w, r, http.StatusOK, v, err)
}
