// Package licences holds the licence texts that every agent binary carries.
package licences

import (
	_ "embed"
	"strings"

	"patchmon-agent/ee"
)

var (
	//go:embed LICENSE
	agent string
	//go:embed THIRD-PARTY-NOTICES
	thirdParty string
)

// Text returns the licence of the agent, that of its Enterprise Code where the source has it, and the third-party notices.
func Text() string {
	parts := []string{agent}
	if enterprise := ee.Licence(); enterprise != "" {
		parts = append(parts, enterprise)
	}
	return strings.Join(append(parts, thirdParty), "\n"+strings.Repeat("=", 80)+"\n\n")
}
