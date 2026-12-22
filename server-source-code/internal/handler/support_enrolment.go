package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type enrolmentService interface {
	JoiningServed(ctx context.Context) bool
	StartEnrolment(ctx context.Context, r accountlink.JoinRequest) (*accountlink.CodeSent, error)
	ResendCode(ctx context.Context, r accountlink.JoinRequest) (*accountlink.CodeSent, error)
	ConfirmEnrolment(ctx context.Context, r accountlink.JoinRequest, code string) (*accountlink.Joined, error)
}

// JoiningServed reports whether people in this context may join for support with an emailed code.
func (h *AccountLinkHandler) JoiningServed(ctx context.Context) bool {
	return h != nil && h.links.JoiningServed(ctx)
}

// RequireJoining answers 404 wherever nobody can join with an emailed code.
func (h *AccountLinkHandler) RequireJoining(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.JoiningServed(r.Context()) {
			linkNotFound(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireExpectedUser refuses a request that the page made for another user than the one now signed in, as after a renewed session.
// It must come before the rate limits: such a request may not count against either of them.
func (h *AccountLinkHandler) RequireExpectedUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if code := expectedUser(r); code != "" {
			refuseSupport(w, code)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// joiner describes the signed-in user from their user record. Nothing about a person is ever taken from the request.
func (h *AccountLinkHandler) joiner(w http.ResponseWriter, r *http.Request) (accountlink.JoinRequest, bool) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	if mainURL(ctx) != "" {
		linkError(w, http.StatusForbidden, "other_address", "Open PatchMon at its main address to raise tickets.")
		return accountlink.JoinRequest{}, false
	}
	if !h.ready(w, r) {
		return accountlink.JoinRequest{}, false
	}
	userID, _ := ctx.Value(middleware.UserIDKey).(string)
	sessionID, _ := ctx.Value(middleware.SessionIDKey).(string)
	u, err := h.users.GetByID(ctx, userID)
	if err != nil {
		h.unavailable(w, r, err)
		return accountlink.JoinRequest{}, false
	}
	return accountlink.JoinRequest{
		UserID: u.ID, SessionID: sessionID, Email: u.Email, EmailSetBy: u.EmailSetBy, PortalSubject: u.PortalSubject,
		FirstName: strings.TrimSpace(strVal(u.FirstName, "")), LastName: strings.TrimSpace(strVal(u.LastName, "")),
		Browser: browserCookie(r, u.ID), IPAddress: requestClientIP(r), UserAgent: truncateForLog(r.UserAgent(), 512),
	}, true
}

func (h *AccountLinkHandler) StartEnrolment(w http.ResponseWriter, r *http.Request) {
	h.sendCode(w, r, h.links.StartEnrolment)
}

func (h *AccountLinkHandler) ResendCode(w http.ResponseWriter, r *http.Request) {
	h.sendCode(w, r, h.links.ResendCode)
}

func (h *AccountLinkHandler) sendCode(w http.ResponseWriter, r *http.Request, send func(context.Context, accountlink.JoinRequest) (*accountlink.CodeSent, error)) {
	who, ok := h.joiner(w, r)
	if !ok {
		return
	}
	sent, err := send(r.Context(), who)
	if err != nil {
		h.enrolmentFailed(w, r, err)
		return
	}
	JSON(w, http.StatusAccepted, sent)
}

func (h *AccountLinkHandler) ConfirmEnrolment(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	if err := decodeJSON(r, &req); err != nil || !accountlink.ValidJoinCode(req.Code) {
		linkError(w, http.StatusBadRequest, "invalid_request", "The code has 6 digits.")
		return
	}
	who, ok := h.joiner(w, r)
	if !ok {
		return
	}
	joined, err := h.links.ConfirmEnrolment(r.Context(), who, req.Code)
	if err != nil {
		h.enrolmentFailed(w, r, err)
		return
	}
	if joined.Status == store.AccountLinkAwaitingOwner {
		JSON(w, http.StatusAccepted, joined)
		return
	}
	if joined.Browser != "" {
		setBrowserCookie(w, r, who.UserID, joined.Browser)
	}
	JSON(w, http.StatusOK, joined)
}

var codeInvalidMessages = map[string]string{
	"wrong_code":     "That code is not right. Check the email and type it again.",
	"too_many_tries": "That was the last try with this code. Ask for a new one.",
	"expired":        "This code has expired. Ask for a new one.",
	"used":           "This code can no longer be used. Start again.",
}

var notAllowedToJoin = map[string]string{
	"joins_closed": "Your company doesn't let people join from PatchMon. Ask your main contact to add you in the portal.",
	"declined":     "Your main contact declined this request. Ask them if you think that is a mistake.",
	"full_contact": "You already have an account in the client portal. Use Connect instead.",
}

func (h *AccountLinkHandler) enrolmentFailed(w http.ResponseWriter, r *http.Request, err error) {
	var ae *accountlink.APIError
	switch {
	case errors.Is(err, accountlink.ErrEmailUnusable):
		linkError(w, http.StatusUnprocessableEntity, "email_unusable", "We can't send a code to the email address of your PatchMon account. Change it, or ask an administrator to.")
		return
	case errors.Is(err, accountlink.ErrAlreadyLinked):
		linkError(w, http.StatusConflict, "already_linked", "Your account is already connected in this browser.")
		return
	case errors.Is(err, store.ErrAccountLinkUserChanged):
		linkError(w, http.StatusConflict, "account_changed", "Your PatchMon account changed meanwhile. Start again.")
		return
	case errors.As(err, &ae):
	default:
		h.linkFailed(w, r, err)
		return
	}
	body := map[string]any{"code": ae.Code, "reason": nil}
	if ae.Reason != "" {
		body["reason"] = ae.Reason
	}
	status := http.StatusServiceUnavailable
	switch ae.Code {
	case "code_invalid":
		status, body["error"] = http.StatusGone, codeInvalidMessages[ae.Reason]
	case "access_denied":
		status, body["error"] = http.StatusForbidden, notAllowedToJoin[ae.Reason]
		if body["error"] == "" {
			body["error"], body["reason"] = "You can't join from here. Ask your main contact.", nil
		}
	case "rate_limited":
		status, body["error"] = http.StatusTooManyRequests, "Too many attempts. Try again later."
		ae.RetryAfter = max(ae.RetryAfter, time.Second)
	case "temporarily_unavailable", "cover_unknown":
		body["error"] = supportRefusals[ae.Code].message
	case "support_not_included":
		refuseSupport(w, ae.Code)
		return
	default:
		h.unavailable(w, r, err)
		return
	}
	if secs := int(ae.RetryAfter.Seconds()); secs > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		body["retry_after"] = secs
	}
	var kept *accountlink.CodeKept
	if errors.As(err, &kept) {
		body["code_expires_at"] = kept.CodeEnds
	}
	JSON(w, status, body)
}
