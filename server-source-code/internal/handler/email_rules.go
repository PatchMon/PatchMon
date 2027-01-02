package handler

import (
	"strings"
	"unicode"
)

const emailInvalidMessage = "Enter a valid email address, such as name@example.com"

// validEmail reports whether s, trimmed, has exactly one @ with text on both sides and no whitespace.
func validEmail(s string) bool {
	s = strings.TrimSpace(s)
	local, domain, ok := strings.Cut(s, "@")
	return ok && local != "" && domain != "" && !strings.Contains(domain, "@") && strings.IndexFunc(s, unicode.IsSpace) < 0
}

// emailChangeInvalid reports whether requested replaces stored with an address validEmail rejects.
func emailChangeInvalid(requested, stored string) bool {
	return !strings.EqualFold(strings.TrimSpace(requested), strings.TrimSpace(stored)) && !validEmail(requested)
}
