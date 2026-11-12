package handler

import (
	"reflect"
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
