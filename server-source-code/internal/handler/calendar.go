package handler

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/calendar"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

const (
	maxCalendarFeedsPerUser    = 25
	maxFeedNameLen             = 100
	maxFeedFilterItems         = 100
	maxFeedHiddenItems         = 500
	maxFeedFilterValueLen      = 256
	feedSecretBytes            = 32
	feedUserAgentMax           = 256
	feedBusyWait               = 3 * time.Second
	calendarWriteTimeout       = 30 * time.Second
	approxEventBytes           = 400
	writeBytesPerSecond        = 16 << 10
	maxCalendarWriteTimeout    = calendarWriteTimeout + time.Duration(calendar.MaxEvents*approxEventBytes/writeBytesPerSecond)*time.Second
	calendarWriteSlots         = 32
	calendarWriteSlotsPerCtx   = 8
	expansionsPerContextMinute = 600
	expansionCountTimeout      = 500 * time.Millisecond
	feedBusyRetryAfter         = "60"
	calendarBusyRetryAfter     = "5"
)

const (
	AuditCalendarFeedCreated     = "calendar_feed_created"
	AuditCalendarFeedRegenerated = "calendar_feed_regenerated"
	AuditCalendarFeedDeleted     = "calendar_feed_deleted"
)

var feedNotFoundBody = []byte(`{"error":"Not found"}` + "\n")

type CalendarModuleGate interface {
	Has(ctx context.Context, key string) license.ModuleState
}

type CalendarHandler struct {
	store        *store.CalendarStore
	builder      *calendar.Builder
	users        *store.UsersStore
	permissions  *store.PermissionsStore
	settings     *store.SettingsStore
	audit        *store.AuditLogsStore
	modules      CalendarModuleGate
	cfg          *config.Config
	log          *slog.Logger
	now          func() time.Time
	writeTimeout time.Duration
	writes       *writeSlots
}

func (h *CalendarHandler) limitWrite(w http.ResponseWriter, events int) func() {
	limit := h.writeTimeout + time.Duration(events*approxEventBytes/writeBytesPerSecond)*time.Second
	rc := http.NewResponseController(w)
	if rc.SetWriteDeadline(time.Now().Add(min(limit, maxCalendarWriteTimeout))) != nil {
		return func() {}
	}
	return func() { _ = rc.SetWriteDeadline(time.Time{}) }
}

func (h *CalendarHandler) admitExpansion(ctx context.Context) error {
	key := hostctx.TenantKey(ctx, "ratelimit:context:calendar-expansion")
	n, err := int64(0), errors.New("no redis")
	if rdb := hostctx.RedisFromContext(ctx); rdb != nil {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), expansionCountTimeout)
		n, err = middleware.RateLimitHit(rctx, rdb, key, time.Minute)
		cancel()
	}
	if err != nil {
		n = localExpansions.hit(key, time.Now(), time.Minute)
	}
	if n > expansionsPerContextMinute {
		return calendar.ErrBusy
	}
	return nil
}

var localExpansions = &windowCounter{m: map[string]*windowCount{}}

var responseWrites = &writeSlots{total: calendarWriteSlots, perKey: calendarWriteSlotsPerCtx, held: map[string]int{}}

type writeSlots struct {
	mu            sync.Mutex
	total, perKey int
	inUse         int
	held          map[string]int
}

func (s *writeSlots) tryAcquire(key string) (func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inUse >= s.total || s.held[key] >= s.perKey {
		return nil, false
	}
	s.inUse++
	s.held[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.inUse--
			if s.held[key]--; s.held[key] <= 0 {
				delete(s.held, key)
			}
		})
	}, true
}

type windowCount struct {
	start time.Time
	n     int64
}

type windowCounter struct {
	mu sync.Mutex
	m  map[string]*windowCount
}

func (c *windowCounter) hit(key string, now time.Time, window time.Duration) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.m) > 4096 {
		for k, v := range c.m {
			if now.Sub(v.start) >= window {
				delete(c.m, k)
			}
		}
	}
	w := c.m[key]
	if w == nil || now.Sub(w.start) >= window {
		w = &windowCount{start: now}
		c.m[key] = w
	}
	w.n++
	return w.n
}

func (h *CalendarHandler) WithRebuild(n *CalendarRebuildNotifier) *CalendarHandler {
	if n != nil {
		h.builder.WithRebuildRequest(func(ctx context.Context) {
			n.requestWithin(context.WithoutCancel(ctx), afterWriteEnqueueTimeout)
		})
	}
	return h
}

func NewCalendarHandler(cs *store.CalendarStore, users *store.UsersStore, permissions *store.PermissionsStore, settings *store.SettingsStore,
	audit *store.AuditLogsStore, modules CalendarModuleGate, cfg *config.Config, log *slog.Logger) *CalendarHandler {
	if log == nil {
		log = slog.Default()
	}
	h := &CalendarHandler{store: cs, builder: calendar.NewBuilder(cs), users: users, permissions: permissions, settings: settings,
		audit: audit, modules: modules, cfg: cfg, log: log, now: time.Now, writeTimeout: calendarWriteTimeout, writes: responseWrites}
	h.builder.WithExpansionAdmission(h.admitExpansion)
	return h
}

type FeedFilter struct {
	Kinds        []calendar.Kind   `json:"kinds"`
	HostGroupIDs []string          `json:"host_group_ids"`
	PolicyIDs    []string          `json:"policy_ids"`
	Hidden       []calendar.Hidden `json:"hidden"`
}

type feedResponse struct {
	ID            string     `json:"id"`
	UserID        string     `json:"user_id,omitempty"`
	Username      string     `json:"username,omitempty"`
	Name          string     `json:"name"`
	Filter        FeedFilter `json:"filter"`
	DetailLevel   string     `json:"detail_level"`
	CreatedAt     time.Time  `json:"created_at"`
	LastFetchedAt *time.Time `json:"last_fetched_at"`
	FetchCount    int64      `json:"fetch_count"`
	LastUserAgent *string    `json:"last_user_agent"`
}

func parseFeedFilter(raw []byte) FeedFilter {
	var f FeedFilter
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &f)
	}
	return f.normalised()
}

func (f FeedFilter) normalised() FeedFilter {
	if f.Kinds == nil {
		f.Kinds = []calendar.Kind{}
	}
	if f.HostGroupIDs == nil {
		f.HostGroupIDs = []string{}
	}
	if f.PolicyIDs == nil {
		f.PolicyIDs = []string{}
	}
	if f.Hidden == nil {
		f.Hidden = []calendar.Hidden{}
	}
	return f
}

func validFilterValue(v string) bool {
	return v != "" && len(v) <= maxFeedFilterValueLen && utf8.ValidString(v)
}

func (f FeedFilter) validate() error {
	if len(f.Kinds) > maxFeedFilterItems || len(f.HostGroupIDs) > maxFeedFilterItems || len(f.PolicyIDs) > maxFeedFilterItems || len(f.Hidden) > maxFeedHiddenItems {
		return errors.New("filter has too many entries")
	}
	for _, k := range f.Kinds {
		if !calendar.ValidKind(k) {
			return errors.New("unknown kind: " + truncateForLog(string(k), 40))
		}
	}
	for _, id := range append(slicesClone(f.HostGroupIDs), f.PolicyIDs...) {
		if !validFilterValue(id) {
			return errors.New("invalid id in filter")
		}
	}
	for _, h := range f.Hidden {
		switch h.Type {
		case calendar.HideByPolicy, calendar.HideByUID:
		case calendar.HideByKind:
			if !calendar.ValidKind(calendar.Kind(h.Value)) {
				return errors.New("unknown kind in hidden list")
			}
		default:
			return errors.New("hidden type must be policy, kind or uid")
		}
		if !validFilterValue(h.Value) {
			return errors.New("invalid hidden value")
		}
	}
	return nil
}

func slicesClone(s []string) []string {
	return append([]string(nil), s...)
}

func toFeedResponse(f store.CalendarFeed, withOwner bool) feedResponse {
	out := feedResponse{ID: f.ID, Name: f.Name, Filter: parseFeedFilter(f.Filter), DetailLevel: f.DetailLevel, CreatedAt: f.CreatedAt,
		LastFetchedAt: f.LastFetchedAt, FetchCount: f.FetchCount, LastUserAgent: f.LastUserAgent}
	if withOwner {
		out.UserID, out.Username = f.UserID, f.Username
	}
	return out
}

func errorCode(w http.ResponseWriter, status int, message, code string) {
	JSON(w, status, map[string]string{"error": message, "code": code})
}

func (h *CalendarHandler) settingsFor(ctx context.Context) (*models.Settings, error) {
	return h.settings.GetFirst(ctx)
}

func (h *CalendarHandler) env(r *http.Request, s *models.Settings) calendar.Env {
	env := calendar.Env{ContextHost: contextHostName(r)}
	if h.cfg != nil {
		env.AdminMode = h.cfg.AdminMode
	}
	if s != nil {
		env.AlertsEnabled = s.AlertsEnabled
		env.OrgTimezone = config.ResolveTimezone(s.Timezone, h.cfg)
	} else {
		env.OrgTimezone = config.ResolveTimezone(nil, h.cfg)
	}
	return env
}

func contextHostName(r *http.Request) string {
	host := hostctx.TenantHostKey(r.Context())
	if host == "" {
		parts := strings.Split(r.Header.Get("X-Forwarded-Host"), ",")
		for i := len(parts) - 1; i >= 0 && host == ""; i-- {
			host = strings.TrimSpace(parts[i])
		}
	}
	if host == "" {
		host = r.Host
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	return strings.Map(func(c rune) rune {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '-' || c == ':' {
			return c
		}
		return -1
	}, host)
}

func (h *CalendarHandler) sessionViewer(r *http.Request) (calendar.Viewer, bool) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	role, _ := r.Context().Value(middleware.UserRoleKey).(string)
	if userID == "" || role == "" {
		return calendar.Viewer{}, false
	}
	p, err := h.permissions.GetByRole(r.Context(), role)
	if err != nil || p == nil {
		return calendar.Viewer{}, false
	}
	return calendar.Viewer{UserID: userID, Perms: p}, true
}

func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (h *CalendarHandler) Events(w http.ResponseWriter, r *http.Request) {
	v, ok := h.sessionViewer(r)
	if !ok || !calendar.CanSeeCalendar(v.Perms) {
		Error(w, http.StatusForbidden, "Insufficient permissions")
		return
	}
	if h.modules != nil && h.modules.Has(r.Context(), "core") == license.ModuleAbsent {
		license.WriteRefusal(w, &license.Refusal{Body: map[string]any{"error": "module not available in your plan",
			"code": "module_not_available", "module": "core", "state": "unlicensed"}})
		return
	}
	qv := r.URL.Query()
	from, errFrom := time.Parse(time.RFC3339, qv.Get("from"))
	to, errTo := time.Parse(time.RFC3339, qv.Get("to"))
	if errFrom != nil || errTo != nil || !to.After(from) {
		errorCode(w, http.StatusBadRequest, "from and to must be RFC 3339 times with to after from", "invalid_range")
		return
	}
	if to.Sub(from) > calendar.MaxPageSpan {
		errorCode(w, http.StatusBadRequest, "The range may span at most 100 days", "range_too_large")
		return
	}
	q := calendar.Query{From: from, To: to, Limit: calendar.MaxEvents}
	if qv.Has("kinds") && strings.TrimSpace(qv.Get("kinds")) != "" {
		q.Kinds = []calendar.Kind{}
		for _, k := range splitList(qv.Get("kinds")) {
			if !calendar.ValidKind(calendar.Kind(k)) {
				errorCode(w, http.StatusBadRequest, "Unknown kind", "invalid_kind")
				return
			}
			q.Kinds = append(q.Kinds, calendar.Kind(k))
		}
	}
	for _, s := range splitList(qv.Get("status")) {
		if !calendar.ValidStatus(calendar.Status(s)) {
			errorCode(w, http.StatusBadRequest, "Unknown status", "invalid_status")
			return
		}
		q.Statuses = append(q.Statuses, calendar.Status(s))
	}
	if g := strings.TrimSpace(qv.Get("host_group_id")); g != "" {
		q.HostGroupIDs = []string{g}
	}
	if p := strings.TrimSpace(qv.Get("policy_id")); p != "" {
		q.PolicyIDs = []string{p}
	}
	s, err := h.settingsFor(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load settings")
		return
	}
	res, err := h.builder.Build(r.Context(), v, h.env(r, s), q)
	if errors.Is(err, context.Canceled) {
		return
	}
	if errors.Is(err, calendar.ErrBusy) || errors.Is(err, context.DeadlineExceeded) {
		w.Header().Set("Retry-After", calendarBusyRetryAfter)
		errorCode(w, http.StatusTooManyRequests, "The calendar is busy, try again in a few seconds", "calendar_busy")
		return
	}
	if err != nil {
		h.log.Error("calendar: build failed", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to load calendar")
		return
	}
	release, ok := h.writes.tryAcquire(hostctx.TenantHostKey(r.Context()))
	if !ok {
		w.Header().Set("Retry-After", calendarBusyRetryAfter)
		errorCode(w, http.StatusTooManyRequests, "The calendar is busy, try again in a few seconds", "calendar_busy")
		return
	}
	defer release()
	defer h.limitWrite(w, len(res.Events))()
	JSON(w, http.StatusOK, res)
}

func (h *CalendarHandler) ListFeeds(w http.ResponseWriter, r *http.Request) {
	v, ok := h.sessionViewer(r)
	if !ok {
		Error(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	feeds, err := h.store.ListFeeds(r.Context(), v.UserID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load calendar feeds")
		return
	}
	out := make([]feedResponse, 0, len(feeds))
	for _, f := range feeds {
		out = append(out, toFeedResponse(f, false))
	}
	JSON(w, http.StatusOK, map[string]any{"feeds": out})
}

func (h *CalendarHandler) ListAllFeeds(w http.ResponseWriter, r *http.Request) {
	feeds, err := h.store.ListAllFeeds(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load calendar feeds")
		return
	}
	out := make([]feedResponse, 0, len(feeds))
	for _, f := range feeds {
		out = append(out, toFeedResponse(f, true))
	}
	JSON(w, http.StatusOK, map[string]any{"feeds": out})
}

type feedWriteRequest struct {
	Name        *string     `json:"name"`
	Filter      *FeedFilter `json:"filter"`
	DetailLevel *string     `json:"detail_level"`
}

func newFeedSecret() (string, []byte, error) {
	raw := make([]byte, feedSecretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(raw), sum[:], nil
}

func feedPath(id, secret string) string {
	return middleware.CalendarFeedPathPrefix + id + "/" + secret + ".ics"
}

func validateFeedName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	return name, name != "" && utf8.RuneCountInString(name) <= maxFeedNameLen && utf8.ValidString(name) && !strings.ContainsAny(name, "\r\n")
}

func (h *CalendarHandler) detailAllowed(detail string, s *models.Settings) bool {
	return detail != store.CalendarDetailFull || (s != nil && s.CalendarFeedMaxDetail == store.CalendarDetailFull)
}

func (h *CalendarHandler) feedsEnabled(w http.ResponseWriter, r *http.Request) (*models.Settings, bool) {
	s, err := h.settingsFor(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load settings")
		return nil, false
	}
	if s == nil || !s.CalendarFeedsEnabled {
		errorCode(w, http.StatusForbidden, "Calendar subscriptions are turned off", "calendar_feeds_disabled")
		return nil, false
	}
	return s, true
}

func (h *CalendarHandler) CreateFeed(w http.ResponseWriter, r *http.Request) {
	v, ok := h.sessionViewer(r)
	if !ok || !calendar.CanSubscribe(v.Perms) {
		Error(w, http.StatusForbidden, "Insufficient permissions")
		return
	}
	s, ok := h.feedsEnabled(w, r)
	if !ok {
		return
	}
	var req feedWriteRequest
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.Name == nil {
		Error(w, http.StatusBadRequest, "name is required")
		return
	}
	name, ok := validateFeedName(*req.Name)
	if !ok {
		Error(w, http.StatusBadRequest, "name must be 1 to 100 characters on one line")
		return
	}
	filter := FeedFilter{}
	if req.Filter != nil {
		filter = *req.Filter
	}
	filter = filter.normalised()
	if err := filter.validate(); err != nil {
		Error(w, http.StatusBadRequest, err.Error())
		return
	}
	detail := store.CalendarDetailMinimal
	if req.DetailLevel != nil {
		detail = *req.DetailLevel
	}
	if !store.ValidCalendarDetail(detail) {
		Error(w, http.StatusBadRequest, "detail_level must be minimal or full")
		return
	}
	if !h.detailAllowed(detail, s) {
		errorCode(w, http.StatusBadRequest, "Your administrator does not allow full detail feeds", "detail_level_not_allowed")
		return
	}
	filterJSON, err := json.Marshal(filter)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to save calendar feed")
		return
	}
	secret, hash, err := newFeedSecret()
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to create calendar feed")
		return
	}
	f, err := h.store.CreateFeed(r.Context(), uuid.NewString(), v.UserID, name, hash, filterJSON, detail, maxCalendarFeedsPerUser)
	if errors.Is(err, store.ErrCalendarFeedLimit) {
		errorCode(w, http.StatusConflict, "You already have the maximum number of calendar feeds", "calendar_feed_limit")
		return
	}
	if err != nil {
		h.log.Error("calendar: create feed failed", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to create calendar feed")
		return
	}
	h.record(r, AuditCalendarFeedCreated, v.UserID, v.UserID, map[string]any{"feed_id": f.ID, "name": f.Name, "detail_level": f.DetailLevel})
	JSON(w, http.StatusCreated, map[string]any{"feed": toFeedResponse(*f, false), "path": feedPath(f.ID, secret)})
}

func (h *CalendarHandler) UpdateFeed(w http.ResponseWriter, r *http.Request) {
	v, ok := h.sessionViewer(r)
	if !ok {
		Error(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	if !calendar.CanSubscribe(v.Perms) {
		Error(w, http.StatusForbidden, "Insufficient permissions")
		return
	}
	s, ok := h.feedsEnabled(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	cur, err := h.store.GetOwnedFeed(r.Context(), id, v.UserID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load calendar feed")
		return
	}
	if cur == nil {
		Error(w, http.StatusNotFound, "Calendar feed not found")
		return
	}
	var req feedWriteRequest
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	name := cur.Name
	if req.Name != nil {
		n, ok := validateFeedName(*req.Name)
		if !ok {
			Error(w, http.StatusBadRequest, "name must be 1 to 100 characters on one line")
			return
		}
		name = n
	}
	filter := parseFeedFilter(cur.Filter)
	if req.Filter != nil {
		filter = req.Filter.normalised()
		if err := filter.validate(); err != nil {
			Error(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	detail := cur.DetailLevel
	if req.DetailLevel != nil {
		detail = *req.DetailLevel
		if !store.ValidCalendarDetail(detail) {
			Error(w, http.StatusBadRequest, "detail_level must be minimal or full")
			return
		}
		if !h.detailAllowed(detail, s) {
			errorCode(w, http.StatusBadRequest, "Your administrator does not allow full detail feeds", "detail_level_not_allowed")
			return
		}
	}
	filterJSON, err := json.Marshal(filter)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to save calendar feed")
		return
	}
	f, err := h.store.UpdateFeed(r.Context(), id, v.UserID, name, filterJSON, detail)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to save calendar feed")
		return
	}
	if f == nil {
		Error(w, http.StatusNotFound, "Calendar feed not found")
		return
	}
	JSON(w, http.StatusOK, map[string]any{"feed": toFeedResponse(*f, false)})
}

func (h *CalendarHandler) RegenerateFeed(w http.ResponseWriter, r *http.Request) {
	v, ok := h.sessionViewer(r)
	if !ok {
		Error(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	if !calendar.CanSubscribe(v.Perms) {
		Error(w, http.StatusForbidden, "Insufficient permissions")
		return
	}
	if _, ok := h.feedsEnabled(w, r); !ok {
		return
	}
	id := chi.URLParam(r, "id")
	secret, hash, err := newFeedSecret()
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to regenerate calendar feed")
		return
	}
	found, err := h.store.RegenerateSecret(r.Context(), id, v.UserID, hash)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to regenerate calendar feed")
		return
	}
	if !found {
		Error(w, http.StatusNotFound, "Calendar feed not found")
		return
	}
	h.record(r, AuditCalendarFeedRegenerated, v.UserID, v.UserID, map[string]any{"feed_id": id})
	JSON(w, http.StatusOK, map[string]any{"path": feedPath(id, secret)})
}

func (h *CalendarHandler) DeleteFeed(w http.ResponseWriter, r *http.Request) {
	v, ok := h.sessionViewer(r)
	if !ok {
		Error(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	id := chi.URLParam(r, "id")
	found, err := h.store.DeleteOwnedFeed(r.Context(), id, v.UserID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to delete calendar feed")
		return
	}
	if found {
		h.record(r, AuditCalendarFeedDeleted, v.UserID, v.UserID, map[string]any{"feed_id": id})
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !v.Perms.CanManageUsers {
		Error(w, http.StatusNotFound, "Calendar feed not found")
		return
	}
	callerRole, _ := r.Context().Value(middleware.UserRoleKey).(string)
	owner, refused, err := h.store.DeleteAnyFeed(r.Context(), id, func(ownerRole string) bool {
		return roleCovers(r.Context(), h.permissions, callerRole, ownerRole)
	})
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to delete calendar feed")
		return
	}
	if refused {
		Error(w, http.StatusForbidden, "Cannot delete a feed owned by a user whose role holds permissions you do not have")
		return
	}
	if owner == "" {
		Error(w, http.StatusNotFound, "Calendar feed not found")
		return
	}
	h.record(r, AuditCalendarFeedDeleted, v.UserID, owner, map[string]any{"feed_id": id, "by_admin": true})
	w.WriteHeader(http.StatusNoContent)
}

func (h *CalendarHandler) record(r *http.Request, event, actor, target string, meta map[string]any) {
	if h.audit == nil {
		return
	}
	if err := h.audit.Record(r.Context(), newAuditEntry(r, event, actor, target, true, meta)); err != nil {
		h.log.Warn("calendar: audit write failed", "event", event, "error", err)
	}
}

func feedNotFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write(feedNotFoundBody)
}

var dummyFeedHash = sha256.Sum256([]byte("calendar-feed-dummy"))

func (h *CalendarHandler) feedViewer(ctx context.Context, feedID, secret string) (*store.CalendarFeedAuth, *models.Settings, calendar.Viewer, bool) {
	raw, decErr := base64.RawURLEncoding.DecodeString(secret)
	sum := sha256.Sum256(raw)
	if _, err := uuid.Parse(feedID); err != nil || decErr != nil || len(raw) != feedSecretBytes {
		subtle.ConstantTimeCompare(sum[:], dummyFeedHash[:])
		return nil, nil, calendar.Viewer{}, false
	}
	feed, err := h.store.GetFeedForAuth(ctx, feedID)
	if err != nil || feed == nil {
		subtle.ConstantTimeCompare(sum[:], dummyFeedHash[:])
		return nil, nil, calendar.Viewer{}, false
	}
	if subtle.ConstantTimeCompare(sum[:], feed.SecretHash) != 1 {
		return nil, nil, calendar.Viewer{}, false
	}
	s, err := h.settingsFor(ctx)
	if err != nil || s == nil || !s.CalendarFeedsEnabled {
		return nil, nil, calendar.Viewer{}, false
	}
	if h.modules != nil && h.modules.Has(ctx, "core") == license.ModuleAbsent {
		return nil, nil, calendar.Viewer{}, false
	}
	u, err := h.users.GetByID(ctx, feed.UserID)
	if err != nil || u == nil || !u.IsActive || u.PasswordChangePending() || u.TfaEnrolmentPending() {
		return nil, nil, calendar.Viewer{}, false
	}
	p, err := h.permissions.GetByRole(ctx, u.Role)
	if err != nil || p == nil || !calendar.CanSubscribe(p) {
		return nil, nil, calendar.Viewer{}, false
	}
	return feed, s, calendar.Viewer{UserID: u.ID, Perms: p}, true
}

func (h *CalendarHandler) ServeFeed(w http.ResponseWriter, r *http.Request) {
	feed, s, v, ok := h.feedViewer(r.Context(), chi.URLParam(r, "feedId"), chi.URLParam(r, "secret"))
	if !ok {
		feedNotFound(w)
		return
	}
	filter := parseFeedFilter(feed.Filter)
	now := h.now().UTC()
	q := calendar.Query{From: now.Add(-calendar.FeedPast), To: now.Add(calendar.FeedFuture), HostGroupIDs: filter.HostGroupIDs,
		PolicyIDs: filter.PolicyIDs, Hidden: filter.Hidden, Limit: calendar.MaxEvents, BusyWait: feedBusyWait, AllowStale: true}
	if len(filter.Kinds) > 0 {
		q.Kinds = filter.Kinds
	}
	res, err := h.builder.Build(r.Context(), v, h.env(r, s), q)
	if errors.Is(err, context.Canceled) {
		return
	}
	if errors.Is(err, calendar.ErrBusy) || errors.Is(err, context.DeadlineExceeded) {
		w.Header().Set("Retry-After", feedBusyRetryAfter)
		w.Header().Set("Cache-Control", "no-store")
		Error(w, http.StatusServiceUnavailable, "The calendar is busy, try again shortly")
		return
	}
	if err != nil {
		h.log.Error("calendar feed: build failed", "feed_id", feed.ID, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to build calendar")
		return
	}
	opts := calendar.ICSOptions{Name: feed.Name, Detail: calendar.EffectiveDetail(feed.DetailLevel, s.CalendarFeedMaxDetail),
		BaseURL: middleware.EffectiveOrigin(r, requestHost(r)), Now: now}
	etag := calendar.FeedETag(res.Events, opts)
	ua := truncateForLog(strings.ToValidUTF8(r.UserAgent(), ""), feedUserAgentMax)
	var uaPtr *string
	if ua != "" {
		uaPtr = &ua
	}
	if err := h.store.TouchFeed(r.Context(), feed.ID, uaPtr); err != nil {
		h.log.Warn("calendar feed: could not record fetch", "feed_id", feed.ID, "error", err)
	}
	for _, k := range []string{"Access-Control-Allow-Origin", "Access-Control-Allow-Methods", "Access-Control-Allow-Headers", "Access-Control-Allow-Credentials", "Vary"} {
		w.Header().Del(k)
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("ETag", etag)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	release, ok := h.writes.tryAcquire(hostctx.TenantHostKey(r.Context()))
	if !ok {
		w.Header().Set("Retry-After", feedBusyRetryAfter)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Del("ETag")
		Error(w, http.StatusServiceUnavailable, "The calendar is busy, try again shortly")
		return
	}
	defer release()
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	defer h.limitWrite(w, len(res.Events))()
	w.WriteHeader(http.StatusOK)
	if err := calendar.WriteICS(w, res.Events, opts); err != nil {
		h.log.Warn("calendar feed: write failed", "feed_id", feed.ID, "error", err)
	}
}

func etagMatches(header, etag string) bool {
	if header == "" {
		return false
	}
	want := strings.TrimPrefix(etag, "W/")
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimSpace(t)
		if t == "*" || strings.TrimPrefix(t, "W/") == want {
			return true
		}
	}
	return false
}

func requestHost(r *http.Request) string {
	parts := strings.Split(r.Header.Get("X-Forwarded-Host"), ",")
	for i := len(parts) - 1; i >= 0; i-- {
		if p := strings.TrimSpace(parts[i]); p != "" {
			return p
		}
	}
	return r.Host
}
