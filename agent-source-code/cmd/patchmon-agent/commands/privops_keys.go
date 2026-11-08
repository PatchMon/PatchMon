package commands

import (
	"errors"
	"fmt"
	"runtime"

	"patchmon-agent/internal/keystore"
	"patchmon-agent/internal/pkgversion"
	"patchmon-agent/internal/release"
)

var helperKeyStore = keystore.Default

// darwinRequiresReleaseSignature stays false until darwin agents are Ed25519-signed at release.
const darwinRequiresReleaseSignature = false

func releaseSignatureRequired(goos string) bool {
	return signatureRequiredFor(goos, darwinRequiresReleaseSignature)
}

func signatureRequiredFor(goos string, darwinRequired bool) bool {
	return goos != "darwin" || darwinRequired
}

func applyKeyBundle(bundle string) (any, error) {
	chain, serial, changed, err := helperKeyStore().Apply([]byte(bundle))
	if errors.Is(err, release.ErrStaleBundle) {
		return map[string]any{"chain": chain, "serial": serial, "changed": false, "stale": true}, nil
	}
	if errors.Is(err, keystore.ErrNewerState) {
		return nil, fmt.Errorf("key bundle only partly recorded (changed=%v): %w", changed, err)
	}
	if err != nil {
		return nil, fmt.Errorf("key bundle refused: %w", err)
	}
	if changed {
		logger.WithField("chain", chain).WithField("serial", serial).Info("helper: accepted a new key bundle")
	}
	return map[string]any{"chain": chain, "serial": serial, "changed": changed}, nil
}

// storedTrust records the bundle sent with an update, then returns the trust from this host's stored key state.
func storedTrust(keyBundle, logPrefix string) (release.Trust, error) {
	if keyBundle != "" {
		if _, err := applyKeyBundle(keyBundle); errors.Is(err, keystore.ErrNewerState) {
			logger.WithError(err).Warn(logPrefix + "recorded revocations only from the key bundle sent with the update")
		} else if err != nil {
			logger.WithError(err).Warn(logPrefix + "the key bundle sent with the update was not applied")
		}
	}
	return helperKeyStore().Trusted()
}

// verifyUpdateInProcess is the check an agent that replaces its own binary makes, with no helper to defer to.
func verifyUpdateInProcess(data []byte, signature, keyBundle string) (release.Signature, error) {
	keys, err := storedTrust(keyBundle, "")
	if err != nil {
		return release.Signature{}, fmt.Errorf("update refused: %w", err)
	}
	return verifyDownloadedAgent(data, signature, keys, runtime.GOOS, runtime.GOARCH, pkgversion.Version)
}
