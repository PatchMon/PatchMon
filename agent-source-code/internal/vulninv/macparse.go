package vulninv

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// AppBundle is the identity of one macOS application bundle.
type AppBundle struct {
	ID      string
	Name    string
	Version string
}

// ParseAppInfo reads the bundle id and version from a decoded Info.plist; name is the bundle's folder name.
func ParseAppInfo(v any, name string) (AppBundle, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return AppBundle{}, false
	}
	str := func(k string) string {
		s, _ := m[k].(string)
		return strings.TrimSpace(s)
	}
	a := AppBundle{ID: str("CFBundleIdentifier"), Name: name, Version: str("CFBundleShortVersionString")}
	if a.Version == "" {
		a.Version = str("CFBundleVersion")
	}
	if a.Name == "" {
		a.Name = str("CFBundleName")
	}
	return a, a.ID != "" && a.Version != ""
}

// ParseLsof parses `lsof -nP -iTCP -sTCP:LISTEN -iUDP -FpcPtn`; connected UDP sockets and unbound ports are skipped.
func ParseLsof(out string) []Listener {
	var res []Listener
	pid, cmd, proto, fam := 0, "", "", ""
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		val := line[1:]
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(val)
			cmd = ""
		case 'c':
			cmd = val
		case 'f':
			proto, fam = "", ""
		case 't':
			fam = val
		case 'P':
			proto = strings.ToLower(val)
		case 'n':
			if (proto != "tcp" && proto != "udp") || strings.Contains(val, "->") {
				continue
			}
			addr, port, ok := splitHostPort(val)
			if !ok || port == 0 {
				continue
			}
			if fam == "IPv6" && addr == "0.0.0.0" {
				addr = "::"
			}
			res = append(res, Listener{Proto: proto, Address: addr, Port: port, Process: cmd, PID: pid, Public: !isLoopback(addr)})
		}
	}
	return res
}

// ParsePsComm maps pid to executable path from `ps -axo pid=,comm=`.
func ParsePsComm(out string) map[int]string {
	res := map[int]string{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		res[pid] = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), f[0]))
	}
	return res
}

var alfAppRe = regexp.MustCompile(`^\s*\d+\s*:\s*(\S.*?)\s*$`)

// ParseSocketFilterFW parses the macOS application firewall's global settings and `--listapps` output.
func ParseSocketFilterFW(global, apps string) Firewall {
	fw := Firewall{Backend: "socketfilterfw", DefaultInbound: "unknown", Rules: []FirewallRule{}}
	g := strings.ToLower(global)
	fw.Active = strings.Contains(g, "firewall is enabled") || strings.Contains(g, "(state = 1)") || strings.Contains(g, "(state = 2)")
	blockAll := strings.Contains(g, "block all state set to enabled") || strings.Contains(g, "(state = 2)")
	switch {
	case !fw.Active:
	case blockAll:
		fw.DefaultInbound = "deny"
	default:
		fw.DefaultInbound = "prompt"
	}
	onOff := func(b bool) string {
		if b {
			return "on"
		}
		return "off"
	}
	for _, s := range []struct{ key, label string }{
		{"stealth mode is ", "stealth mode"},
		{"block all state set to ", "block all incoming connections"},
		{"built-in signed software ", "automatically allow built-in signed software"},
		{"downloaded signed software ", "automatically allow downloaded signed software"},
	} {
		i := strings.Index(g, s.key)
		if i < 0 {
			continue
		}
		rest := g[i+len(s.key):]
		fw.Rules = append(fw.Rules, FirewallRule{Raw: s.label + ": " + onOff(strings.HasPrefix(rest, "on") || strings.HasPrefix(rest, "enabled"))})
	}
	path := ""
	for _, line := range strings.Split(apps, "\n") {
		if m := alfAppRe.FindStringSubmatch(line); m != nil {
			path = m[1]
			continue
		}
		t := strings.ToLower(strings.TrimSpace(line))
		if path == "" || !strings.HasPrefix(t, "(") {
			continue
		}
		action := ""
		switch {
		case strings.HasPrefix(t, "(allow"):
			action = "allow"
		case strings.HasPrefix(t, "(block"):
			action = "block"
		}
		fw.Rules = append(fw.Rules, FirewallRule{Raw: path, Action: action})
		path = ""
	}
	return fw
}

// ParsePfInfo reads the status line of `pfctl -s info`.
func ParsePfInfo(out string) (enabled, ok bool) {
	for _, line := range strings.Split(out, "\n") {
		if v, found := strings.CutPrefix(strings.TrimSpace(line), "Status:"); found {
			return strings.HasPrefix(strings.TrimSpace(v), "Enabled"), true
		}
	}
	return false, false
}

// DirUser is one local account from Directory Services.
type DirUser struct {
	Name  string
	UID   int
	GID   int
	Shell string
	Home  string
	Auth  []string
}

func dsValues(m map[string]any, attr string) []string {
	arr, _ := m["dsAttrTypeStandard:"+attr].([]any)
	out := make([]string, 0, len(arr))
	for _, v := range arr {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func dsFirst(m map[string]any, attr string) string {
	if v := dsValues(m, attr); len(v) > 0 {
		return v[0]
	}
	return ""
}

// ParseDsclUsers reads `dscl -plist . -readall /Users ...` decoded from its plist.
func ParseDsclUsers(v any) []DirUser {
	arr, _ := v.([]any)
	var out []DirUser
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		uid, err := strconv.Atoi(dsFirst(m, "UniqueID"))
		name := dsFirst(m, "RecordName")
		if err != nil || name == "" {
			continue
		}
		gid, _ := strconv.Atoi(dsFirst(m, "PrimaryGroupID"))
		out = append(out, DirUser{Name: name, UID: uid, GID: gid, Shell: dsFirst(m, "UserShell"), Home: dsFirst(m, "NFSHomeDirectory"), Auth: dsValues(m, "AuthenticationAuthority")})
	}
	return out
}

// ParseDsclGroupMembers reads GroupMembership from `dscl -plist . -read /Groups/<name> GroupMembership`.
func ParseDsclGroupMembers(v any) []string {
	m, _ := v.(map[string]any)
	return dsValues(m, "GroupMembership")
}

// MacPasswordState derives the password state from AuthenticationAuthority without reading any hash.
func MacPasswordState(auth []string) string {
	all := strings.Join(auth, " ")
	switch {
	case len(auth) == 0:
		return "none"
	case strings.Contains(all, ";DisabledUser;"):
		return "locked"
	case strings.Contains(all, ";ShadowHash;"), strings.Contains(all, ";LocalCachedUser;"):
		return "set"
	default:
		return "unknown"
	}
}

var macLastDateRe = regexp.MustCompile(`(?:Mon|Tue|Wed|Thu|Fri|Sat|Sun) ([A-Z][a-z]{2})\s+(\d{1,2}) (\d{4}) (\d{2}:\d{2})`)

// ParseMacLast maps user to their newest login from macOS `last -y` output, which lists newest first.
func ParseMacLast(out string, loc *time.Location) map[string]string {
	res := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] == "reboot" || f[0] == "shutdown" || f[0] == "wtmp" {
			continue
		}
		if _, ok := res[f[0]]; ok {
			continue
		}
		m := macLastDateRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if t, err := time.ParseInLocation("Jan 2 2006 15:04", m[1]+" "+m[2]+" "+m[3]+" "+m[4], loc); err == nil {
			res[f[0]] = t.UTC().Format(time.RFC3339)
		}
	}
	return res
}

var brewRevisionRe = regexp.MustCompile(`_\d+$`)

// BrewVersion drops the Homebrew packaging revision (8.4.26_1 is upstream 8.4.26).
func BrewVersion(v string) string {
	return brewRevisionRe.ReplaceAllString(strings.TrimSpace(v), "")
}

// FirefoxESR reports an ESR build from its Contents/Resources/platform.ini, whose source repository is releases/mozilla-esrNNN.
func FirefoxESR(platformINI string) bool {
	for _, line := range strings.Split(platformINI, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "SourceRepository="); ok {
			return strings.Contains(v, "/mozilla-esr")
		}
	}
	return false
}
