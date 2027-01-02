package handler

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// wholeHash is what every agent computes.
func wholeHash(t testing.TB, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hashedLikeMarshal(t testing.TB, name string, v any) {
	t.Helper()
	got, err := canonicalHash(v)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if want := wholeHash(t, v); got != want {
		t.Errorf("%s: hash %s, json.Marshal gives %s", name, got, want)
	}
}

var awkward = []string{
	"<", ">", "&", `"`, `\`, "/", "'", "\n", "\r", "\t", "\b", "\f", "\x00", "\x1f", "\x7f", "\u0080", "\u2028", "\u2029", "\u2027", "\ufffd", "\ufeff", "é", "e\u0301", "日本", "🙂", "\U0001D160",
	"\xff", "\xc0\xaf", "\xe2\x80", "\xed\xa0\x80", "\xf0\x9f\x98", "\xf4\x90\x80\x80", "\x80\x80\x80\x80\x80", "\xe2\x80\xa8\xa8",
}

func randomText(r *rand.Rand, most int) string {
	var b strings.Builder
	for n := r.IntN(most + 1); b.Len() < n; {
		switch r.IntN(6) {
		case 0, 1:
			b.WriteString(awkward[r.IntN(len(awkward))])
		case 2:
			b.WriteByte(byte(r.IntN(256)))
		case 3:
			b.WriteString("Ensure that /etc/ssh/sshd_config is owned by root")
		default:
			b.WriteString(strings.Repeat(string(rune('a'+r.IntN(26))), r.IntN(40)))
		}
	}
	return b.String()
}

func fillRandom(r *rand.Rand, v reflect.Value, text int) {
	switch v.Kind() {
	case reflect.String:
		v.SetString(randomText(r, text))
	case reflect.Bool:
		v.SetBool(r.IntN(2) == 0)
	case reflect.Int, reflect.Int32, reflect.Int64:
		v.SetInt([]int64{0, 1, -1, 1701, 1 << 30, -1 << 31}[r.IntN(6)])
	case reflect.Float64:
		v.SetFloat([]float64{0, 100, 92.4567, 1e-7, 1e21, -0.5, 3.3333}[r.IntN(7)])
	case reflect.Pointer:
		if r.IntN(3) > 0 {
			v.Set(reflect.New(v.Type().Elem()))
			fillRandom(r, v.Elem(), text)
		}
	case reflect.Slice:
		if n := r.IntN(6); n > 0 {
			v.Set(reflect.MakeSlice(v.Type(), n-1, n-1))
			for i := range v.Len() {
				fillRandom(r, v.Index(i), text)
			}
		}
	case reflect.Struct:
		for i := range v.NumField() {
			fillRandom(r, v.Field(i), text)
		}
	default:
		panic("no random value for " + v.Type().String())
	}
}

func TestCanonicalHashIsTheHashOfJSONMarshal(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, typ := range []reflect.Type{
		reflect.TypeFor[[]PackageHashRow](), reflect.TypeFor[[]RepoHashRow](), reflect.TypeFor[[]InterfaceHashRow](),
		reflect.TypeFor[DockerHashEnvelope](), reflect.TypeFor[ComplianceHashEnvelope](),
	} {
		t.Run(typ.String(), func(t *testing.T) {
			if row := typ; row.Kind() == reflect.Struct && canonicalFields(row) == nil {
				t.Errorf("%s is encoded as a whole", row)
			}
			for i := range 3000 {
				v := reflect.New(typ)
				fillRandom(r, v.Elem(), []int{3, 40, 400}[i%3])
				hashedLikeMarshal(t, fmt.Sprintf("random value %d", i), v.Elem().Interface())
				if t.Failed() {
					return
				}
			}
		})
	}
	type odd struct {
		At     time.Time         `json:"at"`
		Labels map[string]string `json:"labels"`
		Raw    []byte            `json:"raw"`
		Quoted int               `json:"quoted,string"`
	}
	type holder struct {
		Odd  odd            `json:"<odd>"`
		Any  any            `json:"any,omitempty"`
		Time *time.Time     `json:"time,omitempty"`
		Rows []RepoHashRow  `json:"rows,omitempty"`
		Row  RepoHashRow    `json:"row,omitempty"`
		Arr  [2]string      `json:"arr"`
		Map  map[string]int `json:"map,omitempty"`
	}
	now := time.Now()
	hashedLikeMarshal(t, "types the hashes do not use", holder{Odd: odd{At: now, Labels: map[string]string{"b": "<", "a": "&"}, Raw: []byte("x"), Quoted: 5}, Any: []int{1}, Time: &now, Arr: [2]string{"<", ""}})
	hashedLikeMarshal(t, "the same, empty", holder{})
	if _, err := canonicalHash(struct {
		F func() `json:"f"`
	}{}); err == nil {
		t.Error("a value that has no JSON got a hash")
	}
}

func TestCanonicalHashOfLongTexts(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for _, el := range awkward {
		for shift := range 6 {
			s := strings.Repeat("x", shift) + strings.Repeat(el, 3*hashedPiece/len(el))
			hashedLikeMarshal(t, fmt.Sprintf("%q shifted by %d", el, shift), ComplianceResultHashRow{Finding: s})
		}
	}
	for i := range 200 {
		hashedLikeMarshal(t, fmt.Sprintf("random text %d", i), ComplianceResultHashRow{Description: randomText(r, 5*hashedPiece), Remediation: randomText(r, 5*hashedPiece)})
	}
}

func FuzzCanonicalHash(f *testing.F) {
	for _, s := range awkward {
		f.Add(s, uint8(1))
	}
	f.Fuzz(func(t *testing.T, s string, repeat uint8) {
		if s == "" {
			return
		}
		long := strings.Repeat("y", int(repeat)) + strings.Repeat(s, hashedPiece/len(s)+2)
		hashedLikeMarshal(t, "short", ComplianceResultHashRow{Title: s})
		hashedLikeMarshal(t, "long", ComplianceResultHashRow{Title: long})
	})
}

// The hashes as an agent sends them, from its wire types through the server's own functions.
func TestCanonicalHashesOfRealLookingUploads(t *testing.T) {
	var p store.ReportPayload
	if err := json.Unmarshal(hostReportOf(t, 500), &p); err != nil {
		t.Fatal(err)
	}
	for i := range p.Packages {
		p.Packages[i].Description += [...]string{" <maintainer@example.org> & others", "", " \u2028 e\u0301"}[i%3]
	}
	rows := make([]PackageHashRow, 0, len(p.Packages))
	sorted := slices.SortedStableFunc(slices.Values(p.Packages), func(a, b store.ReportPackage) int { return strings.Compare(a.Name, b.Name) })
	for _, q := range sorted {
		rows = append(rows, PackageHashRow{Name: q.Name, Description: nfc(q.Description), Category: q.Category, CurrentVersion: q.CurrentVersion, AvailableVersion: *q.AvailableVersion,
			NeedsUpdate: q.NeedsUpdate, IsSecurityUpdate: q.IsSecurityUpdate, SourceRepository: q.SourceRepository})
	}
	if got, err := CanonicalPackagesHash(p.Packages); err != nil || got != wholeHash(t, rows) {
		t.Errorf("packages: %s, %v", got, err)
	}
	ifaces := []models.NetworkInterface{{Name: "eth0", Type: "ethernet", MACAddress: "02:42", Addresses: []models.NetworkAddress{{Address: "192.0.2.1", Family: "inet"}}}}
	want := []InterfaceHashRow{{Name: "eth0", Type: "ethernet", MACAddress: "02:42", Addresses: []InterfaceAddressHashRow{{Address: "192.0.2.1", Family: "inet"}}}}
	if got, err := CanonicalInterfacesHash(ifaces); err != nil || got != wholeHash(t, want) {
		t.Errorf("interfaces: %s, %v", got, err)
	}
	if got, err := CanonicalReposHash(nil); err != nil || got != wholeHash(t, []RepoHashRow{}) {
		t.Errorf("no repositories: %s, %v", got, err)
	}
}

func TestHashingTakesLittleMemory(t *testing.T) {
	for _, tc := range []struct{ results, size int }{{2000, 10 << 10}, {20, 1 << 20}, {1, 20 << 20}} {
		scan := ComplianceScanHashRow{ProfileName: "a<b"}
		for range tc.results {
			scan.Results = append(scan.Results, ComplianceResultHashRow{RuleRef: "r&1", Finding: strings.Repeat("<", tc.size)})
		}
		var err error
		live := peakHeap(func() { _, err = canonicalHash(ComplianceHashEnvelope{Scans: []ComplianceScanHashRow{scan}}) })
		t.Logf("%d results of %d KiB: %d MiB more heap at most", tc.results, tc.size>>10, live/mib)
		if err != nil || live > 24*mib {
			t.Errorf("%d results of %d KiB: %d MiB more heap, err %v", tc.results, tc.size>>10, live/mib, err)
		}
	}
}
