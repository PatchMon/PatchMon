package handler

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// hashedPiece is how much of a text is encoded at a time.
const hashedPiece = 32 << 10

// canonicalHash is the SHA-256 of json.Marshal(v), written piece by piece, because the whole can take six times the memory of v.
// Agents hash json.Marshal(v), so the bytes must stay the same.
func canonicalHash(v any) (string, error) {
	h := sha256.New()
	w := &canonicalWriter{Writer: bufio.NewWriterSize(h, hashedPiece)}
	w.value(reflect.ValueOf(v))
	if w.err != nil {
		return "", w.err
	}
	if err := w.Flush(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type canonicalWriter struct {
	*bufio.Writer
	err error
}

func (w *canonicalWriter) value(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		w.text(v.String())
	case reflect.Bool:
		_, _ = w.WriteString(strconv.FormatBool(v.Bool()))
	case reflect.Int, reflect.Int32, reflect.Int64:
		_, _ = w.WriteString(strconv.FormatInt(v.Int(), 10))
	case reflect.Slice:
		if v.IsNil() {
			_, _ = w.WriteString("null")
			return
		}
		if v.Type().Elem().Kind() == reflect.Uint8 {
			w.marshal(v)
			return
		}
		_ = w.WriteByte('[')
		for i := range v.Len() {
			if i > 0 {
				_ = w.WriteByte(',')
			}
			w.value(v.Index(i))
		}
		_ = w.WriteByte(']')
	case reflect.Struct:
		fields := canonicalFields(v.Type())
		if fields == nil {
			w.marshal(v)
			return
		}
		sep := byte('{')
		for _, f := range fields {
			fv := v.Field(f.index)
			if f.omitEmpty && emptyValue(fv) {
				continue
			}
			_ = w.WriteByte(sep)
			sep = ','
			_, _ = w.WriteString(f.name)
			w.value(fv)
		}
		if sep == '{' {
			_ = w.WriteByte('{')
		}
		_ = w.WriteByte('}')
	default:
		w.marshal(v)
	}
}

func (w *canonicalWriter) marshal(v reflect.Value) {
	b, err := json.Marshal(v.Interface())
	if err != nil {
		w.err = err
		return
	}
	_, _ = w.Write(b)
}

func (w *canonicalWriter) text(s string) {
	_ = w.WriteByte('"')
	for len(s) > 0 {
		n := pieceEnd(s, hashedPiece)
		w.piece(s[:n])
		s = s[n:]
	}
	_ = w.WriteByte('"')
}

func (w *canonicalWriter) piece(s string) {
	if plainText(s) {
		_, _ = w.WriteString(s)
		return
	}
	b, err := json.Marshal(s)
	if err != nil {
		w.err = err
		return
	}
	_, _ = w.Write(b[1 : len(b)-1])
}

func plainText(s string) bool {
	for i := range len(s) {
		if c := s[i]; c < ' ' || c > '~' || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			return false
		}
	}
	return true
}

// pieceEnd is where a piece of at most n bytes ends without cutting a character in two. Between two bytes that are not part of one
// character, valid or not, every place is as good as another.
func pieceEnd(s string, n int) int {
	if len(s) <= n {
		return len(s)
	}
	for i := n; i > n-utf8.UTFMax; i-- {
		if utf8.RuneStart(s[i]) {
			return i
		}
	}
	return n
}

type canonicalField struct {
	index     int
	name      string
	omitEmpty bool
}

var canonicalTypes sync.Map

// canonicalFields is nil for a type this writer leaves to encoding/json.
func canonicalFields(t reflect.Type) []canonicalField {
	if f, ok := canonicalTypes.Load(t); ok {
		return f.([]canonicalField)
	}
	fields := readCanonicalFields(t)
	canonicalTypes.Store(t, fields)
	return fields
}

func readCanonicalFields(t reflect.Type) []canonicalField {
	if t.Implements(reflect.TypeFor[json.Marshaler]()) || reflect.PointerTo(t).Implements(reflect.TypeFor[json.Marshaler]()) {
		return nil
	}
	var fields []canonicalField
	for i := range t.NumField() {
		f := t.Field(i)
		name, options, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.Anonymous || !f.IsExported() || name == "" || name == "-" || (options != "" && options != "omitempty") {
			return nil
		}
		quoted, err := json.Marshal(name)
		if err != nil {
			return nil
		}
		fields = append(fields, canonicalField{index: i, name: string(quoted) + ":", omitEmpty: options == "omitempty"})
	}
	return fields
}

func emptyValue(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() == 0
	case reflect.Struct:
		return false
	default:
		return v.IsZero()
	}
}
