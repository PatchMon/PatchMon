package vuln

import "strings"

func compareVersions(family, a, b string) int {
	switch family {
	case "rpm":
		return rpmCompare(a, b)
	case "alpm":
		return alpmCompare(a, b)
	case "apk":
		return apkCompare(a, b)
	case "golang":
		return semverCompare(a, b)
	default:
		return dpkgCompare(a, b)
	}
}

func dpkgSplit(v string) (epoch, upstream, revision string) {
	if i := strings.IndexByte(v, ':'); i >= 0 {
		epoch, v = v[:i], v[i+1:]
	}
	if i := strings.LastIndexByte(v, '-'); i >= 0 {
		return epoch, v[:i], v[i+1:]
	}
	return epoch, v, ""
}

func dpkgCompare(a, b string) int {
	ea, ua, ra := dpkgSplit(a)
	eb, ub, rb := dpkgSplit(b)
	if c := numCompare(ea, eb); c != 0 {
		return c
	}
	if c := verrevcmp(ua, ub); c != 0 {
		return c
	}
	return verrevcmp(ra, rb)
}

func numCompare(a, b string) int {
	a = strings.TrimLeft(a, "0")
	b = strings.TrimLeft(b, "0")
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

func dpkgOrder(c byte) int {
	switch {
	case c == 0 || isDigit(c):
		return 0
	case c == '~':
		return -1
	case (c|0x20 >= 'a' && c|0x20 <= 'z'):
		return int(c)
	default:
		return int(c) + 256
	}
}

func verrevcmp(a, b string) int {
	// A zero byte in a version must not look like its end.
	at := func(s string, i int) byte {
		if i < len(s) {
			return max(s[i], 1)
		}
		return 0
	}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		for (at(a, i) != 0 && !isDigit(at(a, i))) || (at(b, j) != 0 && !isDigit(at(b, j))) {
			ac, bc := dpkgOrder(at(a, i)), dpkgOrder(at(b, j))
			if ac != bc {
				if ac < bc {
					return -1
				}
				return 1
			}
			i++
			j++
		}
		for at(a, i) == '0' {
			i++
		}
		for at(b, j) == '0' {
			j++
		}
		diff := 0
		for isDigit(at(a, i)) && isDigit(at(b, j)) {
			if diff == 0 {
				diff = int(a[i]) - int(b[j])
			}
			i++
			j++
		}
		if isDigit(at(a, i)) {
			return 1
		}
		if isDigit(at(b, j)) {
			return -1
		}
		if diff != 0 {
			if diff < 0 {
				return -1
			}
			return 1
		}
	}
	return 0
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func rpmSplit(v string) (epoch, rest string) {
	if i := strings.IndexByte(v, ':'); i >= 0 {
		return v[:i], v[i+1:]
	}
	return "0", v
}

func rpmCompare(a, b string) int {
	ea, ra := rpmSplit(a)
	eb, rb := rpmSplit(b)
	if c := numCompare(ea, eb); c != 0 {
		return c
	}
	va, releaseA, _ := strings.Cut(ra, "-")
	vb, releaseB, _ := strings.Cut(rb, "-")
	if c := rpmvercmp(va, vb); c != 0 {
		return c
	}
	return rpmvercmp(releaseA, releaseB)
}

func rpmvercmp(a, b string) int {
	if a == b {
		return 0
	}
	i, j := 0, 0
	isAlnum := func(c byte) bool { return isDigit(c) || (c|0x20 >= 'a' && c|0x20 <= 'z') }
	for i < len(a) || j < len(b) {
		for i < len(a) && !isAlnum(a[i]) && a[i] != '~' && a[i] != '^' {
			i++
		}
		for j < len(b) && !isAlnum(b[j]) && b[j] != '~' && b[j] != '^' {
			j++
		}
		if (i < len(a) && a[i] == '~') || (j < len(b) && b[j] == '~') {
			if i >= len(a) || a[i] != '~' {
				return 1
			}
			if j >= len(b) || b[j] != '~' {
				return -1
			}
			i++
			j++
			continue
		}
		if (i < len(a) && a[i] == '^') || (j < len(b) && b[j] == '^') {
			switch {
			case i >= len(a):
				return -1
			case j >= len(b), a[i] != '^':
				return 1
			case b[j] != '^':
				return -1
			}
			i++
			j++
			continue
		}
		if i >= len(a) || j >= len(b) {
			break
		}
		si, sj := i, j
		numeric := isDigit(a[i])
		if numeric {
			for i < len(a) && isDigit(a[i]) {
				i++
			}
			for j < len(b) && isDigit(b[j]) {
				j++
			}
		} else {
			for i < len(a) && isAlnum(a[i]) && !isDigit(a[i]) {
				i++
			}
			for j < len(b) && isAlnum(b[j]) && !isDigit(b[j]) {
				j++
			}
		}
		if sj == j {
			if numeric {
				return 1
			}
			return -1
		}
		var c int
		if numeric {
			c = numCompare(a[si:i], b[sj:j])
		} else {
			c = strings.Compare(a[si:i], b[sj:j])
		}
		if c != 0 {
			return c
		}
	}
	switch {
	case i >= len(a) && j >= len(b):
		return 0
	case i >= len(a):
		return -1
	default:
		return 1
	}
}

func semverCompare(a, b string) int {
	norm := func(v string) (core []string, pre string) {
		v = strings.TrimPrefix(strings.TrimSuffix(v, "+incompatible"), "v")
		v = strings.TrimPrefix(v, "go")
		if i := strings.IndexByte(v, '+'); i >= 0 {
			v = v[:i]
		}
		if i := strings.IndexByte(v, '-'); i >= 0 {
			v, pre = v[:i], v[i+1:]
		}
		return strings.Split(v, "."), pre
	}
	ca, pa := norm(a)
	cb, pb := norm(b)
	for i := 0; i < max(len(ca), len(cb)); i++ {
		var x, y string
		if i < len(ca) {
			x = ca[i]
		}
		if i < len(cb) {
			y = cb[i]
		}
		if c := numCompare(x, y); c != 0 {
			return c
		}
	}
	switch {
	case pa == pb:
		return 0
	case pa == "":
		return 1
	case pb == "":
		return -1
	}
	xs, ys := strings.Split(pa, "."), strings.Split(pb, ".")
	for i := 0; i < min(len(xs), len(ys)); i++ {
		xn, yn := allDigits(xs[i]), allDigits(ys[i])
		var c int
		switch {
		case xn && yn:
			c = numCompare(xs[i], ys[i])
		case xn:
			c = -1
		case yn:
			c = 1
		default:
			c = strings.Compare(xs[i], ys[i])
		}
		if c != 0 {
			return c
		}
	}
	switch {
	case len(xs) < len(ys):
		return -1
	case len(xs) > len(ys):
		return 1
	}
	return 0
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return true
}
