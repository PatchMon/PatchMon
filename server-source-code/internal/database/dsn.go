package database

import "strings"

// NormalizeURL percent-encodes '@' in a postgres URL's userinfo, taking the last '@' in the authority as the separator.
func NormalizeURL(databaseURL string) string {
	i := strings.Index(databaseURL, "://")
	if i < 0 {
		return databaseURL
	}
	switch strings.ToLower(databaseURL[:i]) {
	case "postgres", "postgresql":
	default:
		return databaseURL
	}
	prefix, rest := databaseURL[:i+3], databaseURL[i+3:]
	authority, tail := rest, ""
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		authority, tail = rest[:end], rest[end:]
	}
	if strings.HasPrefix(tail, "?") && strings.Contains(tail, "@") {
		tail = "/" + tail
	}
	if at := strings.LastIndex(authority, "@"); at > 0 {
		authority = strings.ReplaceAll(authority[:at], "@", "%40") + authority[at:]
	}
	return prefix + authority + tail
}
