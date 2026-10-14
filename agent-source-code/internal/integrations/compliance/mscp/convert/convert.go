// Package convert turns mSCP rule and baseline YAML into the compact bundle
// the agent embeds. It is used by the generator and its tests only.
package convert

import (
	"encoding/base64"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"

	"patchmon-agent/internal/integrations/compliance/mscp"

	"go.yaml.in/yaml/v3"
)

// Options selects what to convert from an extracted mSCP release tree.
type Options struct {
	Source  string
	OSMajor int
}

// Baselines lists the baseline ids carried in a bundle, in profile order.
var Baselines = []string{
	"cis_lvl1", "cis_lvl2",
	"800-53r5_low", "800-53r5_moderate", "800-53r5_high",
	"800-171", "cmmc_lvl1", "cmmc_lvl2", "disa_stig",
}

const (
	legacyRulesDir = "rules"
	v2DataDir      = "src/mscp/data"
	recommended    = "recommended"
	profileFixText = "This is implemented by a Configuration Profile."
)

type baselineYAML struct {
	Title        string `yaml:"title"`
	ParentValues string `yaml:"parent_values"`
	Profile      []struct {
		Section string   `yaml:"section"`
		Rules   []string `yaml:"rules"`
	} `yaml:"profile"`
}

// Convert reads an extracted mSCP release (either the per-OS-branch layout
// or the mSCP 2.0 layout) and returns the bundle for opts.OSMajor.
func Convert(fsys fs.FS, opts Options) (*mscp.Bundle, error) {
	if _, err := fs.Stat(fsys, path.Join(v2DataDir, "rules")); err == nil {
		return convertV2(fsys, opts)
	}
	if _, err := fs.Stat(fsys, "VERSION.yaml"); err == nil {
		return convertLegacy(fsys, opts)
	}
	return nil, fmt.Errorf("unrecognised mSCP layout")
}

func readYAML(fsys fs.FS, name string, out any) error {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return err
	}
	if err := yaml.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

type ruleFile struct {
	section string
	data    map[string]any
}

func loadRules(fsys fs.FS, dir string) (map[string]ruleFile, error) {
	rules := map[string]ruleFile{}
	err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || (!strings.HasSuffix(p, ".yaml") && !strings.HasSuffix(p, ".yml")) {
			return nil
		}
		var m map[string]any
		if err := readYAML(fsys, p, &m); err != nil {
			return err
		}
		id, _ := m["id"].(string)
		if id == "" {
			id = strings.TrimSuffix(strings.TrimSuffix(path.Base(p), ".yaml"), ".yml")
		}
		rel := strings.TrimPrefix(p, dir+"/")
		rules[id] = ruleFile{section: strings.SplitN(rel, "/", 2)[0], data: m}
		return nil
	})
	return rules, err
}

func loadBaseline(fsys fs.FS, name, id string) (*mscp.Baseline, error) {
	var by baselineYAML
	if err := readYAML(fsys, name, &by); err != nil {
		return nil, err
	}
	bl := &mscp.Baseline{ID: id, Title: strings.TrimSpace(by.Title), ParentValues: by.ParentValues}
	seen := map[string]bool{}
	for _, sec := range by.Profile {
		for _, r := range sec.Rules {
			if !seen[r] {
				seen[r] = true
				bl.Rules = append(bl.Rules, r)
			}
		}
	}
	return bl, nil
}

type resolved struct {
	title, check, expected, fix, severity, odv string
}

func buildBundle(opts Options, version string, baselines []*mscp.Baseline, rules map[string]ruleFile,
	conv func(id string, rf ruleFile) (mscp.Rule, func(pv string) resolved, bool),
) (*mscp.Bundle, error) {
	b := &mscp.Bundle{Source: opts.Source, Version: version, OSMajor: opts.OSMajor}
	parentValues := map[string][]string{}
	var order []string
	for _, bl := range baselines {
		var kept []string
		for _, id := range bl.Rules {
			if _, ok := rules[id]; !ok {
				continue
			}
			kept = append(kept, id)
			if _, seen := parentValues[id]; !seen {
				order = append(order, id)
			}
			parentValues[id] = appendUnique(parentValues[id], bl.ParentValues)
		}
		bl.Rules = kept
		b.Baselines = append(b.Baselines, *bl)
	}
	sort.Strings(order)
	for _, id := range order {
		rule, resolve, ok := conv(id, rules[id])
		if !ok {
			continue
		}
		def := resolve(recommended)
		applyResolved(&rule, def)
		for _, pv := range parentValues[id] {
			if pv == "" || pv == recommended {
				continue
			}
			r := resolve(pv)
			v := mscp.Variant{}
			if r.title != def.title {
				v.Title = r.title
			}
			if r.check != def.check {
				v.Check = r.check
			}
			if r.expected != def.expected {
				v.Expected = r.expected
			}
			if r.fix != def.fix {
				v.Fix = r.fix
			}
			if r.severity != def.severity {
				v.Severity = r.severity
			}
			if r.odv != def.odv {
				v.ODV = r.odv
			}
			if v != (mscp.Variant{}) {
				if rule.Variants == nil {
					rule.Variants = map[string]mscp.Variant{}
				}
				rule.Variants[pv] = v
			}
		}
		b.Rules = append(b.Rules, rule)
	}
	if len(b.Baselines) == 0 {
		return nil, fmt.Errorf("no supported baselines found for macOS %d", opts.OSMajor)
	}
	return b, nil
}

func applyResolved(r *mscp.Rule, v resolved) {
	r.Title = v.title
	r.Check = v.check
	r.Expected = v.expected
	r.Fix = v.fix
	r.Severity = v.severity
	r.ODV = v.odv
}

func appendUnique(list []string, s string) []string {
	for _, v := range list {
		if v == s {
			return list
		}
	}
	return append(list, s)
}

func convertLegacy(fsys fs.FS, opts Options) (*mscp.Bundle, error) {
	var ver struct {
		Version string `yaml:"version"`
	}
	if err := readYAML(fsys, "VERSION.yaml", &ver); err != nil {
		return nil, err
	}
	rules, err := loadRules(fsys, legacyRulesDir)
	if err != nil {
		return nil, err
	}
	var baselines []*mscp.Baseline
	for _, id := range Baselines {
		name := path.Join("baselines", id+".yaml")
		if id == "disa_stig" {
			name = path.Join("baselines", "DISA-STIG.yaml")
		}
		if _, err := fs.Stat(fsys, name); err != nil {
			continue
		}
		bl, err := loadBaseline(fsys, name, id)
		if err != nil {
			return nil, err
		}
		baselines = append(baselines, bl)
	}
	return buildBundle(opts, ver.Version, baselines, rules, convertLegacyRule)
}

func convertLegacyRule(id string, rf ruleFile) (mscp.Rule, func(string) resolved, bool) {
	m := rf.data
	r := mscp.Rule{
		ID:           id,
		Section:      rf.section,
		Tags:         stringList(m["tags"]),
		Mobileconfig: truthy(m["mobileconfig"]),
	}
	refs, _ := m["references"].(map[string]any)
	r.NIST = filterNA(stringList(refs["800-53r5"]))
	r.STIG = filterNA(stringList(refs["disa_stig"]))
	if cis, ok := refs["cis"].(map[string]any); ok {
		r.CIS = filterNA(stringList(cis["benchmark"]))
	}

	title, _ := m["title"].(string)
	check, _ := m["check"].(string)
	fix, _ := m["fix"].(string)
	resultType, resultVal := firstResult(m["result"])
	odv, hasODV := m["odv"].(map[string]any)
	r.ResultType = resultType
	if resultType == "" {
		check = ""
	}

	resolve := func(pv string) resolved {
		out := resolved{title: title, check: check, fix: fix, severity: severityFor(m["severity"], pv)}
		val := resultVal
		if hasODV {
			o := odvValue(odv, pv, true)
			out.odv = pyStr(o)
			out.title = strings.ReplaceAll(out.title, "$ODV", pyStr(o))
			out.check = strings.ReplaceAll(out.check, "$ODV", pyStr(o))
			out.fix = strings.ReplaceAll(out.fix, "$ODV", pyStr(o))
			if strings.Contains(pyStr(val), "$ODV") {
				val = o
			}
		}
		out.fix = cleanFix(out.fix)
		if resultType != "" {
			out.expected = stringifyResult(resultType, val, true)
		}
		return out
	}
	return r, resolve, true
}

func convertV2(fsys fs.FS, opts Options) (*mscp.Bundle, error) {
	rules, err := loadRules(fsys, path.Join(v2DataDir, "rules"))
	if err != nil {
		return nil, err
	}
	osVer := fmt.Sprintf("%d.0", opts.OSMajor)
	key := fmt.Sprintf("macos_%d", opts.OSMajor)
	supported := map[string]ruleFile{}
	for id, rf := range rules {
		plat, _ := rf.data["platforms"].(map[string]any)
		mac, _ := plat["macOS"].(map[string]any)
		if _, ok := mac[osVer]; ok {
			supported[id] = rf
		}
	}
	var baselines []*mscp.Baseline
	for _, id := range Baselines {
		name := path.Join(v2DataDir, "baselines", "macos", fmt.Sprintf("%s_macos_%s.yaml", id, osVer))
		if _, err := fs.Stat(fsys, name); err != nil {
			continue
		}
		bl, err := loadBaseline(fsys, name, id)
		if err != nil {
			return nil, err
		}
		baselines = append(baselines, bl)
	}
	version := fmt.Sprintf("mSCP %s, macOS %s", opts.Source, osVer)
	return buildBundle(opts, version, baselines, supported, func(id string, rf ruleFile) (mscp.Rule, func(string) resolved, bool) {
		return convertV2Rule(id, rf, osVer, key)
	})
}

func convertV2Rule(id string, rf ruleFile, osVer, key string) (mscp.Rule, func(string) resolved, bool) {
	m := rf.data
	mac := m["platforms"].(map[string]any)["macOS"].(map[string]any)
	verInfo, _ := mac[osVer].(map[string]any)
	r := mscp.Rule{ID: id, Section: rf.section, Tags: stringList(m["tags"])}
	r.Mobileconfig = m["mobileconfig_info"] != nil || verInfo["mobileconfig_info"] != nil

	refs, _ := m["references"].(map[string]any)
	if nist, ok := refs["nist"].(map[string]any); ok {
		r.NIST = filterNA(stringList(nist["800-53r5"]))
	}
	if disa, ok := refs["disa"].(map[string]any); ok {
		r.STIG = filterNA(versioned(disa["disa_stig"], key))
	}
	if cis, ok := refs["cis"].(map[string]any); ok {
		r.CIS = filterNA(versioned(cis["benchmark"], key))
	}

	ei, _ := verInfo["enforcement_info"].(map[string]any)
	if ei == nil {
		ei, _ = mac["enforcement_info"].(map[string]any)
	}
	var check, fix string
	var resultType string
	var resultVal any
	if ei != nil && !r.HasTag("n_a") {
		chk, _ := ei["check"].(map[string]any)
		check, _ = chk["shell"].(string)
		resultType, resultVal = firstResult(chk["result"])
		fx, _ := ei["fix"].(map[string]any)
		fix, _ = fx["shell"].(string)
		if fix == "" {
			fix, _ = fx["additional_info"].(string)
		}
	}
	if fix == "" && r.Mobileconfig {
		fix = profileFixText
	}
	fix = strings.TrimSpace(fix)
	if resultType == "" {
		check = ""
	}
	r.ResultType = resultType

	benchSeverity := map[string]string{}
	if benches, ok := verInfo["benchmarks"].([]any); ok {
		for _, b := range benches {
			bm, _ := b.(map[string]any)
			name, _ := bm["name"].(string)
			if sev, ok := bm["severity"].(string); ok && name != "" {
				benchSeverity[name] = sev
			}
		}
	}
	defaultSeverity := benchSeverity["disa_stig"]
	if defaultSeverity == "" {
		names := make([]string, 0, len(benchSeverity))
		for n := range benchSeverity {
			names = append(names, n)
		}
		sort.Strings(names)
		if len(names) > 0 {
			defaultSeverity = benchSeverity[names[0]]
		}
	}

	title, _ := m["title"].(string)
	odv, hasODV := m["odv"].(map[string]any)
	resolve := func(pv string) resolved {
		out := resolved{title: title, check: check, fix: fix, severity: defaultSeverity}
		if s, ok := benchSeverity[pv]; ok {
			out.severity = s
		}
		val := resultVal
		if hasODV {
			o := odvValue(odv, pv, false)
			out.odv = pyStr(o)
			out.title = replaceODV(out.title, o)
			out.check = replaceODV(out.check, o)
			out.fix = replaceODV(out.fix, o)
			if s, ok := val.(string); ok && strings.Contains(s, "$ODV") {
				if s == "$ODV" {
					val = o
				} else {
					val = strings.ReplaceAll(s, "$ODV", pyStr(o))
				}
			}
		}
		if resultType != "" {
			out.expected = stringifyResult(resultType, val, false)
		}
		return out
	}
	return r, resolve, true
}

func replaceODV(s string, odv any) string {
	return strings.ReplaceAll(s, "$ODV", pyStr(odv))
}

func versioned(v any, key string) []string {
	if m, ok := v.(map[string]any); ok {
		return stringList(m[key])
	}
	return stringList(v)
}

// odvValue mirrors mSCP: the baseline's key, then "custom" (legacy only),
// then "recommended".
func odvValue(odv map[string]any, pv string, allowCustom bool) any {
	if v, ok := odv[pv]; ok && v != nil {
		return v
	}
	if allowCustom {
		if v, ok := odv["custom"]; ok && v != nil {
			return v
		}
	}
	return odv[recommended]
}

func firstResult(v any) (string, any) {
	switch res := v.(type) {
	case map[string]any:
		for _, k := range []string{mscp.ResultExitCode, mscp.ResultInteger, mscp.ResultBoolean, mscp.ResultString, mscp.ResultBase64} {
			if val, ok := res[k]; ok {
				return k, val
			}
		}
	case []any:
		if len(res) > 0 {
			return firstResult(res[0])
		}
	}
	return "", nil
}

// stringifyResult matches mSCP: legacy base64-encodes value+"\n", while
// mSCP 2.0 compares the YAML value verbatim.
func stringifyResult(kind string, v any, legacy bool) string {
	switch kind {
	case mscp.ResultBoolean:
		return strings.ToLower(pyStr(v))
	case mscp.ResultBase64:
		if legacy {
			return base64.StdEncoding.EncodeToString([]byte(pyStr(v) + "\n"))
		}
		return pyStr(v)
	default:
		return pyStr(v)
	}
}

// pyStr formats a YAML scalar the way Python's str() does.
func pyStr(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case string:
		return t
	case bool:
		if t {
			return "True"
		}
		return "False"
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case uint64:
		return strconv.FormatUint(t, 10)
	case float64:
		s := strconv.FormatFloat(t, 'f', -1, 64)
		if !strings.Contains(s, ".") {
			s += ".0"
		}
		return s
	default:
		return fmt.Sprint(t)
	}
}

func severityFor(v any, pv string) string {
	switch s := v.(type) {
	case string:
		return s
	case map[string]any:
		if x, ok := s[pv].(string); ok {
			return x
		}
		if x, ok := s[recommended].(string); ok {
			return x
		}
	}
	return ""
}

func stringList(v any) []string {
	switch t := v.(type) {
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if x == nil {
				continue
			}
			out = append(out, pyStr(x))
		}
		return out
	case string:
		return []string{t}
	case nil:
		return nil
	default:
		return []string{pyStr(t)}
	}
}

func filterNA(list []string) []string {
	out := list[:0]
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s == "" || strings.EqualFold(s, "N/A") {
			continue
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func truthy(v any) bool {
	b, _ := v.(bool)
	return b
}

func cleanFix(s string) string {
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		t := strings.TrimSpace(l)
		if t == "----" || strings.HasPrefix(t, "[source,") {
			continue
		}
		lines = append(lines, l)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
