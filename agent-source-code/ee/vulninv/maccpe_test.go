package vulninv

import (
	"reflect"
	"regexp"
	"testing"
)

func TestAppCPEs(t *testing.T) {
	cases := []struct {
		id, version string
		esr         bool
		want        []string
	}{
		{"org.mozilla.firefox", "154.0.1", false, []string{"cpe:2.3:a:mozilla:firefox:154.0.1:*:*:*:-:*:*:*"}},
		{"org.mozilla.firefox", "153.7.0", true, []string{"cpe:2.3:a:mozilla:firefox:153.7.0:*:*:*:esr:*:*:*", "cpe:2.3:a:mozilla:firefox_esr:153.7.0:*:*:*:*:*:*:*"}},
		{"com.brave.Browser", "156.1.98.60", false, []string{"cpe:2.3:a:brave:brave:1.98.60:*:*:*:*:*:*:*"}},
		{"com.brave.Browser", "1.98.60", false, []string{"cpe:2.3:a:brave:brave:1.98.60:*:*:*:*:*:*:*"}},
		{"us.zoom.xos", "6.2.11 (49145)", false, []string{
			"cpe:2.3:a:zoom:workplace:6.2.11:*:*:*:*:*:*:*", "cpe:2.3:a:zoom:workplace_desktop:6.2.11:*:*:*:*:*:*:*",
			"cpe:2.3:a:zoom:meetings:6.2.11:*:*:*:*:*:*:*", "cpe:2.3:a:zoom:zoom:6.2.11:*:*:*:*:*:*:*",
		}},
		{"org.gimp.gimp-2.10:", "2.10.32", false, []string{"cpe:2.3:a:gimp:gimp:2.10.32:*:*:*:*:*:*:*"}},
		{"com.google.Chrome", "131.0.6778.86", true, []string{"cpe:2.3:a:google:chrome:131.0.6778.86:*:*:*:*:*:*:*"}},
		{"com.tinyspeck.slackmacgap", "4.53.287", false, nil},
		{"com.microsoft.Word", "16.115", false, nil},
		{"org.mozilla.firefox", "Build 1", false, nil},
		{"org.mozilla.firefox", "1.0:*", false, nil},
	}
	for _, c := range cases {
		if got := AppCPEs(c.id, c.version, c.esr); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %s esr=%v: got %q want %q", c.id, c.version, c.esr, got, c.want)
		}
	}
}

func TestFormulaCPEs(t *testing.T) {
	cases := []struct {
		name, tap, version string
		want               []string
	}{
		{"openssl@3", "homebrew/core", "3.4.0", []string{"cpe:2.3:a:openssl:openssl:3.4.0:*:*:*:*:*:*:*"}},
		{"curl", "", "8.11.0", []string{"cpe:2.3:a:haxx:curl:8.11.0:*:*:*:*:*:*:*"}},
		{"mysql@8.4", "homebrew/core", "8.4.7", []string{"cpe:2.3:a:oracle:mysql_server:8.4.7:*:*:*:*:*:*:*", "cpe:2.3:a:oracle:mysql:8.4.7:*:*:*:*:*:*:*"}},
		{"curl", "someone/tap", "8.11.0", nil},
		{"actionlint", "homebrew/core", "1.7.12", nil},
	}
	for _, c := range cases {
		if got := FormulaCPEs(c.name, c.tap, c.version); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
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
			for _, q := range append([]CPEProduct{p}, p.Also...) {
				if !token.MatchString(q.Vendor) || !token.MatchString(q.Product) {
					t.Errorf("%s %s: bad vendor or product %q:%q", table, k, q.Vendor, q.Product)
				}
			}
		}
	}
	check("apps", appCPEs)
	check("formulae", formulaCPEs)
}
