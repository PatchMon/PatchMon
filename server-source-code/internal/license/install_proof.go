package license

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	installProofAudience = "patchmon-portal"
	installProofTimeout  = 10 * time.Second
)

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

func (c *client) installProof(ctx context.Context, token, installID string) (string, error) {
	var out installProofResponse
	err := c.post(ctx, "/v1/install-proofs", token, map[string]string{"install_id": installID, "audience": installProofAudience}, &out)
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

// InstallProof asks the licence service for a single-use proof of this install. No database connection is held while it waits.
func (s *Service) InstallProof(ctx context.Context) (string, error) {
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
	return s.client.installProof(ctx, token, id)
}
