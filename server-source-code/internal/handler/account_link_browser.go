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

// knownBrowser must run before anything of the person's is read, from the request body, the cache or the portal.
func (h *AccountLinkHandler) knownBrowser(w http.ResponseWriter, r *http.Request, failed func(http.ResponseWriter, *http.Request, error)) bool {
	ctx := r.Context()
	if mainURL(ctx) != "" {
		linkError(w, http.StatusForbidden, "other_address", "Open PatchMon at its main address to see this.")
		return false
	}
	userID, _ := ctx.Value(middleware.UserIDKey).(string)
	err := h.links.CheckBrowser(ctx, userID, browserCookie(r, userID))
	switch {
	case err == nil:
		return true
	case errors.Is(err, accountlink.ErrBrowserUnknown):
		linkError(w, http.StatusForbidden, "browser_unknown", "Show that it is you to see this in this browser.")
		return false
	case errors.Is(err, accountlink.ErrNotLinked) && !h.supportReady(w, r):
		return false
	}
	failed(w, r, err)
	return false
}
