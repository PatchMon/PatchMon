package vulninv

import (
	"regexp"
	"testing"
)

func TestAppCPE(t *testing.T) {
	cases := []struct{ id, version, want string }{
		{"org.mozilla.firefox", "154.0.1", "cpe:2.3:a:mozilla:firefox:154.0.1:*:*:*:*:*:*:*"},
		{"com.brave.Browser", "156.1.98.60", "cpe:2.3:a:brave:brave:1.98.60:*:*:*:*:*:*:*"},
		{"com.brave.Browser", "1.98.60", "cpe:2.3:a:brave:brave:1.98.60:*:*:*:*:*:*:*"},
		{"us.zoom.xos", "6.2.11 (49145)", "cpe:2.3:a:zoom:workplace:6.2.11:*:*:*:*:*:*:*"},
		{"org.gimp.gimp-2.10:", "2.10.32", "cpe:2.3:a:gimp:gimp:2.10.32:*:*:*:*:*:*:*"},
		{"com.tinyspeck.slackmacgap", "4.53.287", ""},
		{"com.microsoft.Word", "16.115", ""},
		{"org.mozilla.firefox", "Build 1", ""},
		{"org.mozilla.firefox", "1.0:*", ""},
	}
	for _, c := range cases {
		if got := AppCPE(c.id, c.version); got != c.want {
			t.Errorf("%s %s: got %q want %q", c.id, c.version, got, c.want)
		}
	}
}

func TestFormulaCPE(t *testing.T) {
	if got := FormulaCPE("openssl@3", "homebrew/core", "3.4.0"); got != "cpe:2.3:a:openssl:openssl:3.4.0:*:*:*:*:*:*:*" {
		t.Errorf("openssl@3: %q", got)
	}
	if got := FormulaCPE("curl", "", "8.11.0"); got != "cpe:2.3:a:haxx:curl:8.11.0:*:*:*:*:*:*:*" {
		t.Errorf("curl: %q", got)
	}
	if got := FormulaCPE("curl", "someone/tap", "8.11.0"); got != "" {
		t.Errorf("third-party tap matched: %q", got)
	}
	if got := FormulaCPE("actionlint", "homebrew/core", "1.7.12"); got != "" {
		t.Errorf("unmapped formula matched: %q", got)
	}
}

func TestMacOSCPE(t *testing.T) {
	for v, want := range map[string]string{
		"26.6.2": "cpe:2.3:o:apple:macos:26.6.2:*:*:*:*:*:*:*",
		"11.0":   "cpe:2.3:o:apple:macos:11.0:*:*:*:*:*:*:*",
		"":       "",
	} {
		if got := MacOSCPE(v); got != want {
			t.Errorf("%q: got %q want %q", v, got, want)
		}
	}
}

func TestCPETablesAreWellFormed(t *testing.T) {
	token := regexp.MustCompile(`^[a-z0-9][a-z0-9_.\-]*$`)
	check := func(table string, m map[string]CPEProduct) {
		for k, p := range m {
			if !token.MatchString(p.Vendor) || !token.MatchString(p.Product) {
				t.Errorf("%s %s: bad vendor or product %q:%q", table, k, p.Vendor, p.Product)
			}
		}
	}
	check("apps", appCPEs)
	check("formulae", formulaCPEs)
}
