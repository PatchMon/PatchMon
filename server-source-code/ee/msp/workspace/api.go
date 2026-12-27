package workspace

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	maxName = 200

	// Connections kept free for backups, psql and the server's own short ones.
	connectionReserve = 10

	readLimit = 5 * time.Second
	readAhead = 4
)

const (
	offMessage        = "Own workspaces are switched off on this server. Set MSP_WORKSPACES_ENABLED=true in its environment and restart it."
	unlicensedMessage = "Own workspaces need an active licence that includes them."
	noRightsMessage   = "Not available on this install: PatchMon's database user may not create databases."
	pooledMessage     = "Not available on this install: it needs a direct connection to PostgreSQL. This server connects through a connection pooler such as PgBouncer."
)

// The problems of a workspace that is not served although it should be, or could not be.
const (
	addressListed  = "address_in_cors_origin"
	databaseClosed = "database"
	notServed      = "not_served"
	upgrading      = "upgrading"

	addressListedMessage = "This address is in CORS_ORIGIN, which lists only the addresses of this server itself. Remove it there and restart the server. Until then the address stays closed."
	upgradingMessage     = "This workspace is being upgraded. Its address opens again by itself when that is done."
	notServedMessage     = "This server does not serve the workspace. Resume it to try again. If that does not help, the server log has the reason."
)

type api struct {
	d      server.ModuleDeps
	svc    *service
	checks *checks
	jobs   func(ctx context.Context, address string) (bool, error)
}

func Register() {
	server.RegisterModuleRoutes(server.ModuleRoutes{User: func(r chi.Router, d server.ModuleDeps) { newAPI(d).routes(r) }})
}

func newAPI(d server.ModuleDeps) *api {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	a := &api{d: d, checks: newChecks(), jobs: queuedJobs}
	if d.Workspaces != nil {
		main := d.DB.DB(context.Background())
		a.svc = &service{ws: d.Workspaces, db: main, audit: store.NewAuditLogsStore(main), log: d.Log}
		d.Workspaces.AnswerAddressChecks(a.checks.answer)
	}
	return a
}

func queuedJobs(ctx context.Context, address string) (bool, error) {
	in := asynq.NewInspector(queue.RedisOpts())
	defer func() { _ = in.Close() }()
	return queue.AnyJobNames(ctx, in, address)
}

func (a *api) routes(r chi.Router) {
	r.Route("/msp/workspaces", func(r chi.Router) {
		r.Use(onMain)
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequirePermission("can_view_users", a.d.Permissions), middleware.RequirePermission("can_view_hosts", a.d.Permissions))
			r.Get("/", a.list)
			r.Get("/{id}", a.get)
		})
		r.Group(func(r chi.Router) {
			r.Use(a.superadminOnly, a.switchedOn)
			r.Post("/address-checks", a.startCheck)
			r.Get("/address-checks/{id}", a.getCheck)
			r.Post("/{id}/first-password", a.firstPassword)
			r.Post("/{id}/suspend", a.suspend)
			r.Delete("/{id}", a.remove)
			r.Post("/{id}/release", a.releaseAddress)
			r.Group(func(r chi.Router) {
				r.Use(a.licensed)
				r.Post("/", a.create)
				r.Post("/{id}/continue", a.resumeCreation)
				r.Post("/{id}/resume", a.resume)
			})
		})
	})
}

func onMain(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hostctx.KindOf(r.Context()).RunsInstall() {
			refuse(w, http.StatusNotFound, "not_found", "Not found")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isSuperadmin reads the caller's row and not the role in the token.
func (a *api) isSuperadmin(r *http.Request) bool {
	id, _ := r.Context().Value(middleware.UserIDKey).(string)
	if id == "" {
		return false
	}
	u, err := a.d.Users.Store().GetByID(r.Context(), id)
	return err == nil && u != nil && u.IsActive && u.Role == "superadmin"
}

func (a *api) superadminOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.isSuperadmin(r) {
			refuse(w, http.StatusForbidden, "not_superadmin", "Only a superadmin can manage workspaces")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *api) switchedOn(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.svc == nil {
			refuse(w, http.StatusConflict, "workspaces_off", offMessage)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *api) licensed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if msp.ClientLoginsLicensed(r.Context(), a.d.License) {
			next.ServeHTTP(w, r)
			return
		}
		refusal := &license.Refusal{Body: map[string]any{"code": "module_not_available", "module": msp.Module}}
		if a.d.License != nil {
			if known := a.d.License.Refuse(r.Context(), msp.Module); known != nil {
				refusal = known
			}
		}
		refusal.Body["error"] = unlicensedMessage
		license.WriteRefusal(w, refusal)
	})
}

type serverBody struct {
	State       string           `json:"state"`
	Message     string           `json:"message"`
	Room        int              `json:"room"`
	Connections *serverUsageBody `json:"connections"`
}

// serverUsageBody is what main and every active workspace may open together, and what PostgreSQL allows.
type serverUsageBody struct {
	Needed  int `json:"needed"`
	Allowed int `json:"allowed"`
}

func (a *api) serverState(ctx context.Context) (serverBody, error) {
	if a.svc == nil {
		return serverBody{State: "off", Message: offMessage}, nil
	}
	b, err := a.svc.capacity(ctx)
	if err == nil && !msp.ClientLoginsLicensed(ctx, a.d.License) {
		b.State, b.Message, b.Room = "unlicensed", unlicensedMessage, 0
	}
	return b, err
}

func (s *service) capacity(ctx context.Context) (b serverBody, err error) {
	c, err := s.ws.Connections(ctx)
	if err != nil {
		return b, err
	}
	b.Connections = &serverUsageBody{Needed: c.Needed, Allowed: c.Allowed}
	f, err := cluster{s.db}.facts(ctx)
	if err != nil {
		return b, err
	}
	if f.pooled || !f.mayCreate {
		b.State, b.Message = "no_rights", noRightsMessage
		if f.pooled {
			b.Message = pooledMessage
		}
		return b, nil
	}
	rows, err := s.db.Queries.ListWorkspaces(ctx)
	if err != nil {
		return b, err
	}
	used := 0
	for _, r := range rows {
		if slices.Contains([]string{creating, active, suspended}, r.State) {
			used++
		}
	}
	b.Room = max(0, roomFor(c.Allowed, s.ws.MainConnections(), s.ws.ConnectionsEach())-used)
	switch {
	case c.Needed > c.Allowed:
		b.State, b.Room = "full", 0
		b.Message = fmt.Sprintf("This server and its workspaces may open %d database connections, but PostgreSQL allows %d. Pages can fail when many people work at the same time. Raise max_connections in PostgreSQL.", c.Needed, c.Allowed)
	case b.Room == 0:
		b.State = "full"
		b.Message = fmt.Sprintf("The database server has no room for another workspace: it allows %d connections. Raise max_connections in PostgreSQL to add more.", c.Allowed)
	default:
		b.State = "ready"
	}
	return b, nil
}

func roomFor(allowed, main, each int) int { return max(0, (allowed-main-connectionReserve)/each) }

type creationBody struct {
	Steps   []string `json:"steps"`
	Done    []string `json:"done"`
	Running bool     `json:"running"`
	Error   *string  `json:"error"`
}

type administratorBody struct {
	Username string `json:"username"`
	Email    string `json:"email"`
	SignedIn *bool  `json:"signed_in"`
}

type connectionsBody struct {
	Used  int `json:"used"`
	Limit int `json:"limit"`
}

// countsBody is the last count for the licence, which can be older than hosts.
type countsBody struct {
	Total     int     `json:"total"`
	Active30d int     `json:"active_30d"`
	Outdated  int     `json:"outdated"`
	Security  int     `json:"security"`
	CountedAt *string `json:"counted_at"`
}

// Counted is a workspace that has hosts, for the lists of the MSP's clients. Known is false until it was counted once.
type Counted struct {
	Name, Address string
	Usage         license.Usage
	Known         bool
	At            time.Time
}

// LastCounts reads what is stored and opens no database of a workspace.
func LastCounts(ctx context.Context, main *database.DB) ([]Counted, error) {
	rows, err := main.Queries.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	var out []Counted
	for _, row := range rows {
		if slices.Contains([]string{active, suspended, deleting}, row.State) {
			u, known := lastUsage(row)
			out = append(out, Counted{Name: row.Name, Address: row.Address, Usage: u, Known: known, At: row.CountedAt.Time})
		}
	}
	return out, nil
}

func lastCounts(row db.MspWorkspace) *countsBody {
	u, ok := lastUsage(row)
	if !ok || row.State == deleted || row.State == released {
		return nil
	}
	return &countsBody{Total: u.TotalHosts, Active30d: u.ActiveHosts30d, Outdated: u.Outdated, Security: u.Security, CountedAt: stamp(row.CountedAt)}
}

type workspaceBody struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Address       string            `json:"address"`
	State         string            `json:"state"`
	Served        bool              `json:"served"`
	Creation      *creationBody     `json:"creation"`
	Administrator administratorBody `json:"administrator"`
	Hosts         *int64            `json:"hosts"`
	Counts        *countsBody       `json:"counts"`
	Connections   *connectionsBody  `json:"connections"`
	SizeBytes     *int64            `json:"size_bytes"`
	Problem       *string           `json:"problem"`
	LastError     *string           `json:"last_error"`
	CreatedAt     *string           `json:"created_at"`
	ActiveAt      *string           `json:"active_at"`
	SuspendedAt   *string           `json:"suspended_at"`
	DeletedAt     *string           `json:"deleted_at"`
}

func stamp(t pgtype.Timestamptz) *string {
	if !t.Valid {
		return nil
	}
	s := t.Time.UTC().Format(time.RFC3339)
	return &s
}

// body takes what was running before row was read. The other way round, a creation that just ended would look stopped without a reason.
func (a *api) body(ctx context.Context, row db.MspWorkspace, use map[string]usage, running string) workspaceBody {
	b := workspaceBody{ID: row.ID, Counts: lastCounts(row), Name: row.Name, Address: row.Address, State: row.State, Administrator: administratorBody{Username: row.AdminUsername, Email: row.AdminEmail},
		CreatedAt: stamp(row.CreatedAt), ActiveAt: stamp(row.ActiveAt), SuspendedAt: stamp(row.SuspendedAt), DeletedAt: stamp(row.DeletedAt)}
	if row.State == active && running == row.ID {
		// The row is active a moment before the address is.
		b.State = creating
	}
	if b.State == creating {
		b.Creation = &creationBody{Steps: allSteps, Done: append([]string{}, row.Done...), Running: running == row.ID, Error: row.LastError}
	} else {
		b.LastError = row.LastError
	}
	if a.svc == nil {
		return b
	}
	if u, ok := use[row.DatabaseName]; ok {
		b.Connections, b.SizeBytes = &connectionsBody{Used: u.connections, Limit: a.d.Workspaces.ConnectionsEach()}, u.size
	}
	say := func(problem, msg string) { b.Problem, b.LastError = &problem, &msg }
	if a.d.Workspaces.InCORSOrigin(row.Address) && slices.Contains([]string{active, suspended}, row.State) {
		say(addressListed, addressListedMessage)
		return b
	}
	entry, _ := a.d.Workspaces.JobEntry(row.Address)
	if entry == nil || entry.ID != row.ID {
		if b.State == active {
			say(notServed, notServedMessage)
		}
		return b
	}
	b.Served = true
	ctx, cancel := context.WithTimeout(ctx, readLimit)
	defer cancel()
	d, done, err := a.svc.openDatabase(ctx, row)
	if err != nil {
		b.Served = false
		if errors.Is(err, hostctx.ErrUpgrading) {
			say(upgrading, upgradingMessage)
			return b
		}
		say(databaseClosed, "The database could not be opened. "+shortReason(err))
		return b
	}
	defer done()
	if n, err := d.Queries.CountHosts(ctx); err == nil {
		b.Hosts = &n
	}
	if in, err := d.Queries.WorkspaceSignedIn(ctx); err == nil {
		b.Administrator.SignedIn = &in
	}
	return b
}

func (a *api) running() string {
	if a.svc == nil {
		return ""
	}
	return a.svc.runningNow()
}

func (a *api) usage(ctx context.Context) map[string]usage {
	if a.svc == nil {
		return nil
	}
	use, err := cluster{a.svc.db}.usage(ctx)
	if err != nil {
		a.d.Log.Warn("workspaces: the use of the database server cannot be read", "error", err)
	}
	return use
}

func (a *api) list(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	running := a.running()
	rows, err := a.d.DB.DB(ctx).Queries.ListWorkspaces(ctx)
	if err != nil {
		a.fail(w, "load the workspaces", err)
		return
	}
	state, err := a.serverState(ctx)
	if err != nil {
		a.fail(w, "read the state of the database server", err)
		return
	}
	use := a.usage(ctx)
	out := make([]workspaceBody, len(rows))
	slots := make(chan struct{}, readAhead)
	var wg sync.WaitGroup
	for i, row := range rows {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			out[i] = a.body(ctx, row, use, running)
		})
	}
	wg.Wait()
	handler.JSON(w, http.StatusOK, map[string]any{"server": state, "can_manage": a.isSuperadmin(r), "workspaces": out})
}

func (a *api) row(w http.ResponseWriter, r *http.Request) (db.MspWorkspace, bool) {
	row, err := a.d.DB.DB(r.Context()).Queries.GetWorkspace(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, pgx.ErrNoRows) {
		refuse(w, http.StatusNotFound, "workspace_not_found", "Workspace not found")
		return row, false
	}
	if err != nil {
		a.fail(w, "load the workspace", err)
		return row, false
	}
	return row, true
}

func (a *api) write(w http.ResponseWriter, r *http.Request, status int, row db.MspWorkspace, running, password string) {
	out := map[string]any{"workspace": a.body(r.Context(), row, a.usage(r.Context()), running)}
	if password != "" {
		w.Header().Set("Cache-Control", "no-store")
		out["password"] = password
	}
	handler.JSON(w, status, out)
}

func (a *api) get(w http.ResponseWriter, r *http.Request) {
	running := a.running()
	if row, ok := a.row(w, r); ok {
		a.write(w, r, http.StatusOK, row, running, "")
	}
}

type createRequest struct {
	Name          string `json:"name"`
	Address       string `json:"address"`
	CheckID       string `json:"check_id"`
	Administrator struct {
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		Username  string `json:"username"`
		Email     string `json:"email"`
	} `json:"administrator"`
}

func (a *api) create(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req createRequest
	if !decode(w, r, &req) {
		return
	}
	n := newWorkspace{Name: strings.TrimSpace(req.Name), Username: strings.TrimSpace(req.Administrator.Username), Email: strings.TrimSpace(req.Administrator.Email),
		FirstName: strings.TrimSpace(req.Administrator.FirstName), LastName: strings.TrimSpace(req.Administrator.LastName)}
	if n.Name == "" || utf8.RuneCountInString(n.Name) > maxName {
		refuse(w, http.StatusBadRequest, "invalid_name", "Enter a name of at most 200 characters")
		return
	}
	if n.FirstName == "" || n.LastName == "" {
		refuse(w, http.StatusBadRequest, "invalid_administrator", "Enter the first and last name of the administrator")
		return
	}
	var ok bool
	if n.Address, ok = a.usableAddress(w, r, req.Address); !ok {
		return
	}
	sample, err := randomPassword(a.svc.passwordLength(ctx))
	if err != nil {
		a.fail(w, "create the workspace", err)
		return
	}
	if problem := a.d.Users.NewUserProblem(ctx, n.Username, &n.Email, &sample); problem != "" {
		refuse(w, http.StatusBadRequest, "invalid_administrator", problem)
		return
	}
	state, err := a.svc.capacity(ctx)
	if err != nil {
		a.fail(w, "read the state of the database server", err)
		return
	}
	if state.State != "ready" {
		refuse(w, http.StatusConflict, state.State, state.Message)
		return
	}
	if !a.checks.passed(req.CheckID, n.Address) {
		refuse(w, http.StatusConflict, "check_missing", "Check the address first. A check is valid for 15 minutes and for one workspace.")
		return
	}
	row, first, err := a.svc.create(ctx, n, handler.NewAuditEntry(r, ""))
	if err != nil {
		a.refuseError(w, "create the workspace", err)
		return
	}
	a.checks.drop(req.CheckID)
	a.write(w, r, http.StatusAccepted, row, row.ID, first)
}

// usableAddress refuses every name that main answers on, or that another workspace has or had.
func (a *api) usableAddress(w http.ResponseWriter, r *http.Request, raw string) (string, bool) {
	ctx := r.Context()
	address := hostctx.Hostname(raw)
	if address == "" || address != strings.ToLower(strings.TrimSpace(raw)) {
		refuse(w, http.StatusBadRequest, "invalid_address", "Enter only the hostname, for example acme.example.com")
		return "", false
	}
	mains, err := a.mainAddresses(r)
	if err != nil {
		a.fail(w, "check the address", err)
		return "", false
	}
	if slices.Contains(mains, address) {
		refuse(w, http.StatusConflict, "address_is_main", "This server itself uses that address")
		return "", false
	}
	rows, err := a.svc.db.Queries.ListWorkspaces(ctx)
	if err != nil {
		a.fail(w, "check the address", err)
		return "", false
	}
	for _, row := range rows {
		if row.Address != address || row.State == released {
			continue
		}
		msg := "The workspace " + row.Name + " has that address"
		if row.State == deleted {
			msg = "The deleted workspace " + row.Name + " had that address. Its agents may still use it. Release the address first."
		}
		refuse(w, http.StatusConflict, "address_in_use", msg)
		return "", false
	}
	named, err := a.jobs(ctx, address)
	if err != nil {
		a.fail(w, "check the address", err)
		return "", false
	}
	if named {
		refuse(w, http.StatusConflict, "address_has_jobs", "Jobs that this server still has to do name that address. Try again when they are done, or use another address.")
		return "", false
	}
	return address, true
}

func (a *api) mainAddresses(r *http.Request) ([]string, error) {
	ctx, cfg := r.Context(), a.d.Workspaces.Config()
	settings, err := store.NewSettingsStore(a.svc.db).GetFirst(ctx)
	if err != nil {
		return nil, err
	}
	out := []string{hostctx.RequestAddress(r), hostctx.Hostname(r.Host)}
	urls := append(strings.Split(cfg.CORSOrigin, ","), settings.ServerURL)
	if resolved := config.ResolveConfig(ctx, cfg, settings); resolved != nil {
		urls = append(urls, strings.Split(resolved.CORSOrigin, ",")...)
	}
	for _, raw := range urls {
		if u, err := url.Parse(strings.TrimSpace(raw)); err == nil {
			out = append(out, hostctx.Hostname(u.Host))
		}
	}
	return out, nil
}

func (a *api) resumeCreation(w http.ResponseWriter, r *http.Request) {
	row, ok := a.row(w, r)
	if !ok {
		return
	}
	row, password, err := a.svc.resumeCreation(r.Context(), row.ID, handler.NewAuditEntry(r, ""))
	if err != nil {
		a.refuseError(w, "continue the creation", err)
		return
	}
	a.write(w, r, http.StatusAccepted, row, row.ID, password)
}

func (a *api) firstPassword(w http.ResponseWriter, r *http.Request) {
	row, ok := a.row(w, r)
	if !ok {
		return
	}
	if row.State != active {
		a.refuseError(w, "renew the first password", errWrongState)
		return
	}
	password, err := a.svc.renewFirstPassword(r.Context(), row)
	if err != nil {
		a.refuseError(w, "renew the first password", err)
		return
	}
	a.svc.record(r.Context(), handler.NewAuditEntry(r, ""), auditFirstPassword, row, nil)
	w.Header().Set("Cache-Control", "no-store")
	handler.JSON(w, http.StatusOK, map[string]string{"password": password})
}

func (a *api) suspend(w http.ResponseWriter, r *http.Request) {
	a.change(w, r, auditSuspended, suspended, active)
}

func (a *api) resume(w http.ResponseWriter, r *http.Request) {
	a.change(w, r, auditResumed, active, suspended)
}

func (a *api) releaseAddress(w http.ResponseWriter, r *http.Request) {
	a.change(w, r, auditReleased, released, deleted)
}

func (a *api) change(w http.ResponseWriter, r *http.Request, event, to string, from ...string) {
	row, ok := a.row(w, r)
	if !ok {
		return
	}
	before := row.State
	row, err := a.svc.move(r.Context(), row.ID, to, from...)
	if err == nil || errors.Is(err, errReload) {
		if before != to {
			a.svc.record(r.Context(), handler.NewAuditEntry(r, ""), event, row, nil)
		}
	}
	if err != nil {
		a.refuseError(w, "change the workspace", err)
		return
	}
	a.write(w, r, http.StatusOK, row, "", "")
}

func (a *api) remove(w http.ResponseWriter, r *http.Request) {
	row, ok := a.row(w, r)
	if !ok {
		return
	}
	var req struct {
		Confirm string `json:"confirm"`
	}
	if !decode(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Confirm) != strings.TrimSpace(row.Name) {
		refuse(w, http.StatusBadRequest, "not_confirmed", "Type the name of the workspace to delete it and its database")
		return
	}
	row, err := a.svc.remove(r.Context(), row, handler.NewAuditEntry(r, ""))
	if err != nil {
		a.refuseError(w, "delete the workspace", err)
		return
	}
	a.write(w, r, http.StatusOK, row, "", "")
}

func checkBody(k addressCheck) map[string]any {
	out := map[string]any{"id": k.ID, "address": k.Address, "state": "waiting", "link": k.link(), "problem": nil, "message": "", "expires_at": k.Expires.UTC().Format(time.RFC3339)}
	switch {
	case k.Passed:
		out["state"], out["message"] = "passed", "The address reaches this server."
	case k.Problem != "":
		out["problem"], out["message"] = k.Problem, problemTexts[k.Problem]
	}
	return map[string]any{"check": out}
}

func (a *api) startCheck(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Address string `json:"address"`
	}
	if !decode(w, r, &req) {
		return
	}
	address, ok := a.usableAddress(w, r, req.Address)
	if !ok {
		return
	}
	handler.JSON(w, http.StatusOK, checkBody(a.checks.run(r.Context(), address)))
}

func (a *api) getCheck(w http.ResponseWriter, r *http.Request) {
	k, ok := a.checks.get(chi.URLParam(r, "id"))
	if !ok {
		refuse(w, http.StatusNotFound, "check_not_found", "This check has ended. Start a new one.")
		return
	}
	handler.JSON(w, http.StatusOK, checkBody(k))
}

func (a *api) refuseError(w http.ResponseWriter, what string, err error) {
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, errBusy):
		refuse(w, http.StatusConflict, "busy", "Another workspace is being created or deleted. Try again when it is done.")
	case errors.Is(err, errWrongState):
		refuse(w, http.StatusConflict, "wrong_state", "That does not fit the current state of the workspace")
	case errors.Is(err, errAlreadyUsed):
		refuse(w, http.StatusConflict, "already_used", "Somebody has signed in to this workspace already. Only its own administrators can reset passwords there.")
	case errors.Is(err, hostctx.ErrUpgrading):
		refuse(w, http.StatusServiceUnavailable, upgrading, "This workspace is being upgraded. Try again when that is done.")
	case errors.Is(err, errReload):
		a.d.Log.Error("workspace: "+what+": not in force", "error", err)
		refuse(w, http.StatusServiceUnavailable, "reload_failed", "The change is stored but not in force yet. Try again.")
	case errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "msp_workspaces_address_key":
		refuse(w, http.StatusConflict, "address_in_use", "Another workspace has that address")
	case errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "msp_workspaces_name_key":
		refuse(w, http.StatusConflict, "name_in_use", "Another workspace has that name")
	default:
		a.fail(w, what, err)
	}
}

func (a *api) fail(w http.ResponseWriter, what string, err error) {
	a.d.Log.Error("workspace: could not "+what, "error", err)
	refuse(w, http.StatusInternalServerError, "internal", "Failed to "+what)
}

func refuse(w http.ResponseWriter, status int, code, msg string) {
	handler.JSON(w, status, map[string]string{"error": msg, "code": code})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if handler.DecodeJSON(r, v) != nil {
		refuse(w, http.StatusBadRequest, "invalid_request", "Invalid request body")
		return false
	}
	return true
}
