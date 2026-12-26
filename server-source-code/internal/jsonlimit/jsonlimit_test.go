package jsonlimit

import (
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"
)

type item struct {
	Name     string            `json:"name"`
	Tags     []string          `json:"tags"`
	Labels   map[string]string `json:"labels"`
	Pointers []*string         `json:"pointers"`
	Pad      [32]uint64        `json:"-"`
}

type settings struct {
	Rules []item `json:"rules"`
}

type embedded struct {
	Extra []int `json:"extra"`
}

type body struct {
	embedded
	Items    []item          `json:"items"`
	Settings settings        `json:"settings"`
	Raw      json.RawMessage `json:"raw"`
	Any      interface{}     `json:"any"`
	Events   []map[string]any
	At       *time.Time `json:"at"`
	Times    []time.Time
	Plain    struct {
		Name string `json:"name"`
	} `json:"plain"`
}

var limits = map[string]int{
	"items": 5, "items.tags": 6, "items.labels": 4, "items.pointers": 3, "settings.rules": 3, "settings.rules.tags": 3, "settings.rules.labels": 3,
	"settings.rules.pointers": 3, "raw": 7, "any": 7, "Events": 4, "Times": 2, "extra": 3,
}

func many(n int, el string) string {
	return strings.TrimSuffix(strings.Repeat(el+",", n), ",")
}

func TestCount(t *testing.T) {
	shape := For[body](limits)
	for _, tc := range []struct {
		name, body, list string
	}{
		{"at the limit", `{"items":[` + many(5, `{}`) + `]}`, ""},
		{"objects", `{"items":[` + many(6, `{}`) + `]}`, "items"},
		{"numbers", `{"items":[` + many(6, `0`) + `]}`, "items"},
		{"strings", `{"items":[` + many(6, `"a,]}"`) + `]}`, "items"},
		{"null and booleans", `{"items":[null,true,false,null,true,false]}`, "items"},
		{"lists", `{"items":[` + many(6, `[]`) + `]}`, "items"},
		{"white space", "{ \"items\" :\n[ 0 ,\t0 , 0 , 0 , 0 , 0 ] }", "items"},
		{"other case", `{"ITEMS":[` + many(6, `0`) + `]}`, "items"},
		{"escaped name", `{"\u0069tems":[` + many(6, `0`) + `]}`, "items"},
		{"the same name twice", `{"items":[0,0,0],"items":[0,0,0]}`, "items"},
		{"total over all parents", `{"items":[{"tags":["","","",""]},{"tags":["","",""]}]}`, "items.tags"},
		{"map", `{"items":[{"labels":{"a":"","b":""}},{"labels":{"a":"","b":"","c":""}}]}`, "items.labels"},
		{"list in a struct", `{"settings":{"rules":[0,0,0,0]}}`, "settings.rules"},
		{"list in a list in a struct", `{"settings":{"rules":[{"tags":[1,2,3,4]}]}}`, "settings.rules.tags"},
		{"embedded struct", `{"extra":[0,0,0,0]}`, "extra"},
		{"free-form list", `{"any":[` + many(8, `0`) + `]}`, "any"},
		{"free-form object", `{"any":{"a":0,"b":0,"c":0,"d":0,"e":0,"f":0,"g":0,"h":0}}`, "any"},
		{"free-form, at any depth", `{"raw":[{"a":[0,0]},{"b":{"c":0,"d":[0]}}]}`, "raw"},
		{"free-form at the limit", `{"raw":[{"a":[0,0]},{"b":{"c":0}}]}`, ""},
		{"list of maps", `{"Events":[{"a":0},{"b":0},{}]}`, "Events"},
		{"list of times", `{"times":[0,0,0]}`, "Times"},
		{"names in a list of structs are not entries", `{"items":[{"name":"","a":0,"b":0,"c":0,"d":0,"e":0}]}`, ""},
		{"unknown names", `{"later":[` + many(1000, `{}`) + `],"plain":{"later":[` + many(1000, `0`) + `]}}`, ""},
		{"an object where a list belongs", `{"items":{"a":0,"b":0,"c":0,"d":0,"e":0,"f":0}}`, ""},
		{"not an object", `[` + many(1000, `0`) + `]`, ""},
		{"a string", `"items"`, ""},
	} {
		_, err := shape.Count([]byte(tc.body))
		var limit *LimitError
		switch {
		case tc.list == "" && err != nil:
			t.Errorf("%s: refused: %v", tc.name, err)
		case tc.list != "" && (!errors.As(err, &limit) || limit.List != tc.list || limit.Max != limits[tc.list]):
			t.Errorf("%s: err = %v, want the limit of %s", tc.name, err, tc.list)
		}
	}
	for _, bad := range []string{``, `{`, `{"items":[}`, `]`, `{"items":[]}}`, `{} {}`, `{"a"`} {
		if _, err := shape.Count([]byte(bad)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
	if _, err := shape.Count([]byte(`{"x":` + strings.Repeat("[", 40) + strings.Repeat("]", 40) + `}`)); !errors.Is(err, ErrDepth) {
		t.Errorf("deep body: err = %v", err)
	}
}

func TestDecodeReadsLikeEncodingJSON(t *testing.T) {
	shape := For[body](limits)
	raw := []byte(`{"extra":[1,2],"items":[{"name":"a","tags":["x"],"labels":{"k":"v"}},{"name":"b"}],"settings":{"rules":[{"name":"r"}]},` +
		`"raw":{"a":[1]},"any":[1,"2"],"Events":[{"a":1}],"at":"2026-12-25T00:00:00Z","plain":{"name":"p"},"later":1}`)
	var got, want body
	if err := shape.Decode(raw, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	if string(a) != string(b) {
		t.Errorf("decoded\n%s\nwant\n%s", a, b)
	}
	if cap(got.Items) != 2 || cap(got.Settings.Rules) != 1 {
		t.Errorf("lists were not sized from their counts: %d and %d", cap(got.Items), cap(got.Settings.Rules))
	}
	if got.Times != nil {
		t.Error("an absent list is no longer nil")
	}
}

func TestForNeedsALimitForEveryList(t *testing.T) {
	panicOf := func(build func()) (msg string) {
		defer func() { msg, _ = recover().(string) }()
		build()
		return ""
	}
	for name := range limits {
		short := map[string]int{}
		for k, v := range limits {
			if k != name {
				short[k] = v
			}
		}
		if msg := panicOf(func() { For[body](short) }); !strings.Contains(msg, name+" has no limit") {
			t.Errorf("without %s: %q", name, msg)
		}
	}
	extra := map[string]int{"plain.name": 1, "itms": 1}
	for k, v := range limits {
		extra[k] = v
	}
	if msg := panicOf(func() { For[body](extra) }); !strings.Contains(msg, "itms is not a list, plain.name is not a list") {
		t.Errorf("wrong names: %q", msg)
	}
	if msg := panicOf(func() { For[[]int](nil) }); msg == "" {
		t.Error("a type that is not a struct was accepted")
	}
	type opaque struct {
		One  selfDecoding   `json:"one"`
		Many []selfDecoding `json:"many"`
	}
	if msg := panicOf(func() { For[opaque](map[string]int{"many": 1}) }); !strings.Contains(msg, "many holds a type that decodes itself, one decodes itself") {
		t.Errorf("types that decode themselves: %q", msg)
	}
}

type selfDecoding struct{ entries []int }

func (s *selfDecoding) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &s.entries) }

func TestSize(t *testing.T) {
	shape := For[body](limits)
	counts, err := shape.Count([]byte(`{"items":[{"tags":["a","b"]},{}],"raw":[0,0],"plain":{"name":"p"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := shape.Size(counts), int64(2*unsafe.Sizeof(item{})+2*unsafe.Sizeof("")+2*openEntry); got != want {
		t.Errorf("size = %d, want %d", got, want)
	}
}

func TestARefusedBodyIsNotDecoded(t *testing.T) {
	shape := For[body](limits)
	raw := []byte(`{"items":[` + many(1<<20, `0`) + `]}`)
	var a, z runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	var v body
	err := shape.Decode(raw, &v)
	runtime.ReadMemStats(&z)
	if err == nil {
		t.Fatal("a million entries were accepted")
	}
	if got := z.TotalAlloc - a.TotalAlloc; got > 64<<10 {
		t.Errorf("refusing a %d KiB body allocated %d KiB", len(raw)>>10, got>>10)
	}
}

func FuzzCount(f *testing.F) {
	shape := For[body](limits)
	for _, s := range []string{`{"items":[{"tags":["a"]}]}`, `[]`, `"\""`, `{"raw":{"a":[1,{"b":null}]}}`, `{"\u0069tems":[1]}`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 1<<16 {
			return
		}
		if _, err := shape.Count(raw); err != nil {
			return
		}
		var v body
		if json.Unmarshal(raw, &v) == nil && (len(v.Items) > limits["items"] || len(v.Settings.Rules) > limits["settings.rules"] || len(v.Extra) > limits["extra"]) {
			t.Fatalf("%q decodes above a limit", raw)
		}
	})
}
