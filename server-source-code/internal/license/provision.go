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

func provisionBusy() *FlowError {
	return flowErr(http.StatusConflict, "provision_in_progress", "Another licence delivery for this context is in progress. Retry shortly.")
}

func provisionLockErr(err error) error {
	switch {
	case errors.Is(err, store.ErrProvisionBusy):
		return provisionBusy()
	case errors.Is(err, store.ErrProvisionPoolTooSmall):
		return flowErr(http.StatusServiceUnavailable, "db_error", "Licence delivery needs a database pool of at least 2 connections for this context (HOST_POOL_MAX_CONNS)")
	}
	return err
}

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

// Provision activates a platform-delivered key for the request's context; the same key again only refreshes.
// Otherwise the context must hold expectLicenceID, or nothing when it is "".
func (s *Service) Provision(ctx context.Context, key, expectLicenceID string) error {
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
			if prev, derr := s.decrypt(st.LicenceKeyEnc); derr == nil && sameLicenceKey(prev, key) {
				return s.refresh(ctx, st)
			}
		}
		held := s.heldLicenceID(ctx, st)
		if held != expectLicenceID || (expectLicenceID == "" && st.Source != SourceNone) {
			return flowErr(http.StatusConflict, "licence_mismatch", "This context holds a different licence")
		}
		err = s.activateWith(ctx, "", key, SourceProvisioned, &st.Revision)
		var stale *staleActivation
		if errors.As(err, &stale) {
			s.record(ctx, "", "license.provision_conflict", false, mergeMeta(map[string]any{"key_hint": keyHint(key), "licence_id": stale.licenceID}, platformActor))
			return provisionBusy()
		}
		if err != nil {
			s.record(ctx, "", "license.provision_failed", false, mergeMeta(map[string]any{"key_hint": keyHint(key), "code": codeOf(err)}, platformActor))
			return err
		}
		s.record(ctx, "", "license.provisioned", true, mergeMeta(map[string]any{"key_hint": keyHint(key)}, platformActor))
		if !s.sameHeldLicence(ctx, held) {
			s.releasePrevious(ctx, st)
		}
		return nil
	})
	return provisionLockErr(err)
}

func (s *Service) sameHeldLicence(ctx context.Context, prevLicenceID string) bool {
	if prevLicenceID == "" {
		return false
	}
	cur, err := s.store.State(ctx)
	if err != nil {
		return false
	}
	return s.heldLicenceID(ctx, cur) == prevLicenceID
}

func (s *Service) releasePrevious(ctx context.Context, prev *store.LicenseState) {
	if prev.ActivationTokenEnc == "" {
		return
	}
	token, err := s.decrypt(prev.ActivationTokenEnc)
	if err != nil {
		return
	}
	joinedOn, err := s.joinedOn(ctx, prev)
	if err != nil {
		s.log.Warn("the replaced licence was not released, because it is not known where it came from", "error", err)
		return
	}
	s.releaseActivation(ctx, token, joinedOn)
}

// joinedOn returns the cluster on which prev came from a fleet, or "" for a licence that did not.
func (s *Service) joinedOn(ctx context.Context, prev *store.LicenseState) (string, error) {
	lookup := registeredFleet().JoinedOn
	if lookup == nil || prev.ActivationID == "" {
		return "", nil
	}
	v, err := s.verifyNew(ctx, prev.Token)
	if err != nil || (v.Payload != nil && !v.Provided()) {
		return "", err
	}
	return lookup(ctx, s.store.Database(ctx), prev.ActivationID)
}

// heldByFleet reports whether v is provided by a fleet that this server is still in, so that only leaving ends it.
func (s *Service) heldByFleet(ctx context.Context, v Verified) (bool, error) {
	if !v.Provided() {
		return false, nil
	}
	home, err := s.fleetHome(ctx)
	return home != nil, err
}

func (s *Service) fleetHome(ctx context.Context) (*FleetHome, error) {
	lookup := registeredFleet().Home
	if lookup == nil {
		return nil, nil
	}
	return lookup(ctx, s.store.Database(ctx))
}

// managedBy returns the MSP that looks after this server and is the one to ask about a licence, or nil.
func (s *Service) managedBy(ctx context.Context, v Verified) *FleetHome {
	if s.registry != nil || s.cfg.MultiContext || s.cfg.AdminMode || dealsWithUs(v) {
		return nil
	}
	home, err := s.fleetHome(ctx)
	if err != nil {
		s.log.Warn("licence: could not tell whether this server is in a fleet", "error", err)
		return nil
	}
	return home
}

// dealsWithUs reports whether this server has business of its own with PatchMon: a working licence, a paid one that may be due, or one that needs repair.
func dealsWithUs(v Verified) bool {
	switch {
	case v.State == StateUnlicensed, v.Provided():
		return false
	case v.State != StateReadOnly, v.Reason == ReasonClockRollback:
		return true
	}
	return !v.Trial() && v.Payload.Plan != communityPlan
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
	if st.Source == SourceProvisioned {
		return provisionLockErr(s.store.WithProvisionLock(ctx, func(ctx context.Context) error {
			st, err := s.store.State(ctx)
			if err != nil {
				return err
			}
			return s.refreshOnline(ctx, st)
		}))
	}
	return s.refreshOnline(ctx, st)
}

func (s *Service) refreshOnline(ctx context.Context, st *store.LicenseState) error {
	if st.Source != SourceOnline && st.Source != SourceProvisioned {
		return flowErr(http.StatusConflict, "license_not_online", "This licence does not renew online")
	}
	return s.refresh(ctx, st)
}
