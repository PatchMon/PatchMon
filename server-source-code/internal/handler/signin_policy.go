package handler

import (
	"context"
	"errors"

	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/oidc"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

// FirstUserRule applies only where a registry lists the contexts; without one, the first visitor sets the install up.
func FirstUserRule(cfg *config.Config, registry bool) store.FirstUserRule {
	return func(ctx context.Context, portalOwner bool) error {
		switch {
		case !registry:
			return nil
		case hostctx.EntryFromContext(ctx) == nil:
			return store.ErrFirstUserNoContext
		case !portalOwner && cfg.PortalHandoffConfigured():
			return store.ErrFirstUserPortalOnly
		}
		return nil
	}
}

// managedServer reports a server that somebody else runs for the context: managed mode, a registry of contexts, also for a request that names none of
// them, or a workspace.
func managedServer(ctx context.Context, cfg *config.Config) bool {
	return cfg != nil && (cfg.AdminMode || cfg.RegistryDatabaseURL != "") || hostctx.EntryFromContext(ctx) != nil || inWorkspace(ctx)
}

func signUpOpen(ctx context.Context, cfg *config.Config, s *models.Settings) bool {
	return s != nil && s.SignupEnabled && !managedServer(ctx, cfg)
}

// firstUserRefusal is what to tell a visitor whom the FirstUserRule refused; err may be anything else.
func firstUserRefusal(err error) (message string, refused bool) {
	switch {
	case errors.Is(err, store.ErrFirstUserNoContext):
		return "No context matches this host", true
	case errors.Is(err, store.ErrFirstUserPortalOnly):
		return portalMsgSetupOnly, true
	}
	return "", false
}

// SignInPolicy applies only where the client portal hand-off applies; self-hosted installs keep their behaviour.
func SignInPolicy(cfg *config.Config, enc *util.Encryption) store.SignInPolicyFunc {
	return func(ctx context.Context, s *models.Settings) store.SignInPolicy {
		if portalHandoffEntry(ctx, cfg) == nil || s == nil {
			return store.SignInPolicy{}
		}
		r, _ := config.ResolveOidcConfig(ctx, ContextConfig(ctx, cfg), func(context.Context) (*models.Settings, error) { return s, nil })
		secret, _ := OidcClientSecret(r, enc)
		sso := r.Enabled && r.IssuerURL != "" && r.ClientID != "" && secret != "" && r.RedirectURI != ""
		issuer := r.IssuerURL
		return store.SignInPolicy{
			Applies:      true,
			LocalAuthOff: sso && r.DisableLocalAuth,
			SSOUsable:    sso,
			SSOMatches:   func(provider string) bool { return oidc.SameIssuer(provider, issuer) },
		}
	}
}
