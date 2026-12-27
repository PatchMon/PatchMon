package convert

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"patchmon-agent/internal/integrations/compliance/winbaseline"

	"go.yaml.in/yaml/v3"
)

type manifest struct {
	Resources []resource `yaml:"resources"`
}

type resource struct {
	Name       string `yaml:"name"`
	Type       string `yaml:"type"`
	Properties struct {
		KeyPath     string    `yaml:"keyPath"`
		ValueName   string    `yaml:"valueName"`
		ValueType   string    `yaml:"valueType"`
		Subcategory string    `yaml:"subcategory"`
		Name        string    `yaml:"name"`
		Value       yaml.Node `yaml:"value"`
	} `yaml:"properties"`
}

var (
	subRe    = regexp.MustCompile(`<br\s*/?><sub>\((\w+)\)</sub>\s*$`)
	unescape = strings.NewReplacer(`\=`, "=", `\>`, ">", `\<`, "<", `\!`, "!", `\|`, "|", `\*`, "*", `\_`, "_")
	aliases  = map[string]string{"Increase scheduling priority - WS2016 and below": "Increase scheduling priority"}
	unlisted = map[string]row{
		"Windows Server must be configured to use FIPS-compliant algorithms for encryption, hashing, and signing. (STE)": {severity: "Important", expected: "= 1"},
	}
	// Rows the table gives for these versions although no manifest has them.
	leftOut = map[string][]int{
		"Enable RPC Endpoint Mapper Client Authentication":                                                         {2016, 2019, 2022},
		"Accounts: Block Microsoft accounts":                                                                       {2019, 2022},
		"Network Security: Allow PKU2U authentication requests to this computer to use online identities":          {2019, 2022},
		"Windows Server must be configured to use FIPS-compliant algorithms for encryption, hashing, and signing.": {2016, 2019, 2022},
	}
	// Hardware rows, for which the table names no version.
	hardware = map[string]bool{
		"Enable boot DMA protection": true, "Enable hypervisor enforced code integrity": true, "Enable secure boot": true,
		"Enable system guard": true, "Enable virtualization based security": true, "Set TPM version": true,
	}
	osRe     = regexp.MustCompile(`\*\*OS\*\*: (.*?)<br`)
	auditSet = map[string]int64{"No Auditing": 0, "Success": 1, "Failure": 2, "Success and Failure": 3}
)

func parseManifest(data []byte) ([]resource, error) {
	var m manifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if len(m.Resources) == 0 {
		return nil, fmt.Errorf("manifest has no resources")
	}
	return m.Resources, nil
}

func (r resource) check() (winbaseline.Check, error) {
	switch r.Type {
	case "Microsoft.Windows/Registry":
		key, err := registryKey(r.Properties.KeyPath)
		if err != nil {
			return winbaseline.Check{}, err
		}
		return winbaseline.Check{Kind: winbaseline.KindRegistry, Key: key, Value: strings.ReplaceAll(r.Properties.ValueName, `\\`, `\`), Type: r.Properties.ValueType}, nil
	case "Microsoft.Windows/AuditPolicy":
		return winbaseline.Check{Kind: winbaseline.KindAudit, Key: strings.ToUpper(r.Properties.Subcategory)}, nil
	case "Microsoft.Windows/UserRightsAssignment":
		return winbaseline.Check{Kind: winbaseline.KindRight, Key: r.Properties.Name}, nil
	case "Microsoft.Windows/AccountPolicy":
		return winbaseline.Check{Kind: winbaseline.KindAccount, Key: r.Properties.Name}, nil
	}
	return winbaseline.Check{}, fmt.Errorf("unknown resource type %q", r.Type)
}

func (r resource) list() []string {
	var out []string
	for _, n := range r.Properties.Value.Content {
		if n.Value != "" {
			out = append(out, strings.ReplaceAll(n.Value, `\\`, `\`))
		}
	}
	return out
}

// Names returns the audit subcategory or user right behind each setting name.
func Names(manifests ...[]byte) (map[string]winbaseline.Check, error) {
	out := map[string]winbaseline.Check{}
	for _, data := range manifests {
		rs, err := parseManifest(data)
		if err != nil {
			return nil, err
		}
		for _, r := range rs {
			c, err := r.check()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", r.Name, err)
			}
			if c.Kind != winbaseline.KindAudit && c.Kind != winbaseline.KindRight {
				continue
			}
			if old, ok := out[r.Name]; ok && old != c {
				return nil, fmt.Errorf("%s: two different settings", r.Name)
			}
			out[r.Name] = c
		}
	}
	return out, nil
}

// Older converts the manifests of one server version before 2025, one per role, using the
// table for the operator and severity.
func Older(osYear int, md, source string, byRole map[string][]byte) (*winbaseline.Bundle, error) {
	rows, err := parseRows(md, 3, 2)
	if err != nil {
		return nil, err
	}
	table := map[string]row{}
	for _, r := range rows {
		name := brRe.Split(r.name, 2)[0]
		if _, dup := table[name]; dup {
			return nil, fmt.Errorf("the table lists %q twice", name)
		}
		table[name] = r
	}
	rules := map[string]*winbaseline.Rule{}
	used := map[string]bool{}
	var order []string
	for _, role := range []string{winbaseline.RoleDomainController, winbaseline.RoleMember, winbaseline.RoleWorkgroup} {
		rs, err := parseManifest(byRole[role])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", role, err)
		}
		for _, res := range rs {
			if name, ok := aliases[res.Name]; ok {
				res.Name = name
			}
			used[res.Name] = true
			tr, ok := table[res.Name]
			if !ok {
				tr, ok = unlisted[res.Name]
			}
			if !ok {
				return nil, fmt.Errorf("%s: not in the table", res.Name)
			}
			c, err := res.check()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", res.Name, err)
			}
			e, err := res.expect(tr, c)
			if err != nil {
				return nil, fmt.Errorf("%s (%s): %w", res.Name, role, err)
			}
			title := cleanTitle(res.Name)
			id := ruleID(tr.name, title)
			if have, ok := rules[id]; ok {
				if have.Check != c {
					return nil, fmt.Errorf("%s: id %s is used for two settings", res.Name, id)
				}
				have.Expect[role] = e
				continue
			}
			rules[id] = &winbaseline.Rule{ID: id, Title: title, Section: section(c), Severity: severities[tr.severity], Check: c, Expect: map[string]winbaseline.Expr{role: e}}
			order = append(order, id)
		}
	}
	for name, tr := range table {
		m := osRe.FindStringSubmatch(tr.detail)
		if m == nil && !used[name] && !hardware[name] {
			return nil, fmt.Errorf("%s: the table names no version", name)
		}
		if m != nil && strings.Contains(m[1], fmt.Sprintf("WS%d", osYear)) && !used[name] && !slices.Contains(leftOut[name], osYear) {
			return nil, fmt.Errorf("%s: in the table but in no manifest", name)
		}
	}
	out := make([]winbaseline.Rule, 0, len(order))
	for _, id := range order {
		out = append(out, *rules[id])
	}
	return finish(source, osYear, out)
}

func (r resource) expect(t row, c winbaseline.Check) (winbaseline.Expr, error) {
	text := strings.TrimSpace(unescape.Replace(subRe.ReplaceAllString(t.expected, "")))
	optional := false
	if rest, ok := strings.CutPrefix(text, "Doesn't exist or "); ok {
		optional, text = true, rest
	}
	e, err := r.operator(text, c)
	if err != nil {
		return winbaseline.Expr{}, fmt.Errorf("%w (expected value %q)", err, t.expected)
	}
	if optional {
		e = anyOf(e, winbaseline.Expr{Op: winbaseline.OpMissing})
	}
	if r.Properties.Value.Tag == "!!null" {
		return renamed(c, e), nil
	}
	ok, err := e.Match(r.value(c))
	if err != nil {
		return winbaseline.Expr{}, err
	}
	if !ok {
		return winbaseline.Expr{}, fmt.Errorf("the table wants %q but the manifest sets %q %q", text, r.Properties.Value.Value, r.list())
	}
	return renamed(c, e), nil
}

func (r resource) operator(text string, c winbaseline.Check) (winbaseline.Expr, error) {
	if lo, hi, ok := strings.Cut(strings.TrimPrefix(text, "In "), "-"); ok && strings.HasPrefix(text, "In ") {
		a, errA := parseInt(lo)
		b, errB := parseInt(hi)
		if errA != nil || errB != nil {
			return winbaseline.Expr{}, fmt.Errorf("bad range")
		}
		return between(&a, &b), nil
	}
	op, arg, _ := strings.Cut(text, " ")
	arg = strings.TrimSpace(arg)
	if !slices.Contains([]string{"=", ">=", "<=", "!="}, op) {
		return winbaseline.Expr{}, fmt.Errorf("unknown operator")
	}
	if op == "!=" {
		if arg == "" {
			return winbaseline.Expr{Op: winbaseline.OpNot, Args: []winbaseline.Expr{anyOf(eq(""), winbaseline.Expr{Op: winbaseline.OpMissing})}}, nil
		}
		return winbaseline.Expr{Op: winbaseline.OpNot, Args: []winbaseline.Expr{eq(arg)}}, nil
	}
	switch {
	case c.Kind == winbaseline.KindAudit:
		want, ok := auditSet[arg]
		if !ok || op == "<=" {
			return winbaseline.Expr{}, fmt.Errorf("unknown audit value")
		}
		if op == "=" {
			return eq(fmt.Sprint(want)), nil
		}
		var opts []winbaseline.Expr
		for n := int64(0); n <= 3; n++ {
			if n&want == want {
				opts = append(opts, eq(fmt.Sprint(n)))
			}
		}
		if len(opts) == 1 {
			return opts[0], nil
		}
		return anyOf(opts...), nil
	case c.Kind == winbaseline.KindRight:
		return set(map[string]string{"=": winbaseline.OpSame, ">=": winbaseline.OpAtLeast, "<=": winbaseline.OpAtMost}[op], trimSIDs(r.list())), nil
	case c.Type == "REG_MULTI_SZ":
		if op != "=" {
			return winbaseline.Expr{}, fmt.Errorf("unknown list comparison")
		}
		return set(winbaseline.OpSame, r.list()), nil
	}
	if op == "=" {
		return eq(arg), nil
	}
	n, err := parseInt(arg)
	if err != nil {
		return winbaseline.Expr{}, err
	}
	if op == ">=" {
		return between(&n, nil), nil
	}
	return between(nil, &n), nil
}

func (r resource) value(c winbaseline.Check) winbaseline.Value {
	switch {
	case c.Kind == winbaseline.KindRight:
		return winbaseline.ListValue(trimSIDs(r.list())...)
	case c.Type == "REG_MULTI_SZ":
		return winbaseline.ListValue(r.list()...)
	}
	switch v := strings.ReplaceAll(r.Properties.Value.Value, `\\`, `\`); v {
	case "true":
		return winbaseline.IntValue(1)
	case "false":
		return winbaseline.IntValue(0)
	default:
		if n, err := parseInt(v); err == nil {
			return winbaseline.IntValue(n)
		}
		return winbaseline.TextValue(v)
	}
}
