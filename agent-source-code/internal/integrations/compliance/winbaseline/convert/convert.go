// Package convert turns Microsoft's published Windows Server baselines into the agent's rule files.
package convert

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"patchmon-agent/internal/integrations/compliance/winbaseline"
)

var (
	brRe       = regexp.MustCompile(`\s*<br\s*/?>\s*`)
	idRe       = regexp.MustCompile(`\((CCE-\d+-\d+|AZ-WIN-\d+)\)`)
	ensureRe   = regexp.MustCompile(`^Ensure '(.+?)' is set to .*$`)
	cellSplit  = regexp.MustCompile(`([^\\])\|`)
	slugRe     = regexp.MustCompile(`[^A-Za-z0-9]+`)
	severities = map[string]string{"Critical": "high", "Important": "medium", "Warning": "medium", "Informational": "low"}
)

type row struct {
	name, detail, severity, expected string
}

func parseRows(md string, severityCol, expectedCol int) ([]row, error) {
	var out []row
	lines := strings.Split(md, "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		heading := i+1 < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i+1]), "|---")
		if !strings.HasPrefix(line, "|") || strings.HasPrefix(line, "|---") || heading {
			continue
		}
		cells := strings.Split(cellSplit.ReplaceAllString(strings.Trim(line, "|"), "$1\x00"), "\x00")
		if len(cells) != 4 {
			return nil, fmt.Errorf("expected 4 columns, got %d: %.80s", len(cells), line)
		}
		r := row{name: strings.TrimSpace(cells[0]), detail: cells[1], severity: strings.TrimSpace(cells[severityCol]), expected: strings.TrimSpace(cells[expectedCol])}
		if _, ok := severities[r.severity]; !ok {
			return nil, fmt.Errorf("%s: unknown severity %q", r.name, r.severity)
		}
		out = append(out, r)
	}
	if len(out) == 0 {
		return nil, errors.New("no rules found in the table")
	}
	return out, nil
}

func ruleID(name, fallback string) string {
	if m := idRe.FindStringSubmatch(name); m != nil {
		return m[1]
	}
	return strings.Trim(slugRe.ReplaceAllString(fallback, "-"), "-")
}

func cleanTitle(s string) string {
	s = strings.TrimSpace(s)
	if m := ensureRe.FindStringSubmatch(s); m != nil {
		s = m[1]
	}
	return s
}

func section(c winbaseline.Check) string {
	switch c.Kind {
	case winbaseline.KindAudit:
		return "Audit policy"
	case winbaseline.KindRight:
		return "User rights"
	case winbaseline.KindAccount:
		return "Accounts and passwords"
	}
	k := strings.ToLower(c.Key)
	has := func(parts ...string) bool {
		return slices.ContainsFunc(parts, func(p string) bool { return strings.Contains(k, p) })
	}
	switch {
	case has("windowsfirewall"):
		return "Windows Firewall"
	case has("windows defender", "microsoft antimalware"):
		return "Microsoft Defender"
	case has("terminal server", "terminal services"):
		return "Remote Desktop"
	case has("lanman", "mrxsmb"):
		return "File sharing (SMB)"
	case has(`\lsa`, "netlogon", `services\ldap`, `services\ntds`, "kerberos"):
		return "Sign-in and network security"
	case has("deviceguard"):
		return "Hardware protection"
	case has(`windows\eventlog`):
		return "Event log"
	case has("schannel", "cryptography"):
		return "Encryption"
	}
	return "Windows settings"
}

func registryKey(s string) (string, error) {
	s = strings.ReplaceAll(strings.TrimSpace(s), `\\`, `\`)
	for _, p := range []string{`HKLM:\`, `HKEY_LOCAL_MACHINE\`} {
		if len(s) > len(p) && strings.EqualFold(s[:len(p)], p) {
			return strings.Trim(s[len(p):], `\`), nil
		}
	}
	return "", fmt.Errorf("registry key outside HKLM: %q", s)
}

func finish(source string, osYear int, rules []winbaseline.Rule) (*winbaseline.Bundle, error) {
	sort.Slice(rules, func(i, j int) bool {
		if rules[i].Section != rules[j].Section {
			return rules[i].Section < rules[j].Section
		}
		return rules[i].ID < rules[j].ID
	})
	seen := map[string]bool{}
	for _, r := range rules {
		if seen[r.ID] {
			return nil, fmt.Errorf("duplicate rule id %s", r.ID)
		}
		seen[r.ID] = true
		if err := r.Check.Validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", r.ID, err)
		}
		if len(r.Expect) == 0 {
			return nil, fmt.Errorf("%s: applies to no role", r.ID)
		}
	}
	return &winbaseline.Bundle{Source: source, OS: osYear, Rules: rules}, nil
}

// SameSeverity gives rules that several versions share the severity of the newest one, because the
// server keeps one severity per rule.
func SameSeverity(newest *winbaseline.Bundle, older ...*winbaseline.Bundle) {
	by := map[string]string{}
	for _, r := range newest.Rules {
		by[r.ID] = r.Severity
	}
	for _, b := range older {
		for i, r := range b.Rules {
			if s, ok := by[r.ID]; ok {
				b.Rules[i].Severity = s
			}
		}
	}
}

func eq(v string) winbaseline.Expr {
	return winbaseline.Expr{Op: winbaseline.OpEqual, Values: []string{v}}
}

func set(op string, v []string) winbaseline.Expr { return winbaseline.Expr{Op: op, Values: v} }

func anyOf(args ...winbaseline.Expr) winbaseline.Expr {
	return winbaseline.Expr{Op: winbaseline.OpAny, Args: args}
}

func between(lo, hi *int64) winbaseline.Expr {
	return winbaseline.Expr{Op: winbaseline.OpRange, Min: lo, Max: hi}
}

func ptr(n int64) *int64 { return &n }

// The names Windows itself gives the account. Every language not listed uses the English one:
// https://learn.microsoft.com/en-us/archive/technet-wiki/13813.localized-names-for-administrator-account-in-windows
var administratorNames = []string{"Administrator", "Administrateur", "Administrador", "Administrat\u00f6r", "J\u00e4rjestelm\u00e4nvalvoja", "Rendszergazda", "\u0410\u0434\u043c\u0438\u043d\u0438\u0441\u0442\u0440\u0430\u0442\u043e\u0440"}

func renamed(c winbaseline.Check, e winbaseline.Expr) winbaseline.Expr {
	if c.Kind != winbaseline.KindAccount || c.Key != winbaseline.AccountAdminName {
		return e
	}
	names := make([]winbaseline.Expr, len(administratorNames))
	for i, n := range administratorNames {
		names[i] = eq(n)
	}
	return winbaseline.Expr{Op: winbaseline.OpNot, Args: []winbaseline.Expr{anyOf(names...)}}
}

func binaryHex(s string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return "", err
	}
	if _, err := hex.DecodeString(string(raw)); err != nil {
		return "", err
	}
	return strings.ToLower(string(raw)), nil
}

func trimSIDs(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s = strings.TrimPrefix(strings.TrimSpace(s), "*"); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parseInt(s string) (int64, error) {
	return strconv.ParseInt(strings.ReplaceAll(strings.TrimSpace(s), ",", ""), 10, 64)
}
