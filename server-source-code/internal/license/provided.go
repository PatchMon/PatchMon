package license

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// ProvidedPlan is the plan of a licence that an MSP provides to a server in its fleet.
const ProvidedPlan = "msp_client"

const (
	communityPlan = "community"
	mspModule     = "msp"

	claimSecretPrefix = "pmcs1_"

	providedTries          = 5
	providedReleaseTimeout = 10 * time.Second
	providedRedeemNeeds    = 25 * time.Second
	provisionLockPoll      = 100 * time.Millisecond
)

// Provided reports whether the verified document is a licence that an MSP provides.
func (v Verified) Provided() bool {
	return v.Payload != nil && v.Payload.Plan == ProvidedPlan
}

// ProvidedVerdict is what this context's stored licence says about a licence from its fleet.
type ProvidedVerdict string

// Only ProvidedAsk lets a provided licence take the place of what is stored.
const (
	ProvidedAsk          ProvidedVerdict = "ask"
	ProvidedInstalled    ProvidedVerdict = "provided_licence_installed"
	ProvidedOwn          ProvidedVerdict = "own_licence"
	ProvidedOwnSuspended ProvidedVerdict = "own_licence_suspended"
	ProvidedInvalid      ProvidedVerdict = "licence_not_valid"
	ProvidedClock        ProvidedVerdict = ReasonClockRollback
	ProvidedEnvFile      ProvidedVerdict = "license_env_managed"
	ProvidedManaged      ProvidedVerdict = "license_managed"
)

func (p ProvidedVerdict) refusal() *FlowError {
	msg := "This server has a licence of its own"
	switch p {
	case ProvidedInstalled:
		msg = "The provided licence is already installed"
	case ProvidedOwnSuspended:
		msg = "This server has its own licence, which is suspended"
	case ProvidedInvalid:
		msg = "The stored licence needs a newer version of PatchMon"
	case ProvidedClock:
		msg = "The clock on this server is wrong"
	case ProvidedEnvFile:
		msg = "The licence is supplied by PATCHMON_LICENSE_FILE"
	case ProvidedManaged:
		msg = "The licence on this server is managed by PatchMon Cloud"
	}
	return flowErr(http.StatusConflict, string(p), msg)
}

var (
	// unreadableHere are the faults of this server's clock or version, which say nothing about the licence.
	unreadableHere = []string{string(licfmt.CodeNotYetValid), string(licfmt.CodeUnknownKid), string(licfmt.CodeUnsupportedVersion), string(licfmt.CodeUnknownField)}
	// renewalsOfALiveLicence are the stored renewal errors that the licence service gives only for a licence that has not ended.
	renewalsOfALiveLicence = []string{renewalUpgradeRequired, inactiveError("offline_licence"), inactiveError("")}
)

func (s *Service) judgeProvided(st *store.LicenseState, v Verified, installedID string) ProvidedVerdict {
	refused, last := splitRefreshError(st.LastRefreshError)
	community := v.Payload != nil && v.Payload.Plan == communityPlan
	switch {
	case s.registry != nil || s.cfg.MultiContext || s.cfg.AdminMode || st.Source == SourceProvisioned:
		return ProvidedManaged
	case s.cfg.File != "":
		return ProvidedEnvFile
	case s.clockBehind(st):
		return ProvidedClock
	case st.Token == "":
		return ProvidedAsk
	case slices.Contains(unreadableHere, v.Reason):
		return ProvidedInvalid
	case v.Provided() && v.Payload.LicenceID == installedID:
		if last == renewalUnknownActivation || !s.activationReadable(st) {
			return ProvidedAsk
		}
		return ProvidedInstalled
	case v.Provided() || refused == refusedRevoked:
		return ProvidedAsk
	case st.Source != SourceOnline:
		if v.Usable() || st.ActivationTokenEnc != "" {
			return ProvidedOwn
		}
		return ProvidedAsk
	case community:
		return ProvidedAsk
	case refused == refusedSuspended:
		return ProvidedOwnSuspended
	case v.Usable() || slices.Contains(renewalsOfALiveLicence, last):
		return ProvidedOwn
	}
	return ProvidedAsk
}

func (s *Service) clockBehind(st *store.LicenseState) bool {
	in := verifyInput{now: s.now().UTC()}
	if st.HighWaterAt != nil {
		in.highWater = *st.HighWaterAt
	}
	if st.ClockHighWaterAt != nil {
		in.clockHighWater = *st.ClockHighWaterAt
	}
	return in.clockRolledBack()
}

func (s *Service) activationReadable(st *store.LicenseState) bool {
	token, err := s.decrypt(st.ActivationTokenEnc)
	return err == nil && token != ""
}

func (s *Service) heldLicence(ctx context.Context) (*store.LicenseState, Verified, error) {
	st, err := s.store.State(ctx)
	if err != nil || st.Token == "" {
		return st, Verified{State: StateUnlicensed}, err
	}
	v, err := s.verifyNew(ctx, st.Token)
	return st, v, err
}

// JudgeProvided says whether this context may ask its fleet for a licence, and returns the stored licence it judged.
// installedID is the licence this membership installed, or "".
func (s *Service) JudgeProvided(ctx context.Context, installedID string) (ProvidedVerdict, Verified, error) {
	st, v, err := s.heldLicence(ctx)
	if err != nil {
		return "", Verified{}, err
	}
	return s.judgeProvided(st, v, installedID), v, nil
}

// OnlineAvailable reports whether this server may call the licence service.
func (s *Service) OnlineAvailable() bool { return s.cfg.OnlineAvailable() }

// NewClaimSecret makes the secret that a claim for a provided licence needs, and the hash that others may see.
func NewClaimSecret() (secret, hash string) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	secret = claimSecretPrefix + base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(secret))
	return secret, hex.EncodeToString(sum[:])
}

var reClaimSecret = regexp.MustCompile(`^` + claimSecretPrefix + `[A-Za-z0-9_-]{43}$`)

// ProvidedInstall identifies one installed provided licence. The same licence installed again has another activation.
type ProvidedInstall struct {
	LicenceID    string
	ActivationID string
}

// ProvidedClaim is a claim code for a provided licence and what the membership that received it knows.
type ProvidedClaim struct {
	Code   string
	Secret string
	// InstalledID is the licence this membership installed before, or "".
	InstalledID string
	// Active reports whether the membership still exists. It is asked before the code is spent.
	Active func(ctx context.Context) (bool, error)
	// Installing records what is about to be stored and reports whether the membership still exists. It can run more than once.
	Installing func(ctx context.Context, in ProvidedInstall) (bool, error)
}

var errMembershipEnded = flowErr(http.StatusConflict, "membership_ended", "This server has left the fleet")

func whileMember(active bool, err error) error {
	if err == nil && !active {
		return errMembershipEnded
	}
	return err
}

type providedClaimRequest struct {
	Code        string `json:"code"`
	ClaimSecret string `json:"claim_secret"`
	installDescriptor
}

func (c *client) redeemProvidedClaim(ctx context.Context, code, secret string, d installDescriptor) (*activationResponse, error) {
	var out activationResponse
	err := c.post(ctx, "/v1/claims/redeem", "", providedClaimRequest{code, secret, d}, &out)
	return &out, err
}

// RedeemProvidedClaim installs the licence an MSP provides. A live licence of the client's own is never replaced.
func (s *Service) RedeemProvidedClaim(ctx context.Context, c ProvidedClaim) (ProvidedInstall, error) {
	var in ProvidedInstall
	err := s.guardOnline(ctx)
	if err == nil && (!reClaimCode.MatchString(c.Code) || !reClaimSecret.MatchString(c.Secret)) {
		err = claimErr("claim_invalid")
	}
	if err == nil {
		err = provisionLockErr(s.store.WithProvisionLock(ctx, func(ctx context.Context) error {
			var err error
			in, err = s.redeemProvided(ctx, c)
			return err
		}))
	}
	if err != nil {
		s.record(ctx, "", "license.claimed", false, map[string]any{"code": codeOf(err), "provided": true})
		return ProvidedInstall{}, err
	}
	return in, nil
}

func (s *Service) redeemProvided(ctx context.Context, c ProvidedClaim) (ProvidedInstall, error) {
	var none ProvidedInstall
	st, err := s.replaceableLicence(ctx, c)
	if err != nil {
		return none, err
	}
	if s.enc == nil {
		return none, errors.New("encryption is not available")
	}
	if end, ok := ctx.Deadline(); ok && time.Until(end) < providedRedeemNeeds {
		return none, mapServerError(errUnreachable)
	}
	d, _, err := s.descriptor(ctx)
	if err != nil {
		return none, err
	}
	resp, err := s.client.redeemProvidedClaim(ctx, c.Code, c.Secret, d)
	if err != nil {
		return none, mapClaimError(err)
	}
	v, err := s.verifyNew(ctx, resp.Licence.Token)
	if err != nil {
		return none, err
	}
	rejected := flowErr(http.StatusBadGateway, "activation_document_rejected", "The licence service returned a document this server cannot use")
	if v.Reason == string(licfmt.CodeWrongInstall) || (v.Payload != nil && (!v.Provided() || slices.Contains(v.Payload.Modules, mspModule))) {
		s.releaseActivation(ctx, resp.ActivationToken)
		return none, rejected
	}
	// Releasing ends a provided licence for good, so a document that only this server cannot use now is left for the next claim to replace.
	if v.Reason == string(licfmt.CodeNotYetValid) || v.Reason == ReasonClockRollback {
		return none, ProvidedClock.refusal()
	}
	if !v.Usable() || resp.ActivationToken == "" || resp.ActivationID == "" {
		return none, rejected
	}
	installing := ProvidedInstall{LicenceID: v.Payload.LicenceID, ActivationID: resp.ActivationID}
	replaced, err := s.storeProvided(ctx, c, st, installing, resp)
	if err != nil {
		return none, err
	}
	s.record(ctx, "", "license.claimed", true, mergeMeta(docMeta(v, SourceOnline), map[string]any{"provided": true}))
	if !s.sameHeldLicence(ctx, s.heldLicenceID(ctx, replaced)) {
		s.releasePrevious(ctx, replaced)
	}
	return installing, nil
}

// replaceableLicence returns the stored state when a provided licence may replace it. A stored online licence is renewed first,
// because the licence service may have turned it into a paid one since the last renewal.
func (s *Service) replaceableLicence(ctx context.Context, c ProvidedClaim) (*store.LicenseState, error) {
	if err := whileMember(c.Active(ctx)); err != nil {
		return nil, err
	}
	st, v, err := s.heldLicence(ctx)
	if err != nil {
		return nil, err
	}
	verdict := s.judgeProvided(st, v, c.InstalledID)
	refused, _ := splitRefreshError(st.LastRefreshError)
	if verdict == ProvidedAsk && st.Source == SourceOnline && !v.Provided() && refused != refusedRevoked {
		before := st.Token
		renewal := s.refresh(ctx, st)
		if st, v, err = s.heldLicence(ctx); err != nil {
			return nil, err
		}
		// Without an error the licence service has just renewed it, also when something else changed the stored state meanwhile and the new document was dropped.
		if renewal == nil {
			if v.Payload == nil || v.Payload.Plan != communityPlan {
				return nil, ProvidedOwn.refusal()
			}
			if st.Token == before {
				return nil, errProvidedStateMoves
			}
		}
		if _, last := splitRefreshError(st.LastRefreshError); !settled(renewal) && last != renewalUnknownActivation {
			if fe, ok := errors.AsType[*FlowError](renewal); ok && fe.notYetValid {
				return nil, ProvidedClock.refusal()
			}
			return nil, renewal
		}
		verdict = s.judgeProvided(st, v, c.InstalledID)
	}
	if verdict != ProvidedAsk {
		return nil, verdict.refusal()
	}
	return st, nil
}

// settled reports whether a renewal ended with the licence service's word on the licence, not with a fault.
func settled(err error) bool {
	if err == nil {
		return true
	}
	switch codeOf(err) {
	case "licence_inactive", "activation_refused", "licence_bound_elsewhere", "license_not_online":
		return true
	}
	return false
}

// storeProvided stores the new activation over st, or over what a renewal has made of it since, and returns the state it replaced.
func (s *Service) storeProvided(ctx context.Context, c ProvidedClaim, st *store.LicenseState, in ProvidedInstall, resp *activationResponse) (*store.LicenseState, error) {
	var doc *store.StoredDocument
	for range providedTries {
		if err := whileMember(c.Installing(ctx, in)); err != nil {
			if errors.Is(err, errMembershipEnded) {
				s.releaseActivation(ctx, resp.ActivationToken)
			}
			return nil, err
		}
		var err error
		if doc == nil {
			_, err = s.storeActivation(ctx, "", "", SourceOnline, resp, &st.Revision)
		} else {
			err = s.saveDocumentAt(ctx, *doc, &st.Revision)
		}
		if err == nil {
			return st, nil
		}
		if !errors.Is(err, store.ErrLicenseRevisionChanged) {
			return nil, err
		}
		if stale, ok := errors.AsType[*staleActivation](err); ok {
			doc = &stale.doc
		}
		var held Verified
		if st, held, err = s.heldLicence(ctx); err != nil {
			return nil, err
		}
		if held.Payload != nil && held.Payload.LicenceID == in.LicenceID {
			continue
		}
		if verdict := s.judgeProvided(st, held, c.InstalledID); verdict != ProvidedAsk {
			if verdict == ProvidedOwn {
				s.releaseActivation(ctx, resp.ActivationToken)
			}
			return nil, verdict.refusal()
		}
	}
	return nil, errProvidedStateMoves
}

var errProvidedStateMoves = flowErr(http.StatusConflict, "license_state_changed", "The licence kept changing while the provided one was being installed")

// ReleaseProvided ends the provided licence in and takes it off this server, whether or not the licence service answers.
// Any other licence stays, also the same one installed again. It waits for a claim that is being redeemed, so end the membership first.
func (s *Service) ReleaseProvided(ctx context.Context, in ProvidedInstall) error {
	release := func(ctx context.Context) error { return s.releaseProvided(ctx, in) }
	err := s.waitForProvisionLock(ctx, release)
	if errors.Is(err, store.ErrProvisionPoolTooSmall) {
		err = release(ctx)
	}
	return provisionLockErr(err)
}

func (s *Service) waitForProvisionLock(ctx context.Context, fn func(context.Context) error) error {
	until := time.Now().Add(store.ProvisionLockTimeout + time.Second)
	for {
		err := s.store.WithProvisionLock(ctx, fn)
		if !errors.Is(err, store.ErrProvisionBusy) || time.Now().After(until) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(provisionLockPoll):
		}
	}
}

func (s *Service) releaseProvided(ctx context.Context, in ProvidedInstall) error {
	told := false
	for range providedTries {
		st, v, err := s.heldLicence(ctx)
		if err != nil {
			return err
		}
		if !v.Provided() || st.Source == SourceProvisioned || v.Payload.LicenceID != in.LicenceID || st.ActivationID != in.ActivationID {
			return nil
		}
		if !told && s.cfg.OnlineAvailable() {
			rctx, cancel := context.WithTimeout(ctx, providedReleaseTimeout)
			s.releasePrevious(rctx, st)
			cancel()
			told = true
		}
		err = s.store.ClearAtRevision(ctx, st.Revision)
		if errors.Is(err, store.ErrLicenseRevisionChanged) {
			continue
		}
		if err != nil {
			return err
		}
		s.EvictHost(hostctx.TenantHostKey(ctx))
		s.record(ctx, "", "license.released", true, mergeMeta(docMeta(v, st.Source), map[string]any{"provided": true}))
		s.HostsChanged(ctx)
		return nil
	}
	return errProvidedStateMoves
}

func providedBy(v Verified) *string {
	if !v.Provided() {
		return nil
	}
	return &v.Payload.Customer
}

// providedRefusalBanner tells every page of a provided licence's server that the licence service refused to renew it.
func (s *Service) providedRefusalBanner(ctx context.Context, v Verified) map[string]string {
	if !v.Provided() {
		return nil
	}
	st, err := s.store.State(ctx)
	if err != nil {
		return nil
	}
	refused := refusedRenewal(st, v)
	if refused == nil {
		return nil
	}
	what := "Your licence is suspended."
	if refused.Reason == refusedRevoked {
		what = "Your licence has been revoked."
	}
	level, until := "warning", "PRO features stay on until %s."
	if !refused.FeaturesActive {
		level, until = "danger", "PRO features stopped on %s."
	}
	return map[string]string{"level": level, "message": fmt.Sprintf("%s "+until+" Contact %s, who provides it, or apply your own licence.",
		what, v.GraceEnds.Format("2 Jan 2006"), v.Payload.Customer)}
}
