package fleet

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	codePrefix    = "pmjoin1_"
	secretBytes   = 32
	checksumBytes = 4
	reportIDBytes = 16
	maxCodeLen    = 512
	maxHostLen    = 260
	maxNameRunes  = 100
)

var b64 = base64.RawURLEncoding.Strict()

func randomText(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b64.EncodeToString(b)
}

func validRandomText(s string, n int) bool {
	b, err := b64.DecodeString(s)
	return err == nil && len(b) == n
}

func sameHash(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func hashCode(secret string) string {
	return hashToken(codePrefix + secret)
}

func validHash(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == sha256.Size && s == strings.ToLower(s)
}

type joinCode struct {
	secret string
	host   string
}

func (c joinCode) hash() string { return hashCode(c.secret) }

func checksum(body []byte) []byte {
	h := sha256.New()
	h.Write([]byte(codePrefix))
	h.Write(body)
	return h.Sum(nil)[:checksumBytes]
}

func newJoinCode(host string) (text string, c joinCode) {
	c = joinCode{secret: randomText(secretBytes), host: host}
	return c.text(), c
}

func (c joinCode) text() string {
	secret, _ := b64.DecodeString(c.secret)
	body := append(secret, c.host...)
	return codePrefix + b64.EncodeToString(append(body, checksum(body)...))
}

func parseJoinCode(raw string) (joinCode, bool) {
	raw = strings.TrimSpace(raw)
	if len(raw) > maxCodeLen || !strings.HasPrefix(raw, codePrefix) {
		return joinCode{}, false
	}
	b, err := b64.DecodeString(raw[len(codePrefix):])
	if err != nil || len(b) <= secretBytes+checksumBytes {
		return joinCode{}, false
	}
	body, sum := b[:len(b)-checksumBytes], b[len(b)-checksumBytes:]
	if subtle.ConstantTimeCompare(sum, checksum(body)) != 1 {
		return joinCode{}, false
	}
	host := string(body[secretBytes:])
	if clean, ok := cleanHost(host); !ok || clean != host {
		return joinCode{}, false
	}
	return joinCode{secret: b64.EncodeToString(body[:secretBytes]), host: host}, true
}

func cleanHost(raw string) (string, bool) {
	raw = strings.ToLower(raw)
	if raw == "" || len(raw) > maxHostLen {
		return "", false
	}
	host, port := raw, ""
	if h, p, err := net.SplitHostPort(raw); err == nil {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil || n == 0 {
			return "", false
		}
		host = h
		if n != 443 {
			port = ":" + strconv.FormatUint(n, 10)
		}
	} else if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		host = raw[1 : len(raw)-1]
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" {
			return "", false
		}
		if addr.Is6() {
			return "[" + addr.String() + "]" + port, true
		}
		return addr.String() + port, true
	}
	if !validHostname(host) {
		return "", false
	}
	return host + port, true
}

func validHostname(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return !reNumberLabel.MatchString(host)
}

// Browsers read a name that ends in a number as an IPv4 address: 127.1 and 0x7f000001 are both 127.0.0.1.
var reNumberLabel = regexp.MustCompile(`(^|\.)([0-9]+|0x[0-9a-f]*)$`)

func hostWithoutPort(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return strings.Trim(host, "[]")
}

func localHost(host string) bool {
	name := hostWithoutPort(host)
	if name == "localhost" || strings.HasSuffix(name, ".localhost") {
		return true
	}
	addr, err := netip.ParseAddr(name)
	return err == nil && !addr.Unmap().IsGlobalUnicast()
}

// cleanAddress returns https://host[:port] for a server another machine could open, or "". Open turns it into a link.
func cleanAddress(raw string) string {
	raw = strings.TrimSuffix(strings.TrimSpace(raw), "/")
	host, https := strings.CutPrefix(strings.ToLower(raw), "https://")
	clean, ok := cleanHost(host)
	if !https || !ok || localHost(clean) {
		return ""
	}
	return "https://" + clean
}

func cleanText(v string, limit int) string {
	v = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == utf8.RuneError || unicode.Is(unicode.C, r) || (unicode.IsSpace(r) && r != ' ') {
			return -1
		}
		return r
	}, v))
	if r := []rune(v); len(r) > limit {
		return strings.TrimSpace(string(r[:limit]))
	}
	return v
}
