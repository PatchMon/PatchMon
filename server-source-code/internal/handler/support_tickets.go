package handler

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/go-chi/chi/v5"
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
	if !h.supportReady(w, r) {
		return
	}
	userID, _ := ctx.Value(middleware.UserIDKey).(string)
	v, err := h.links.Tickets(ctx, userID, accountlink.TicketQuery{State: state, Page: page, PerPage: perPage})
	if err != nil {
		h.supportFailed(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, v)
}

func (h *AccountLinkHandler) Ticket(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	reference := chi.URLParam(r, "reference")
	if !accountlink.ValidTicketReference(reference) {
		linkError(w, http.StatusBadRequest, "invalid_request", "Invalid ticket reference")
		return
	}
	if !h.supportReady(w, r) {
		return
	}
	userID, _ := ctx.Value(middleware.UserIDKey).(string)
	v, err := h.links.Ticket(ctx, userID, reference)
	if err != nil {
		h.supportFailed(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, v)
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
	"temporarily_unavailable": {http.StatusServiceUnavailable, "temporarily_unavailable", "Support cannot be reached at the moment. Try again shortly."},
}

func (h *AccountLinkHandler) supportFailed(w http.ResponseWriter, r *http.Request, err error) {
	const connect = "Connect your PatchMon account to see your tickets."
	var ae *accountlink.APIError
	switch {
	case errors.Is(err, accountlink.ErrNotLinked):
		linkError(w, http.StatusConflict, "not_linked", connect)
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
			JSON(w, known.status, body)
			return
		}
	}
	h.linkFailed(w, r, err)
}
