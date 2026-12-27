package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

type portalLinkService interface {
	PortalLinks(ctx context.Context) bool
	PortalLink(ctx context.Context, who accountlink.Person, screen, ref string) (string, error)
	RecordPortalOpened(ctx context.Context, who accountlink.Actor, screen string)
}

const portalLinkBodyLimit = 1 << 10

// RequirePortalLinks answers 404 wherever signed-in portal links are not switched on.
func (h *AccountLinkHandler) RequirePortalLinks(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.links.PortalLinks(r.Context()) {
			linkNotFound(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// addPortalLinks tells the pages that they may ask for signed-in links here. Nothing is added where they are switched off.
func addPortalLinks(cfg *config.Config, r *http.Request, settings map[string]interface{}) map[string]interface{} {
	if cfg.AccountLinkPortalLinksEnabled() && hostctx.TenantHostKey(r.Context()) != "" && !inWorkspace(r.Context()) {
		settings["portal_links"] = true
	}
	return settings
}

type portalLinkRequest struct {
	Screen string `json:"screen"`
	Ref    string `json:"ref"`
}

// readPortalLink refuses every other field, so nobody can name another user.
func readPortalLink(w http.ResponseWriter, r *http.Request) (portalLinkRequest, bool) {
	var in portalLinkRequest
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, portalLinkBodyLimit))
	d.DisallowUnknownFields()
	if err := d.Decode(&in); err != nil {
		return in, false
	}
	return in, errors.Is(d.Decode(&struct{}{}), io.EOF)
}

// PortalLink handles POST /account-link/portal-link. The address in the answer signs the person in, so it goes nowhere else.
func (h *AccountLinkHandler) PortalLink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	switch expectedUser(r) {
	case "":
	case "user_changed":
		linkError(w, http.StatusConflict, "user_changed", "Another user has signed in. Reload the page.")
		return
	default:
		linkError(w, http.StatusBadRequest, "invalid_request", "Invalid request")
		return
	}
	who, ok := h.knownBrowser(w, r, h.linkFailed)
	if !ok {
		return
	}
	in, ok := readPortalLink(w, r)
	screen, known := accountlink.PortalScreenFor(in.Screen, in.Ref)
	if !ok || !known {
		linkError(w, http.StatusBadRequest, "invalid_request", "Invalid request")
		return
	}
	p, err := h.callerPermissions(ctx)
	if err != nil {
		h.unavailable(w, r, err)
		return
	}
	if !screen.Allows(usesOf(p)) {
		linkError(w, http.StatusForbidden, "forbidden", "You are not allowed to open this page of the client portal.")
		return
	}
	address, err := h.links.PortalLink(ctx, who, in.Screen, in.Ref)
	var ae *accountlink.APIError
	if errors.As(err, &ae) && ae.Code == "not_found" {
		linkNotFound(w)
		return
	}
	if err != nil {
		h.linkFailed(w, r, err)
		return
	}
	if !h.stillKnown(w, r, who, h.linkFailed) {
		return
	}
	h.links.RecordPortalOpened(ctx, actor(r, who), in.Screen)
	JSON(w, http.StatusOK, map[string]string{"url": address})
}
