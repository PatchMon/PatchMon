// Package mscp runs NIST macOS Security Compliance Project (mSCP) baselines
// on macOS hosts and maps the outcome onto PatchMon compliance results.
package mscp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// Result type identifiers carried in a bundle rule.
const (
	ResultString   = "string"
	ResultInteger  = "integer"
	ResultBoolean  = "boolean"
	ResultBase64   = "base64"
	ResultExitCode = "exit_code"
)

// Bundle is the converted mSCP content for one macOS major version.
type Bundle struct {
	Source    string     `json:"source"`
	Version   string     `json:"version"`
	OSMajor   int        `json:"os_major"`
	Baselines []Baseline `json:"baselines"`
	Rules     []Rule     `json:"rules"`
}

// Baseline is one mSCP baseline, exposed to PatchMon as a scan profile.
type Baseline struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	ParentValues string   `json:"parent_values,omitempty"`
	Rules        []string `json:"rules"`
}

// Rule is one mSCP rule with its check resolved against the recommended ODV.
type Rule struct {
	ID           string             `json:"id"`
	Title        string             `json:"title"`
	Section      string             `json:"section"`
	Check        string             `json:"check,omitempty"`
	ResultType   string             `json:"result_type,omitempty"`
	Expected     string             `json:"expected,omitempty"`
	Severity     string             `json:"severity,omitempty"`
	Tags         []string           `json:"tags,omitempty"`
	CIS          []string           `json:"cis,omitempty"`
	NIST         []string           `json:"nist_800_53r5,omitempty"`
	STIG         []string           `json:"disa_stig,omitempty"`
	Fix          string             `json:"fix,omitempty"`
	ODV          string             `json:"odv,omitempty"`
	Mobileconfig bool               `json:"mobileconfig,omitempty"`
	Variants     map[string]Variant `json:"variants,omitempty"`
}

// Variant holds the fields of a rule that differ for one baseline's
// parent_values, after ODV substitution and per-baseline severity.
type Variant struct {
	Title    string `json:"title,omitempty"`
	Check    string `json:"check,omitempty"`
	Expected string `json:"expected,omitempty"`
	Fix      string `json:"fix,omitempty"`
	Severity string `json:"severity,omitempty"`
	ODV      string `json:"odv,omitempty"`
}

// Resolve returns the rule as it applies to a baseline with the given parent_values.
func (r Rule) Resolve(parentValues string) Rule {
	v, ok := r.Variants[parentValues]
	if !ok {
		return r
	}
	if v.Title != "" {
		r.Title = v.Title
	}
	if v.Check != "" {
		r.Check = v.Check
	}
	if v.Expected != "" {
		r.Expected = v.Expected
	}
	if v.Fix != "" {
		r.Fix = v.Fix
	}
	if v.Severity != "" {
		r.Severity = v.Severity
	}
	if v.ODV != "" {
		r.ODV = v.ODV
	}
	return r
}

// HasTag reports whether the rule carries the tag.
func (r Rule) HasTag(tag string) bool {
	for _, t := range r.Tags {
		if t == tag {
			return true
		}
	}
	return false
}

// Baseline returns the baseline with the given id.
func (b *Bundle) Baseline(id string) (Baseline, bool) {
	for _, bl := range b.Baselines {
		if bl.ID == id {
			return bl, true
		}
	}
	return Baseline{}, false
}

// RuleByID returns the rule with the given id.
func (b *Bundle) RuleByID(id string) (Rule, bool) {
	for _, r := range b.Rules {
		if r.ID == id {
			return r, true
		}
	}
	return Rule{}, false
}

// DecodeBundle reads a JSON bundle.
func DecodeBundle(r io.Reader) (*Bundle, error) {
	var b Bundle
	if err := json.NewDecoder(r).Decode(&b); err != nil {
		return nil, fmt.Errorf("decode mSCP bundle: %w", err)
	}
	return &b, nil
}

// EncodeBundle writes a bundle as deterministic JSON with one baseline and
// one rule per line, so content changes show up as reviewable line diffs.
func EncodeBundle(w io.Writer, b *Bundle) error {
	var buf bytes.Buffer
	line := func(v any) error {
		var lb bytes.Buffer
		enc := json.NewEncoder(&lb)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			return err
		}
		buf.Write(bytes.TrimRight(lb.Bytes(), "\n"))
		return nil
	}
	buf.WriteString("{\n\"source\": ")
	if err := line(b.Source); err != nil {
		return err
	}
	buf.WriteString(",\n\"version\": ")
	if err := line(b.Version); err != nil {
		return err
	}
	fmt.Fprintf(&buf, ",\n\"os_major\": %d,\n\"baselines\": [\n", b.OSMajor)
	for i, bl := range b.Baselines {
		if err := line(bl); err != nil {
			return err
		}
		if i < len(b.Baselines)-1 {
			buf.WriteByte(',')
		}
		buf.WriteByte('\n')
	}
	buf.WriteString("],\n\"rules\": [\n")
	for i, r := range b.Rules {
		if err := line(r); err != nil {
			return err
		}
		if i < len(b.Rules)-1 {
			buf.WriteByte(',')
		}
		buf.WriteByte('\n')
	}
	buf.WriteString("]\n}\n")
	_, err := w.Write(buf.Bytes())
	return err
}
