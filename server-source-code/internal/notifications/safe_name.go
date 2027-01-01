package notifications

import (
	"strings"
	"unicode"
)

var nameReplacer = strings.NewReplacer(`"`, "'", "\u201c", "'", "\u201d", "'", "\u201e", "'", "\u201f", "'", "\u2033", "'", "\uff02", "'",
	"\u02ba", "'", "\u301d", "'", "\u301e", "'", "\u275d", "'", "\u275e", "'", "`", "'", "[", "(", "]", ")")

// SafeName makes a name that a user or another system chose fit for an alert's text: on one line, and without the characters
// that could end its quotes or make a Markdown link. A name with nothing left is "(unnamed)".
func SafeName(s string) string {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(s, "")), " ")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	if s = strings.TrimSpace(nameReplacer.Replace(s)); s == "" {
		return "(unnamed)"
	}
	return s
}
