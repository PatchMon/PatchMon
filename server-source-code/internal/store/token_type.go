package store

import "encoding/json"

const (
	IntegrationTypeAPI         = "api"
	IntegrationTypeGetHomepage = "gethomepage"
)

// IsIntegrationType reports whether tokens of type t call an integration API and so cannot enrol hosts.
// Any other type enrols, because token creation has always accepted custom types.
func IsIntegrationType(t string) bool {
	return t == IntegrationTypeAPI || t == IntegrationTypeGetHomepage
}

// TokenIntegrationType reads integration_type from an auto_enrollment_tokens row's metadata, or "" when it has none.
func TokenIntegrationType(metadata []byte) string {
	var m struct {
		IntegrationType string `json:"integration_type"`
	}
	_ = json.Unmarshal(metadata, &m)
	return m.IntegrationType
}
