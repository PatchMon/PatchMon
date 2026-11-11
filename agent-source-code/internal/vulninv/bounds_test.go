package vulninv

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestKernelSourcesFirst(t *testing.T) {
	got := KernelSourcesFirst([]string{"curl", "linux-firmware", "linux", "openssl", "linux-signed"})
	want := []string{"linux", "linux-signed", "curl", "linux-firmware", "openssl"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestBoundCapsAndRecords(t *testing.T) {
	inv := newInventory("1")
	inv.Firewall.Rules = make([]FirewallRule, maxFirewallRules+5)
	inv.Firewall.Rules[0].Raw = strings.Repeat("é", maxLongField)
	inv.PendingFixCVEs = []PendingFix{{Package: "a", CVEs: []string{"CVE-2024-1234", "CVE-2024-123456789", "bogus"}}}
	inv.Websites = []Website{{ServerNames: make([]string, maxNamesPerWebsite+1)}}
	inv.Bound()
	if len(inv.Firewall.Rules) != maxFirewallRules {
		t.Fatalf("rules %d", len(inv.Firewall.Rules))
	}
	raw := inv.Firewall.Rules[0].Raw
	if len(raw) > maxLongField || !utf8.ValidString(raw) {
		t.Fatalf("raw not clipped on a rune boundary: %d", len(raw))
	}
	if !reflect.DeepEqual(inv.PendingFixCVEs[0].CVEs, []string{"CVE-2024-1234"}) {
		t.Fatalf("cves %v", inv.PendingFixCVEs[0].CVEs)
	}
	if len(inv.Websites[0].ServerNames) != maxNamesPerWebsite {
		t.Fatalf("names %d", len(inv.Websites[0].ServerNames))
	}
	last := inv.CollectorErrors[len(inv.CollectorErrors)-1]
	if last.Collector != "bounds" || !strings.Contains(last.Error, "firewall rules") || !strings.Contains(last.Error, "2 CVE ids dropped") {
		t.Fatalf("bounds error %+v", last)
	}
}

func TestBoundTotalCVEsAndErrors(t *testing.T) {
	inv := newInventory("1")
	ids := make([]string, maxCVEsPerFix)
	for i := range ids {
		ids[i] = "CVE-2024-10000"
	}
	for range 10 {
		inv.PendingFixCVEs = append(inv.PendingFixCVEs, PendingFix{CVEs: append([]string(nil), ids...)})
	}
	inv.CollectorErrors = make([]CollectorError, maxCollectorErrors+3)
	inv.Bound()
	total := 0
	for _, p := range inv.PendingFixCVEs {
		total += len(p.CVEs)
	}
	if total != maxCVEsTotal || len(inv.CollectorErrors) != maxCollectorErrors {
		t.Fatalf("total %d errors %d", total, len(inv.CollectorErrors))
	}
}

func TestBoundLeavesSmallInventoryAlone(t *testing.T) {
	inv := newInventory("1")
	inv.Packages = []Package{{Name: "curl", Version: "8"}}
	inv.Bound()
	if len(inv.CollectorErrors) != 0 {
		t.Fatalf("unexpected %v", inv.CollectorErrors)
	}
}

func TestChangelogCVEsWholeTokens(t *testing.T) {
	cl := "pkg (2) noble; urgency=medium\n\n  * CVE-2024-12345, CVE-2024-123456789 and xCVE-2024-1111\n\n pkg (1) noble; urgency=medium\n"
	if got := ChangelogCVEs(cl, "1"); !reflect.DeepEqual(got, []string{"CVE-2024-12345"}) {
		t.Fatalf("got %v", got)
	}
}
