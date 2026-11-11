package licfmt

import (
	"slices"
	"strconv"
)

var limitModules = map[string]string{
	"macos":               "macos",
	"pmvas":               "pmvas",
	"pmvas_lookups_month": "pmvas",
	"pmvas_scans_day":     "pmvas",
}

// LimitKeys returns the registered limit keys in byte order.
func LimitKeys() []string {
	out := make([]string, 0, len(limitModules))
	for k := range limitModules {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// LimitModule returns the module a registered limit key requires.
func LimitModule(key string) (string, bool) {
	m, ok := limitModules[key]
	return m, ok
}

// CheckIssuable applies the issuer-only limit rules: every key registered and its module granted.
func CheckIssuable(p *Payload) error {
	for _, k := range sortedKeys(p.Limits) {
		m, ok := limitModules[k]
		if !ok {
			return fail(CodeMalformed, "limits: unregistered key "+strconv.Quote(k))
		}
		if !slices.Contains(p.Modules, m) {
			return fail(CodeMalformed, "limits: "+k+" requires module "+m)
		}
	}
	return nil
}
