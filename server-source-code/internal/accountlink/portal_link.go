package accountlink

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	ScopePortalLink = "portal_link"
	// screenHome is the portal's start page. Older portals do not have it, so it is only asked for when /meta lists it.
	screenHome = "home"

	eventPortalOpened = "account_link_portal_opened"
	limitPortalLinks  = "portal:"
	portalLinkPath    = "/patchmon/link/open#"

	// Calls to it have their own breaker: these buttons have a plain link to fall back on, billing and tickets do not.
	portalLinksPath = "/portal-links"
)

var (
	portalLinkToken = regexp.MustCompile(`^pmlo1_[A-Za-z0-9_-]{43}$`)
	invoiceID       = regexp.MustCompile(`^[1-9]\d{0,17}$`)
)

// PortalScreen is one portal page that a signed-in link can open.
type PortalScreen struct {
	Uses Uses
	ref  func(string) bool
}

var portalScreens = map[string]PortalScreen{
	"payment_methods": {Uses: Uses{Billing: true}},
	"invoices":        {Uses: Uses{Billing: true}},
	"invoice":         {Uses: Uses{Billing: true}, ref: invoiceID.MatchString},
	"add_packs":       {Uses: Uses{Billing: true}},
	"support_plans":   {Uses: Uses{Billing: true}},
	"raise_request":   {Uses: Uses{Support: true}},
	"ticket":          {Uses: Uses{Support: true}, ref: ValidTicketReference},
	screenHome:        {},
}

// PortalScreenFor returns the screen when it exists and ref is one it can take.
func PortalScreenFor(name, ref string) (PortalScreen, bool) {
	screen, ok := portalScreens[name]
	if !ok || (screen.ref == nil) != (ref == "") || (screen.ref != nil && !screen.ref(ref)) {
		return PortalScreen{}, false
	}
	return screen, true
}

// Allows reports whether somebody with these uses may open the screen. Every screen needs at least one of them.
func (p PortalScreen) Allows(u Uses) bool {
	return u.any() && (!p.Uses.Billing || u.Billing) && (!p.Uses.Support || u.Support)
}

func (s *Service) PortalLinks(ctx context.Context) bool { return s.Served(ctx) && s.cfg.PortalLinks }

func (s *Service) offersPortalLinks(ctx context.Context) bool { return len(s.offeredScreens(ctx)) > 0 }

func (s *Service) offersPortalHome(ctx context.Context) bool {
	return slices.Contains(s.offeredScreens(ctx), screenHome)
}

func (s *Service) offeredScreens(ctx context.Context) []string {
	if !s.PortalLinks(ctx) {
		return nil
	}
	m, known := s.portalMeta(ctx)
	if !known || !m.usable() || !slices.Contains(m.Scopes, ScopePortalLink) {
		return nil
	}
	return m.Screens
}

// withPortalLinks adds the portal link scope to what an exchange asks for. It is never shown as missing: nobody is sent to the
// portal only to get it.
func (s *Service) withPortalLinks(ctx context.Context, scopes []string) []string {
	if len(missingScopes(scopes, nil)) == 0 || !s.offersPortalLinks(ctx) {
		return scopes
	}
	return append(slices.Clone(scopes), ScopePortalLink)
}

const (
	keyDeclined = "acctlink:declined:"
	// declinedFor is how long a scope the portal did not give this grant is left alone before a sign-in asks for it again. Nobody can
	// ask for portal links themselves, and the portal's switch may have changed since its last /meta, so those are tried again sooner.
	declinedFor           = 30 * 24 * time.Hour
	declinedPortalLinkFor = 24 * time.Hour
)

// worthAsking lists what an exchange could add to a live link. A scope the portal listed but did not give this person, billing without
// the billing role for one, is left out: every exchange replaces the grant. asked is true when somebody who sees that a feature is
// missing has pressed Connect for it.
func (s *Service) worthAsking(ctx context.Context, l *store.AccountLinkUser, scopes []string, asked bool) []string {
	missing := missingScopes(s.withPortalLinks(ctx, scopes), l.Scopes)
	if len(missing) == 0 || (asked && len(missingScopes(scopes, l.Scopes)) > 0) {
		return missing
	}
	return slices.DeleteFunc(missing, func(v string) bool { return s.declined(ctx, l.GrantID, v) })
}

func declinedKey(ctx context.Context, grantID, scope string) string {
	return hostctx.TenantKey(ctx, keyDeclined+grantID+":"+scope)
}

func (s *Service) declined(ctx context.Context, grantID, scope string) bool {
	rdb := s.rdb(ctx)
	if rdb == nil {
		return false
	}
	n, err := rdb.Exists(ctx, declinedKey(ctx, grantID, scope)).Result()
	return err == nil && n > 0
}

func (s *Service) keepDeclined(ctx context.Context, grantID string, asked, given []string) {
	rdb := s.rdb(ctx)
	if rdb == nil {
		return
	}
	for _, scope := range missingScopes(asked, given) {
		keep := declinedFor
		if scope == ScopePortalLink {
			keep = declinedPortalLinkFor
		}
		rdb.Set(context.WithoutCancel(ctx), declinedKey(ctx, grantID, scope), "1", keep)
	}
}

func (s *Service) shownScopes(ctx context.Context, held []string) []string {
	if !slices.Contains(held, ScopePortalLink) || s.offersPortalLinks(ctx) {
		return held
	}
	return slices.DeleteFunc(slices.Clone(held), func(v string) bool { return v == ScopePortalLink })
}

type portalLinkAnswer struct {
	URL string `json:"url"`
}

func (c *client) portalLink(ctx context.Context, access, screen, ref string) (portalLinkAnswer, error) {
	in := map[string]string{"screen": screen}
	if ref != "" {
		in["ref"] = ref
	}
	var out portalLinkAnswer
	err := c.postJSON(ctx, portalLinksPath, bearer(access), in, &out)
	return out, err
}

// PortalLink asks for an address that opens one portal screen with the person signed in. It works once and must never be logged,
// stored or shared between requests, so this call goes past the cache and the shared work.
func (s *Service) PortalLink(ctx context.Context, who Person, screen, ref string) (string, error) {
	if _, ok := PortalScreenFor(screen, ref); !ok {
		return "", refuse(codeInvalidRequest)
	}
	if screen == screenHome && !s.offersPortalHome(ctx) {
		return "", refuse(codeNotFound)
	}
	if _, _, err := s.linkFor(ctx, who, ScopePortalLink); err != nil {
		return "", err
	}
	a, _, err := asPersonWith(ctx, s, who, ScopePortalLink, limitPortalLinks, func(ctx context.Context, access string) (portalLinkAnswer, error) {
		return s.client.portalLink(ctx, access, screen, ref)
	})
	if hasCode(err, codeBillingRole) {
		return "", ErrBillingRole
	}
	if err != nil {
		return "", err
	}
	token, ok := strings.CutPrefix(a.URL, s.cfg.PortalOrigin+portalLinkPath)
	if !ok || !portalLinkToken.MatchString(token) {
		return "", &APIError{Status: http.StatusCreated, Code: codeInvalidAnswer}
	}
	return a.URL, nil
}

func (s *Service) RecordPortalOpened(ctx context.Context, who Actor, screen string) {
	s.record(ctx, store.AuditEntry{Event: eventPortalOpened, ActorUserID: who.UserID, IPAddress: who.IPAddress, UserAgent: who.UserAgent, Success: true,
		Metadata: map[string]any{"screen": screen}})
}
