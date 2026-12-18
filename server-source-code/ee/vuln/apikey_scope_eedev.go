//go:build eedev

package vuln

// Dev servers only: lets a named context use CVEAPI_API_KEY, since dev licences are not trusted by cveapi.
const contextsUseAPIKey = true
