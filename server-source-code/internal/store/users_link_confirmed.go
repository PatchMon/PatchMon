package store

import (
	"context"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

// LinkOidcConfirmed links an SSO subject to a user that has none yet, and reports whether it did. Its owner has just confirmed it as the user given.
// It returns ErrSignInChanged when what they confirmed with, or the email the link was offered for, is no longer the same.
func (s *UsersStore) LinkOidcConfirmed(ctx context.Context, checked *models.User, oidcSub, oidcProvider string, avatarURL *string) (bool, error) {
	return s.portalLinkTx(ctx, nil, confirmedLink(ctx, checked, func(q *db.Queries) (int64, error) {
		n, err := q.LinkUserOidcIfUnlinked(ctx, db.LinkUserOidcIfUnlinkedParams{ID: checked.ID, OidcSub: &oidcSub, OidcProvider: &oidcProvider, AvatarUrl: avatarURL})
		if isUniqueViolation(err) {
			return 0, ErrOidcSubjectTaken
		}
		return n, err
	}))
}

// LinkPortalConfirmed does the same for a portal subject, and writes audit in the same transaction.
func (s *UsersStore) LinkPortalConfirmed(ctx context.Context, checked *models.User, subject string, audit *AuditEntry) (bool, error) {
	return s.portalLinkTx(ctx, audit, confirmedLink(ctx, checked, func(q *db.Queries) (int64, error) {
		return q.LinkUserPortalIfUnlinked(ctx, db.LinkUserPortalIfUnlinkedParams{ID: checked.ID, PortalSubject: &subject})
	}))
}

func confirmedLink(ctx context.Context, checked *models.User, link func(*db.Queries) (int64, error)) func(*db.Queries) (int64, error) {
	return func(q *db.Queries) (int64, error) {
		now, err := lockChecked(ctx, q, checked)
		if err != nil {
			return 0, err
		}
		if !strings.EqualFold(now.Email, checked.Email) {
			return 0, ErrSignInChanged
		}
		return link(q)
	}
}
