package store

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

type SignInPolicy struct {
	Applies      bool
	LocalAuthOff bool
	SSOUsable    bool
	SSOMatches   func(provider string) bool
}

// SignInPolicyFunc must not touch the database: it runs inside the admin-set transaction.
type SignInPolicyFunc func(ctx context.Context, s *models.Settings) SignInPolicy

func (s *UsersStore) WithSignInPolicy(fn SignInPolicyFunc) *UsersStore {
	s.signInPolicy = fn
	return s
}

func (s *SettingsStore) WithSignInPolicy(fn SignInPolicyFunc) *SettingsStore {
	s.signInPolicy = fn
	return s
}
