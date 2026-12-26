package jsonlimit

import (
	"bytes"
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

func TestForRefusesTwoFieldsWithOneName(t *testing.T) {
	type inner struct {
		Items []int `json:"items"`
	}
	type single struct {
		Items string `json:"Items"`
	}
	for name, build := range map[string]func(){
		"an embedded struct has the same list": func() {
			type outer struct {
				Items []item `json:"items"`
				inner
			}
			For[outer](limits)
		},
		"an embedded struct has the name in another case": func() {
			type outer struct {
				inner
				single
			}
			For[outer](limits)
		},
	} {
		msg := func() (msg string) {
			defer func() { msg, _ = recover().(string) }()
			build()
			return ""
		}()
		if !strings.Contains(strings.ToLower(msg), `two fields of "" are called items`) {
			t.Errorf("%s: %q", name, msg)
		}
	}
	type nested struct {
		Items    []inner `json:"items"`
		Settings struct {
			Items []int `json:"items"`
		} `json:"settings"`
	}
	For[nested](map[string]int{"items": 1, "items.items": 1, "settings.items": 1})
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

// decodedCounts is what encoding/json put into the lists of v, by path.
func decodedCounts(v *body) map[string]int {
	n := map[string]int{"items": len(v.Items), "settings.rules": len(v.Settings.Rules), "extra": len(v.Extra), "Events": len(v.Events), "Times": len(v.Times)}
	for _, l := range []struct {
		path  string
		items []item
	}{{"items", v.Items}, {"settings.rules", v.Settings.Rules}} {
		for _, i := range l.items {
			n[l.path+".tags"] += len(i.Tags)
			n[l.path+".labels"] += len(i.Labels)
			n[l.path+".pointers"] += len(i.Pointers)
		}
	}
	for _, e := range v.Events {
		n["Events"] += len(e)
	}
	return n
}

func unlimited() *Shape[body] {
	high := map[string]int{}
	for k := range limits {
		high[k] = 1 << 30
	}
	return For[body](high)
}

func TestCountIsWhatIsDecoded(t *testing.T) {
	shape := unlimited()
	for _, tc := range []struct {
		name, body string
		more       bool // the count covers entries that decoding overwrites or skips
	}{
		{"plain", `{"items":[{"tags":["a","b"],"labels":{"k":"v"}},{},{"pointers":[null,"x"]}],"extra":[1,2]}`, false},
		{"other case", `{"ITEMS":[{"Tags":["a","b"]},{}],"Settings":{"RULES":[{"tAgS":["a"]}]},"EXTRA":[1],"events":[{"a":1}]}`, false},
		{"special case folding", `{"itemſ":[{},{}],"ſettings":{"ruleſ":[{},{},{}]}}`, false},
		{"escaped names", `{"\u0069\u0074ems":[{"\u0074ags":["a"]}],"sett\u0069ngs":{"\u0052ules":[{}]}}`, false},
		{"an escape and case folding", `{"item\u017f":[{},{}]}`, false},
		{"escaped quotes and backslashes", `{"it\"ems":[1,2],"items\\":[1,2],"items":[{"tags":["\"]","\\"]}]}`, false},
		{"almost the name", `{"items ":[1],"item":[1],"itemss":[1],"items\u0000":[1],"settings.rules":[1]}`, false},
		{"entries of the wrong type", `{"extra":["a","b",{}],"items":[1,"a",[1,2],null]}`, true},
		{"the same name twice", `{"items":[{},{},{}],"items":[{"tags":["a"]}]}`, true},
		{"the same name in two cases", `{"items":[{}],"Items":[{},{}],"\u0069tems":[{}]}`, true},
		{"a list where an object belongs", `{"settings":[{"rules":[{},{}]}],"items":[{}]}`, true},
		{"an object where a list belongs", `{"items":{"tags":["a"],"0":{}},"extra":{"a":[1,2]},"settings":{"rules":{"tags":[1]}}}`, true},
		{"a list where a map belongs", `{"items":[{"labels":["a","b"]}]}`, true},
		{"null", `{"items":null,"settings":null,"extra":null,"raw":null,"any":null}`, false},
	} {
		raw := []byte(tc.body)
		counts, err := shape.Count(raw)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		var v body
		_ = json.Unmarshal(raw, &v)
		for path, decoded := range decodedCounts(&v) {
			if counts.Lists[path] < decoded || !tc.more && counts.Lists[path] != decoded {
				t.Errorf("%s: %s counted %d, decoded %d", tc.name, path, counts.Lists[path], decoded)
			}
		}
	}
}

func TestTextLimit(t *testing.T) {
	shape := For[body](limits).Text(10)
	long := strings.Repeat("x", 11)
	for _, tc := range []struct{ name, body, text string }{
		{"at the limit", `{"items":[{"name":"0123456789"}],"later":"0123456789"}`, "-"},
		{"field", `{"items":[{"name":"` + long + `"}]}`, "items.name"},
		{"field of a struct", `{"plain":{"name":"` + long + `"}}`, "-"},
		{"list of texts", `{"items":[{"tags":["","` + long + `"]}]}`, "items.tags"},
		{"map value", `{"items":[{"labels":{"key":"` + long + `"}}]}`, "items.labels.key"},
		{"map key", `{"items":[{"labels":{"` + long + `":""}}]}`, "items.labels"},
		{"free-form", `{"any":{"a":["` + long + `"]}}`, "any"},
		{"name of a field", `{"` + long + `":1}`, ""},
		{"value of the whole body", `"` + long + `"`, ""},
		{"a text where a list belongs", `{"items":"` + long + `"}`, "items"},
		{"a name nobody should print", `{"a<b":"` + long + `"}`, ""},
		{"escapes count as sent", `{"items":[{"name":"\u0041\u0041"}]}`, "items.name"},
		{"what is not decoded", `{"later":{"a":"` + long + `","b":["` + long + `"]}}`, "-"},
	} {
		_, err := shape.Count([]byte(tc.body))
		var text *TextError
		switch {
		case tc.text == "-" && err != nil:
			t.Errorf("%s: refused: %v", tc.name, err)
		case tc.text != "-" && (!errors.As(err, &text) || text.Text != tc.text || text.Max != 10):
			t.Errorf("%s: err = %v, want a text in %q", tc.name, err, tc.text)
		}
	}
	if _, err := For[body](limits).Count([]byte(`{"items":[{"name":"` + strings.Repeat("x", MaxText+1) + `"}]}`)); err == nil {
		t.Error("the default limit does not apply")
	}
	if _, err := For[body](limits).Count([]byte(`{"items":[{"name":"` + strings.Repeat("x", MaxText) + `"}]}`)); err != nil {
		t.Errorf("a text at the default limit: %v", err)
	}
}

func TestGrowthIsWhatDecodingAndWritingAdds(t *testing.T) {
	shape := unlimited()
	for _, text := range []string{"", "plain", "é日本🙂", "\xff", "\xe2\x80", "\u2028\u2029", "\xf0\x9f\x98a\xff\u2028", "\x80\x80\x80\x80\x80", "\ufffd"} {
		raw := []byte(`{"items":[{"name":"` + text + `"}],"plain":{"name":""}}`)
		counts, err := shape.Count(raw)
		if err != nil {
			t.Fatal(err)
		}
		var v body
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		enc := json.NewEncoder(&out)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v.Items[0].Name); err != nil {
			t.Fatal(err)
		}
		if got, want := counts.Growth, int64(out.Len()-len(text)-3); got != want {
			t.Errorf("%q: growth %d, want %d", text, got, want)
		}
	}
}

func FuzzCount(f *testing.F) {
	shape := unlimited()
	for _, s := range []string{`{"ITEMS":[{"tags":["a"],"labels":{"a":"b"}},{}],"items":[{}],"settings":{"rules":[{"pointers":["a"]}]},"Events":[{"a":[1]}]}`, `[]`, `"\""`, `{"raw":{"a":[1,{"b":null}]}}`, `{"\u0069tems":[1]}`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 1<<16 {
			return
		}
		counts, err := shape.Count(raw)
		if err != nil {
			return
		}
		var v body
		_ = json.Unmarshal(raw, &v)
		for path, decoded := range decodedCounts(&v) {
			if counts.Lists[path] < decoded {
				t.Fatalf("%q: %s counted %d, decoded %d", raw, path, counts.Lists[path], decoded)
			}
		}
	})
}
