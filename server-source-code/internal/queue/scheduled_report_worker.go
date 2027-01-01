package queue

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/mailer"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

const (
	scheduledReportTimeout = 5 * time.Minute
	// scheduledReportWorkTime ends rendering and sending early enough to store the run before the task's own limit.
	scheduledReportWorkTime = scheduledReportTimeout - 30*time.Second
)

// ScheduledReportsDispatchHandler enqueues run jobs for due scheduled reports.
type ScheduledReportsDispatchHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	qc        *asynq.Client
	tasks     *asynq.Inspector
	log       *slog.Logger
}

// NewScheduledReportsDispatchHandler creates the handler.
func NewScheduledReportsDispatchHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, qc *asynq.Client, tasks *asynq.Inspector, log *slog.Logger) *ScheduledReportsDispatchHandler {
	return &ScheduledReportsDispatchHandler{defaultDB: defaultDB, poolCache: poolCache, qc: qc, tasks: tasks, log: log}
}

func (h *ScheduledReportsDispatchHandler) resolveDB(ctx context.Context, payload []byte) (context.Context, *database.DB, error) {
	return resolveDBFromPayload(ctx, payload, h.defaultDB, h.poolCache)
}

func (h *ScheduledReportsDispatchHandler) processDB(ctx context.Context, d *database.DB, tenantHost string) {
	keepReportClients(ctx, d, h.log)
	rows, err := d.Queries.ListScheduledReportsDue(ctx, pgtime.From(time.Now()))
	if err != nil {
		if h.log != nil {
			h.log.Error("scheduled_reports_dispatch: list due", "error", err)
		}
		return
	}
	for _, r := range rows {
		if err := h.queueDue(r, tenantHost); err != nil && h.log != nil {
			h.log.Debug("scheduled_reports_dispatch: enqueue skipped", "report_id", r.ID, "error", err)
		}
	}
}

// queueDue uses the task ID the run was planned with, so a run that still waits is not queued twice. One that gave up
// keeps its ID in the archive and is started again from there.
func (h *ScheduledReportsDispatchHandler) queueDue(r db.ScheduledReport, host string) error {
	task, err := NewScheduledReportRunTask(ScheduledReportRunPayload{ReportID: r.ID, Host: host}, r.NextRunAt.Time)
	if err != nil {
		return err
	}
	_, err = h.qc.Enqueue(task)
	if errors.Is(err, asynq.ErrTaskIDConflict) && h.tasks != nil {
		return h.tasks.RunTask(QueueScheduledReports, scheduledReportTaskID(r.ID, r.NextRunAt.Time))
	}
	return err
}

// ProcessTask implements asynq.Handler.
func (h *ScheduledReportsDispatchHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	payload := t.Payload()
	if len(payload) > 0 {
		ctx, d, err := h.resolveDB(ctx, payload)
		if err != nil {
			return err
		}
		h.processDB(ctx, d, tenantHostFromPayload(payload))
		return nil
	}
	forEachDB(ctx, h.defaultDB, h.poolCache, h.processDB)
	return nil
}

// ScheduledReportRunPayload is the payload for scheduled_report_run.
type ScheduledReportRunPayload struct {
	ReportID string `json:"report_id"`
	Host     string `json:"host,omitempty"`
	// RunID is the same on every try of one run, so a run that began to send is not sent again.
	RunID string `json:"run_id,omitempty"`
}

// NewScheduledReportRunTask enqueues report generation and delivery.
// The TaskID includes a minute-bucket of the target run time so that each
// scheduled execution is unique, self-enqueue doesn't collide with the
// currently-active task, and "Run Now" can always enqueue.
func NewScheduledReportRunTask(p ScheduledReportRunPayload, runAt time.Time) (*asynq.Task, error) {
	if p.RunID == "" {
		p.RunID = uuid.NewString()
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeScheduledReportRun, b,
		asynq.Queue(QueueScheduledReports),
		asynq.MaxRetry(3),
		asynq.TaskID(scheduledReportTaskID(p.ReportID, runAt)),
		asynq.Timeout(scheduledReportTimeout),
	), nil
}

func scheduledReportTaskID(reportID string, runAt time.Time) string {
	return fmt.Sprintf("scheduled-report-run-%s-%d", reportID, runAt.Unix()/60)
}

// EnqueueScheduledReportAt enqueues a scheduled report run to fire at a specific time.
// Duplicate tasks for the same report+time bucket are silently ignored.
func EnqueueScheduledReportAt(qc *asynq.Client, reportID, host string, runAt time.Time) error {
	if qc == nil {
		return nil
	}
	task, err := NewScheduledReportRunTask(ScheduledReportRunPayload{ReportID: reportID, Host: host}, runAt)
	if err != nil {
		return err
	}
	_, err = qc.Enqueue(task, asynq.ProcessAt(runAt))
	if errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	return err
}

// ScheduledReportRunHandler builds and sends a scheduled report.
type ScheduledReportRunHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	qc        *asynq.Client
	enc       *util.Encryption
	log       *slog.Logger
	workTime  time.Duration
}

// NewScheduledReportRunHandler creates the handler.
func NewScheduledReportRunHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, qc *asynq.Client, enc *util.Encryption, log *slog.Logger) *ScheduledReportRunHandler {
	return &ScheduledReportRunHandler{defaultDB: defaultDB, poolCache: poolCache, qc: qc, enc: enc, log: log, workTime: scheduledReportWorkTime}
}

func (h *ScheduledReportRunHandler) resolveDB(ctx context.Context, payload []byte) (context.Context, *database.DB, error) {
	var p ScheduledReportRunPayload
	if len(payload) == 0 || json.Unmarshal(payload, &p) != nil {
		return ctx, h.defaultDB, nil
	}
	return resolveDBForHost(ctx, p.Host, h.defaultDB, h.poolCache)
}

// ProcessTask implements asynq.Handler.
func (h *ScheduledReportRunHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p ScheduledReportRunPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return err
	}
	ctx, d, err := h.resolveDB(ctx, t.Payload())
	if err != nil {
		return err
	}
	rep, err := d.Queries.GetScheduledReportByID(ctx, p.ReportID)
	if err != nil {
		return nil
	}
	if !rep.Enabled {
		return nil
	}
	if p.RunID == "" {
		p.RunID, _ = asynq.GetTaskID(ctx)
	}
	defer h.queueNext(ctx, d, rep, p.Host)
	// Before the work, or the hourly dispatch queues a run that is still going on a second time.
	if _, err := h.storeNext(ctx, d, rep); err != nil {
		return err
	}
	workCtx, cancel := context.WithTimeout(ctx, h.workTime)
	defer cancel()

	// Build branding from settings for email template.
	branding := notifications.ReportBranding{}
	if settings, sErr := d.Queries.GetFirstSettings(ctx); sErr == nil {
		baseURL := strings.TrimRight(settings.ServerUrl, "/")
		branding.ServerURL = baseURL
		if settings.LogoLight != nil && *settings.LogoLight != "" {
			branding.LogoLightURL = baseURL + *settings.LogoLight
		}
		if settings.LogoDark != nil && *settings.LogoDark != "" {
			branding.LogoDarkURL = baseURL + *settings.LogoDark
		}
	}

	var subject, htmlBody, csvBody string
	if err = keepReportClient(workCtx, d, &rep); err == nil {
		subject, htmlBody, csvBody, err = notifications.BuildScheduledReport(workCtx, d, rep.Name, rep.Definition, branding)
	}
	if err != nil {
		h.notSent(rep.ID, p.Host, err.Error())
		if errors.Is(err, asynq.SkipRetry) {
			h.insertRun(ctx, d, p.ReportID, "failed", err.Error(), "")
			return fmt.Errorf("%w: %w", err, asynq.SkipRetry)
		}
		h.insertRun(ctx, d, p.ReportID, "failed", reportNotBuilt, "")
		return err
	}
	sum := sha256.Sum256([]byte(htmlBody + csvBody))
	sumHex := hex.EncodeToString(sum[:])

	var destIDs []string
	if len(rep.DestinationIds) > 0 {
		_ = json.Unmarshal(rep.DestinationIds, &destIDs)
	}
	dests, err := reportDestinations(ctx, d, destIDs)
	if err != nil {
		h.insertRun(ctx, d, p.ReportID, "failed", "could not read the destinations", sumHex)
		return err
	}
	if len(dests) == 0 {
		h.insertRun(ctx, d, p.ReportID, "failed", noReportDestinations, sumHex)
		h.notSent(rep.ID, p.Host, noReportDestinations)
		return nil
	}
	note := ""
	if n := len(dests); n > notifications.MaxReportDestinations {
		dests = dests[:notifications.MaxReportDestinations]
		note = fmt.Sprintf("sent to the first %d of %d destinations", len(dests), n)
	}
	claimed, err := d.Queries.ClaimScheduledReportRun(ctx, db.ClaimScheduledReportRunParams{ID: p.RunID, ScheduledReportID: rep.ID, SummaryHash: &sumHex})
	if err != nil {
		return err
	}
	if claimed == 0 {
		h.finishRun(ctx, d, p.RunID, "failed", "the server stopped while the report was being sent, so some destinations may not have it")
		h.notSent(rep.ID, p.Host, "this run was already being sent")
		return nil
	}
	status, failed := "completed", 0
	for i, id := range dests {
		if workCtx.Err() != nil {
			status, note = "failed", fmt.Sprintf("the time limit passed before %d of %d destinations were sent to", len(dests)-i, len(dests))
			break
		}
		dest, err := d.Queries.GetNotificationDestinationByID(workCtx, id)
		if err == nil {
			err = h.send(workCtx, dest, subject, htmlBody, csvBody)
		}
		if err != nil {
			failed++
			if h.log != nil {
				h.log.Error("scheduled_report: send failed", "destination_id", id, "error", notifications.ErrorDetail(err))
			}
		}
	}
	if failed > 0 && status == "completed" {
		if failed == len(dests) {
			status = "failed"
		}
		note = strings.TrimPrefix(fmt.Sprintf("%s; %d of %d destinations did not accept it", note, failed, len(dests)), "; ")
	}
	if note != "" && h.log != nil {
		h.log.Warn("scheduled_report: not every destination was sent to", "report_id", rep.ID, "context", p.Host, "reason", note)
	}
	h.finishRun(ctx, d, p.RunID, status, note)
	return nil
}

const (
	noReportDestinations = "no destination that is switched on"
	reportNotBuilt       = "the report could not be built; the server log says why"
)

// keepReportClients does keepReportClient for every report, switched off ones too, so that a host group that goes to
// another client before a report runs does not take the report with it.
func keepReportClients(ctx context.Context, d *database.DB, log *slog.Logger) {
	hook := clientscope.Installed()
	if hook == nil {
		return
	}
	if has, err := hook.HasClients(ctx, d.RawQueryRow); err == nil && !has {
		return
	}
	rows, err := d.Queries.ListScheduledReports(ctx)
	if err != nil {
		if log != nil {
			log.Error("scheduled_report: could not read the reports to store their clients", "error", err)
		}
		return
	}
	for i := range rows {
		if err := keepReportClient(ctx, d, &rows[i]); err != nil && log != nil {
			log.Warn("scheduled_report: could not store the client", "report_id", rows[i].ID, "error", err)
		}
	}
}

// keepReportClient stores the client of a report that was saved before reports had one.
func keepReportClient(ctx context.Context, d *database.DB, rep *db.ScheduledReport) error {
	if notifications.ReportHasClient(rep.Definition) {
		return nil
	}
	def, err := notifications.SetReportClient(ctx, d, rep.Definition)
	if err != nil || !notifications.ReportHasClient(def) {
		return err
	}
	stored, err := d.Queries.SetScheduledReportClient(ctx, db.SetScheduledReportClientParams{ID: rep.ID, Definition: def, Was: rep.Definition})
	if err != nil {
		return err
	}
	if stored == 0 {
		return errors.New("the report was changed while it started")
	}
	rep.Definition = def
	return nil
}

func (h *ScheduledReportRunHandler) notSent(reportID, host, reason string) {
	if h.log != nil {
		h.log.Warn("scheduled_report: not sent", "report_id", reportID, "context", host, "reason", reason)
	}
}

func (h *ScheduledReportRunHandler) finishRun(ctx context.Context, d *database.DB, runID, status, note string) {
	ctx, cancel := detached(ctx)
	defer cancel()
	var msg *string
	if note != "" {
		msg = &note
	}
	if err := d.Queries.FinishScheduledReportRun(ctx, db.FinishScheduledReportRunParams{ID: runID, Status: status, ErrorMessage: msg}); err != nil && h.log != nil {
		h.log.Error("scheduled_report: could not store the outcome", "run_id", runID, "status", status, "error", err)
	}
}

// storeNext moves the report on to its next run; one left due is queued again every hour.
func (h *ScheduledReportRunHandler) storeNext(ctx context.Context, d *database.DB, rep db.ScheduledReport) (time.Time, error) {
	now := time.Now()
	next, err := notifications.NextCronRun(rep.CronExpr, cmp.Or(rep.Timezone, "UTC"), now)
	if err != nil {
		next = now.Add(24 * time.Hour)
	}
	return next, d.Queries.UpdateScheduledReportRunTimes(ctx, db.UpdateScheduledReportRunTimesParams{ID: rep.ID, LastRunAt: pgtime.From(now), NextRunAt: pgtime.From(next)})
}

// queueNext runs at every end of a run, so a report that could not be sent keeps its schedule.
func (h *ScheduledReportRunHandler) queueNext(ctx context.Context, d *database.DB, rep db.ScheduledReport, host string) {
	ctx, cancel := detached(ctx)
	defer cancel()
	next, err := h.storeNext(ctx, d, rep)
	if qerr := EnqueueScheduledReportAt(h.qc, rep.ID, host, next); err == nil {
		err = qerr
	}
	if err != nil && h.log != nil {
		h.log.Error("scheduled_report: failed to schedule the next run", "report_id", rep.ID, "next", next, "error", err)
	}
}

// reportDestinations returns the IDs of the enabled destinations among ids, in the report's order and each once.
func reportDestinations(ctx context.Context, d *database.DB, ids []string) ([]string, error) {
	rows, err := d.Queries.ListNotificationDestinationNames(ctx)
	if err != nil {
		return nil, err
	}
	enabled := make(map[string]bool, len(rows))
	for _, row := range rows {
		enabled[row.ID] = row.Enabled
	}
	return slices.DeleteFunc(notifications.UniqueDestinationIDs(ids), func(id string) bool { return !enabled[id] }), nil
}

func (h *ScheduledReportRunHandler) send(ctx context.Context, dest db.NotificationDestination, subject, htmlBody, csvBody string) error {
	plain, err := decryptNotifConfig(h.enc, dest.ConfigEncrypted)
	if err != nil {
		return err
	}
	switch strings.ToLower(dest.ChannelType) {
	case "webhook":
		return sendScheduledWebhook(ctx, plain, subject, htmlBody, csvBody)
	case "email":
		return sendScheduledEmail(ctx, h.log, plain, subject, htmlBody, csvBody)
	case "ntfy":
		return sendScheduledNtfy(ctx, plain, subject, htmlBody, csvBody)
	}
	return fmt.Errorf("unknown channel %q", dest.ChannelType)
}

func (h *ScheduledReportRunHandler) insertRun(ctx context.Context, d *database.DB, reportID, status, errMsg, hash string) {
	var em *string
	if errMsg != "" {
		em = &errMsg
	}
	var sh *string
	if hash != "" {
		sh = &hash
	}
	_, err := d.Queries.InsertScheduledReportRun(ctx, db.InsertScheduledReportRunParams{
		ID:                uuid.New().String(),
		ScheduledReportID: reportID,
		Status:            status,
		ErrorMessage:      em,
		SummaryHash:       sh,
	})
	if err != nil && h.log != nil {
		h.log.Debug("scheduled_report: insert run failed", "error", err)
	}
}

func decryptNotifConfig(enc *util.Encryption, s string) (string, error) {
	if s == "" {
		return "{}", nil
	}
	if enc != nil && util.IsEncrypted(s) {
		return enc.Decrypt(s)
	}
	return s, nil
}

type scheduledWebhookConfig struct {
	URL           string            `json:"url"`
	Headers       map[string]string `json:"headers"`
	SigningSecret string            `json:"signing_secret"`
}

func sendScheduledWebhook(ctx context.Context, plain, subject, html, csv string) error {
	var cfg scheduledWebhookConfig
	if err := json.Unmarshal([]byte(plain), &cfg); err != nil {
		return err
	}
	if cfg.URL == "" {
		return fmt.Errorf("webhook url missing")
	}
	var b []byte
	var err error
	switch {
	case isDiscordWebhookURL(cfg.URL):
		b, err = discordScheduledReportWebhookBody(subject, html, csv)
	case isSlackIncomingWebhookURL(cfg.URL), isSlackCompatibleWebhookURL(cfg.URL):
		b, err = slackScheduledReportWebhookBody(subject, html, csv)
	default:
		body := map[string]interface{}{
			"kind":    "scheduled_report",
			"subject": subject,
			"html":    html,
			"csv":     csv,
			"text":    genericScheduledReportText(subject, html),
		}
		b, err = json.Marshal(body)
	}
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL, bytes.NewReader(b))
	if err != nil {
		return notifications.NewDeliveryError(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range cfg.Headers {
		if strings.TrimSpace(k) != "" {
			req.Header.Set(k, v)
		}
	}
	if cfg.SigningSecret != "" {
		mac := hmac.New(sha256.New, []byte(cfg.SigningSecret))
		mac.Write(b)
		sig := hex.EncodeToString(mac.Sum(nil))
		req.Header.Set("X-PatchMon-Signature", "sha256="+sig)
	}
	client := outboundClient(ctx, 45*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return notifications.NewDeliveryError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook status %d", resp.StatusCode)
	}
	return nil
}

type scheduledEmailConfig struct {
	SMTPHost string `json:"smtp_host"`
	SMTPPort int    `json:"smtp_port"`
	Username string `json:"username"`
	Password string `json:"password"`
	From     string `json:"from"`
	FromName string `json:"from_name"`
	To       string `json:"to"`
	// UseTLS is the legacy boolean preserved for backward compatibility on rows
	// written before TLSMode existed. New code should set TLSMode and let
	// mailer.ResolveMode pick the effective policy.
	UseTLS  *bool  `json:"use_tls"`
	TLSMode string `json:"tls_mode"`
	// AllowInsecureAuth permits PLAIN or LOGIN auth over cleartext. Only meaningful
	// with tls_mode=none; see mailer.Config.AllowInsecureAuth.
	AllowInsecureAuth bool `json:"allow_insecure_auth"`
}

func sendScheduledEmail(ctx context.Context, log *slog.Logger, plain, subject, html, _csv string) error {
	var cfg scheduledEmailConfig
	if err := json.Unmarshal([]byte(plain), &cfg); err != nil {
		return err
	}
	if cfg.SMTPHost == "" || cfg.From == "" || cfg.To == "" {
		return fmt.Errorf("email smtp_host, from, to required")
	}
	if cfg.SMTPPort == 0 {
		cfg.SMTPPort = 587
	}

	mode := mailer.ResolveMode(cfg.TLSMode, cfg.UseTLS, cfg.SMTPPort)
	mc := mailer.Config{
		Host:     cfg.SMTPHost,
		Port:     cfg.SMTPPort,
		Username: cfg.Username,
		Password: cfg.Password,
		From:     cfg.From,
		FromName: cfg.FromName,
		TLSMode:  mode,
		// Only honoured for tls_mode=none; mailer.validate() rejects the
		// combination when this is false.
		AllowInsecureAuth: cfg.AllowInsecureAuth,
	}
	if err := mailer.Send(ctx, mc, mailer.Message{To: cfg.To, Subject: subject, HTMLBody: html}); err != nil {
		var se *mailer.SendError
		if errors.As(err, &se) && log != nil {
			log.Warn("scheduled report smtp send failed",
				"stage", string(se.Stage),
				"host", cfg.SMTPHost,
				"port", cfg.SMTPPort,
				"tls_mode", string(mode),
				"error", se.Err)
		}
		return mailer.PublicError(err)
	}
	return nil
}

func sendScheduledNtfy(ctx context.Context, plain, subject, html, csv string) error {
	var cfg ntfyConfig
	if err := json.Unmarshal([]byte(plain), &cfg); err != nil {
		return err
	}
	if cfg.Topic == "" {
		return fmt.Errorf("ntfy topic is required")
	}
	if cfg.ServerURL == "" {
		cfg.ServerURL = "https://ntfy.sh"
	}
	serverURL := strings.TrimRight(cfg.ServerURL, "/")

	title := strings.TrimSpace(subject)
	if title == "" {
		title = "PatchMon scheduled report"
	}

	// Build a plain-text excerpt from the HTML for ntfy
	message := stripScheduledReportHTML(html)
	if message == "" {
		message = "Scheduled report delivered"
	}
	message = truncateUTF8(message, 4000)

	body := map[string]interface{}{
		"topic":    cfg.Topic,
		"title":    truncateUTF8(title, 256),
		"message":  message,
		"priority": 3,
		"tags":     []string{"bar_chart", "clipboard"},
	}

	b, err := json.Marshal(body)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, serverURL, bytes.NewReader(b))
	if err != nil {
		return notifications.NewDeliveryError(err)
	}
	req.Header.Set("Content-Type", "application/json")

	if cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	} else if cfg.Username != "" {
		req.SetBasicAuth(cfg.Username, cfg.Password)
	}

	client := outboundClient(ctx, 30*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return notifications.NewDeliveryError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("ntfy status %d", resp.StatusCode)
	}
	return nil
}
