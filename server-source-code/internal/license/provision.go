package license

import (
	"context"
	"errors"
	"net/http"
	"strings"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (s *Service) guardPlatform(ctx context.Context) error {
	if !s.cfg.MultiContext || hostctx.EntryFromContext(ctx) == nil {
		return flowErr(http.StatusNotFound, "unknown_context", "No context matches this host")
	}
	if !s.cfg.OnlineAvailable() {
		return flowErr(http.StatusConflict, "license_online_disabled", "Online activation is turned off on this server")
	}
	return nil
}

var platformActor = map[string]any{"actor": "platform"}

// Held reports the source of the request's context licence and its licence id, read from the database rather than the cache.
func (s *Service) Held(ctx context.Context) (source, licenceID string) {
	st, err := s.store.State(ctx)
	if err != nil {
		return "", ""
	}
	return st.Source, s.heldLicenceID(ctx, st)
}

func (s *Service) heldLicenceID(ctx context.Context, st *store.LicenseState) string {
	if st.Token == "" {
		return ""
	}
	v, err := s.verifyNew(ctx, st.Token)
	if err != nil || v.Payload == nil {
		return ""
	}
	return v.Payload.LicenceID
}

// Provision stores a licence key delivered by the platform for the request's context and activates it.
// The same key again only refreshes. Otherwise, with expectLicenceID set, it installs only while the
// context holds that licence, or nothing when it is empty.
func (s *Service) Provision(ctx context.Context, key string, expectLicenceID *string) error {
	if err := s.guardPlatform(ctx); err != nil {
		return err
	}
	key = strings.TrimSpace(key)
	if !reLicenceKey.MatchString(strings.ToUpper(key)) {
		return flowErr(http.StatusBadRequest, "invalid_request", "Enter a licence key in the form PMK1-XXXX-XXXX")
	}
	err := s.store.WithProvisionLock(ctx, func(ctx context.Context) error {
		st, err := s.store.State(ctx)
		if err != nil {
			return err
		}
		if st.Source == SourceProvisioned && st.ActivationTokenEnc != "" {
			if prev, derr := s.decrypt(st.LicenceKeyEnc); derr == nil && prev == key {
				return s.refresh(ctx, st)
			}
		}
		if expectLicenceID != nil {
			held := s.heldLicenceID(ctx, st)
			if held != *expectLicenceID || (*expectLicenceID == "" && st.Source != SourceNone) {
				return flowErr(http.StatusConflict, "licence_mismatch", "This context holds a different licence")
			}
		}
		if err := s.activateWith(ctx, "", key, SourceProvisioned); err != nil {
			s.record(ctx, "", "license.provision_failed", false, mergeMeta(map[string]any{"key_hint": keyHint(key), "code": codeOf(err)}, platformActor))
			return err
		}
		s.record(ctx, "", "license.provisioned", true, mergeMeta(map[string]any{"key_hint": keyHint(key)}, platformActor))
		s.releasePrevious(ctx, st)
		return nil
	})
	if errors.Is(err, store.ErrProvisionBusy) {
		return flowErr(http.StatusConflict, "provision_in_progress", "Another licence delivery for this context is in progress. Retry shortly.")
	}
	return err
}

func (s *Service) releasePrevious(ctx context.Context, prev *store.LicenseState) {
	if prev.ActivationTokenEnc == "" {
		return
	}
	token, err := s.decrypt(prev.ActivationTokenEnc)
	if err != nil || token == "" {
		return
	}
	id, err := s.installIdentity(ctx)
	if err != nil {
		return
	}
	if err := s.client.release(ctx, token, id.InstallID); err != nil {
		s.log.Info("previous licence activation was not released", "error", err)
	}
}

// PlatformRefresh renews the request's context licence now, on behalf of the platform.
func (s *Service) PlatformRefresh(ctx context.Context) error {
	if err := s.guardPlatform(ctx); err != nil {
		return err
	}
	st, err := s.store.State(ctx)
	if err != nil {
		return err
	}
	if st.Source != SourceOnline && st.Source != SourceProvisioned {
		return flowErr(http.StatusConflict, "license_not_online", "This licence does not renew online")
	}
	return s.refresh(ctx, st)
}
