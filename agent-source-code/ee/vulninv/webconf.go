package vulninv

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"regexp"
	"strings"
	"time"
)

// ParseNginxDump parses `nginx -T` output (or concatenated config files with the same
// "# configuration file <path>:" markers) into one Website per server block.
func ParseNginxDump(dump string) []Website {
	var sites []Website
	file := ""
	var stack []string
	var cur *Website
	var serverDepth int
	var stmt strings.Builder

	flush := func(term byte) {
		s := strings.TrimSpace(stmt.String())
		stmt.Reset()
		switch term {
		case '{':
			stack = append(stack, firstWord(s))
			if firstWord(s) == "server" && cur == nil && len(stack) >= 1 && parentIsHTTP(stack) {
				cur = &Website{Server: "nginx", ConfigFile: file, ServerNames: []string{}, Listen: []string{}}
				serverDepth = len(stack)
			}
		case '}':
			if cur != nil && len(stack) == serverDepth {
				sites = append(sites, *cur)
				cur = nil
			}
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case ';':
			if cur == nil || len(stack) != serverDepth || s == "" {
				return
			}
			f := strings.Fields(s)
			args := strings.TrimSpace(strings.TrimPrefix(s, f[0]))
			switch f[0] {
			case "server_name":
				for _, n := range f[1:] {
					if n != "_" && n != `""` {
						cur.ServerNames = append(cur.ServerNames, strings.Trim(n, `"'`))
					}
				}
			case "listen":
				cur.Listen = append(cur.Listen, args)
			case "root":
				cur.Root = strings.Trim(args, `"'`)
			case "ssl_certificate":
				cur.TLS = &TLSInfo{CertPath: strings.Trim(args, `"'`)}
			}
		}
	}

	for _, line := range strings.Split(dump, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "# configuration file ") {
			file = strings.TrimSuffix(strings.TrimPrefix(t, "# configuration file "), ":")
			stack, cur = nil, nil
			stmt.Reset()
			continue
		}
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		for i := 0; i < len(line); i++ {
			c := line[i]
			if c == '{' || c == '}' || c == ';' {
				flush(c)
				continue
			}
			stmt.WriteByte(c)
		}
		stmt.WriteByte(' ')
	}
	return sites
}

func parentIsHTTP(stack []string) bool {
	return len(stack) >= 2 && stack[len(stack)-2] == "http" || len(stack) == 1
}

func firstWord(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

var nginxVersionRe = regexp.MustCompile(`nginx/(\S+)`)

// ParseNginxVersion extracts the version from `nginx -v`.
func ParseNginxVersion(out string) string {
	if m := nginxVersionRe.FindStringSubmatch(out); m != nil {
		return m[1]
	}
	return ""
}

var apacheVersionRe = regexp.MustCompile(`Apache/(\S+)`)

// ParseApacheVersion extracts the version from `apache2ctl -v` or `httpd -v`.
func ParseApacheVersion(out string) string {
	if m := apacheVersionRe.FindStringSubmatch(out); m != nil {
		return m[1]
	}
	return ""
}

// ParseApacheVhosts parses <VirtualHost> blocks of one Apache config file.
func ParseApacheVhosts(content, file string) []Website {
	var sites []Website
	var cur *Website
	for _, line := range strings.Split(content, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		lower := strings.ToLower(t)
		if strings.HasPrefix(lower, "<virtualhost") {
			addr := strings.TrimSuffix(strings.TrimSpace(t[len("<virtualhost"):]), ">")
			cur = &Website{Server: "apache", ConfigFile: file, ServerNames: []string{}, Listen: strings.Fields(addr)}
			continue
		}
		if strings.HasPrefix(lower, "</virtualhost") {
			if cur != nil {
				sites = append(sites, *cur)
			}
			cur = nil
			continue
		}
		if cur == nil {
			continue
		}
		f := strings.Fields(t)
		if len(f) < 2 {
			continue
		}
		switch strings.ToLower(f[0]) {
		case "servername", "serveralias":
			for _, n := range f[1:] {
				cur.ServerNames = append(cur.ServerNames, strings.Trim(n, `"`))
			}
		case "documentroot":
			cur.Root = strings.Trim(f[1], `"`)
		case "sslcertificatefile":
			cur.TLS = &TLSInfo{CertPath: strings.Trim(f[1], `"`)}
		}
	}
	return sites
}

// CertInfo reads the first CERTIFICATE block of PEM data; private key blocks are never parsed.
func CertInfo(pemData []byte) (notAfter time.Time, issuer string, err error) {
	rest := pemData
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return time.Time{}, "", errors.New("no certificate in file")
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return time.Time{}, "", err
		}
		return cert.NotAfter, cert.Issuer.String(), nil
	}
}
