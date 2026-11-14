package handler

import "github.com/PatchMon/PatchMon/server-source-code/internal/models"

const oidcFirstLinkRefusedURL = "/login?error=An+account+with+this+email+already+exists.+Ask+an+administrator+to+connect+your+SSO+sign-in."

// hasOwnCredential reports whether an account can sign in on its own, so an email match from SSO or Discord must not take it over.
func hasOwnCredential(u *models.User) bool {
	return u.PasswordHash != nil || u.TfaEnabled
}
