package license

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"
)

func jsonShape(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range t {
			out[k] = jsonShape(e)
		}
		return out
	case []any:
		if len(t) == 0 {
			return []any{}
		}
		return []any{jsonShape(t[0])}
	case float64:
		return "number"
	case string:
		return "string"
	case bool:
		return "bool"
	case nil:
		return "null"
	}
	return reflect.TypeOf(v).String()
}

func readFixture(t *testing.T, name string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("licfmt", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestRequestFileHasTheCanonicalShape(t *testing.T) {
	d := installDescriptor{
		InstallID:           "11111111-2222-4333-8444-555555555555",
		InstallFingerprint:  "abc",
		ProductVersion:      "2.1.57",
		AcceptedKids:        []string{"on-test"},
		AcceptedDocVersions: []int{1},
		Usage: &usageBody{
			ActiveHosts30d:    7,
			TotalHosts:        8,
			ActiveUsers:       1,
			ByPlatform:        map[string]int{"darwin": 1, "freebsd": 1, "linux": 4, "windows": 1},
			ByModule:          map[string]int{"macos": 1, "pmvas": 5},
			ReadOnlyHosts:     1,
			ReadOnlySince:     "2026-12-01T00:00:00Z",
			ReadOnlyWarningAt: "2026-12-15T00:00:00Z",
			ReadOnlyRemovalAt: "2026-12-31T00:00:00Z",
		},
	}
	raw, err := json.Marshal(newRequestFile(d, "pm.example.test", time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := readFixture(t, "request-canonical.json")
	if !reflect.DeepEqual(keys(got), keys(want)) {
		t.Fatalf("keys\n got %v\nwant %v", keys(got), keys(want))
	}
	if !reflect.DeepEqual(jsonShape(got), jsonShape(want)) {
		t.Fatalf("field types\n got %v\nwant %v", jsonShape(got), jsonShape(want))
	}
	if got["type"] != want["type"] || got["v"] != want["v"] {
		t.Fatalf("type/v = %v/%v, want %v/%v", got["type"], got["v"], want["type"], want["v"])
	}
	if got["generated_at"] != "2026-12-20T09:30:00Z" {
		t.Fatalf("generated_at = %v", got["generated_at"])
	}
	legacy := readFixture(t, "request-legacy-pro.json")
	for _, k := range []string{"format", "created_at"} {
		if _, ok := legacy[k]; !ok {
			t.Fatalf("legacy fixture lost %s", k)
		}
		if _, ok := got[k]; ok {
			t.Fatalf("request still carries legacy key %s", k)
		}
	}
}
