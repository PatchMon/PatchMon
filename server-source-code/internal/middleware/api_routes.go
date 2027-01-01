package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	apiReadsPerMinute  = 3000
	apiWritesPerMinute = 60
	apiHeavyPerMinute  = 60
	// AuditEventAPIWrite is a request of a scoped API credential that changes something, also when it was refused.
	AuditEventAPIWrite = "api_credential_write"
)

// ApiRoutes mounts the routes of the scoped API. Each has one scope and says how it is kept to the credential's host groups.
type ApiRoutes struct {
	r           chi.Router
	db          database.DBProvider
	redis       *hostctx.RedisResolver
	users       *store.UsersStore
	permissions *store.PermissionsStore
	audit       *store.AuditLogsStore
	clients     clientscope.Hook
	gate        func(http.Handler) http.Handler
	cache       *apiCache
}

// Cost says what a route takes from the server.
type Cost int

const (
	// CostUsual is the zero value.
	CostUsual Cost = iota
	// CostHeavy routes have a rate limit of their own, and equal requests get the same answer for a short time.
	CostHeavy
	// CostHeavyLimited is CostHeavy for a credential that is limited to host groups.
	CostHeavyLimited
	// OwnCheck routes check the credential's host groups again in the transaction that does the write.
	OwnCheck
)

// NewApiRoutes returns the routes under r, which must run ApiAuth.
func NewApiRoutes(r chi.Router, d database.DBProvider, redis *hostctx.RedisResolver, users *store.UsersStore, permissions *store.PermissionsStore, audit *store.AuditLogsStore, clients clientscope.Hook) *ApiRoutes {
	return &ApiRoutes{r: r, db: d, redis: redis, users: users, permissions: permissions, audit: audit, clients: clients, cache: newAPICache()}
}

// Behind returns the same routes with a licence check after the scope and before the handler.
func (a *ApiRoutes) Behind(gate func(http.Handler) http.Handler) *ApiRoutes {
	b := *a
	b.gate = gate
	return &b
}

// ApiRoute is the endpoint of a scoped API route.
type ApiRoute struct {
	Resource, Action string
	Limit            apiscope.Limit
	next             http.Handler
	param            string
	cost             Cost
	routes           *ApiRoutes
}

// hostOf finds the host behind a path parameter, for a route with LimitHost.
var hostOf = map[string]string{
	"id":       `$1`,
	"hostId":   `$1`,
	"runId":    `(SELECT host_id FROM patch_runs WHERE id = $1)`,
	"scanId":   `(SELECT host_id FROM compliance_scans WHERE id = $1)`,
	"rebootId": `(SELECT host_id FROM host_reboots WHERE id = $1)`,
	"alertId":  `(SELECT CASE WHEN jsonb_typeof(metadata -> 'host_id') = 'string' THEN metadata ->> 'host_id' END FROM alerts WHERE id = $1)`,
}

var notFoundText = map[string]string{"runId": "Patch run not found", "scanId": "Scan not found", "rebootId": "Reboot not found", "alertId": "Alert not found"}

// Handle adds a route. It panics on one whose scope or limit does not fit the list of scopes.
func (a *ApiRoutes) Handle(method, pattern, resource, action string, limit apiscope.Limit, h http.HandlerFunc, cost ...Cost) {
	scope, ok := apiscope.Find(resource, action)
	route := &ApiRoute{Resource: resource, Action: action, Limit: limit, next: h, routes: a}
	for _, c := range cost {
		route.cost = c
	}
	for name := range hostOf {
		if strings.Contains(pattern, "{"+name+"}") {
			route.param = name
		}
	}
	switch {
	case !ok || scope.Unavailable != "":
		panic("scoped api: " + method + " " + pattern + " has no available scope")
	case limit == apiscope.LimitHost && route.param == "":
		panic("scoped api: " + method + " " + pattern + " names no host")
	case limit != apiscope.LimitHost && limit != apiscope.LimitBody && limit != apiscope.LimitFilter && limit != apiscope.LimitRefuse:
		panic("scoped api: " + method + " " + pattern + " has no limit")
	case writes(method) != scope.Writes:
		panic("scoped api: " + method + " " + pattern + " does not fit " + resource + ":" + action)
	}
	a.r.Method(method, pattern, route)
}

func writes(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

type apiRefusal struct {
	status         int
	error, message string
	err            error
	retry          time.Duration
	first          bool
}

func denied(message string) *apiRefusal {
	return &apiRefusal{status: http.StatusForbidden, error: "Access denied", message: message}
}

func (f *apiRefusal) write(w http.ResponseWriter) {
	if f.status == http.StatusTooManyRequests {
		tooManyRequests(w, f.retry, time.Minute)
		return
	}
	if f.status == http.StatusServiceUnavailable {
		authfail.WriteUnavailable(w, "scoped api", f.err)
		return
	}
	body := map[string]string{"error": f.error}
	if f.message != "" {
		body["message"] = f.message
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(f.status)
	_ = json.NewEncoder(w).Encode(body)
}

func (e *ApiRoute) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a := e.routes
	token := GetApiToken(r.Context())
	if token == nil {
		apiError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	r = r.WithContext(apiscope.WithCredential(r.Context(), apiscope.Credential{ID: token.ID, Name: token.TokenName}))
	if !writes(r.Method) {
		if refusal := a.rate(r, "read", token.ID, apiReadsPerMinute, false); refusal != nil {
			refusal.write(w)
			return
		}
		e.serve(w, r, token)
		return
	}

	refusal := a.rate(r, "write", token.ID, apiWritesPerMinute, true)
	if refusal != nil && refusal.status == http.StatusTooManyRequests && !refusal.first {
		refusal.write(w)
		return
	}
	notes := map[string]any{}
	r = r.WithContext(apiscope.WithNotes(r.Context(), notes))
	wrapped := chimw.NewWrapResponseWriter(w, r.ProtoMajor)
	defer func() {
		status := wrapped.Status()
		p := recover()
		if p != nil {
			status = http.StatusInternalServerError
		}
		if status < http.StatusBadRequest || status >= http.StatusInternalServerError {
			a.cache.written(r.Context())
		}
		a.record(r, token, e, status, notes)
		if p != nil {
			panic(p)
		}
	}()
	if refusal != nil {
		refusal.write(wrapped)
		return
	}
	e.serve(wrapped, r, token)
}

func (e *ApiRoute) serve(w http.ResponseWriter, r *http.Request, token *db.AutoEnrollmentToken) {
	a := e.routes
	if refusal := unreadable(r); refusal != nil {
		refusal.write(w)
		return
	}
	ctx, refusal := a.Allow(r.Context(), e.Resource, e.Action)
	if refusal != nil {
		refusal.write(w)
		return
	}
	limited := token.AllowedHostGroupIds != nil
	if limited {
		ctx = apiscope.WithGroups(ctx, token.AllowedHostGroupIds)
		id := chi.URLParam(r, e.param)
		if refusal := a.outside(ctx, e, id); refusal != nil {
			refusal.write(w)
			return
		}
	}
	if e.Limit == apiscope.LimitBody {
		if refusal := a.unknownHosts(ctx, r); refusal != nil {
			refusal.write(w)
			return
		}
	}
	work := e.next
	if e.cost == CostHeavy || e.cost == CostHeavyLimited && limited {
		work = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if refusal := a.rate(r, "heavy", token.ID, apiHeavyPerMinute, false); refusal != nil {
				refusal.write(w)
				return
			}
			a.cache.serve(w, r, a.db.DB(r.Context()), e.next)
		})
	}
	if a.gate != nil {
		work = a.gate(work)
	}
	work.ServeHTTP(w, r.WithContext(ctx))
}

// plainText reports whether Postgres can store s.
func plainText(s string) bool { return utf8.ValidString(s) && !strings.ContainsRune(s, 0) }

func plainJSON(v any) bool {
	switch v := v.(type) {
	case string:
		return plainText(v)
	case []any:
		return !slices.ContainsFunc(v, func(x any) bool { return !plainJSON(x) })
	case map[string]any:
		for k, x := range v {
			if !plainText(k) || !plainJSON(x) {
				return false
			}
		}
	}
	return true
}

// unreadable refuses a request with text that Postgres cannot store, before anything is done.
func unreadable(r *http.Request) *apiRefusal {
	bad := func(where string) *apiRefusal {
		return &apiRefusal{status: http.StatusBadRequest, error: "The " + where + " holds characters that are not valid text"}
	}
	if !plainText(r.URL.Path) {
		return bad("path")
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return bad("query")
	}
	for k, values := range query {
		if !plainText(k) || slices.ContainsFunc(values, func(v string) bool { return !plainText(v) }) {
			return bad("query")
		}
	}
	if !writes(r.Method) || r.Body == nil {
		return nil
	}
	raw, err := jsonlimit.ReadAll(r)
	if err != nil {
		var large *http.MaxBytesError
		var tooMany *jsonlimit.RequestError
		if errors.As(err, &large) || errors.As(err, &tooMany) {
			return &apiRefusal{status: http.StatusRequestEntityTooLarge, error: "The request body is too large"}
		}
		return &apiRefusal{status: http.StatusBadRequest, error: "The request body could not be read"}
	}
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
	var body any
	if !utf8.Valid(raw) || json.Unmarshal(raw, &body) == nil && !plainJSON(body) {
		return bad("request body")
	}
	return nil
}

const inGroupsSQL = `SELECT 1 FROM host_group_memberships WHERE host_group_id = ANY($2::text[]) AND host_id = `

// outside refuses a route that does not reach the credential's host groups. Before a write it waits for a change of the host or its
// groups that is under way, and it keeps no lock while the handler works. OwnCheck routes look again in their own transaction.
func (a *ApiRoutes) outside(ctx context.Context, e *ApiRoute, id string) *apiRefusal {
	switch e.Limit {
	case apiscope.LimitFilter, apiscope.LimitBody:
		return nil
	case apiscope.LimitHost:
	default:
		return denied("This API key is limited to host groups and cannot be used for this")
	}
	d, host := a.db.DB(ctx), hostOf[e.param]
	var one int
	err := d.RawQueryRow(ctx, inGroupsSQL+host+` LIMIT 1`, id, apiscope.Groups(ctx)).Scan(&one)
	if scope, _ := apiscope.Find(e.Resource, e.Action); err == nil && scope.Writes && e.cost != OwnCheck {
		err = settled(ctx, d, func(tx pgx.Tx) error {
			if err := tx.QueryRow(ctx, `SELECT 1 FROM hosts WHERE id = `+host+` FOR KEY SHARE`, id).Scan(&one); err != nil {
				return err
			}
			return tx.QueryRow(ctx, inGroupsSQL+host+` ORDER BY id LIMIT 1 FOR SHARE`, id, apiscope.Groups(ctx)).Scan(&one)
		})
	}
	if authfail.Outage(err) {
		return &apiRefusal{status: http.StatusServiceUnavailable, err: err}
	}
	if err != nil {
		text := notFoundText[e.param]
		if text == "" {
			text = "Host not found"
		}
		return &apiRefusal{status: http.StatusNotFound, error: text}
	}
	return nil
}

// unknownHosts refuses a request when one of the hosts that its body names does not exist or is outside the credential's host groups.
// It passes a body without a usable list, which the handler refuses. The store looks again when it writes for a host.
func (a *ApiRoutes) unknownHosts(ctx context.Context, r *http.Request) *apiRefusal {
	raw, err := jsonlimit.ReadAll(r)
	if err != nil {
		return &apiRefusal{status: http.StatusBadRequest, error: "The request body could not be read"}
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	var body struct {
		HostIDs []string `json:"host_ids"`
	}
	if json.Unmarshal(raw, &body) != nil || len(body.HostIDs) == 0 {
		return nil
	}
	slices.Sort(body.HostIDs)
	ids, known := slices.Compact(body.HostIDs), 0
	err = a.db.DB(ctx).RawQueryRow(ctx, `SELECT COUNT(*) FROM hosts h WHERE h.id = ANY($1::text[]) AND ($2::text[] IS NULL OR EXISTS (
		SELECT 1 FROM host_group_memberships m WHERE m.host_id = h.id AND m.host_group_id = ANY($2::text[])))`, ids, apiscope.Groups(ctx)).Scan(&known)
	if err != nil {
		return &apiRefusal{status: http.StatusServiceUnavailable, err: err}
	}
	if known < len(ids) {
		return &apiRefusal{status: http.StatusNotFound, error: "Host not found"}
	}
	return nil
}

// settled runs look in a transaction that waits at most five seconds for a lock, and ends it.
func settled(ctx context.Context, d *database.DB, look func(tx pgx.Tx) error) error {
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
		return err
	}
	return look(tx)
}

// Allow checks that the request's credential has a scope, and for a scope that is not from before the owner check that its owner
// may still use it. It returns the context for the work, which then runs as the owner.
func (a *ApiRoutes) Allow(ctx context.Context, resource, action string) (context.Context, *apiRefusal) {
	token := GetApiToken(ctx)
	if token == nil {
		return ctx, &apiRefusal{status: http.StatusUnauthorized, error: "Unauthorized"}
	}
	if message := missingScope(token, resource, action); message != "" {
		return ctx, denied(message)
	}
	scope, ok := apiscope.Find(resource, action)
	if !ok || scope.Unavailable != "" {
		return ctx, denied("This API key does not have permission to " + action + " " + resource)
	}
	if scope.AsBefore {
		return ctx, nil
	}
	owner, refusal := a.owner(ctx, token)
	if refusal != nil {
		return ctx, refusal
	}
	p, err := a.permissions.GetByRole(ctx, owner.Role)
	if authfail.Outage(err) {
		return ctx, &apiRefusal{status: http.StatusServiceUnavailable, err: err}
	}
	for _, perm := range scope.Permissions {
		if err != nil || p == nil || !hasPermission(p, perm) {
			return ctx, denied("The owner of this API key no longer has the permission " + apiscope.PermissionNames(perm))
		}
	}
	ctx = context.WithValue(ctx, UserIDKey, owner.ID)
	return context.WithValue(ctx, UserRoleKey, owner.Role), nil
}

// May reports whether the request's credential also has a scope that its owner may use.
func (a *ApiRoutes) May(r *http.Request, resource, action string) bool {
	_, refusal := a.Allow(r.Context(), resource, action)
	return refusal == nil
}

// Refused is Allow for a handler that needs a second scope. It answers the request when the scope is missing.
func (a *ApiRoutes) Refused(w http.ResponseWriter, r *http.Request, resource, action string) bool {
	_, refusal := a.Allow(r.Context(), resource, action)
	if refusal != nil {
		refusal.write(w)
	}
	return refusal != nil
}

func (a *ApiRoutes) owner(ctx context.Context, token *db.AutoEnrollmentToken) (*models.User, *apiRefusal) {
	const gone = "The owner of this API key does not exist any more"
	if token.CreatedByUserID == nil {
		return nil, denied(gone)
	}
	u, err := a.users.GetByID(ctx, *token.CreatedByUserID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && u == nil) {
		return nil, denied(gone)
	}
	if err != nil {
		return nil, &apiRefusal{status: http.StatusServiceUnavailable, err: err}
	}
	if !u.IsActive {
		return nil, denied("The owner of this API key is not active")
	}
	client := u.Role == models.RoleMSPClient
	if !client && a.clients != nil {
		if client, err = a.clients.BelongsToClient(ctx, a.db.DB(ctx).RawQueryRow, u.ID); err != nil {
			return nil, &apiRefusal{status: http.StatusServiceUnavailable, err: err}
		}
	}
	if client {
		return nil, denied("The owner of this API key is a client user")
	}
	return u, nil
}

// rate counts the request in a bucket of its credential. closed refuses it when it cannot be counted.
func (a *ApiRoutes) rate(r *http.Request, kind, id string, most int64, closed bool) *apiRefusal {
	return a.count(r, "ratelimit:api-credential:"+kind+":"+id, most, closed)
}

func (a *ApiRoutes) count(r *http.Request, bucket string, most int64, closed bool) *apiRefusal {
	err := errors.New("no Redis")
	if a.redis != nil && a.redis.RDB(r.Context()) != nil {
		var n int64
		var ttl time.Duration
		n, ttl, err = rateLimitHit(r.Context(), a.redis.RDB(r.Context()), hostctx.TenantKey(r.Context(), bucket), int(time.Minute.Milliseconds()))
		if err == nil && n <= most {
			return nil
		}
		if err == nil {
			return &apiRefusal{status: http.StatusTooManyRequests, retry: ttl, first: n == most+1}
		}
	}
	if closed {
		return &apiRefusal{status: http.StatusServiceUnavailable, err: err}
	}
	slog.Warn("rate limiter unavailable, allowing request (non-critical)", "path", LogPath(r), "error", err)
	return nil
}

// PerContext limits a write across the whole context, in the bucket that RateLimitPerContext uses for name.
func (a *ApiRoutes) PerContext(name string, most int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if refusal := a.count(r, "ratelimit:context:"+name, most, true); refusal != nil {
				refusal.write(w)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func tooManyRequests(w http.ResponseWriter, ttl, window time.Duration) {
	seconds := int((ttl + time.Second - 1) / time.Second)
	if seconds <= 0 {
		seconds = int(window.Seconds())
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	apiError(w, http.StatusTooManyRequests, "Too many requests. Try again later.")
}

func (a *ApiRoutes) record(r *http.Request, token *db.AutoEnrollmentToken, e *ApiRoute, status int, notes map[string]any) {
	if status == 0 {
		status = http.StatusOK
	}
	meta := map[string]any{"credential_id": token.ID, "credential_name": token.TokenName, "scope": e.Resource + ":" + e.Action, "method": r.Method, "status": status}
	if rctx := chi.RouteContext(r.Context()); rctx != nil {
		meta["route"] = rctx.RoutePattern()
		for i, name := range rctx.URLParams.Keys {
			if name != "*" {
				value := rctx.URLParams.Values[i]
				meta[paramNote(name)] = strings.ToValidUTF8(strings.ReplaceAll(value[:min(len(value), 100)], "\x00", ""), "")
			}
		}
	}
	for k, v := range notes {
		meta[k] = v
	}
	actor := ""
	if token.CreatedByUserID != nil {
		actor = *token.CreatedByUserID
	}
	requestID, _ := r.Context().Value(RequestIDKey).(string)
	agent := r.UserAgent()
	entry := store.AuditEntry{Event: AuditEventAPIWrite, ActorUserID: actor, IPAddress: clientIPFromRequest(r),
		UserAgent: strings.ToValidUTF8(agent[:min(len(agent), 512)], ""), RequestID: strings.ToValidUTF8(requestID[:min(len(requestID), 64)], ""), Success: status < 400, Metadata: meta}
	if err := a.audit.Record(context.WithoutCancel(r.Context()), entry); err != nil {
		slog.Error("scoped api: audit write failed", "credential_id", token.ID, "route", meta["route"], "error", err)
	}
}

func paramNote(name string) string {
	switch name {
	case "id", "hostId":
		return "host_id"
	case "groupId":
		return "host_group_id"
	case "alertId":
		return "alert_id"
	case "runId":
		return "run_id"
	case "rebootId":
		return "reboot_id"
	}
	return name
}
