package store

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCutText(t *testing.T) {
	for _, tc := range []struct {
		in   string
		most int
		want string
	}{
		{"", 5, ""}, {"hello", 5, "hello"}, {"hello!", 5, "hello"}, {"aé", 2, "a"}, {"aé", 3, "aé"}, {"日本", 5, "日"}, {"🙂", 3, ""}, {"🙂a", 4, "🙂"},
	} {
		if got := CutText(tc.in, tc.most); got != tc.want {
			t.Errorf("CutText(%q, %d) = %q, want %q", tc.in, tc.most, got, tc.want)
		}
	}
}

func TestCutOutputKeepsBothEnds(t *testing.T) {
	short := strings.Repeat("é", MaxStoredOutput/2)
	if CutOutput(short) != short {
		t.Error("an output at the limit was cut")
	}
	got := CutOutput("START" + strings.Repeat("é", 4*MaxStoredOutput) + "END")
	if len(got) > MaxStoredOutput || !strings.HasPrefix(got, "START") || !strings.HasSuffix(got, "END") || !strings.Contains(got, "left out here") || !utf8.ValidString(got) {
		t.Errorf("%d bytes, valid %v", len(got), utf8.ValidString(got))
	}
}

// eachText calls fn for every text in v, by the path of its field.
func eachText(v reflect.Value, path string, fn func(path string, v reflect.Value)) {
	switch v.Kind() {
	case reflect.String:
		fn(path, v)
	case reflect.Pointer:
		if !v.IsNil() {
			eachText(v.Elem(), path, fn)
		}
	case reflect.Slice:
		for i := range v.Len() {
			eachText(v.Index(i), path, fn)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if f := v.Type().Field(i); f.IsExported() {
				eachText(v.Field(i), strings.TrimPrefix(path+"."+f.Name, "."), fn)
			}
		}
	}
}

func filled(t *testing.T, v any) {
	t.Helper()
	long := strings.Repeat("é", 300<<10)
	rv := reflect.ValueOf(v).Elem()
	if rv.Kind() == reflect.Slice {
		rv.Set(reflect.MakeSlice(rv.Type(), 1, 1))
		rv = rv.Index(0)
	}
	for i := range rv.NumField() {
		f := rv.Field(i)
		switch {
		case !f.CanSet() || f.Type() == reflect.TypeFor[json.RawMessage]():
		case f.Kind() == reflect.Slice && f.Type().Elem().Kind() == reflect.Struct:
			f.Set(reflect.MakeSlice(f.Type(), 1, 1))
			filled(t, f.Index(0).Addr().Interface())
		case f.Kind() == reflect.Slice && f.Type().Elem().Kind() == reflect.String:
			f.Set(reflect.MakeSlice(f.Type(), 1, 1))
			f.Index(0).SetString(long)
		case f.Kind() == reflect.String:
			f.SetString(long)
		case f.Kind() == reflect.Pointer && f.Type().Elem().Kind() == reflect.String:
			f.Set(reflect.ValueOf(&long))
			copied := long
			f.Set(reflect.ValueOf(&copied))
		case f.Kind() == reflect.Map:
			m := reflect.MakeMap(f.Type())
			for k := range 100 {
				m.SetMapIndex(reflect.ValueOf(fmt.Sprintf("%03d%s", k, long)), reflect.ValueOf(long))
			}
			f.Set(m)
		}
	}
}

func TestEveryStoredAgentTextHasALimit(t *testing.T) {
	report := &ReportPayload{}
	filled(t, report)
	// The handler or ProcessReport checks these and stores nothing that fails.
	report.HostID, report.ConfigVersion, report.Sections, report.Hashes = "", "", nil, ReportHashes{}
	sanitizeReportPayload(report)
	docker := &DockerReceivePayload{}
	filled(t, docker)
	docker.Networks[0].IPAM = map[string]any{"a": strings.Repeat("x", 100<<10)}
	docker.Collected = nil
	sanitizeDockerPayload(docker)
	var scans []SubmittedScan
	filled(t, &scans)
	sanitizeComplianceScans(scans)
	larger := map[string]int{
		"Packages.Description": 128 << 10, "Results.Description": 64 << 10, "Results.Finding": 64 << 10, "Results.Actual": 64 << 10, "Results.Expected": 64 << 10,
		"Results.Remediation": 256 << 10, "Results.Title": 16 << 10, "Error": 16 << 10, "InstallWarning": 4 << 10,
	}
	checked := 0
	for _, v := range []any{report, docker, scans} {
		eachText(reflect.ValueOf(v), "", func(path string, s reflect.Value) {
			most := 1024
			if n, ok := larger[path]; ok {
				most = n
			}
			if checked++; s.Len() > most || !utf8.ValidString(s.String()) {
				t.Errorf("%s keeps %d bytes, want at most %d", path, s.Len(), most)
			}
		})
	}
	if checked < 50 {
		t.Errorf("only %d texts checked", checked)
	}
	for name, m := range map[string]map[string]string{"ports": docker.Containers[0].Ports, "labels": docker.Containers[0].Labels, "volume labels": docker.Volumes[0].Labels, "options": docker.Volumes[0].Options, "network labels": docker.Networks[0].Labels} {
		total := 0
		for k, v := range m {
			total += len(k) + len(v)
		}
		if total == 0 || total > 64<<10 {
			t.Errorf("%s keep %d bytes", name, total)
		}
	}
	if docker.Networks[0].IPAM != nil {
		t.Error("a large address pool is kept")
	}
}

func TestCleanTextMapKeepsWhatFits(t *testing.T) {
	in := map[string]string{"com.docker.compose.project": "web", "devcontainer.metadata": strings.Repeat("x", 7<<10), "": ""}
	if got := cleanTextMap(in); !reflect.DeepEqual(got, in) {
		t.Errorf("usual labels changed: %d of %d", len(got), len(in))
	}
	if cleanTextMap(nil) != nil {
		t.Error("no labels became an empty map")
	}
}

func TestCutInstallEvents(t *testing.T) {
	var events []map[string]interface{}
	for i := range 700 {
		events = append(events, map[string]interface{}{"step": fmt.Sprint(i), "message": strings.Repeat("x", 1<<20), "nested": []interface{}{1.0}, "done": true, "n": 1.0, "none": nil})
	}
	got := CutInstallEvents(events)
	b, _ := json.Marshal(got)
	if len(b) > 300<<10 || len(got) < 200 {
		t.Errorf("%d events take %d bytes", len(got), len(b))
	}
	if short := CutInstallEvents(make([]map[string]interface{}, 700)); len(short) != 500 {
		t.Errorf("%d of 700 short events", len(short))
	}
	if got[len(got)-1]["step"] != "699" || len(got[0]["message"].(string)) != 1024 || got[0]["nested"] != nil || got[0]["done"] != true || got[0]["n"] != 1.0 {
		t.Errorf("%d events, %d bytes, last %v", len(got), len(b), got[len(got)-1]["step"])
	}
	if CutInstallEvents(nil) != nil {
		t.Error("absent events became an empty list")
	}
}

func TestCutNames(t *testing.T) {
	names := make([]string, 20000)
	for i := range names {
		names[i] = "libexample-dev"
	}
	if got := cutNames(names[:4000]); len(got) != 4000 {
		t.Errorf("%d of 4,000 names kept", len(got))
	}
	if b, _ := json.Marshal(cutNames(names)); len(b) > maxNamesTotal+2 || len(b) < maxNamesTotal-100 {
		t.Errorf("%d bytes of names", len(b))
	}
}
