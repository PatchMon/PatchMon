package handler

import (
	"context"
	"errors"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
)

// mainURL returns the context's main address when the request came in on another of its addresses, else "".
func mainURL(ctx context.Context) string {
	entry := hostctx.EntryFromContext(ctx)
	if host := hostctx.RequestHost(ctx); entry != nil && host != "" && !hostctx.SameContextHost(host, entry.Host) {
		return "https://" + entry.Host
	}
	return ""
}

func browserCookie(r *http.Request, userID string) string {
	c, err := r.Cookie(accountlink.BrowserCookieName(r.Context(), userID))
	if err != nil {
		return ""
	}
	return c.Value
}

func setBrowserCookie(w http.ResponseWriter, r *http.Request, userID, proof string) {
	http.SetCookie(w, &http.Cookie{Name: accountlink.BrowserCookieName(r.Context(), userID), Value: proof, Path: "/",
		MaxAge: int(accountlink.BrowserProofFor.Seconds()), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
}

// knownBrowser must run before anything of the person's is read, from the request body, the cache or the portal. Every later step takes
// the person it returns, never just the user.
func (h *AccountLinkHandler) knownBrowser(w http.ResponseWriter, r *http.Request, failed func(http.ResponseWriter, *http.Request, error)) (accountlink.Person, bool) {
	ctx := r.Context()
	if mainURL(ctx) != "" {
		linkError(w, http.StatusForbidden, "other_address", "Open PatchMon at its main address to see this.")
		return accountlink.Person{}, false
	}
	userID, _ := ctx.Value(middleware.UserIDKey).(string)
	who, err := h.links.CheckBrowser(ctx, userID, browserCookie(r, userID))
	if (err == nil || errors.Is(err, accountlink.ErrNotLinked)) && !h.supportReady(w, r) {
		return accountlink.Person{}, false
	}
	if err != nil {
		failed(w, r, err)
		return accountlink.Person{}, false
	}
	return who, true
}

// stillKnown must run right before an answer about the person is written.
func (h *AccountLinkHandler) stillKnown(w http.ResponseWriter, r *http.Request, who accountlink.Person, failed func(http.ResponseWriter, *http.Request, error)) bool {
	if err := h.links.StillKnown(r.Context(), who); err != nil {
		failed(w, r, err)
		return false
	}
	return true
}
