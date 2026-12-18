package store

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

// SignInPolicy is how a context's superadmins can sign in, given its settings.
type SignInPolicy struct {
	Applies      bool
	LocalAuthOff bool
	SSOUsable    bool
	SSOMatches   func(provider string) bool
}

// SignInPolicyFunc derives the policy for the request's context from settings, without touching the database.
type SignInPolicyFunc func(ctx context.Context, s *models.Settings) SignInPolicy

func (s *UsersStore) WithSignInPolicy(fn SignInPolicyFunc) *UsersStore {
	s.signInPolicy = fn
	return s
}

func (s *SettingsStore) WithSignInPolicy(fn SignInPolicyFunc) *SettingsStore {
	s.signInPolicy = fn
	return s
}
