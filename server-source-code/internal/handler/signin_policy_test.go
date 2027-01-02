package handler

import (
	"context"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

func TestSignInPolicyCountsOnlyADecryptableSecret(t *testing.T) {
	enc := testEncryption(t)
	ciphertext, err := enc.Encrypt("s3cret")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{PortalHandoffPublicKeys: "k1=x", PortalHandoffIssuer: portalTestIssuer, PortalHandoffURL: portalTestURL}
	ctx := hostctx.WithEntry(context.Background(), &hostctx.Entry{Slug: portalTestSlug, Host: portalTestHost})
	issuer, clientID, redirect := "https://idp.example.test", "pm", "https://acme.example.test/api/v1/auth/oidc/callback"
	cases := []struct {
		name   string
		secret string
		enc    *util.Encryption
		want   bool
	}{
		{"ciphertext under the key", ciphertext, enc, true},
		{"plaintext row", "s3cret", enc, false},
		{"plaintext row without encryption", "s3cret", nil, false},
		{"ciphertext without encryption", ciphertext, nil, false},
		{"failing encryption", ciphertext, &util.Encryption{}, false},
	}
	for _, c := range cases {
		s := &models.Settings{OidcEnabled: true, OidcIssuerURL: &issuer, OidcClientID: &clientID, OidcClientSecret: &c.secret, OidcRedirectURI: &redirect, OidcDisableLocalAuth: true}
		p := SignInPolicy(cfg, c.enc)(ctx, s)
		if !p.Applies || p.SSOUsable != c.want || p.LocalAuthOff != c.want {
			t.Errorf("%s: applies %v SSOUsable %v LocalAuthOff %v, want SSO and local auth off both %v", c.name, p.Applies, p.SSOUsable, p.LocalAuthOff, c.want)
		}
	}
}
