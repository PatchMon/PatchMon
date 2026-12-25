package fleet

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
)

const (
	codePrefix    = "pmjoin1_"
	secretBytes   = 32
	checksumBytes = 4
	reportIDBytes = 16
	maxCodeLen    = 512
	maxHostLen    = 260
	maxAddressLen = 280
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
	return true
}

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
	return err == nil && !privateOrPublic(addr)
}

// cleanAddress returns scheme://host[:port] for a server URL another machine could open, or "".
func cleanAddress(raw string) string {
	raw = strings.TrimSuffix(strings.TrimSpace(raw), "/")
	if raw == "" || len(raw) > maxAddressLen {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") {
		return ""
	}
	host := u.Host
	switch u.Scheme {
	case "https":
	case "http":
		if u.Port() == "" {
			host += ":80"
		}
	default:
		return ""
	}
	clean, ok := cleanHost(host)
	if !ok || localHost(clean) {
		return ""
	}
	if u.Scheme == "http" {
		if u.Port() == "443" {
			clean += ":443"
		}
		clean = strings.TrimSuffix(clean, ":80")
	}
	return u.Scheme + "://" + clean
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

// privateOrPublic refuses addresses that are never another server: loopback, link-local, metadata, multicast, unspecified.
func privateOrPublic(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.Zone() == "" && addr.IsGlobalUnicast() && addr != awsMetadataV6
}

var (
	awsMetadataV6 = netip.MustParseAddr("fd00:ec2::254")
	publicOnly    = netguard.IsPublicAddr
)
