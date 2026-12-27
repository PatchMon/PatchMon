package winbaseline

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Comparison operators.
const (
	OpEqual    = "eq"
	OpMissing  = "missing"
	OpRange    = "range"
	OpContains = "contains"
	OpSame     = "same"
	OpAtLeast  = "at_least"
	OpAtMost   = "at_most"
	OpNot      = "not"
	OpAny      = "any"
	OpAll      = "all"
)

// Expr is a comparison against the value read from the host.
type Expr struct {
	Op     string   `json:"op"`
	Values []string `json:"values,omitempty"`
	Min    *int64   `json:"min,omitempty"`
	Max    *int64   `json:"max,omitempty"`
	Args   []Expr   `json:"args,omitempty"`
}

// Value is a setting as read from the host.
type Value struct {
	Missing bool
	// WrongType is the stored registry type when it is not the one Windows expects.
	WrongType string
	Int       *int64
	Text      string
	IsList    bool
	List      []string
}

// IntValue returns a numeric value.
func IntValue(n int64) Value { return Value{Int: &n} }

// TextValue returns a string value.
func TextValue(s string) Value { return Value{Text: s} }

// ListValue returns a list value.
func ListValue(items ...string) Value { return Value{IsList: true, List: items} }

// Match reports whether the value satisfies the expression.
func (e Expr) Match(v Value) (bool, error) {
	switch e.Op {
	case OpMissing:
		return v.Missing, nil
	case OpNot:
		if len(e.Args) != 1 {
			return false, fmt.Errorf("operator %q needs one argument", e.Op)
		}
		ok, err := e.Args[0].Match(v)
		return !ok && err == nil, err
	case OpAny, OpAll:
		if len(e.Args) == 0 {
			return false, fmt.Errorf("operator %q has no arguments", e.Op)
		}
		for _, a := range e.Args {
			ok, err := a.Match(v)
			if err != nil {
				return false, err
			}
			if ok == (e.Op == OpAny) {
				return ok, nil
			}
		}
		return e.Op == OpAll, nil
	case OpEqual, OpRange, OpContains, OpSame, OpAtLeast, OpAtMost:
		if v.Missing {
			return false, nil
		}
		return e.compare(v)
	}
	return false, fmt.Errorf("unknown operator %q", e.Op)
}

func (e Expr) compare(v Value) (bool, error) {
	switch e.Op {
	case OpRange:
		if v.IsList {
			return false, fmt.Errorf("a list cannot be compared with a range")
		}
		n, ok := v.number()
		if !ok {
			return false, nil
		}
		return (e.Min == nil || n >= *e.Min) && (e.Max == nil || n <= *e.Max), nil
	case OpEqual, OpContains:
		if len(e.Values) != 1 {
			return false, fmt.Errorf("operator %q needs one value", e.Op)
		}
		want := e.Values[0]
		if e.Op == OpContains {
			if v.IsList {
				return containsFold(v.List, want), nil
			}
			return strings.Contains(strings.ToLower(v.scalar()), strings.ToLower(want)), nil
		}
		if v.IsList {
			return want == "" && len(v.List) == 0 || len(v.List) == 1 && strings.EqualFold(v.List[0], want), nil
		}
		return strings.EqualFold(v.scalar(), want), nil
	}
	list := v.List
	if !v.IsList {
		if v.Int != nil {
			return false, fmt.Errorf("operator %q needs a list", e.Op)
		}
		list = splitList(v.Text)
	}
	atMost, atLeast := subset(list, e.Values), subset(e.Values, list)
	switch e.Op {
	case OpAtMost:
		return atMost, nil
	case OpAtLeast:
		return atLeast, nil
	default:
		return atMost && atLeast, nil
	}
}

func (v Value) number() (int64, bool) {
	if v.Int != nil {
		return *v.Int, true
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v.Text), 10, 64)
	return n, err == nil
}

func (v Value) scalar() string {
	if v.Int != nil {
		return strconv.FormatInt(*v.Int, 10)
	}
	return v.Text
}

func splitList(s string) []string {
	var out []string
	for _, item := range strings.Split(s, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func containsFold(list []string, want string) bool {
	return slices.ContainsFunc(list, func(s string) bool { return strings.EqualFold(s, want) })
}

func subset(a, b []string) bool {
	for _, s := range a {
		if !containsFold(b, s) {
			return false
		}
	}
	return true
}
