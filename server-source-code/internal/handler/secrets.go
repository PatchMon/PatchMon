package handler

import (
	"errors"
	"log/slog"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

var errSecretEncryption = errors.New("secret encryption unavailable")

const secretEncryptionFailedMsg = "Failed to encrypt secret"

func encryptSecret(enc *util.Encryption, field, plaintext string) (string, error) {
	if enc == nil {
		slog.Error("secret not stored: encryption unavailable", "field", field)
		return "", errSecretEncryption
	}
	out, err := enc.Encrypt(plaintext)
	if err != nil {
		slog.Error("secret not stored: encryption failed", "field", field, "error", err)
		return "", errSecretEncryption
	}
	return out, nil
}

const OidcSecretUnreadableWarning = "OIDC client secret could not be decrypted, so SSO is treated as unconfigured and password sign-in is allowed even if local auth is disabled"

// OidcClientSecret returns the client secret to use; ok is false when a stored secret cannot be decrypted.
func OidcClientSecret(r config.ResolvedOidcConfig, enc *util.Encryption) (secret string, ok bool) {
	if r.ConfiguredViaEnv || r.ClientSecret == "" {
		return r.ClientSecret, true
	}
	dec := util.DecryptStored(enc, r.ClientSecret)
	return dec, dec != ""
}
