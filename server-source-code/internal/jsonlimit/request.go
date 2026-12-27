package jsonlimit

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
)

// What one request of a signed-in user may hold. The largest real one lists every host of an install.
const (
	requestValues = 100_000
	requestDepth  = 100
)

// RequestError refuses a request that holds more JSON than a user's request may, or that the server has no memory for now.
type RequestError struct {
	text string
	code int
}

func (e *RequestError) Error() string { return e.text }
func (e *RequestError) status() int   { return e.code }

type refusal interface {
	error
	status() int
}

var (
	errRequestValues = &RequestError{"The request is too large: it holds more than 100,000 values", http.StatusRequestEntityTooLarge}
	errRequestDepth  = &RequestError{"The request is too large: it is nested more than 100 levels deep", http.StatusRequestEntityTooLarge}
	errRequestBusy   = &RequestError{"The server is busy with other large requests. Try again in a few seconds", http.StatusServiceUnavailable}
)

// Busy refuses r because other large requests hold the memory for them.
func Busy(r *http.Request) error { return refuse(r, errRequestBusy) }

// Values returns how many values raw holds, or a RequestError when they are more than a request may hold.
func Values(r *http.Request, raw []byte) (int, error) {
	c := &counter{r: r}
	for _, b := range raw {
		if c.count(b); c.err != nil {
			return 0, refuse(r, c.err)
		}
	}
	return c.values, nil
}

// NewDecoder decodes the body of r and stops with a RequestError at the first value over the limit.
func NewDecoder(r *http.Request) *json.Decoder { return json.NewDecoder(&counter{r: r}) }

// ReadAll reads the body of r and stops with a RequestError at the first value over the limit.
func ReadAll(r *http.Request) ([]byte, error) { return io.ReadAll(&counter{r: r}) }

// counter counts the entries of all lists and objects while the body passes through. It does not check the JSON.
type counter struct {
	r                         *http.Request
	values, depth             int
	inString, escaped, opened bool
	err                       *RequestError
}

func (c *counter) Read(p []byte) (int, error) {
	if c.err != nil {
		return 0, c.err
	}
	n, err := c.r.Body.Read(p)
	for i, b := range p[:n] {
		if c.count(b); c.err != nil {
			return i, refuse(c.r, c.err)
		}
	}
	return n, err
}

func (c *counter) count(b byte) {
	switch {
	case c.escaped:
		c.escaped = false
		return
	case c.inString:
		c.escaped, c.inString = b == '\\', b != '"'
		return
	case b == ' ', b == '\t', b == '\n', b == '\r':
		return
	}
	if c.opened && b != ']' && b != '}' {
		c.values++
	}
	c.opened = b == '[' || b == '{'
	switch b {
	case '"':
		c.inString = true
	case ',':
		c.values++
	case '[', '{':
		c.depth++
	case ']', '}':
		c.depth--
	}
	switch {
	case c.values > requestValues:
		c.err = errRequestValues
	case c.depth > requestDepth:
		c.err = errRequestDepth
	}
}

func refuse(r *http.Request, err refusal) error {
	if a, ok := r.Context().Value(answerKey{}).(*answer); ok {
		a.err = err
	}
	return err
}

type answerKey struct{}

type answer struct {
	http.ResponseWriter
	err            refusal
	begun, refused bool
}

// Answer turns whatever a handler answers to a refused body into a 413 that says what is too large, a 400 that names the
// field, or a 503 when the server is busy.
func Answer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		a := &answer{ResponseWriter: w}
		next.ServeHTTP(a, r.WithContext(context.WithValue(r.Context(), answerKey{}, a)))
	})
}

func (a *answer) Unwrap() http.ResponseWriter { return a.ResponseWriter }

func (a *answer) WriteHeader(code int) {
	if a.refused {
		return
	}
	if a.err == nil || a.begun {
		a.begun = true
		a.ResponseWriter.WriteHeader(code)
		return
	}
	a.refused = true
	write(a.ResponseWriter, a.err)
}

// Answer answers the refused request.
func (e *RequestError) Answer(w http.ResponseWriter) { write(w, e) }

func write(w http.ResponseWriter, err refusal) {
	w.Header().Del("Content-Length")
	w.Header().Set("Content-Type", "application/json")
	if err.status() == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", "5")
	}
	w.WriteHeader(err.status())
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func (a *answer) Write(b []byte) (int, error) {
	if a.err != nil && !a.begun {
		a.WriteHeader(a.err.status())
	}
	if a.refused {
		return len(b), nil
	}
	a.begun = true
	return a.ResponseWriter.Write(b)
}
