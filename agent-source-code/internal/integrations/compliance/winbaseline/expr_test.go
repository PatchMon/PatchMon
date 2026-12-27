package winbaseline

import "testing"

func n(v int64) *int64 { return &v }

func TestMatch(t *testing.T) {
	missing := Expr{Op: OpMissing}
	one := Expr{Op: OpEqual, Values: []string{"1"}}
	empty := Expr{Op: OpEqual, Values: []string{""}}
	admins := []string{"S-1-5-32-544", "S-1-5-19"}
	for name, tc := range map[string]struct {
		e    Expr
		v    Value
		want bool
	}{
		"number equal":                {one, IntValue(1), true},
		"number different":            {one, IntValue(0), false},
		"number as text":              {one, TextValue("1"), true},
		"missing is not zero":         {Expr{Op: OpEqual, Values: []string{"0"}}, Value{Missing: true}, false},
		"missing is not in a range":   {Expr{Op: OpRange, Max: n(5)}, Value{Missing: true}, false},
		"missing allowed":             {Expr{Op: OpAny, Args: []Expr{one, missing}}, Value{Missing: true}, true},
		"set value with missing":      {Expr{Op: OpAny, Args: []Expr{one, missing}}, IntValue(2), false},
		"not empty and not missing":   {Expr{Op: OpNot, Args: []Expr{{Op: OpAny, Args: []Expr{empty, missing}}}}, TextValue("Welcome"), true},
		"not empty, value missing":    {Expr{Op: OpNot, Args: []Expr{{Op: OpAny, Args: []Expr{empty, missing}}}}, Value{Missing: true}, false},
		"text ignores case":           {Expr{Op: OpEqual, Values: []string{"administrator"}}, TextValue("Administrator"), true},
		"open range":                  {Expr{Op: OpRange, Min: n(14)}, IntValue(14), true},
		"below open range":            {Expr{Op: OpRange, Min: n(14)}, IntValue(13), false},
		"never expires":               {Expr{Op: OpRange, Min: n(1), Max: n(70)}, IntValue(-1), false},
		"text in a range":             {Expr{Op: OpRange, Min: n(1)}, TextValue("none"), false},
		"contains":                    {Expr{Op: OpContains, Values: []string{".LOG"}}, TextValue(`C:\fw.log`), true},
		"at most, fewer":              {Expr{Op: OpAtMost, Values: admins}, ListValue("S-1-5-19"), true},
		"at most, nobody":             {Expr{Op: OpAtMost, Values: admins}, ListValue(), true},
		"at most, extra":              {Expr{Op: OpAtMost, Values: admins}, ListValue("S-1-1-0"), false},
		"at least, more":              {Expr{Op: OpAtLeast, Values: admins[:1]}, ListValue(admins...), true},
		"at least, nobody":            {Expr{Op: OpAtLeast, Values: admins}, ListValue(), false},
		"same in another order":       {Expr{Op: OpSame, Values: admins}, ListValue("s-1-5-19", "S-1-5-32-544"), true},
		"same, nobody":                {Expr{Op: OpSame}, ListValue(), true},
		"same, someone":               {Expr{Op: OpSame}, ListValue("S-1-1-0"), false},
		"empty list is an empty text": {empty, ListValue(), true},
		"text holding a list":         {Expr{Op: OpAtMost, Values: []string{"TLS_A", "TLS_B"}}, TextValue("TLS_B, TLS_A"), true},
		"text holding a longer list":  {Expr{Op: OpAtMost, Values: []string{"TLS_A"}}, TextValue("TLS_A,TLS_C"), false},
		"all":                         {Expr{Op: OpAll, Args: []Expr{{Op: OpRange, Min: n(1)}, {Op: OpRange, Max: n(3)}}}, IntValue(4), false},
	} {
		got, err := tc.e.Match(tc.v)
		if err != nil || got != tc.want {
			t.Errorf("%s: got %v, %v, want %v", name, got, err, tc.want)
		}
	}
}

func TestMatchErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		e Expr
		v Value
	}{
		"unknown operator":       {Expr{Op: "like"}, IntValue(1)},
		"no operator":            {Expr{}, IntValue(1)},
		"empty any":              {Expr{Op: OpAny}, IntValue(1)},
		"not without argument":   {Expr{Op: OpNot}, IntValue(1)},
		"not around an error":    {Expr{Op: OpNot, Args: []Expr{{Op: "like"}}}, IntValue(1)},
		"list check on a number": {Expr{Op: OpAtMost, Values: []string{"1"}}, IntValue(1)},
		"range on a list":        {Expr{Op: OpRange, Min: n(1)}, ListValue("1")},
	} {
		if ok, err := tc.e.Match(tc.v); err == nil || ok {
			t.Errorf("%s: got %v, %v, want an error and no match", name, ok, err)
		}
	}
}
