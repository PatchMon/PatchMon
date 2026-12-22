package handler

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func (h *AccountLinkHandler) supportReady(w http.ResponseWriter, r *http.Request) bool {
	reason, err := h.links.Unavailable(r.Context())
	if err != nil {
		h.unavailable(w, r, err)
		return false
	}
	if reason != "" {
		linkError(w, http.StatusConflict, reason, accountLinkReasons[reason])
		return false
	}
	return true
}

func (h *AccountLinkHandler) SupportCover(w http.ResponseWriter, r *http.Request) {
	if !h.supportReady(w, r) {
		return
	}
	v, err := h.links.Cover(r.Context())
	if err != nil {
		h.supportFailed(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, v)
}

func pageQuery(r *http.Request, key string, def, most int) (int, bool) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def, true
	}
	n, err := strconv.Atoi(v)
	return n, err == nil && n >= 1 && n <= most
}

func (h *AccountLinkHandler) Tickets(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	page, okPage := pageQuery(r, "page", 1, accountlink.MaxTicketPage)
	perPage, okPer := pageQuery(r, "per_page", accountlink.TicketsPerPage, accountlink.MaxTicketsPerPage)
	state := r.URL.Query().Get("state")
	if !okPage || !okPer || (state != "" && state != "open" && state != "all") {
		linkError(w, http.StatusBadRequest, "invalid_request", "Invalid request")
		return
	}
	who, ok := h.knownBrowser(w, r, h.supportFailed)
	if !ok {
		return
	}
	v, err := h.links.Tickets(ctx, who, accountlink.TicketQuery{State: state, Page: page, PerPage: perPage})
	if err != nil {
		h.supportFailed(w, r, err)
		return
	}
	if !h.stillKnown(w, r, who, h.supportFailed) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, v)
}

func (h *AccountLinkHandler) Ticket(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	reference := chi.URLParam(r, "reference")
	if !accountlink.ValidTicketReference(reference) {
		refuseSupport(w, "not_found")
		return
	}
	who, ok := h.knownBrowser(w, r, h.supportFailed)
	if !ok {
		return
	}
	v, err := h.links.Ticket(ctx, who, reference)
	if err != nil {
		h.supportFailed(w, r, err)
		return
	}
	if !h.stillKnown(w, r, who, h.supportFailed) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, v)
}

func actor(r *http.Request, who accountlink.Person) accountlink.Actor {
	return accountlink.Actor{Person: who, IPAddress: requestClientIP(r), UserAgent: truncateForLog(r.UserAgent(), 512)}
}

type progressReader struct {
	io.ReadCloser
	moved func(int)
}

func (p progressReader) Read(b []byte) (int, error) {
	n, err := p.ReadCloser.Read(b)
	if n > 0 {
		p.moved(n)
	}
	return n, err
}

func (h *AccountLinkHandler) CreateTicket(w http.ResponseWriter, r *http.Request) {
	h.upload(w, r, func(t *accountlink.Transfer, who accountlink.Person, key string, form *accountlink.Form) (any, error) {
		return h.links.CreateTicket(t, actor(r, who), key, form)
	})
}

func (h *AccountLinkHandler) ReplyToTicket(w http.ResponseWriter, r *http.Request) {
	reference := chi.URLParam(r, "reference")
	if !accountlink.ValidTicketReference(reference) {
		limitDrain(http.NewResponseController(w))
		refuseSupport(w, "not_found")
		return
	}
	h.upload(w, r, func(t *accountlink.Transfer, who accountlink.Person, key string, form *accountlink.Form) (any, error) {
		return h.links.ReplyToTicket(t, actor(r, who), reference, key, form)
	})
}

const (
	expectedUserHeader = "X-Expected-User"
	expectedUserMax    = 64
	drainLimit         = 2 * time.Second
)

// expectedUser refuses a form that was written for another user than the one now signed in. It never grants anything.
func expectedUser(r *http.Request) (code string) {
	given := r.Header.Values(expectedUserHeader)
	if len(given) != 1 || given[0] == "" || len(given[0]) > expectedUserMax ||
		strings.Trim(given[0], "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-") != "" {
		return "invalid_request"
	}
	if userID, _ := r.Context().Value(middleware.UserIDKey).(string); userID == "" || given[0] != userID {
		return "user_changed"
	}
	return ""
}

// limitDrain bounds how long the server reads on after a refusal: it takes in some of an unread body before it sends the answer.
func limitDrain(rc *http.ResponseController) {
	_ = rc.SetReadDeadline(time.Now().Add(drainLimit))
}

func (h *AccountLinkHandler) upload(w http.ResponseWriter, r *http.Request, send func(*accountlink.Transfer, accountlink.Person, string, *accountlink.Form) (any, error)) {
	rc := http.NewResponseController(w)
	sent := false
	defer func() {
		if !sent {
			limitDrain(rc)
		}
	}()
	if code := expectedUser(r); code != "" {
		refuseSupport(w, code)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if _, err := uuid.Parse(key); err != nil || len(key) != 36 {
		linkError(w, http.StatusBadRequest, "invalid_request", "Idempotency-Key must be a UUID")
		return
	}
	who, ok := h.knownBrowser(w, r, h.supportFailed)
	if !ok {
		return
	}
	t, err := h.links.BeginTransfer(r.Context(), who.UserID, func() { _ = rc.SetReadDeadline(time.Unix(1, 0)) })
	if err != nil {
		h.supportFailed(w, r, err)
		return
	}
	defer t.End()
	_ = rc.SetReadDeadline(time.Now().Add(accountlink.TransferLimit))
	r.Body = progressReader{ReadCloser: http.MaxBytesReader(w, r.Body, accountlink.MaxUploadBody), moved: t.Progress}
	form, err := accountlink.NewForm(r.Header.Get("Content-Type"), r.Body)
	if err != nil {
		refuseSupport(w, "invalid_request")
		return
	}
	out, err := send(t, who, key, form)
	if err != nil {
		h.supportFailed(w, r, err)
		return
	}
	sent = true
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusCreated, out)
}

// TicketAttachment streams one file. Once bytes have left, every failure breaks the connection, so the browser never keeps a cut-off file as whole.
func (h *AccountLinkHandler) TicketAttachment(w http.ResponseWriter, r *http.Request) {
	reference, id := chi.URLParam(r, "reference"), chi.URLParam(r, "id")
	if !accountlink.ValidTicketReference(reference) || !accountlink.ValidAttachmentID(id) {
		refuseSupport(w, "not_found")
		return
	}
	who, ok := h.knownBrowser(w, r, h.supportFailed)
	if !ok {
		return
	}
	rc := http.NewResponseController(w)
	t, err := h.links.BeginTransfer(r.Context(), who.UserID, func() { _ = rc.SetWriteDeadline(time.Unix(1, 0)) })
	if err != nil {
		h.supportFailed(w, r, err)
		return
	}
	defer func() {
		t.End()
		_ = rc.SetWriteDeadline(time.Time{})
	}()
	_ = rc.SetReadDeadline(time.Now().Add(accountlink.TransferLimit))
	a, err := h.links.Attachment(t, who, reference, id)
	if err != nil {
		h.supportFailed(w, r, err)
		return
	}
	defer func() { _ = a.Body.Close() }()
	buf := make([]byte, 32<<10)
	n, err := io.ReadAtLeast(a.Body, buf, 1)
	if err != nil && !errors.Is(err, io.EOF) {
		h.supportFailed(w, r, accountlink.ErrUnavailable)
		return
	}
	if !h.stillKnown(w, r, who, h.supportFailed) {
		return
	}
	head := w.Header()
	head.Set("Content-Type", "application/octet-stream")
	head.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.Name}))
	head.Set("X-Content-Type-Options", "nosniff")
	head.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	head.Set("Cache-Control", "no-store")
	if a.Size >= 0 {
		head.Set("Content-Length", strconv.FormatInt(a.Size, 10))
	}
	w.WriteHeader(http.StatusOK)
	for {
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				panic(http.ErrAbortHandler)
			}
			t.Progress(n)
		}
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			panic(http.ErrAbortHandler)
		}
		n, err = a.Body.Read(buf)
	}
}

type supportRefusal struct {
	status        int
	code, message string
}

var supportRefusals = map[string]supportRefusal{
	"not_found":               {http.StatusNotFound, "not_found", "This ticket was not found."},
	"support_not_included":    {http.StatusForbidden, "support_not_included", "Your licence does not include support."},
	"ticket_closed":           {http.StatusConflict, "ticket_closed", "This ticket is closed, so it cannot be answered."},
	"idempotency_conflict":    {http.StatusConflict, "idempotency_conflict", "The message changed since it was first sent. Send it again."},
	"cover_unknown":           {http.StatusServiceUnavailable, "cover_unknown", "Your support plan cannot be checked at the moment. Try again shortly."},
	"access_denied":           {http.StatusForbidden, "access_denied", "The client portal did not allow this."},
	"user_changed":            {http.StatusConflict, "user_changed", "Another user has signed in since you wrote this. Reload the page."},
	"invalid_request":         {http.StatusBadRequest, "invalid_request", "Invalid request"},
	"validation_failed":       {http.StatusUnprocessableEntity, "validation_failed", "Check the marked fields."},
	"too_large":               {http.StatusRequestEntityTooLarge, "too_large", "The files are too large. Send at most 10 files, 20 MB each and 25 MB together."},
	"temporarily_unavailable": {http.StatusServiceUnavailable, "temporarily_unavailable", "Support cannot be reached at the moment. Try again shortly."},
}

func refuseSupport(w http.ResponseWriter, code string) {
	known := supportRefusals[code]
	linkError(w, known.status, known.code, known.message)
}

func (h *AccountLinkHandler) supportFailed(w http.ResponseWriter, r *http.Request, err error) {
	const connect = "Connect your PatchMon account to see your tickets."
	var ae *accountlink.APIError
	switch {
	case errors.Is(err, accountlink.ErrNotLinked):
		linkError(w, http.StatusConflict, "not_linked", connect)
		return
	case errors.Is(err, accountlink.ErrTransferInProgress):
		w.Header().Set("Retry-After", "5")
		JSON(w, http.StatusConflict, map[string]any{"error": "Another file is still being sent or downloaded.", "code": "transfer_in_progress", "retry_after": 5})
		return
	case errors.Is(err, accountlink.ErrTransferTimeout):
		linkError(w, http.StatusRequestTimeout, "upload_timeout", "The transfer took too long. Check your connection and try again.")
		return
	case errors.Is(err, accountlink.ErrFileTooLarge):
		linkError(w, http.StatusBadGateway, "too_large", "This file is too large to download here. Open the ticket in the client portal.")
		return
	case errors.Is(err, accountlink.ErrNeedsScope):
		linkError(w, http.StatusConflict, "insufficient_scope", connect)
		return
	case errors.As(err, &ae):
		if known, ok := supportRefusals[ae.Code]; ok {
			body := map[string]any{"error": known.message, "code": known.code}
			if secs := int(ae.RetryAfter.Seconds()); secs > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(secs))
				body["retry_after"] = secs
			}
			if len(ae.Fields) > 0 {
				body["fields"] = ae.Fields
			}
			JSON(w, known.status, body)
			return
		}
	}
	h.linkFailed(w, r, err)
}
