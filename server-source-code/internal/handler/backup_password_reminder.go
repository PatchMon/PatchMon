package handler

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

const backupPasswordReminderDismissedPref = "backup_password_reminder_dismissed"

// canSetFirstPassword includes administrators who sign in with SSO or Discord, so that the only one can prepare for an outage there.
// Everybody else stays with their provider unless an administrator gives them a password. The SetFirstPassword query repeats this.
func canSetFirstPassword(u *models.User) bool {
	return u.PasswordHash == nil && (!hasOtherSignIn(u) || u.Role == "admin" || u.Role == "superadmin")
}

// showBackupPasswordReminder belongs only in a user's own response, never in one about another account.
func (h *AuthHandler) showBackupPasswordReminder(ctx context.Context, u *models.User) bool {
	if h.settings == nil || u.PortalSubject == nil || u.PasswordHash != nil || hasOtherSignIn(u) || portalHandoffEntry(ctx, h.cfg) == nil {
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
	return (s.PortalSigninEnabled || u.Role == "superadmin") && !h.localAuthConfiguredOff(ctx)
}
