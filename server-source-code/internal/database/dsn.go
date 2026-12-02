package database

import "strings"

// NormalizeURL percent-encodes any '@' in a postgres URL's userinfo, splitting on the last '@',
// so passwords that pgx before 5.11 accepted unescaped still parse.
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
	at := strings.LastIndex(authority, "@")
	if at < 0 || strings.Count(authority, "@") == 1 {
		return databaseURL
	}
	userinfo := strings.ReplaceAll(authority[:at], "@", "%40")
	return prefix + userinfo + authority[at:] + tail
}
