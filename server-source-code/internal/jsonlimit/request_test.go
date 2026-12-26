package jsonlimit

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
)

func request(body io.Reader) *http.Request {
	return httptest.NewRequest(http.MethodPost, "/", body)
}

func list(item string, n int) string { return "[" + strings.Repeat(item+",", n-1) + item + "]" }

func nested(open, shut string, n int) string {
	return strings.Repeat(open, n) + strings.Repeat(shut, n)
}

func TestRequestLimits(t *testing.T) {
	for name, c := range map[string]struct {
		body string
		want error
	}{
		"as many numbers as fit":       {list(`1`, requestValues), nil},
		"one more":                     {list(`1`, requestValues+1), errRequestValues},
		"empty lists":                  {list(`[]`, requestValues), nil},
		"objects count with entries":   {list(`{"a":1}`, requestValues/2), nil},
		"one object more":              {list(`{"a":1}`, requestValues/2+1), errRequestValues},
		"spread over many lists":       {`{"a":` + list(`1`, requestValues/2) + `,"b":` + list(`1`, requestValues/2) + `}`, errRequestValues},
		"with spaces":                  {list(" 1 \n", requestValues+1), errRequestValues},
		"10,000 host IDs":              {`{"host_ids":` + list(`"6f1c2d3e-0000-4000-8000-000000000001"`, 10_000) + `}`, nil},
		"text full of brackets":        {`"` + strings.Repeat(`[{,\"\\`, 200_000) + `"`, nil},
		"as deep as fits":              {nested("[", "]", requestDepth), nil},
		"one level deeper":             {nested("[", "]", requestDepth+1), errRequestDepth},
		"deep objects":                 {strings.Repeat(`{"a":`, requestDepth+1) + `1` + strings.Repeat(`}`, requestDepth+1), errRequestDepth},
		"many shallow lists in a list": {list(nested("[", "]", requestDepth-1), 900), nil},
	} {
		for how, wrap := range map[string]func(io.Reader) io.Reader{
			"at once":  func(r io.Reader) io.Reader { return r },
			"in parts": iotest.HalfReader,
		} {
			var v any
			err := NewDecoder(request(wrap(strings.NewReader(c.body)))).Decode(&v)
			if !errors.Is(err, c.want) {
				t.Errorf("%s, %s: %v, want %v", name, how, err, c.want)
			}
		}
	}
}

func TestABrokenBodyIsNotTooLarge(t *testing.T) {
	for body, want := range map[string]error{
		`{"a":[1,2`: io.ErrUnexpectedEOF, ``: io.EOF, `{"a":"unfinished`: io.ErrUnexpectedEOF,
	} {
		var v any
		if err := NewDecoder(request(strings.NewReader(body))).Decode(&v); !errors.Is(err, want) {
			t.Errorf("%q: %v, want %v", body, err, want)
		}
	}
	var syntax *json.SyntaxError
	var v any
	if err := NewDecoder(request(strings.NewReader(`{"a":]}`))).Decode(&v); !errors.As(err, &syntax) {
		t.Errorf("got %v", err)
	}
}

func randomValue(r *rand.Rand, depth int) (any, int) {
	kinds := 6
	if depth > 6 {
		kinds = 4
	}
	switch r.IntN(kinds) {
	case 0:
		return r.IntN(1000), 0
	case 1:
		return nil, 0
	case 2:
		return r.IntN(2) == 0, 0
	case 3:
		return []string{"", `"`, `\`, `[,]`, `{"a":1}`, "é\n", `\"`, `\\"`}[r.IntN(8)], 0
	case 4:
		out, n := []any{}, 0
		for range r.IntN(5) {
			v, k := randomValue(r, depth+1)
			out, n = append(out, v), n+k+1
		}
		return out, n
	}
	out, n := map[string]any{}, 0
	for i := range r.IntN(5) {
		v, k := randomValue(r, depth+1)
		out[string(rune('a'+i))+`,"[`], n = v, n+k+1
	}
	return out, n
}

func TestCountsLikeTheDecoder(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 5000 {
		v, want := randomValue(r, 0)
		plain, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		spaced, _ := json.MarshalIndent(v, " ", "\t")
		for _, body := range [][]byte{plain, spaced} {
			c := &counter{r: request(bytes.NewReader(body))}
			var got any
			if err := json.NewDecoder(c).Decode(&got); err != nil || c.values != want || c.depth != 0 {
				t.Fatalf("%s: %d values at depth %d, want %d (%v)", body, c.values, c.depth, want, err)
			}
		}
	}
}

func TestARefusedBodyTakesLittleMemory(t *testing.T) {
	const five = 5 << 20
	for name, item := range map[string]string{"alert settings": `{}`, "channel config": `{"a":{"b":{"c":{}}}}`, "columns": `[0]`} {
		body := list(item, five/(len(item)+1))
		var v any
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		err := NewDecoder(request(strings.NewReader(body))).Decode(&v)
		runtime.ReadMemStats(&after)
		if got := (after.TotalAlloc - before.TotalAlloc) >> 20; !errors.Is(err, errRequestValues) || got > 10 {
			t.Errorf("%s: %d MiB for a 5 MiB body, %v", name, got, err)
		}
	}
}

func TestAnswer(t *testing.T) {
	big := list(`1`, requestValues+1)
	decode := func(r *http.Request) error { var v any; return NewDecoder(r).Decode(&v) }
	for name, c := range map[string]struct {
		body    string
		handler http.HandlerFunc
		code    int
		text    string
	}{
		"the handler answers 400": {big, func(w http.ResponseWriter, r *http.Request) {
			if decode(r) != nil {
				w.Header().Set("Content-Length", "3")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, "bad")
			}
		}, 413, `{"error":"The request is too large: it holds more than 100,000 values"}`},
		"the handler only writes": {nested("[", "]", 101), func(w http.ResponseWriter, r *http.Request) {
			_ = decode(r)
			_, _ = io.WriteString(w, "done")
			_, _ = io.WriteString(w, "more")
		}, 413, `{"error":"The request is too large: it is nested more than 100 levels deep"}`},
		"broken JSON": {`{`, func(w http.ResponseWriter, r *http.Request) {
			if decode(r) != nil {
				http.Error(w, "bad", http.StatusBadRequest)
			}
		}, 400, "bad"},
		"fine": {`{}`, func(w http.ResponseWriter, r *http.Request) {
			_ = decode(r)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, "made")
		}, 201, "made"},
	} {
		rec := httptest.NewRecorder()
		Answer(c.handler).ServeHTTP(rec, request(strings.NewReader(c.body)))
		if rec.Code != c.code || strings.TrimSpace(rec.Body.String()) != c.text || (c.code == 413 && rec.Header().Get("Content-Length") != "") {
			t.Errorf("%s: %d %q", name, rec.Code, rec.Body)
		}
	}
	srv := httptest.NewServer(Answer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Error(err)
		}
	})))
	defer srv.Close()
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		req, _ := http.NewRequest(method, srv.URL, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}
}

// The bodies read directly are from agents, or have a small limit of their own.
var directReads = map[string]int{
	"internal/handler/account_link_portal.go":        1,
	"internal/handler/compliance.go":                 1,
	"internal/handler/install.go":                    2,
	"internal/handler/integrations.go":               2,
	"internal/handler/integrations_docker_checks.go": 1,
	"internal/mcpserver/limits.go":                   1,
	"internal/mcpserver/tools.go":                    1,
	"ee/vuln/api.go":                                 1,
}

func TestRequestBodiesAreReadThroughTheLimit(t *testing.T) {
	direct := regexp.MustCompile(`(json\.NewDecoder|io\.ReadAll)\(.*\b(r|req|request)\.Body\b`)
	root := filepath.Join("..", "..")
	for _, dir := range []string{"internal", "ee"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "accountlinktest") {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			if got := len(direct.FindAll(src, -1)); got > directReads[filepath.ToSlash(rel)] {
				t.Errorf("%s reads a request body directly %d times, %d allowed: use decodeJSON or jsonlimit.NewDecoder", rel, got, directReads[filepath.ToSlash(rel)])
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
