package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/redis/go-redis/v9"
)

const oidcPendingLinkPrefix = "oidc:pending_link:"

// OidcPendingLink is a verified SSO sign-in waiting for the matching account's owner to confirm it.
type OidcPendingLink struct {
	UserID     string   `json:"userId"`
	Email      string   `json:"email"`
	Sub        string   `json:"sub"`
	Issuer     string   `json:"issuer"`
	Groups     []string `json:"groups,omitempty"`
	Picture    string   `json:"picture,omitempty"`
	GivenName  string   `json:"givenName,omitempty"`
	FamilyName string   `json:"familyName,omitempty"`
	IDToken    string   `json:"idToken,omitempty"`
	ReturnTo   string   `json:"returnTo,omitempty"`
	Method     string   `json:"method,omitempty"`
	ExpiresAt  int64    `json:"expiresAt"`
	// EmailVerified is false for a claim that was only trusted because of trust_unverified_email.
	EmailVerified bool `json:"emailVerified,omitempty"`
}

func pendingLinkKey(ctx context.Context, token string) string {
	sum := sha256.Sum256([]byte(token))
	return hostctx.TenantKey(ctx, oidcPendingLinkPrefix+hex.EncodeToString(sum[:]))
}

// StorePendingLink saves a pending link under a hash of token.
func (s *OidcSessionStore) StorePendingLink(ctx context.Context, token string, data *OidcPendingLink, ttl time.Duration) error {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return redis.Nil
	}
	data.ExpiresAt = time.Now().Add(ttl).Unix()
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return rdb.Set(ctx, pendingLinkKey(ctx, token), b, ttl).Err()
}

// GetPendingLink returns the pending link for token, or redis.Nil when it is missing or expired.
func (s *OidcSessionStore) GetPendingLink(ctx context.Context, token string) (*OidcPendingLink, error) {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil || token == "" {
		return nil, redis.Nil
	}
	b, err := rdb.Get(ctx, pendingLinkKey(ctx, token)).Bytes()
	if err != nil {
		return nil, err
	}
	var data OidcPendingLink
	if err := json.Unmarshal(b, &data); err != nil {
		return nil, err
	}
	return &data, nil
}

// ConsumePendingLink deletes the pending link and reports whether this call was the one that removed it.
func (s *OidcSessionStore) ConsumePendingLink(ctx context.Context, token string) (bool, error) {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil || token == "" {
		return false, redis.Nil
	}
	n, err := rdb.Del(ctx, pendingLinkKey(ctx, token)).Result()
	return n == 1, err
}
