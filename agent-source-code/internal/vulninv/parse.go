package vulninv

import (
	"bufio"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// ParseOSRelease reads /etc/os-release content into OSInfo.
func ParseOSRelease(content string) OSInfo {
	kv := map[string]string{}
	for _, line := range strings.Split(content, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		kv[k] = strings.Trim(v, `"'`)
	}
	o := OSInfo{ID: strings.ToLower(kv["ID"]), VersionID: kv["VERSION_ID"], Codename: kv["VERSION_CODENAME"]}
	like := " " + strings.ToLower(kv["ID_LIKE"]) + " "
	if o.ID != "ubuntu" && strings.Contains(like, " ubuntu ") && kv["UBUNTU_CODENAME"] != "" {
		o.Codename = kv["UBUNTU_CODENAME"]
	}
	switch {
	case o.ID == "debian" || o.ID == "ubuntu" || strings.Contains(like, " debian ") || strings.Contains(like, " ubuntu "):
		o.Family = "debian"
	case o.ID == "alpine":
		o.Family = "alpine"
	case o.ID == "arch" || strings.Contains(like, " arch "):
		o.Family = "arch"
	case strings.Contains(o.ID, "suse") || strings.Contains(like, " suse "):
		o.Family = "suse"
	case o.ID == "rhel" || o.ID == "fedora" || strings.Contains(like, " rhel ") || strings.Contains(like, " fedora ") || strings.Contains(like, " centos "):
		o.Family = "rhel"
	default:
		o.Family = o.ID
	}
	return o
}

// DebPURL builds a deb purl. Debian advisories are keyed by source package, so Debian purls carry
// the source name and version; Ubuntu binary names resolve through cveapi's binary map.
func DebPURL(namespace string, p Package, codename string) string {
	name, ver := p.Name, p.Version
	if namespace == "debian" && p.Source != "" {
		name = p.Source
		if p.SourceVersion != "" {
			ver = p.SourceVersion
		}
	}
	return buildPURL("deb", namespace, name, ver, map[string]string{"arch": p.Arch, "distro": codename})
}

var rpmNamespaces = map[string]string{
	"rhel": "redhat", "centos": "centos", "rocky": "rocky", "almalinux": "almalinux", "ol": "oracle",
	"photon": "photon", "mageia": "mageia", "openeuler": "openeuler", "azurelinux": "azurelinux", "mariner": "mariner",
	"sles": "suse", "sled": "suse", "opensuse-leap": "opensuse", "opensuse-tumbleweed": "opensuse", "opensuse": "opensuse",
	"fedora": "fedora", "amzn": "amzn",
}

// RPMPURL builds an rpm purl; epoch goes in the qualifier as the purl spec and cveapi expect.
func RPMPURL(o OSInfo, name, epoch, verRel, arch string) string {
	ns := rpmNamespaces[o.ID]
	if ns == "" {
		ns = o.ID
	}
	q := map[string]string{"arch": arch, "distro": o.ID + "-" + o.VersionID}
	if epoch != "" && epoch != "0" && epoch != "(none)" {
		q["epoch"] = epoch
	}
	return buildPURL("rpm", ns, name, verRel, q)
}

func buildPURL(typ, namespace, name, version string, qualifiers map[string]string) string {
	var b strings.Builder
	b.WriteString("pkg:")
	b.WriteString(typ)
	b.WriteByte('/')
	if namespace != "" {
		b.WriteString(url.PathEscape(namespace))
		b.WriteByte('/')
	}
	b.WriteString(url.PathEscape(name))
	if version != "" {
		b.WriteByte('@')
		b.WriteString(url.PathEscape(version))
	}
	keys := make([]string, 0, len(qualifiers))
	for k, v := range qualifiers {
		if v != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for i, k := range keys {
		if i == 0 {
			b.WriteByte('?')
		} else {
			b.WriteByte('&')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(url.QueryEscape(qualifiers[k]))
	}
	return b.String()
}

// GoPURL builds a golang purl; module paths keep their slashes.
func GoPURL(module, version string) string {
	parts := strings.Split(module, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	s := "pkg:golang/" + strings.Join(parts, "/")
	if version != "" {
		s += "@" + url.PathEscape(version)
	}
	return s
}

// GoStdlibVersion turns "go1.22.1 X:foo" into "1.22.1".
func GoStdlibVersion(goVersion string) string {
	v := strings.TrimPrefix(strings.Fields(goVersion + " ")[0], "go")
	if v == "" || !unicode.IsDigit(rune(v[0])) {
		return ""
	}
	return v
}

// ParseDpkgQuery parses dpkg-query lines: package, version, arch, source, source version, status.
func ParseDpkgQuery(out string) []Package {
	var pkgs []Package
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 6 || !strings.HasPrefix(strings.TrimSpace(f[5]), "ii") {
			continue
		}
		p := Package{Name: f[0], Version: f[1], Arch: f[2], Source: f[3], SourceVersion: f[4]}
		if p.Source == "" {
			p.Source = p.Name
		}
		if i := strings.Index(p.Source, " ("); i > 0 {
			p.Source = p.Source[:i]
		}
		if p.SourceVersion == "" {
			p.SourceVersion = p.Version
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

var aptUpgradableRe = regexp.MustCompile(`^([^/\s]+)/\S+\s+(\S+)\s+\S+\s+\[upgradable from:\s*([^\]]+)\]`)

// AptUpgradable is one row of `apt list --upgradable`.
type AptUpgradable struct {
	Name      string
	Candidate string
	Installed string
}

// ParseAptUpgradable parses `apt list --upgradable` output.
func ParseAptUpgradable(out string) []AptUpgradable {
	var res []AptUpgradable
	for _, line := range strings.Split(out, "\n") {
		m := aptUpgradableRe.FindStringSubmatch(strings.TrimSpace(line))
		if m != nil {
			res = append(res, AptUpgradable{Name: m[1], Candidate: m[2], Installed: strings.TrimSpace(m[3])})
		}
	}
	return res
}

var (
	changelogHeaderRe = regexp.MustCompile(`^(\S+) \(([^)]+)\) `)
	cveRe             = regexp.MustCompile(`\bCVE-\d{4}-\d{4,7}\b`)
)

// ChangelogCVEs returns the CVE ids in Debian changelog entries newer than installed.
// If installed never appears, only the newest entry is used so old history is not claimed.
func ChangelogCVEs(changelog, installed string) []string {
	type entry struct {
		version string
		cves    []string
	}
	var entries []entry
	for _, line := range strings.Split(changelog, "\n") {
		if m := changelogHeaderRe.FindStringSubmatch(line); m != nil {
			entries = append(entries, entry{version: m[2]})
			continue
		}
		if len(entries) > 0 {
			entries[len(entries)-1].cves = append(entries[len(entries)-1].cves, cveRe.FindAllString(line, -1)...)
		}
	}
	stop := -1
	for i, e := range entries {
		if e.version == installed {
			stop = i
			break
		}
	}
	if stop < 0 {
		stop = min(1, len(entries))
	}
	seen := map[string]bool{}
	cves := []string{}
	for _, e := range entries[:stop] {
		for _, c := range e.cves {
			if !seen[c] {
				seen[c] = true
				cves = append(cves, c)
			}
		}
	}
	sort.Strings(cves)
	return cves
}

// SplitNEVRA splits "name-[epoch:]version-release.arch" into name and [epoch:]version-release.
func SplitNEVRA(nevra string) (name, evr string) {
	s := nevra
	if i := strings.LastIndexByte(s, '.'); i > 0 {
		s = s[:i]
	}
	r := strings.LastIndexByte(s, '-')
	if r <= 0 {
		return s, ""
	}
	v := strings.LastIndexByte(s[:r], '-')
	if v <= 0 {
		return s, ""
	}
	return s[:v], s[v+1:]
}

// ParseDnfUpdateinfoCVEs parses `dnf updateinfo list --updates --cves` into pending fixes per package.
func ParseDnfUpdateinfoCVEs(out string) []PendingFix {
	byPkg := map[string]*PendingFix{}
	var order []string
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || !cveRe.MatchString(f[0]) {
			continue
		}
		name, evr := SplitNEVRA(f[len(f)-1])
		pf := byPkg[name]
		if pf == nil {
			pf = &PendingFix{Package: name, CandidateVersion: evr, Source: "updateinfo"}
			byPkg[name] = pf
			order = append(order, name)
		}
		if !contains(pf.CVEs, f[0]) {
			pf.CVEs = append(pf.CVEs, f[0])
		}
	}
	res := make([]PendingFix, 0, len(order))
	for _, n := range order {
		sort.Strings(byPkg[n].CVEs)
		res = append(res, *byPkg[n])
	}
	return res
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// ShadowPasswordState derives locked|set|empty|none from a shadow password field without exposing it.
func ShadowPasswordState(field string) string {
	switch {
	case field == "":
		return "empty"
	case strings.HasPrefix(field, "!"):
		return "locked"
	case strings.HasPrefix(field, "*") || field == "x":
		return "none"
	default:
		return "set"
	}
}

// ParseSS parses `ss -H -tulnp` output.
func ParseSS(out string) []Listener {
	var res []Listener
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		proto := f[0]
		if proto != "tcp" && proto != "udp" {
			continue
		}
		state := f[1]
		if proto == "tcp" && state != "LISTEN" {
			continue
		}
		if proto == "udp" && state != "UNCONN" {
			continue
		}
		addr, port, ok := splitHostPort(f[4])
		if !ok {
			continue
		}
		l := Listener{Proto: proto, Address: addr, Port: port, Public: !isLoopback(addr)}
		if len(f) >= 7 {
			l.Process, l.PID = parseSSUsers(strings.Join(f[6:], " "))
		}
		res = append(res, l)
	}
	return res
}

var ssUsersRe = regexp.MustCompile(`\(\("([^"]+)",pid=(\d+)`)

func parseSSUsers(s string) (string, int) {
	m := ssUsersRe.FindStringSubmatch(s)
	if m == nil {
		return "", 0
	}
	pid, _ := strconv.Atoi(m[2])
	return m[1], pid
}

func splitHostPort(s string) (string, int, bool) {
	i := strings.LastIndexByte(s, ':')
	if i < 0 {
		return "", 0, false
	}
	port, err := strconv.Atoi(s[i+1:])
	if err != nil {
		return "", 0, false
	}
	host := strings.Trim(s[:i], "[]")
	if j := strings.IndexByte(host, '%'); j >= 0 {
		host = host[:j]
	}
	if host == "*" || host == "" {
		host = "0.0.0.0"
	}
	return host, port, true
}

func isLoopback(addr string) bool {
	if addr == "localhost" {
		return true
	}
	ip := net.ParseIP(addr)
	return ip != nil && ip.IsLoopback()
}

// ParseUFWStatus parses `ufw status verbose`.
func ParseUFWStatus(out string) Firewall {
	fw := Firewall{Backend: "ufw", DefaultInbound: "unknown", Rules: []FirewallRule{}}
	inRules := false
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "Status:"):
			fw.Active = strings.TrimSpace(strings.TrimPrefix(t, "Status:")) == "active"
		case strings.HasPrefix(t, "Default:"):
			for _, part := range strings.Split(strings.TrimPrefix(t, "Default:"), ",") {
				part = strings.TrimSpace(part)
				if strings.HasSuffix(part, "(incoming)") {
					fw.DefaultInbound = normaliseAction(strings.Fields(part)[0])
				}
			}
		case strings.HasPrefix(t, "--"):
			inRules = true
		case inRules && t != "":
			cols := splitWide(t)
			if len(cols) < 3 {
				continue
			}
			r := FirewallRule{Raw: t, Action: strings.ToLower(strings.Fields(cols[1])[0]), Source: cols[2]}
			if strings.HasPrefix(r.Source, "Anywhere") {
				r.Source = "any"
			}
			r.Port = strings.Fields(cols[0])[0]
			if i := strings.IndexByte(r.Port, '/'); i >= 0 {
				r.Port = r.Port[:i]
			}
			fw.Rules = append(fw.Rules, r)
		}
	}
	return fw
}

var wideSep = regexp.MustCompile(`\s{2,}`)

func splitWide(s string) []string { return wideSep.Split(s, -1) }

func normaliseAction(a string) string {
	switch strings.ToLower(a) {
	case "deny", "drop", "reject":
		return "deny"
	case "allow", "accept":
		return "allow"
	}
	return "unknown"
}

var (
	iptPolicyRe = regexp.MustCompile(`^-P INPUT (\S+)`)
	iptDportRe  = regexp.MustCompile(`--dports? (\S+)`)
	iptJumpRe   = regexp.MustCompile(`-j (\S+)`)
	iptSrcRe    = regexp.MustCompile(`-s (\S+)`)
)

// ParseIptables parses `iptables -S INPUT`.
func ParseIptables(out string) Firewall {
	fw := Firewall{Backend: "iptables", DefaultInbound: "unknown", Rules: []FirewallRule{}}
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		if m := iptPolicyRe.FindStringSubmatch(t); m != nil {
			fw.DefaultInbound = normaliseAction(m[1])
			if fw.DefaultInbound == "deny" {
				fw.Active = true
			}
			continue
		}
		if !strings.HasPrefix(t, "-A INPUT") {
			continue
		}
		r := FirewallRule{Raw: t, Source: "any"}
		if m := iptDportRe.FindStringSubmatch(t); m != nil {
			r.Port = m[1]
		}
		if m := iptJumpRe.FindStringSubmatch(t); m != nil {
			r.Action = strings.ToLower(m[1])
			if r.Action == "drop" || r.Action == "reject" {
				fw.Active = true
			}
		}
		if m := iptSrcRe.FindStringSubmatch(t); m != nil {
			r.Source = m[1]
		}
		fw.Rules = append(fw.Rules, r)
	}
	return fw
}

var (
	nftHookInputRe = regexp.MustCompile(`hook input .*policy (\w+)`)
	nftDportRe     = regexp.MustCompile(`dport \{?\s*([0-9][0-9, -]*)\}?`)
	nftSaddrRe     = regexp.MustCompile(`saddr (\S+)`)
)

// ParseNftRuleset parses `nft list ruleset`, reading only chains hooked on input.
func ParseNftRuleset(out string) Firewall {
	fw := Firewall{Backend: "nftables", DefaultInbound: "unknown", Rules: []FirewallRule{}}
	inInput := false
	depth := 0
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "chain ") {
			inInput = false
			depth = 0
		}
		if m := nftHookInputRe.FindStringSubmatch(t); m != nil {
			inInput = true
			fw.Active = true
			fw.DefaultInbound = normaliseAction(m[1])
			continue
		}
		depth += strings.Count(t, "{") - strings.Count(t, "}")
		if !inInput || t == "" || strings.HasPrefix(t, "}") {
			continue
		}
		var action string
		for _, a := range []string{"accept", "drop", "reject"} {
			if strings.HasSuffix(t, a) || strings.Contains(t, " "+a+" ") {
				action = a
				break
			}
		}
		if action == "" {
			continue
		}
		r := FirewallRule{Raw: t, Action: action, Source: "any"}
		if m := nftDportRe.FindStringSubmatch(t); m != nil {
			r.Port = strings.TrimSpace(m[1])
		}
		if m := nftSaddrRe.FindStringSubmatch(t); m != nil {
			r.Source = m[1]
		}
		fw.Rules = append(fw.Rules, r)
	}
	return fw
}

// ParseFirewalldListAll parses `firewall-cmd --list-all` for the default zone.
func ParseFirewalldListAll(out string) Firewall {
	fw := Firewall{Backend: "firewalld", Active: true, DefaultInbound: "deny", Rules: []FirewallRule{}}
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "target":
			if strings.EqualFold(v, "ACCEPT") {
				fw.DefaultInbound = "allow"
			}
		case "services":
			for _, s := range strings.Fields(v) {
				fw.Rules = append(fw.Rules, FirewallRule{Raw: "service " + s, Port: s, Action: "allow", Source: "any"})
			}
		case "ports":
			for _, p := range strings.Fields(v) {
				port := p
				if i := strings.IndexByte(port, '/'); i >= 0 {
					port = port[:i]
				}
				fw.Rules = append(fw.Rules, FirewallRule{Raw: "port " + p, Port: port, Action: "allow", Source: "any"})
			}
		}
	}
	return fw
}

var (
	lastlogDateRe = regexp.MustCompile(`[A-Z][a-z]{2} [A-Z][a-z]{2} [ \d]\d \d{2}:\d{2}:\d{2} [+-]\d{4} \d{4}`)
	lastDateRe    = regexp.MustCompile(`[A-Z][a-z]{2} [A-Z][a-z]{2} [ \d]\d \d{2}:\d{2}:\d{2} \d{4}`)
)

// ParseLastlog maps user to last login (RFC3339) from `lastlog` output; never-logged-in users are absent.
func ParseLastlog(out string) map[string]string {
	res := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] == "Username" {
			continue
		}
		m := lastlogDateRe.FindString(line)
		if m == "" {
			continue
		}
		if t, err := time.Parse("Mon Jan _2 15:04:05 -0700 2006", strings.Join(strings.Fields(m), " ")); err == nil {
			res[f[0]] = t.UTC().Format(time.RFC3339)
		} else if t, err := time.Parse("Mon Jan 2 15:04:05 -0700 2006", strings.Join(strings.Fields(m), " ")); err == nil {
			res[f[0]] = t.UTC().Format(time.RFC3339)
		}
	}
	return res
}

// ParseLast maps user to their newest login from `last -F -w` output, which lists newest first.
func ParseLast(out string, loc *time.Location) map[string]string {
	res := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] == "reboot" || f[0] == "wtmp" || f[0] == "btmp" {
			continue
		}
		if _, ok := res[f[0]]; ok {
			continue
		}
		m := lastDateRe.FindString(line)
		if m == "" {
			continue
		}
		if t, err := time.ParseInLocation("Mon Jan 2 15:04:05 2006", strings.Join(strings.Fields(m), " "), loc); err == nil {
			res[f[0]] = t.UTC().Format(time.RFC3339)
		}
	}
	return res
}

// ParseSudoersUsers returns user names granted rules directly in sudoers content.
func ParseSudoersUsers(content string) []string {
	var users []string
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		t := strings.TrimSpace(sc.Text())
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "%") || strings.HasPrefix(t, "Defaults") ||
			strings.HasPrefix(t, "@") || strings.Contains(t, "_Alias") {
			continue
		}
		f := strings.Fields(t)
		if len(f) >= 2 && strings.Contains(t, "=") {
			users = append(users, f[0])
		}
	}
	return users
}

// CompareKernel orders kernel release strings by their numeric runs.
func CompareKernel(a, b string) int {
	na, nb := numericRuns(a), numericRuns(b)
	for i := 0; i < len(na) && i < len(nb); i++ {
		if na[i] != nb[i] {
			if na[i] < nb[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(na) < len(nb):
		return -1
	case len(na) > len(nb):
		return 1
	}
	return strings.Compare(a, b)
}

var digitsRe = regexp.MustCompile(`\d+`)

func numericRuns(s string) []int {
	var out []int
	for _, d := range digitsRe.FindAllString(s, -1) {
		n, _ := strconv.Atoi(d)
		out = append(out, n)
	}
	return out
}

// ParseProcNet parses /proc/net/{tcp,udp}[6] into listeners, resolving owners through socket inodes.
func ParseProcNet(content, proto string, inodePID map[string]int) []Listener {
	var res []Listener
	for _, line := range strings.Split(content, "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || f[0] == "sl" {
			continue
		}
		if (proto == "tcp" && f[3] != "0A") || (proto == "udp" && f[3] != "07") {
			continue
		}
		hostHex, portHex, ok := strings.Cut(f[1], ":")
		if !ok {
			continue
		}
		port, err := strconv.ParseInt(portHex, 16, 32)
		if err != nil {
			continue
		}
		ip := procNetIP(hostHex)
		if ip == nil {
			continue
		}
		addr := ip.String()
		if ip.IsUnspecified() {
			addr = "0.0.0.0"
			if len(hostHex) == 32 {
				addr = "::"
			}
		}
		res = append(res, Listener{Proto: proto, Address: addr, Port: int(port), PID: inodePID[f[9]], Public: !ip.IsLoopback()})
	}
	return res
}

func procNetIP(h string) net.IP {
	if len(h) != 8 && len(h) != 32 {
		return nil
	}
	ip := make(net.IP, len(h)/2)
	for w := 0; w < len(h)/8; w++ {
		for b := 0; b < 4; b++ {
			v, err := strconv.ParseUint(h[w*8+(3-b)*2:w*8+(3-b)*2+2], 16, 8)
			if err != nil {
				return nil
			}
			ip[w*4+b] = byte(v)
		}
	}
	return ip
}
