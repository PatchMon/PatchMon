package handler

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/oidc"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

// SignInPolicy applies only where the client portal hand-off applies; self-hosted installs keep their behaviour.
func SignInPolicy(cfg *config.Config, enc *util.Encryption) store.SignInPolicyFunc {
	return func(ctx context.Context, s *models.Settings) store.SignInPolicy {
		if portalHandoffEntry(ctx, cfg) == nil || s == nil {
			return store.SignInPolicy{}
		}
		r, _ := config.ResolveOidcConfig(ctx, cfg, func(context.Context) (*models.Settings, error) { return s, nil })
		secret := r.ClientSecret
		if !r.ConfiguredViaEnv && secret != "" && enc != nil {
			dec, err := enc.Decrypt(secret)
			if err != nil {
				dec = ""
			}
			secret = dec
		}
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
