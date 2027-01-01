package vuln

import "strings"

// alpmCompare orders two pacman versions, [epoch:]version[-pkgrel], the way vercmp does.
func alpmCompare(a, b string) int {
	ea, va, ra, hasA := alpmSplit(a)
	eb, vb, rb, hasB := alpmSplit(b)
	if c := alpmSegments(ea, eb); c != 0 {
		return c
	}
	if c := alpmSegments(va, vb); c != 0 || !hasA || !hasB {
		return c
	}
	return alpmSegments(ra, rb)
}

func alpmSplit(v string) (epoch, version, release string, hasRelease bool) {
	epoch = "0"
	if i := strings.IndexByte(v, ':'); i >= 0 && strings.Trim(v[:i], "0123456789") == "" {
		epoch, v = max(v[:i], "0"), v[i+1:]
	}
	if i := strings.LastIndexByte(v, '-'); i >= 0 {
		return epoch, v[:i], v[i+1:], true
	}
	return epoch, v, "", false
}

func isLetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

// alpmSegments is rpmvercmp of libalpm: unlike rpm, it counts separators, and a letter after the end is older.
func alpmSegments(a, b string) int {
	span := func(s string, ok func(byte) bool) int {
		n := 0
		for n < len(s) && ok(s[n]) {
			n++
		}
		return n
	}
	separator := func(c byte) bool { return !isDigit(c) && !isLetter(c) }
	if a == b {
		return 0
	}
	for a != "" && b != "" {
		sa, sb := span(a, separator), span(b, separator)
		a, b = a[sa:], b[sb:]
		if a == "" || b == "" {
			break
		}
		if sa != sb {
			if sa < sb {
				return -1
			}
			return 1
		}
		number, class := isDigit(a[0]), isLetter
		if number {
			class = isDigit
		}
		na, nb := span(a, class), span(b, class)
		if nb == 0 {
			if number {
				return 1
			}
			return -1
		}
		c := strings.Compare(a[:na], b[:nb])
		if number {
			c = numCompare(a[:na], b[:nb])
		}
		if c != 0 {
			return c
		}
		a, b = a[na:], b[nb:]
	}
	switch {
	case a == "" && b == "":
		return 0
	case a == "" && !isLetter(b[0]), a != "" && isLetter(a[0]):
		return -1
	}
	return 1
}
