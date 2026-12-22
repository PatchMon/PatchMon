package handler

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

const backupPasswordReminderDismissedPref = "backup_password_reminder_dismissed"

func canSetFirstPassword(u *models.User) bool {
	return u.PasswordHash == nil && !hasOtherSignIn(u)
}

// showBackupPasswordReminder belongs only in a user's own response, never in one about another account.
func (h *AuthHandler) showBackupPasswordReminder(ctx context.Context, u *models.User) bool {
	if h.settings == nil || u.PortalSubject == nil || !canSetFirstPassword(u) || portalHandoffEntry(ctx, h.cfg) == nil {
		return false
	}
	if dismissed, _ := parseUIPreferences(u.UIPreferences)[backupPasswordReminderDismissedPref].(bool); dismissed {
		return false
	}
	s, err := h.settings.GetFirst(ctx)
	if err != nil {
		if h.log != nil {
			h.log.Warn("backup password reminder: settings read failed", "user_id", u.ID, "error", err)
		}
		return false
	}
	if !s.PortalSigninEnabled {
		return false
	}
	off, fallback := h.localAuthDecision(ctx)
	return !off && fallback == ""
}
