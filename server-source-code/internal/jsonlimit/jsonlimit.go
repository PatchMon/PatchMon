// Package jsonlimit counts the entries of every list in a JSON body before the body is decoded.
package jsonlimit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxDepth = 32
	// openEntry is about what an entry of a map or a free-form value takes in memory.
	openEntry = 40
)

var (
	// ErrInvalid is returned for a body that is not JSON.
	ErrInvalid = errors.New("not valid JSON")
	// ErrDepth is returned for a body nested deeper than any agent sends.
	ErrDepth = errors.New("nested too deeply")
)

// LimitError is a list with more entries than its limit.
type LimitError struct {
	List string
	Max  int
}

func (e *LimitError) Error() string {
	return fmt.Sprintf("too many entries in %s (at most %d)", e.List, e.Max)
}

// MaxText is the most bytes one text may have unless the shape says otherwise.
const MaxText = 1 << 20

// TextError is a text longer than its limit. Text is empty for one outside every named field.
type TextError struct {
	Text string
	Max  int
}

func (e *TextError) Error() string {
	return fmt.Sprintf("a text in %q is longer than %d bytes", e.Text, e.Max)
}

// Counts is what a body holds.
type Counts struct {
	// Lists is the number of entries in each list, by its path.
	Lists map[string]int
	// Growth is how many bytes the texts gain when they are decoded and written as JSON again: a byte that is not UTF-8 becomes three, and
	// U+2028 and U+2029 are written with an escape.
	Growth int64
}

// Shape is the lists of T and the most entries each may hold.
type Shape[T any] struct {
	root *node
	text int
}

// Text returns the shape with another limit for each text, in bytes as sent.
func (s *Shape[T]) Text(most int) *Shape[T] {
	return &Shape[T]{root: s.root, text: most}
}

type node struct {
	path  string
	size  int64
	limit int
	list  bool
	open  bool
	kids  map[string]*node
}

// For builds the shape of T from the limit of each list, named by its JSON path ("scans.results"). A limit covers all lists at that path
// together. In a map or a free-form value every entry counts, at any depth.
// It panics when a list of T has no limit, when a limit names no list of T, or when two fields answer to the same name, so that a new field
// cannot go unlimited.
func For[T any](limits map[string]int) *Shape[T] {
	b := builder{limits: limits, used: map[string]bool{}}
	root := &node{}
	b.fields(root, reflect.TypeFor[T](), &names{}, 0)
	for path := range limits {
		if !b.used[path] {
			b.problems = append(b.problems, path+" is not a list")
		}
	}
	if len(b.problems) > 0 {
		sort.Strings(b.problems)
		panic(fmt.Sprintf("jsonlimit: %s: %s", reflect.TypeFor[T](), strings.Join(b.problems, ", ")))
	}
	return &Shape[T]{root: root, text: MaxText}
}

// names are the JSON names in one struct, those of its embedded structs included.
type names []string

type builder struct {
	limits   map[string]int
	used     map[string]bool
	problems []string
}

var (
	rawMessage  = reflect.TypeFor[json.RawMessage]()
	timeType    = reflect.TypeFor[time.Time]()
	unmarshaler = reflect.TypeFor[json.Unmarshaler]()
)

func deref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

func (b *builder) fields(n *node, t reflect.Type, seen *names, depth int) {
	t = deref(t)
	if t.Kind() != reflect.Struct || depth > maxDepth {
		b.problems = append(b.problems, fmt.Sprintf("%q is not a plain struct", n.path))
		return
	}
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if f.Anonymous && name == "" && deref(f.Type).Kind() == reflect.Struct {
			b.fields(n, f.Type, seen, depth+1)
			continue
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		if slices.ContainsFunc(*seen, func(other string) bool { return strings.EqualFold(name, other) }) {
			b.problems = append(b.problems, fmt.Sprintf("two fields of %q are called %s", n.path, name))
		}
		*seen = append(*seen, name)
		b.field(n, name, f.Type, depth)
	}
}

func (b *builder) field(parent *node, name string, t reflect.Type, depth int) {
	n := &node{path: strings.TrimPrefix(parent.path+"."+name, ".")}
	t = deref(t)
	switch {
	case t == rawMessage:
		n.open = true
	case t == timeType:
		return
	case reflect.PointerTo(t).Implements(unmarshaler):
		b.problems = append(b.problems, n.path+" decodes itself")
		return
	case t.Kind() == reflect.Map, t.Kind() == reflect.Interface:
		n.open = true
	case t.Kind() == reflect.Slice, t.Kind() == reflect.Array:
		n.list = true
		switch el := deref(t.Elem()); {
		case el == timeType:
		case el == rawMessage:
			n.open = true
		case reflect.PointerTo(el).Implements(unmarshaler):
			b.problems = append(b.problems, n.path+" holds a type that decodes itself")
		case el.Kind() == reflect.Struct:
			b.fields(n, el, &names{}, depth+1)
		case el.Kind() == reflect.Map, el.Kind() == reflect.Interface, el.Kind() == reflect.Slice, el.Kind() == reflect.Array:
			n.open = true
		}
	case t.Kind() == reflect.Struct:
		b.fields(n, t, &names{}, depth+1)
		if len(n.kids) == 0 {
			return
		}
	default:
		return
	}
	if n.list || n.open {
		n.size = openEntry
		if !n.open {
			n.size = int64(t.Elem().Size())
		}
		limit, ok := b.limits[n.path]
		if !ok || limit <= 0 {
			b.problems = append(b.problems, n.path+" has no limit")
		}
		n.limit, b.used[n.path] = limit, true
	}
	if parent.kids == nil {
		parent.kids = map[string]*node{}
	}
	parent.kids[name] = n
}

// Decode counts the entries of raw and decodes it into v.
func (s *Shape[T]) Decode(raw []byte, v *T) error {
	counts, err := s.Count(raw)
	if err != nil {
		return err
	}
	return s.DecodeCounted(raw, counts, v)
}

// DecodeCounted decodes raw into v once Count has accepted it. Lists outside other lists are sized once, from their counts.
func (s *Shape[T]) DecodeCounted(raw []byte, counts Counts, v *T) error {
	size(s.root, reflect.ValueOf(v).Elem(), counts)
	return json.Unmarshal(raw, v)
}

// Size is what the counted lists take in memory once decoded, without their text.
func (s *Shape[T]) Size(counts Counts) int64 {
	return s.root.total(counts)
}

func (n *node) total(counts Counts) int64 {
	sum := int64(counts.Lists[n.path]) * n.size
	for _, kid := range n.kids {
		sum += kid.total(counts)
	}
	return sum
}

func size(parent *node, v reflect.Value, counts Counts) {
	for f, fv := range v.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		n := parent.kids[name]
		switch {
		case n == nil || !fv.CanSet():
		case n.list && fv.Kind() == reflect.Slice && counts.Lists[n.path] > 0:
			fv.Set(reflect.MakeSlice(fv.Type(), 0, counts.Lists[n.path]))
		case !n.list && !n.open && fv.Kind() == reflect.Struct:
			size(n, fv, counts)
		}
	}
}

type frame struct {
	n       *node
	arr     bool
	key     []byte
	wantKey bool
}

var plainName = regexp.MustCompile(`^"[A-Za-z0-9_-]{1,64}"$`)

func textPath(stack []frame) string {
	if len(stack) == 0 {
		return ""
	}
	top := stack[len(stack)-1]
	if top.arr || top.wantKey || !plainName.Match(top.key) {
		return top.n.path
	}
	return strings.TrimPrefix(top.n.path+"."+string(top.key[1:len(top.key)-1]), ".")
}

// Count walks raw without decoding it and returns the entries at each path, or a LimitError at the first list above its limit, or a TextError
// at the first text that is too long. What T has no field for is not checked, because it is not decoded either.
func (s *Shape[T]) Count(raw []byte) (Counts, error) {
	if !json.Valid(raw) {
		return Counts{}, ErrInvalid
	}
	stack := make([]frame, 0, maxDepth)
	counts := Counts{Lists: map[string]int{}}
	enter := func() (*node, error) {
		if len(stack) == 0 {
			return s.root, nil
		}
		top := &stack[len(stack)-1]
		if top.n == nil {
			return nil, nil
		}
		if top.n.open || (top.arr && top.n.list) {
			counts.Lists[top.n.path]++
			if counts.Lists[top.n.path] > top.n.limit {
				return nil, &LimitError{List: top.n.path, Max: top.n.limit}
			}
		}
		if top.arr || top.n.open {
			return top.n, nil
		}
		return child(top.n, top.key), nil
	}
	for i := 0; i < len(raw); {
		switch c := raw[i]; c {
		case ' ', '\t', '\n', '\r', ':':
			i++
		case ',':
			if n := len(stack); n > 0 && !stack[n-1].arr {
				stack[n-1].wantKey = true
			}
			i++
		case '}', ']':
			stack = stack[:len(stack)-1]
			i++
		case '"':
			end, growth := skipString(raw, i)
			if len(stack) == 0 || stack[len(stack)-1].n != nil {
				if end-i-2 > s.text {
					return Counts{}, &TextError{Text: textPath(stack), Max: s.text}
				}
				counts.Growth += growth
			}
			if n := len(stack); n > 0 && !stack[n-1].arr && stack[n-1].wantKey {
				stack[n-1].key, stack[n-1].wantKey = raw[i:end], false
			} else if _, err := enter(); err != nil {
				return Counts{}, err
			}
			i = end
		case '{', '[':
			n, err := enter()
			if err != nil {
				return Counts{}, err
			}
			if len(stack) >= maxDepth {
				return Counts{}, ErrDepth
			}
			stack = append(stack, frame{n: n, arr: c == '[', wantKey: c == '{'})
			i++
		default:
			if _, err := enter(); err != nil {
				return Counts{}, err
			}
			for i < len(raw) && !literalEnd(raw[i]) {
				i++
			}
		}
	}
	return counts, nil
}

func literalEnd(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', ',', ']', '}':
		return true
	}
	return false
}

func skipString(raw []byte, i int) (end int, growth int64) {
	for j := i + 1; j < len(raw); j++ {
		switch c := raw[j]; {
		case c == '\\':
			j++
		case c == '"':
			return j + 1, growth
		case c >= utf8.RuneSelf:
			r, size := utf8.DecodeRune(raw[j:])
			switch {
			case r == utf8.RuneError && size == 1:
				growth += 2
			case r == '\u2028' || r == '\u2029':
				growth += 3
			}
			j += size - 1
		}
	}
	return len(raw), growth
}

// child matches a quoted key the way encoding/json does: unescaped, and case-insensitive when no name is the same.
func child(n *node, quoted []byte) *node {
	if len(n.kids) == 0 {
		return nil
	}
	key := quoted[1 : len(quoted)-1]
	if bytes.IndexByte(key, '\\') >= 0 {
		var s string
		if json.Unmarshal(quoted, &s) != nil {
			return nil
		}
		key = []byte(s)
	}
	if kid, ok := n.kids[string(key)]; ok {
		return kid
	}
	for name, kid := range n.kids {
		if strings.EqualFold(string(key), name) {
			return kid
		}
	}
	return nil
}
