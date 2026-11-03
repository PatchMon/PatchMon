package macos

import (
	"bufio"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// SwVers is the parsed output of sw_vers.
type SwVers struct {
	ProductName    string
	ProductVersion string
	BuildVersion   string
}

// ParseSwVers parses `sw_vers` output.
func ParseSwVers(output string) SwVers {
	var v SwVers
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		key, value, ok := strings.Cut(scanner.Text(), ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(key) {
		case "ProductName":
			v.ProductName = value
		case "ProductVersion":
			v.ProductVersion = value
		case "BuildVersion":
			v.BuildVersion = value
		}
	}
	return v
}

// ReadSwVers runs sw_vers.
func ReadSwVers() (SwVers, error) {
	out, err := runOutput(quickTimeout, SwVersPath)
	if err != nil {
		return SwVers{}, err
	}
	v := ParseSwVers(string(out))
	if v.ProductVersion == "" {
		return v, errors.New("sw_vers returned no ProductVersion")
	}
	return v, nil
}

var bootTimeRe = regexp.MustCompile(`sec\s*=\s*(\d+)`)

// ParseBootTime parses `sysctl kern.boottime` output.
func ParseBootTime(output string) (time.Time, error) {
	m := bootTimeRe.FindStringSubmatch(output)
	if m == nil {
		return time.Time{}, errors.New("kern.boottime: no sec field")
	}
	sec, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	return time.Unix(sec, 0).UTC(), nil
}

// BootTime returns the kernel boot time.
func BootTime() (time.Time, error) {
	out, err := runOutput(quickTimeout, SysctlPath, "kern.boottime")
	if err != nil {
		return time.Time{}, err
	}
	return ParseBootTime(string(out))
}

var (
	scutilNameserverRe = regexp.MustCompile(`^\s*nameserver\[\d+\]\s*:\s*(\S+)`)
	scutilDomainRe     = regexp.MustCompile(`^\s*domain\s*:`)
)

// ParseScutilDNS returns the unique general-purpose nameservers from
// `scutil --dns`, in order. Resolvers bound to one domain (mDNS, *.test) are skipped.
func ParseScutilDNS(output string) []string {
	seen := map[string]bool{}
	servers := []string{}
	var block []string
	flush := func() {
		scoped := false
		for _, line := range block {
			if scutilDomainRe.MatchString(line) {
				scoped = true
				break
			}
		}
		if !scoped {
			for _, line := range block {
				if m := scutilNameserverRe.FindStringSubmatch(line); m != nil && !seen[m[1]] {
					seen[m[1]] = true
					servers = append(servers, m[1])
				}
			}
		}
		block = block[:0]
	}
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "resolver #") || strings.HasPrefix(line, "DNS configuration") {
			flush()
		}
		block = append(block, line)
	}
	flush()
	return servers
}

// DNSServers runs `scutil --dns`.
func DNSServers() ([]string, error) {
	out, err := runOutput(quickTimeout, ScutilPath, "--dns")
	if err != nil {
		return nil, err
	}
	return ParseScutilDNS(string(out)), nil
}
