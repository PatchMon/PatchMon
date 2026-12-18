package handler

import (
	"errors"
	"log/slog"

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

// sealSecret keeps a value unchanged only when it is ciphertext under the current key.
func sealSecret(enc *util.Encryption, field, v string) (string, error) {
	if enc != nil && util.IsEncrypted(v) {
		if _, err := enc.Decrypt(v); err == nil {
			return v, nil
		}
	}
	return encryptSecret(enc, field, v)
}
