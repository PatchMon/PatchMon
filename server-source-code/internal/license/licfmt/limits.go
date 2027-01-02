package licfmt

import (
	"slices"
	"strconv"
)

var limitModules = map[string]string{
	"macos":               "macos",
	"pmvas":               "pmvas",
	"pmvas_live":          "pmvas",
	"pmvas_lookups_month": "pmvas",
	"pmvas_scans_day":     "pmvas",
}

// Append only: removing a token stops every licence that still uses it from being signed.
var labelColours = []string{"amber", "blue", "green", "grey", "pink", "purple", "red", "teal"}

// LabelColours returns the registered label colour tokens in byte order.
func LabelColours() []string { return slices.Clone(labelColours) }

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

// CheckIssuable applies the issuer-only rules: every limit key registered with its module granted, and a registered label colour.
func CheckIssuable(p *Payload) error {
	if p.LabelColour != "" && !slices.Contains(labelColours, p.LabelColour) {
		return fail(CodeMalformed, "label_colour: unregistered colour "+strconv.Quote(p.LabelColour))
	}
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
