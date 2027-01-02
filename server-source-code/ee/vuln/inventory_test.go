package vuln

import (
	"bytes"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestInventoryBound(t *testing.T) {
	notes, err := testInventory().bound()
	if err != nil || len(notes) != 0 {
		t.Fatalf("valid inventory changed: %v %v", notes, err)
	}
	inv := testInventory()
	inv.PendingFixCVEs[0].CVEs = []string{"<svg onload=alert(1)>", "CVE-2024-123456789", "CVE-2024-1234"}
	inv.OS.ID = strings.Repeat("é", 4096)
	if notes, err = inv.bound(); err != nil || len(notes) != 2 {
		t.Fatalf("bound = %v, %v", notes, err)
	}
	if got := inv.PendingFixCVEs[0].CVEs; len(got) != 1 || got[0] != "CVE-2024-1234" {
		t.Errorf("CVEs = %v", got)
	}
	if len(inv.OS.ID) > maxShortField || !strings.HasPrefix(strings.Repeat("é", 4096), inv.OS.ID) {
		t.Errorf("OS.ID not cut on a rune boundary: %d bytes", len(inv.OS.ID))
	}
	many := testInventory()
	ids := make([]string, maxCVEsPerUpdate+10)
	for i := range ids {
		ids[i] = fmt.Sprintf("CVE-2026-%05d", i)
	}
	many.PendingFixCVEs[0].CVEs = ids
	if _, err := many.bound(); err != nil || len(many.PendingFixCVEs[0].CVEs) != maxCVEsPerUpdate {
		t.Errorf("CVEs per update = %d, %v", len(many.PendingFixCVEs[0].CVEs), err)
	}
}

func TestDecodeInventoryTrimsAndReencodes(t *testing.T) {
	inv := testInventory()
	inv.Schema = 1
	inv.PendingFixCVEs[0].CVEs = append(inv.PendingFixCVEs[0].CVEs, "not-a-cve")
	raw, _ := json.Marshal(inv)
	got, stored, err := decodeInventory(raw)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(stored, raw) || bytes.Contains(stored, []byte("not-a-cve")) {
		t.Error("trimmed inventory not re-encoded")
	}
	last := got.CollectorErrors[len(got.CollectorErrors)-1]
	if last.Collector != "server" || !strings.Contains(last.Error, "malformed") {
		t.Errorf("no server note: %+v", last)
	}
	clean := testInventory()
	clean.Schema = 1
	raw, _ = json.Marshal(clean)
	if _, stored, err := decodeInventory(raw); err != nil || !bytes.Equal(stored, raw) {
		t.Errorf("clean inventory re-encoded or refused: %v", err)
	}
}

func TestTrimmedInventoryStoresAbsentListsAsEmpty(t *testing.T) {
	_, stored, err := decodeInventory([]byte(`{"schema":1,"pending_fix_cves":[{"package":"openssl","cves":["not-a-cve"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range []string{`"packages":[]`, `"unmanaged":[]`, `"listening":[]`, `"rules":[]`, `"users":[]`, `"websites":[]`} {
		if !bytes.Contains(stored, []byte(list)) {
			t.Errorf("stored inventory has no %s: %s", list, stored)
		}
	}
}

func TestInventoryShape(t *testing.T) {
	elems := func(n int, v string) string { return strings.TrimSuffix(strings.Repeat(v+",", n), ",") }
	cases := []struct {
		name string
		body string
		ok   bool
	}{
		{"at cap", `{"schema":1,"websites":[` + elems(5000, `{}`) + `]}`, true},
		{"over cap", `{"schema":1,"websites":[` + elems(5001, `{}`) + `]}`, false},
		{"case folded key", `{"schema":1,"WebSites":[` + elems(5001, `{}`) + `]}`, false},
		{"escaped key", `{"schema":1,"websites":[` + elems(5001, `{}`) + `]}`, false},
		{"nested total", `{"schema":1,"websites":[` + elems(2, `{"listen":[`+elems(10001, `""`)+`]}`) + `]}`, false},
		{"uncapped key", `{"schema":1,"extra":[` + elems(100000, `{}`) + `]}`, true},
		{"strings in a capped array", `{"schema":1,"kernel":{"installed":[` + elems(101, `"a,]}"`) + `]}}`, false},
		{"too deep", `{"schema":1,"x":` + strings.Repeat("[", 40) + strings.Repeat("]", 40) + `}`, false},
	}
	for _, c := range cases {
		if _, err := inventoryShape.Count([]byte(c.body)); (err == nil) != c.ok {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
}

func reviewerPayload(field string) []byte {
	var b bytes.Buffer
	b.WriteString(`{"schema":1,"` + field + `":[{}`)
	for b.Len() < maxInventoryDecoded-8 {
		b.WriteString(`,{}`)
	}
	b.WriteString(`]}`)
	return b.Bytes()
}

func measure(fn func()) (total, live uint64) {
	runtime.GC()
	var a, z runtime.MemStats
	runtime.ReadMemStats(&a)
	fn()
	runtime.ReadMemStats(&z)
	return z.TotalAlloc - a.TotalAlloc, z.HeapAlloc - min(z.HeapAlloc, a.HeapAlloc)
}

const mib = 1 << 20

// TestInventoryDecodeMemory measures the old decode (json.Unmarshal first) against decodeInventory on 4 MiB of empty elements.
func TestInventoryDecodeMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("allocates several hundred MiB for the baseline")
	}
	for _, field := range []string{"websites", "unmanaged", "users", "packages"} {
		raw := reviewerPayload(field)
		var keep *Inventory
		oldTotal, oldLive := measure(func() {
			var inv Inventory
			_ = json.Unmarshal(raw, &inv)
			keep = &inv
		})
		runtime.KeepAlive(keep)
		keep = nil
		var derr error
		newTotal, newLive := measure(func() { keep, _, derr = decodeInventory(raw) })
		runtime.KeepAlive(keep)
		t.Logf("%-9s before: total %4d MiB, live %4d MiB | after: total %.2f MiB, live %.2f MiB, err=%v",
			field, oldTotal/mib, oldLive/mib, float64(newTotal)/mib, float64(newLive)/mib, derr)
		if derr == nil {
			t.Errorf("%s: oversized payload accepted", field)
		}
		if newTotal > 1*mib {
			t.Errorf("%s: decodeInventory allocated %d bytes", field, newTotal)
		}
	}
}

func fullCapPayload() []byte {
	var b bytes.Buffer
	b.WriteString(`{"schema":1`)
	for _, f := range []string{"packages", "pending_fix_cves", "unmanaged", "listening", "users", "websites", "collector_errors"} {
		b.WriteString(`,"` + f + `":[{}`)
		for range inventoryArrays[f] - 1 {
			b.WriteString(`,{}`)
		}
		b.WriteString(`]`)
	}
	b.WriteString(`,"firewall":{"rules":[{}` + strings.Repeat(`,{}`, inventoryArrays["firewall.rules"]-1) + `]}}`)
	return b.Bytes()
}

// TestInventoryDecodeMemoryParallel decodes the largest accepted all-arrays-at-cap payload in 8 parallel requests, the per-process ingest cap, and samples peak heap.
func TestInventoryDecodeMemoryParallel(t *testing.T) {
	if testing.Short() {
		t.Skip("allocates tens of MiB")
	}
	raw := fullCapPayload()
	total, live := measure(func() {
		if _, _, err := decodeInventory(raw); err != nil {
			t.Fatalf("at-cap payload refused: %v", err)
		}
	})
	t.Logf("all arrays at cap (%d KiB): total %.1f MiB, live %.1f MiB per request", len(raw)>>10, float64(total)/mib, float64(live)/mib)
	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)
	var peak atomic.Uint64
	stop := make(chan struct{})
	go func() {
		var ms runtime.MemStats
		for {
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
				runtime.ReadMemStats(&ms)
				if ms.HeapInuse > peak.Load() {
					peak.Store(ms.HeapInuse)
				}
			}
		}
	}()
	var wg sync.WaitGroup
	for range ingestPerProcess {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, _ = decodeInventory(raw)
		}()
	}
	wg.Wait()
	close(stop)
	t.Logf("%d parallel: peak heap in use %.1f MiB (baseline %.1f MiB)", ingestPerProcess, float64(peak.Load())/mib, float64(base.HeapInuse)/mib)
	if total > 64*mib {
		t.Errorf("at-cap payload allocated %.1f MiB", float64(total)/mib)
	}
}

func TestDecodeInventoryKeepsCollectorErrorsWithinCap(t *testing.T) {
	inv := testInventory()
	inv.Schema = 1
	inv.PendingFixCVEs[0].CVEs = append(inv.PendingFixCVEs[0].CVEs, "not-a-cve")
	inv.CollectorErrors = make([]CollectorError, inventoryArrays["collector_errors"])
	for i := range inv.CollectorErrors {
		inv.CollectorErrors[i] = CollectorError{Collector: "agent", Error: "x"}
	}
	raw, _ := json.Marshal(inv)
	got, stored, err := decodeInventory(raw)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got.CollectorErrors); n != inventoryArrays["collector_errors"] || got.CollectorErrors[n-1].Collector != "server" {
		t.Fatalf("collector errors = %d, last %+v", n, got.CollectorErrors[n-1])
	}
	if _, err := unmarshalInventory(stored); err != nil {
		t.Fatalf("stored inventory no longer decodes: %v", err)
	}
}

func TestStoredInventoryWithCaseVariantKeysIsBounded(t *testing.T) {
	raw := []byte(`{"schema":1,"PENDING_FIX_CVES":[],"pending_fix_cves":[{"package":"openssl","candidate_version":"1","cves":["<svg onload=alert(1)>","CVE-2024-1234"]}]}`)
	inv, err := unmarshalInventory(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(inv.PendingFixCVEs) != 1 || len(inv.PendingFixCVEs[0].CVEs) != 2 {
		t.Fatalf("fixture did not decode the junk entry: %+v", inv.PendingFixCVEs)
	}
	if _, err := inv.bound(); err != nil {
		t.Fatal(err)
	}
	for _, p := range inv.PendingFixCVEs {
		for _, c := range p.CVEs {
			if !strings.HasPrefix(c, "CVE-") {
				t.Fatalf("malformed CVE id survived bound: %q", c)
			}
		}
	}
}
