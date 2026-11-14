package handler

import "strings"

const usernameAtMessage = "Username cannot contain @. Use the email field for an email address."

// usernameHasAt reports whether a username contains @, which would let it equal another account's email.
func usernameHasAt(username string) bool {
	return strings.Contains(username, "@")
}

func sameUsername(requested, stored string) bool {
	return strings.TrimSpace(requested) == strings.TrimSpace(stored)
}
