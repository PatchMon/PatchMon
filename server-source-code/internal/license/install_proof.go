package license

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// Audiences of an install proof. A proof for one is refused by the other.
const (
	ProofForPortal = "patchmon-portal"
	ProofForFleet  = "patchmon-fleet"
)

const installProofTimeout = 10 * time.Second

const (
	ProofNoLicence      = "no_licence"
	ProofOfflineLicence = "offline_licence"
)

var (
	ErrProofUnavailable = errors.New("install proof: licence service unavailable")

	// ErrProofServerError is ErrProofUnavailable for a service that answered with a failure.
	ErrProofServerError = fmt.Errorf("%w: server error", ErrProofUnavailable)
)

// ProofError is a refusal to issue an install proof.
type ProofError struct {
	Code       string
	Reason     string
	RetryAfter time.Duration
}

func (e *ProofError) Error() string { return "install proof refused: " + e.Code }

type installProofResponse struct {
	Proof     string    `json:"proof"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (c *client) installProof(ctx context.Context, token, installID, audience string) (string, error) {
	var out installProofResponse
	err := c.post(ctx, "/v1/install-proofs", token, map[string]string{"install_id": installID, "audience": audience}, &out)
	var se *serverError
	switch {
	case errors.As(err, &se):
		return "", &ProofError{Code: se.Code, Reason: se.Reason, RetryAfter: se.RetryAfter}
	case errors.Is(err, context.Canceled):
		return "", context.Canceled
	case errors.Is(err, errServerFailed):
		return "", ErrProofServerError
	case err != nil:
		return "", ErrProofUnavailable
	case out.Proof == "":
		return "", &ProofError{Code: "invalid_answer"}
	}
	return out.Proof, nil
}

func (s *Service) proofBlocked(st *store.LicenseState) string {
	switch {
	case st.ActivationTokenEnc != "" && s.cfg.OnlineAvailable():
		return ""
	case st.Source == SourceNone || st.Source == "":
		return ProofNoLicence
	}
	return ProofOfflineLicence
}

// ProofBlocked says why this context cannot get an install proof, or "" when it can.
func (s *Service) ProofBlocked(ctx context.Context) (string, error) {
	st, err := s.store.State(ctx)
	if err != nil {
		return "", err
	}
	return s.proofBlocked(st), nil
}

func (s *Service) InstallID(ctx context.Context) (string, error) {
	id, err := s.installIdentity(ctx)
	if err != nil {
		return "", err
	}
	return id.InstallID, nil
}

// ClusterIdentifier returns this context's database cluster identifier, or "" when it cannot be read.
func (s *Service) ClusterIdentifier(ctx context.Context) string {
	return s.store.ClusterIdentifier(ctx)
}

// Activation names the activation this context holds, or "" when it has none, and says whether a person made it by entering a key or connecting through
// the portal. The licence service gives a new one each time, also when this server activates again by itself with its stored key.
func (s *Service) Activation(ctx context.Context) (id string, byPerson bool, err error) {
	st, err := s.store.State(ctx)
	if err != nil {
		return "", false, err
	}
	return st.ActivationID, st.UpdatedByUserID != "", nil
}

// InstallProof is InstallProofFor the client portal.
func (s *Service) InstallProof(ctx context.Context) (string, error) {
	return s.InstallProofFor(ctx, ProofForPortal)
}

// InstallProofFor asks the licence service for a single-use proof of this install for one audience. No database connection is held while it waits.
func (s *Service) InstallProofFor(ctx context.Context, audience string) (string, error) {
	st, err := s.store.State(ctx)
	if err != nil {
		return "", err
	}
	if code := s.proofBlocked(st); code != "" {
		return "", &ProofError{Code: code}
	}
	token, err := s.decrypt(st.ActivationTokenEnc)
	if err != nil || token == "" {
		return "", &ProofError{Code: "activation_unreadable"}
	}
	id, err := s.InstallID(ctx)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, installProofTimeout)
	defer cancel()
	return s.client.installProof(ctx, token, id, audience)
}
