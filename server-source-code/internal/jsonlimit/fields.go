package jsonlimit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"
)

// FieldError refuses a value that is longer than its field may be.
type FieldError struct {
	Field string
	Max   int
	text  bool
}

func (e *FieldError) Error() string {
	if e.text {
		return fmt.Sprintf("%s must be at most %d characters", e.Field, e.Max)
	}
	return fmt.Sprintf("%s must be at most %d KB", e.Field, e.Max>>10)
}

func (e *FieldError) status() int { return http.StatusBadRequest }

// Decode decodes the body of r into v like NewDecoder, then refuses a field longer than its tag allows: max:"255" is
// characters for a text and bytes for anything else.
func Decode(r *http.Request, v any) error {
	if err := NewDecoder(r).Decode(v); err != nil {
		return err
	}
	return checkFields(r, v)
}

// Unmarshal is Decode for a body that Values has accepted.
func Unmarshal(r *http.Request, raw []byte, v any) error {
	if err := json.Unmarshal(raw, v); err != nil {
		return err
	}
	return checkFields(r, v)
}

func checkFields(r *http.Request, v any) error {
	if e := tooLong(reflect.ValueOf(v)); e != nil {
		return refuse(r, e)
	}
	return nil
}

func tooLong(v reflect.Value) *FieldError {
	if v = reflect.Indirect(v); v.Kind() != reflect.Struct {
		return nil
	}
	for i := range v.NumField() {
		f := v.Type().Field(i)
		if f.Anonymous {
			if e := tooLong(v.Field(i)); e != nil {
				return e
			}
		}
		if limit, err := strconv.Atoi(f.Tag.Get("max")); err == nil {
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if e := over(name, v.Field(i), limit); e != nil {
				return e
			}
		}
	}
	return nil
}

// CheckMap refuses an entry of m that is longer than limits allows, for a body without a struct.
func CheckMap(m map[string]any, limits map[string]int) error {
	for name, limit := range limits {
		if e := over(name, reflect.ValueOf(m[name]), limit); e != nil {
			return e
		}
	}
	return nil
}

func over(name string, v reflect.Value, limit int) *FieldError {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	if v.Kind() == reflect.String {
		if utf8.RuneCountInString(v.String()) > limit {
			return &FieldError{name, limit, true}
		}
		return nil
	}
	if jsonSize(v) > limit {
		return &FieldError{name, limit, false}
	}
	return nil
}

// jsonSize is about how long v is as JSON.
func jsonSize(v reflect.Value) int {
	n := 2
	switch v.Kind() {
	case reflect.Invalid:
		return 0
	case reflect.Pointer, reflect.Interface:
		return jsonSize(v.Elem())
	case reflect.String:
		return n + v.Len()
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return v.Len()
		}
		for i := range v.Len() {
			n += jsonSize(v.Index(i)) + 1
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			n += jsonSize(it.Key()) + jsonSize(it.Value()) + 2
		}
	case reflect.Struct:
		for i := range v.NumField() {
			n += len(v.Type().Field(i).Name) + jsonSize(v.Field(i)) + 4
		}
	default:
		return 4
	}
	return n
}
