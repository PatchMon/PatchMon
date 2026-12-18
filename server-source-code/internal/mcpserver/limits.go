package mcpserver

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"unicode"
)

const (
	maxOAuthBody      = 16 << 10
	maxOAuthJSONDepth = 32
)

func BoundOAuthInput(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > maxOAuthBody {
			fail(w, http.StatusRequestEntityTooLarge, "invalid_request")
			return
		}
		form, err := inspectForm(w, r)
		if err != nil {
			if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
				fail(w, http.StatusRequestEntityTooLarge, "invalid_request")
				return
			}
			fail(w, http.StatusBadRequest, "invalid_request")
			return
		}
		for _, values := range form {
			for _, v := range values {
				if !boundedValue(v) {
					fail(w, http.StatusBadRequest, "invalid_request")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// Parses a copy so the handler and fosite still parse the request exactly as before.
func inspectForm(w http.ResponseWriter, r *http.Request) (url.Values, error) {
	var body []byte
	if r.Body != nil && r.Body != http.NoBody {
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxOAuthBody))
		if err != nil {
			return nil, err
		}
		body = b
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	probe := r.Clone(r.Context())
	probe.Body = io.NopCloser(bytes.NewReader(body))
	probe.Form, probe.PostForm, probe.MultipartForm = nil, nil, nil
	_ = probe.ParseForm()
	if probe.ParseMultipartForm(maxOAuthBody) == nil && probe.MultipartForm != nil {
		_ = probe.MultipartForm.RemoveAll()
	}
	return probe.Form, nil
}

// Mirrors go-jose's ParseSigned: whitespace stripped, "{" selects the JSON serialisation, otherwise compact.
func boundedValue(v string) bool {
	s := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, v)
	if jsonDepth([]byte(s)) > maxOAuthJSONDepth {
		return false
	}
	if strings.HasPrefix(s, "{") {
		return boundedDocument([]byte(s), true)
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 && len(parts) != 5 {
		return true
	}
	for _, part := range parts {
		if b, err := decodeSegment(part); err == nil && !boundedDocument(b, false) {
			return false
		}
	}
	return true
}

func boundedDocument(b []byte, decodeStrings bool) bool {
	if jsonDepth(b) > maxOAuthJSONDepth {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var doc any
	if dec.Decode(&doc) != nil {
		return true
	}
	return boundedJSON(doc, decodeStrings)
}

func boundedJSON(v any, decodeStrings bool) bool {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			if k == "jwk" || k == "epk" || !boundedJSON(child, decodeStrings) {
				return false
			}
		}
	case []any:
		for _, child := range t {
			if !boundedJSON(child, decodeStrings) {
				return false
			}
		}
	case string:
		if decodeStrings {
			if b, err := decodeSegment(t); err == nil {
				return boundedDocument(b, false)
			}
		}
	}
	return true
}

func decodeSegment(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

func jsonDepth(b []byte) int {
	depth, deepest := 0, 0
	inString, escaped := false, false
	for _, c := range b {
		switch {
		case escaped:
			escaped = false
		case inString:
			switch c {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
		case c == '"':
			inString = true
		case c == '{' || c == '[':
			depth++
			if depth > deepest {
				deepest = depth
				if deepest > maxOAuthJSONDepth {
					return deepest
				}
			}
		case (c == '}' || c == ']') && depth > 0:
			depth--
		}
	}
	return deepest
}
