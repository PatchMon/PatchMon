package middleware

import (
	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// missingScope says why a credential does not hold a scope, or "".
func missingScope(token *db.AutoEnrollmentToken, resource, action string) string {
	if len(token.Scopes) == 0 {
		return "This API key does not have the required permissions"
	}
	scopes, err := apiscope.Parse(token.Scopes)
	if err != nil {
		return "Invalid API key permissions configuration"
	}
	if _, ok := scopes[resource]; !ok {
		return "This API key does not have access to " + resource
	}
	if !apiscope.Has(scopes, resource, action) {
		return "This API key does not have permission to " + action + " " + resource
	}
	return ""
}
