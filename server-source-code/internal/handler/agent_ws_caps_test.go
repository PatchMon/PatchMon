package handler

import (
	"reflect"
	"strings"
	"testing"
)

func TestAgentCapabilitiesHeader(t *testing.T) {
	cases := map[string][]string{
		"":                               nil,
		"vuln-inventory":                 {"vuln-inventory"},
		" vuln-inventory , other_cap ,":  {"vuln-inventory", "other_cap"},
		"vuln-inventory,vuln-inventory":  {"vuln-inventory"},
		"Bad Value,ok,<script>,-leading": {"ok"},
	}
	for in, want := range cases {
		if got := agentCapabilitiesHeader(in); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestActiveRunsHeader(t *testing.T) {
	const a, b = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	for in, want := range map[string]struct {
		ids []string
		ok  bool
	}{
		"":                            {nil, false},
		"none":                        {nil, true},
		a:                             {[]string{a}, true},
		a + "," + b:                   {[]string{a, b}, true},
		a + ",":                       {nil, false},
		"none," + a:                   {nil, false},
		"' OR true --":                {nil, false},
		strings.Repeat(a+",", 32) + a: {nil, false},
	} {
		if ids, ok := activeRunsHeader(in); ok != want.ok || !reflect.DeepEqual(ids, want.ids) {
			t.Errorf("%.80q: %v %v, want %v %v", in, ids, ok, want.ids, want.ok)
		}
	}
}
